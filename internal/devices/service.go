package devices

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/ashtik/ashtik-manager/internal/audit"
	"github.com/ashtik/ashtik-manager/internal/crypto"
	"github.com/ashtik/ashtik-manager/internal/database"
	"github.com/ashtik/ashtik-manager/internal/events"
	"github.com/ashtik/ashtik-manager/internal/routeros"
	"github.com/ashtik/ashtik-manager/internal/settings"
)

// Errors returned by the service.
var (
	ErrNotFound           = errors.New("device not found")
	ErrNoCredentials      = errors.New("device has no SSH password")
	ErrHostKeyNotApproved = errors.New("SSH host key is not approved")
	ErrHostKeyMismatch    = errors.New("host key fingerprint mismatch")
)

// Deps are the service dependencies.
type Deps struct {
	DB                *database.DB
	Keyring           *crypto.Keyring
	Settings          *settings.Service
	Audit             *audit.Logger
	Events            events.Publisher
	Dialer            routeros.Dialer
	MaxSSHConcurrency int
}

// Service manages the device inventory and credentials.
type Service struct {
	db       *database.DB
	keyring  *crypto.Keyring
	settings *settings.Service
	audit    *audit.Logger
	events   events.Publisher
	dialer   routeros.Dialer
	sshSem   chan struct{}
}

// New creates a device service.
func New(d Deps) *Service {
	dialer := d.Dialer
	if dialer == nil {
		dialer = routeros.SSHDialer{}
	}
	pub := d.Events
	if pub == nil {
		pub = events.PublisherNop
	}
	maxSSH := d.MaxSSHConcurrency
	if maxSSH <= 0 {
		maxSSH = 8
	}
	return &Service{
		db: d.DB, keyring: d.Keyring, settings: d.Settings,
		audit: d.Audit, events: pub, dialer: dialer,
		sshSem: make(chan struct{}, maxSSH),
	}
}

// Dial opens a RouterOS client for a device, respecting the global SSH
// concurrency limit. The returned close function must always be called.
func (s *Service) Dial(ctx context.Context, id string) (*routeros.Client, func(), error) {
	d, err := s.Get(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	conn, err := s.LoadConn(ctx, d)
	if err != nil {
		return nil, nil, err
	}
	select {
	case s.sshSem <- struct{}{}:
	case <-ctx.Done():
		return nil, nil, ctx.Err()
	}
	release := func() { <-s.sshSem }

	t, err := s.dialer.Dial(conn)
	if err != nil {
		release()
		return nil, nil, err
	}
	cleanup := func() {
		_ = t.Close()
		release()
	}
	return routeros.NewClient(t), cleanup, nil
}

// EnsureOperable checks that credentials and an approved host key exist and
// that the host key has not changed.
func (s *Service) EnsureOperable(d Device) error {
	if d.HostKey == "" {
		return ErrHostKeyNotApproved
	}
	if d.HostKeyChangedAt != 0 {
		return ErrHostKeyNotApproved
	}
	return nil
}

// ApplyDefaults fills unset fields from global defaults.
func (s *Service) ApplyDefaults(in *Input) {
	if in.Port == 0 {
		in.Port = 22
	}
	setInt := func(p **int, v int) {
		if *p == nil {
			*p = intPtr(v)
		}
	}
	setBool := func(p **bool, v bool) {
		if *p == nil {
			*p = boolPtr(v)
		}
	}
	setInt(&in.PollInterval, s.settings.GetInt(settings.PollInterval))
	setInt(&in.CheckInterval, s.settings.GetInt(settings.CheckInterval))
	setInt(&in.InfoInterval, s.settings.GetInt(settings.InfoInterval))
	setInt(&in.InterfaceInterval, s.settings.GetInt(settings.InterfaceInterval))
	setInt(&in.LogInterval, s.settings.GetInt(settings.LogInterval))
	setInt(&in.UpdateCheckInterval, s.settings.GetInt(settings.DefaultCheckInterval))
	setInt(&in.UpdateDelayDays, s.settings.GetInt(settings.DefaultDelayDays))
	setInt(&in.Priority, 100)
	setInt(&in.BackupRetentionDays, s.settings.GetInt(settings.BackupRetentionDays))
	setBool(&in.MonitoringEnabled, true)
	setBool(&in.AutoUpdate, false)
	setBool(&in.Critical, false)
	setBool(&in.AllowCriticalAuto, false)
	setBool(&in.RouterbootAuto, false)
	setBool(&in.BackupEnabled, true)
	setBool(&in.NotificationsEnabled, true)
	if in.UpdateCheckTime == "" {
		in.UpdateCheckTime = s.settings.Get(settings.DefaultCheckTime)
	}
	if in.Channel == "" {
		in.Channel = s.settings.Get(settings.DefaultChannel)
	}
	if in.MaintenanceStart == "" {
		in.MaintenanceStart = s.settings.Get(settings.DefaultWindowStart)
	}
	if in.MaintenanceEnd == "" {
		in.MaintenanceEnd = s.settings.Get(settings.DefaultWindowEnd)
	}
	if in.AllowedWeekdays == "" {
		in.AllowedWeekdays = s.settings.Get(settings.DefaultWeekdays)
	}
	if in.BackupSchedule == "" {
		in.BackupSchedule = s.settings.Get(settings.DefaultWindowStart)
	}
	if in.MonitorInterfaces == nil {
		in.MonitorInterfaces = []string{}
	}
	if in.CheckTargets == nil {
		in.CheckTargets = []string{}
	}
	if in.TagIDs == nil {
		in.TagIDs = []int64{}
	}
}

// Create validates and stores a new device.
func (s *Service) Create(ctx context.Context, in Input, meta audit.Meta) (Device, error) {
	s.ApplyDefaults(&in)
	if err := ValidateInput(&in); err != nil {
		s.audit.Log(ctx, meta.Actor, "device.create", in.Name, "failure", meta.IP, map[string]string{"error": err.Error()})
		return Device{}, err
	}
	if err := s.validateGroup(ctx, in.GroupID); err != nil {
		return Device{}, err
	}
	if err := s.validateTags(ctx, in.TagIDs); err != nil {
		return Device{}, err
	}

	id, err := newID()
	if err != nil {
		return Device{}, err
	}
	now := time.Now().Unix()

	var hostKey, fingerprint string
	var approvedAt int64
	if strings.TrimSpace(in.HostKey) != "" {
		key, fp, err := parseHostKey(in.HostKey, in.HostKeyFingerprint)
		if err != nil {
			return Device{}, err
		}
		hostKey, fingerprint, approvedAt = key, fp, now
	}

	status := StatusUnknown
	detail := ""
	if !vOr(in.MonitoringEnabled, true) {
		status = StatusMonitoringDisabled
		detail = "monitoring disabled"
	} else if hostKey == "" {
		detail = "awaiting SSH host key approval"
	}

	err = s.db.Tx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO devices (
			id, name, host, port, username, group_id, description, monitoring_enabled,
			poll_interval, check_interval, info_interval, interface_interval, log_interval,
			update_check_interval, update_check_time, channel, auto_update, update_delay_days,
			maintenance_start, maintenance_end, allowed_weekdays, priority, critical,
			allow_critical_auto, routerboot_auto, backup_enabled, backup_schedule,
			backup_frequency, backup_weekday, backup_monthday, backup_retention_days,
			notifications_enabled, monitor_interfaces, check_targets,
			host_key, host_key_fingerprint, host_key_approved_at, host_key_changed_at,
			status, status_since, status_detail, created_at, updated_at
		) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			id, in.Name, in.Host, in.Port, in.Username, in.GroupID, in.Description, vOr(in.MonitoringEnabled, true),
			vOr(in.PollInterval, 30), vOr(in.CheckInterval, 15), vOr(in.InfoInterval, 600),
			vOr(in.InterfaceInterval, 60), vOr(in.LogInterval, 60), vOr(in.UpdateCheckInterval, 86400),
			in.UpdateCheckTime, in.Channel, vOr(in.AutoUpdate, false), vOr(in.UpdateDelayDays, 3),
			in.MaintenanceStart, in.MaintenanceEnd, in.AllowedWeekdays, vOr(in.Priority, 100),
			vOr(in.Critical, false), vOr(in.AllowCriticalAuto, false), vOr(in.RouterbootAuto, false),
			vOr(in.BackupEnabled, true), in.BackupSchedule, vOr(in.BackupFrequency, ""),
			vOr(in.BackupWeekday, 0), vOr(in.BackupMonthday, 0), vOr(in.BackupRetentionDays, 30),
			vOr(in.NotificationsEnabled, true), marshalStrings(in.MonitorInterfaces),
			marshalStrings(in.CheckTargets), hostKey, fingerprint, approvedAt, 0,
			status, now, detail, now, now)
		if err != nil {
			return err
		}
		if err := s.setTagsTx(ctx, tx, id, in.TagIDs); err != nil {
			return err
		}
		return s.setPasswordTx(ctx, tx, id, vOr(in.Password, ""))
	})
	if err != nil {
		return Device{}, err
	}
	s.audit.Log(ctx, meta.Actor, "device.create", id, "success", meta.IP, map[string]string{
		"name": in.Name, "host": in.Host, "port": fmt.Sprint(in.Port),
	})
	d, err := s.Get(ctx, id)
	if err != nil {
		return Device{}, err
	}
	s.events.Publish(events.TopicStatus, map[string]any{"device_id": d.ID, "status": d.Status})
	return d, nil
}

// Update replaces the editable configuration. A host or port change clears the
// approved host key: the new device must be verified again.
func (s *Service) Update(ctx context.Context, id string, in Input, meta audit.Meta) (Device, error) {
	existing, err := s.Get(ctx, id)
	if err != nil {
		return Device{}, err
	}

	if in.Name == "" {
		in.Name = existing.Name
	}
	if in.Host == "" {
		in.Host = existing.Host
	}
	if in.Username == "" {
		in.Username = existing.Username
	}
	if in.Port == 0 {
		in.Port = existing.Port
	}
	if in.Description == "" {
		in.Description = existing.Description
	}
	if in.ClearGroup {
		in.GroupID = nil
	} else if in.GroupID == nil {
		in.GroupID = existing.GroupID
	}
	if in.UpdateCheckTime == "" {
		in.UpdateCheckTime = existing.UpdateCheckTime
	}
	if in.Channel == "" {
		in.Channel = existing.Channel
	}
	if in.MaintenanceStart == "" {
		in.MaintenanceStart = existing.MaintenanceStart
	}
	if in.MaintenanceEnd == "" {
		in.MaintenanceEnd = existing.MaintenanceEnd
	}
	if in.AllowedWeekdays == "" {
		in.AllowedWeekdays = existing.AllowedWeekdays
	}
	if in.BackupSchedule == "" {
		in.BackupSchedule = existing.BackupSchedule
	}
	if in.BackupFrequency == nil {
		in.BackupFrequency = stringPtr(existing.BackupFrequency)
	}
	if in.BackupWeekday == nil {
		in.BackupWeekday = intPtr(existing.BackupWeekday)
	}
	if in.BackupMonthday == nil {
		in.BackupMonthday = intPtr(existing.BackupMonthday)
	}
	if in.MonitorInterfaces == nil {
		in.MonitorInterfaces = existing.MonitorInterfaces
	}
	if in.CheckTargets == nil {
		in.CheckTargets = existing.CheckTargets
	}
	// Fill unset numeric/boolean fields from the existing row.
	if in.PollInterval == nil {
		in.PollInterval = intPtr(existing.PollInterval)
	}
	if in.CheckInterval == nil {
		in.CheckInterval = intPtr(existing.CheckInterval)
	}
	if in.InfoInterval == nil {
		in.InfoInterval = intPtr(existing.InfoInterval)
	}
	if in.InterfaceInterval == nil {
		in.InterfaceInterval = intPtr(existing.InterfaceInterval)
	}
	if in.LogInterval == nil {
		in.LogInterval = intPtr(existing.LogInterval)
	}
	if in.UpdateCheckInterval == nil {
		in.UpdateCheckInterval = intPtr(existing.UpdateCheckInterval)
	}
	if in.AutoUpdate == nil {
		in.AutoUpdate = boolPtr(existing.AutoUpdate)
	}
	if in.UpdateDelayDays == nil {
		in.UpdateDelayDays = intPtr(existing.UpdateDelayDays)
	}
	if in.Priority == nil {
		in.Priority = intPtr(existing.Priority)
	}
	if in.Critical == nil {
		in.Critical = boolPtr(existing.Critical)
	}
	if in.AllowCriticalAuto == nil {
		in.AllowCriticalAuto = boolPtr(existing.AllowCriticalAuto)
	}
	if in.RouterbootAuto == nil {
		in.RouterbootAuto = boolPtr(existing.RouterbootAuto)
	}
	if in.BackupEnabled == nil {
		in.BackupEnabled = boolPtr(existing.BackupEnabled)
	}
	if in.BackupRetentionDays == nil {
		in.BackupRetentionDays = intPtr(existing.BackupRetentionDays)
	}
	if in.NotificationsEnabled == nil {
		in.NotificationsEnabled = boolPtr(existing.NotificationsEnabled)
	}
	if in.MonitoringEnabled == nil {
		in.MonitoringEnabled = boolPtr(existing.MonitoringEnabled)
	}
	if in.TagIDs == nil {
		in.TagIDs = existing.TagIDs
	}

	if err := ValidateInput(&in); err != nil {
		return Device{}, err
	}
	if err := s.validateGroup(ctx, in.GroupID); err != nil {
		return Device{}, err
	}
	if err := s.validateTags(ctx, in.TagIDs); err != nil {
		return Device{}, err
	}

	hostChanged := in.Host != existing.Host || in.Port != existing.Port
	status := existing.Status
	detail := existing.StatusDetail
	hostKey := existing.HostKey
	fingerprint := existing.HostKeyFingerprint
	approvedAt := existing.HostKeyApprovedAt
	changedAt := existing.HostKeyChangedAt

	if hostChanged {
		hostKey, fingerprint, approvedAt, changedAt = "", "", 0, 0
		status = StatusUnknown
		detail = "host changed; host key approval required"
	}
	if !vOr(in.MonitoringEnabled, true) {
		status = StatusMonitoringDisabled
		detail = "monitoring disabled"
	} else if status == StatusMonitoringDisabled {
		status = StatusUnknown
		detail = ""
	}

	now := time.Now().Unix()
	err = s.db.Tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE devices SET
			name=?, host=?, port=?, username=?, group_id=?, description=?, monitoring_enabled=?,
			poll_interval=?, check_interval=?, info_interval=?, interface_interval=?, log_interval=?,
			update_check_interval=?, update_check_time=?, channel=?, auto_update=?, update_delay_days=?,
			maintenance_start=?, maintenance_end=?, allowed_weekdays=?, priority=?, critical=?,
			allow_critical_auto=?, routerboot_auto=?, backup_enabled=?, backup_schedule=?,
			backup_frequency=?, backup_weekday=?, backup_monthday=?, backup_retention_days=?,
			notifications_enabled=?, monitor_interfaces=?, check_targets=?,
			host_key=?, host_key_fingerprint=?, host_key_approved_at=?, host_key_changed_at=?,
			status=?, status_since=?, status_detail=?, updated_at=?
			WHERE id=?`,
			in.Name, in.Host, in.Port, in.Username, in.GroupID, in.Description, vOr(in.MonitoringEnabled, true),
			vOr(in.PollInterval, 30), vOr(in.CheckInterval, 15), vOr(in.InfoInterval, 600),
			vOr(in.InterfaceInterval, 60), vOr(in.LogInterval, 60), vOr(in.UpdateCheckInterval, 86400),
			in.UpdateCheckTime, in.Channel, vOr(in.AutoUpdate, false), vOr(in.UpdateDelayDays, 3),
			in.MaintenanceStart, in.MaintenanceEnd, in.AllowedWeekdays, vOr(in.Priority, 100),
			vOr(in.Critical, false), vOr(in.AllowCriticalAuto, false), vOr(in.RouterbootAuto, false),
			vOr(in.BackupEnabled, true), in.BackupSchedule, vOr(in.BackupFrequency, ""),
			vOr(in.BackupWeekday, 0), vOr(in.BackupMonthday, 0), vOr(in.BackupRetentionDays, 30),
			vOr(in.NotificationsEnabled, true), marshalStrings(in.MonitorInterfaces),
			marshalStrings(in.CheckTargets), hostKey, fingerprint, approvedAt, changedAt,
			status, now, detail, now, id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		if err := s.setTagsTx(ctx, tx, id, in.TagIDs); err != nil {
			return err
		}
		if in.Password != nil {
			if err := s.setPasswordTx(ctx, tx, id, *in.Password); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return Device{}, err
	}
	s.audit.Log(ctx, meta.Actor, "device.update", id, "success", meta.IP, map[string]string{
		"name": in.Name, "host": in.Host, "host_changed": fmt.Sprint(hostChanged),
	})
	d, err := s.Get(ctx, id)
	if err != nil {
		return Device{}, err
	}
	s.events.Publish(events.TopicStatus, map[string]any{
		"device_id": d.ID, "status": d.Status, "detail": d.StatusDetail, "since": d.StatusSince,
	})
	return d, nil
}

// Delete removes a device and its dependent rows.
func (s *Service) Delete(ctx context.Context, id string, meta audit.Meta) error {
	d, err := s.Get(ctx, id)
	if err != nil {
		return err
	}
	res, err := s.db.ExecContext(ctx, `DELETE FROM devices WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	s.audit.Log(ctx, meta.Actor, "device.delete", id, "success", meta.IP, map[string]string{"name": d.Name, "host": d.Host})
	s.events.Publish(events.TopicStatus, map[string]any{"device_id": id, "status": "deleted"})
	return nil
}

// SetPassword encrypts and stores the SSH password; an empty value removes it.
func (s *Service) SetPassword(ctx context.Context, id, password string, meta audit.Meta) error {
	if _, err := s.Get(ctx, id); err != nil {
		return err
	}
	if err := s.db.Tx(ctx, func(tx *sql.Tx) error {
		return s.setPasswordTx(ctx, tx, id, password)
	}); err != nil {
		return err
	}
	s.audit.Log(ctx, meta.Actor, "device.password.change", id, "success", meta.IP,
		map[string]string{"password_set": fmt.Sprint(password != "")})
	return nil
}

func (s *Service) setPasswordTx(ctx context.Context, tx *sql.Tx, id, password string) error {
	if password == "" {
		_, err := tx.ExecContext(ctx, `DELETE FROM device_credentials WHERE device_id = ?`, id)
		return err
	}
	enc, err := s.keyring.EncryptString(password)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO device_credentials (device_id, password_enc, updated_at)
		VALUES (?, ?, ?)
		ON CONFLICT(device_id) DO UPDATE SET password_enc = excluded.password_enc, updated_at = excluded.updated_at`,
		id, enc, time.Now().Unix())
	return err
}

// Password decrypts the stored SSH password.
func (s *Service) Password(ctx context.Context, id string) (string, error) {
	var enc []byte
	err := s.db.QueryRowContext(ctx, `SELECT password_enc FROM device_credentials WHERE device_id = ?`, id).Scan(&enc)
	if database.IsNoRows(err) {
		return "", ErrNoCredentials
	}
	if err != nil {
		return "", err
	}
	pw, err := s.keyring.DecryptString(enc)
	if err != nil {
		return "", fmt.Errorf("decrypt device password: %w", err)
	}
	return pw, nil
}

// LoadConn builds SSH connection parameters for a device.
func (s *Service) LoadConn(ctx context.Context, d Device) (routeros.DeviceConn, error) {
	if d.HostKey == "" {
		return routeros.DeviceConn{}, ErrHostKeyNotApproved
	}
	pw, err := s.Password(ctx, d.ID)
	if err != nil {
		return routeros.DeviceConn{}, err
	}
	return routeros.DeviceConn{
		Host:            d.Host,
		Port:            d.Port,
		Username:        d.Username,
		Password:        pw,
		ApprovedKeyText: d.HostKey,
		DialTimeout:     s.settings.GetInt(settings.SSHDialTimeoutSeconds),
		CommandTimeout:  s.settings.GetInt(settings.SSHCommandTimeoutSeconds),
	}, nil
}

// TestConnection performs the one-time fingerprint scan and returns device
// details. The host key is accepted for this session only so the admin can
// compare the fingerprint; nothing is stored.
func (s *Service) TestConnection(ctx context.Context, host string, port int, username, password string) (Preview, error) {
	if err := ValidateHost(host); err != nil {
		return Preview{}, err
	}
	if port == 0 {
		port = 22
	}
	if port < 1 || port > 65535 {
		return Preview{}, fmt.Errorf("port must be between 1 and 65535")
	}
	if err := ValidateUsername(username); err != nil {
		return Preview{}, err
	}
	if password == "" {
		return Preview{}, fmt.Errorf("password is required")
	}
	if strings.TrimSpace(password) == "" {
		return Preview{}, fmt.Errorf("password is required")
	}

	t, err := s.dialer.Dial(routeros.DeviceConn{
		Host:            host,
		Port:            port,
		Username:        username,
		Password:        password,
		AllowUnknownKey: true,
		DialTimeout:     s.settings.GetInt(settings.SSHDialTimeoutSeconds),
		CommandTimeout:  s.settings.GetInt(settings.SSHCommandTimeoutSeconds),
	})
	if err != nil {
		return Preview{}, err
	}
	defer func() { _ = t.Close() }()

	if err := t.Connect(ctx); err != nil {
		return Preview{}, err
	}
	c := routeros.NewClient(t)
	info, err := c.System(ctx)
	if err != nil {
		return Preview{}, err
	}
	preview := Preview{
		Fingerprint: t.Fingerprint(),
		HostKey:     t.HostKeyText(),
		Identity:    info.Identity,
		Version:     info.Resource.Version,
		BoardName:   info.Resource.BoardName,
		System:      &info,
	}
	if info.RouterBOOT != nil {
		preview.Model = info.RouterBOOT.Model
		preview.Serial = info.RouterBOOT.Serial
	}
	if preview.Model == "" {
		preview.Model = info.Resource.BoardName
	}
	if err := routeros.CheckCompatible(info.Resource.Version); err != nil {
		preview.Compatible = false
		preview.Message = err.Error()
		return preview, nil
	}
	preview.Compatible = true
	preview.RouterOS7 = true
	preview.Message = "RouterOS 7 detected"
	return preview, nil
}

// Scan reads the current host key fingerprint of a stored device.
func (s *Service) Scan(ctx context.Context, id string) (Preview, error) {
	d, err := s.Get(ctx, id)
	if err != nil {
		return Preview{}, err
	}
	pw, err := s.Password(ctx, id)
	if err != nil {
		return Preview{}, err
	}
	t, err := s.dialer.Dial(routeros.DeviceConn{
		Host: d.Host, Port: d.Port, Username: d.Username, Password: pw,
		AllowUnknownKey: true,
		DialTimeout:     s.settings.GetInt(settings.SSHDialTimeoutSeconds),
		CommandTimeout:  s.settings.GetInt(settings.SSHCommandTimeoutSeconds),
	})
	if err != nil {
		return Preview{}, err
	}
	defer func() { _ = t.Close() }()
	if err := t.Connect(ctx); err != nil {
		return Preview{}, err
	}
	c := routeros.NewClient(t)
	stored, _ := s.GetInfo(ctx, id)
	info, err := c.SystemForVersion(ctx, stored.Features.HealthUnsupportedVersion)
	if err != nil {
		return Preview{}, err
	}
	p := Preview{
		Fingerprint: t.Fingerprint(),
		HostKey:     t.HostKeyText(),
		Identity:    info.Identity,
		Version:     info.Resource.Version,
		BoardName:   info.Resource.BoardName,
		System:      &info,
	}
	if info.RouterBOOT != nil {
		p.Model = info.RouterBOOT.Model
		p.Serial = info.RouterBOOT.Serial
	}
	p.Compatible = routeros.CheckCompatible(info.Resource.Version) == nil
	p.RouterOS7 = strings.HasPrefix(strings.TrimSpace(info.Resource.Version), "7.")
	return p, nil
}

// ApproveHostKey verifies the observed key against the fingerprint the
// administrator confirmed and stores the key.
func (s *Service) ApproveHostKey(ctx context.Context, id, fingerprint string, meta audit.Meta) error {
	d, err := s.Get(ctx, id)
	if err != nil {
		return err
	}
	pw, err := s.Password(ctx, id)
	if err != nil {
		return err
	}
	if strings.TrimSpace(fingerprint) == "" {
		return fmt.Errorf("fingerprint is required")
	}
	t, err := s.dialer.Dial(routeros.DeviceConn{
		Host: d.Host, Port: d.Port, Username: d.Username, Password: pw,
		AllowUnknownKey: true,
		DialTimeout:     s.settings.GetInt(settings.SSHDialTimeoutSeconds),
		CommandTimeout:  s.settings.GetInt(settings.SSHCommandTimeoutSeconds),
	})
	if err != nil {
		return err
	}
	defer func() { _ = t.Close() }()
	if err := t.Connect(ctx); err != nil {
		return err
	}
	observed := t.Fingerprint()
	if observed != strings.TrimSpace(fingerprint) {
		s.audit.Log(ctx, meta.Actor, "device.host_key.approve", id, "failure", meta.IP,
			map[string]string{"reason": "fingerprint mismatch"})
		return fmt.Errorf("%w: observed %s", ErrHostKeyMismatch, observed)
	}
	keyText, keyFP, err := parseHostKey(t.HostKeyText(), fingerprint)
	if err != nil {
		return err
	}
	now := time.Now().Unix()
	_, err = s.db.ExecContext(ctx, `UPDATE devices SET
		host_key = ?, host_key_fingerprint = ?, host_key_approved_at = ?, host_key_changed_at = 0,
		status = CASE WHEN monitoring_enabled = 1 THEN ? ELSE ? END,
		status_since = ?, status_detail = CASE WHEN monitoring_enabled = 1 THEN '' ELSE status_detail END,
		consecutive_failures = 0, updated_at = ?
		WHERE id = ?`,
		keyText, keyFP, now, StatusUnknown, StatusMonitoringDisabled, now, now, id)
	if err != nil {
		return err
	}
	s.audit.Log(ctx, meta.Actor, "device.host_key.approve", id, "success", meta.IP,
		map[string]string{"fingerprint": keyFP})
	s.events.Publish(events.TopicStatus, map[string]any{"device_id": id, "status": StatusUnknown, "detail": ""})
	return nil
}

// MarkHostKeyChanged flags a device whose SSH host key no longer matches.
func (s *Service) MarkHostKeyChanged(ctx context.Context, id, fingerprint string) error {
	now := time.Now().Unix()
	status, _ := s.currentStatus(ctx, id)
	_, err := s.db.ExecContext(ctx, `UPDATE devices SET
		host_key_changed_at = ?, status = ?, status_since = CASE WHEN status = ? THEN status_since ELSE ? END,
		status_detail = ?, last_error = ?, updated_at = ?
		WHERE id = ?`,
		now, StatusHostKeyChanged, StatusHostKeyChanged, now,
		"SSH host key changed; approve the new fingerprint", "host key changed", now, id)
	if err != nil {
		return err
	}
	if status != StatusHostKeyChanged {
		s.audit.Log(ctx, "monitor", "device.host_key.changed", id, "failure", "",
			map[string]string{"fingerprint": fingerprint})
	}
	s.events.Publish(events.TopicStatus, map[string]any{
		"device_id": id, "status": StatusHostKeyChanged, "detail": "SSH host key changed", "since": now,
	})
	return nil
}

// SetStatus updates the status when it changes and publishes an event.
func (s *Service) SetStatus(ctx context.Context, id, status, detail string) error {
	if !isValidStatus(status) {
		return fmt.Errorf("invalid status %q", status)
	}
	prev, err := s.currentStatus(ctx, id)
	if err != nil {
		return err
	}
	now := time.Now().Unix()
	_, err = s.db.ExecContext(ctx, `UPDATE devices SET
		status = ?, status_detail = ?, updated_at = ?,
		status_since = CASE WHEN status <> ? THEN ? ELSE status_since END
		WHERE id = ?`, status, detail, now, status, now, id)
	if err != nil {
		return err
	}
	if prev != status {
		s.events.Publish(events.TopicStatus, map[string]any{
			"device_id": id, "status": status, "detail": detail, "since": now, "previous": prev,
		})
	}
	return nil
}

func (s *Service) currentStatus(ctx context.Context, id string) (string, error) {
	var status string
	err := s.db.QueryRowContext(ctx, `SELECT status FROM devices WHERE id = ?`, id).Scan(&status)
	if database.IsNoRows(err) {
		return "", ErrNotFound
	}
	return status, err
}

// MarkPollSuccess records a successful poll.
func (s *Service) MarkPollSuccess(ctx context.Context, id string, at int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE devices SET
		last_seen_at = ?, last_poll_at = ?, last_poll_ok_at = ?, consecutive_failures = 0,
		last_error = '', updated_at = ?
		WHERE id = ?`, at, at, at, at, id)
	return err
}

// MarkPollFailure records a failed poll and increments the failure counter.
func (s *Service) MarkPollFailure(ctx context.Context, id string, at int64, errMsg string) (int, error) {
	_, err := s.db.ExecContext(ctx, `UPDATE devices SET
		last_poll_at = ?, consecutive_failures = consecutive_failures + 1,
		last_error = ?, updated_at = ?
		WHERE id = ?`, at, truncate(errMsg, 500), at, id)
	if err != nil {
		return 0, err
	}
	var n int
	err = s.db.QueryRowContext(ctx, `SELECT consecutive_failures FROM devices WHERE id = ?`, id).Scan(&n)
	return n, err
}

// SetNextPoll schedules the next poll (unix seconds).
func (s *Service) SetNextPoll(ctx context.Context, id string, at int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE devices SET next_poll_at = ? WHERE id = ?`, at, id)
	return err
}

// TouchUpdateCheck records the last successful update check time.
func (s *Service) TouchUpdateCheck(ctx context.Context, id string, at int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE devices SET last_update_check_at = ?, updated_at = ? WHERE id = ?`, at, at, id)
	return err
}

// SetUpdateCheckTime stores the new daily check time after the scheduler runs.
func (s *Service) SetUpdateCheckTime(ctx context.Context, id, clock string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE devices SET update_check_time = ?, updated_at = ? WHERE id = ?`,
		clock, time.Now().Unix(), id)
	return err
}

// SaveInfo upserts static device information.
func (s *Service) SaveInfo(ctx context.Context, id string, info Info) error {
	packages, _ := json.Marshal(info.Packages)
	health, _ := json.Marshal(info.Health)
	features, _ := json.Marshal(info.Features)
	var temp, volt any
	if info.Temperature != nil {
		temp = *info.Temperature
	}
	if info.Voltage != nil {
		volt = *info.Voltage
	}
	now := time.Now().Unix()
	_, err := s.db.ExecContext(ctx, `INSERT INTO device_info (
		device_id, identity, board_name, model, serial, architecture, cpu_model, cpu_count,
		cpu_frequency, ram_total, disk_total, ros_version, ros_channel, routerboot_current,
		routerboot_upgrade, routerboard, packages, health, features, uptime_seconds,
		temperature, voltage, collected_at
	) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
	ON CONFLICT(device_id) DO UPDATE SET
		identity=excluded.identity, board_name=excluded.board_name, model=excluded.model,
		serial=excluded.serial, architecture=excluded.architecture, cpu_model=excluded.cpu_model,
		cpu_count=excluded.cpu_count, cpu_frequency=excluded.cpu_frequency, ram_total=excluded.ram_total,
		disk_total=excluded.disk_total, ros_version=excluded.ros_version, ros_channel=excluded.ros_channel,
		routerboot_current=excluded.routerboot_current, routerboot_upgrade=excluded.routerboot_upgrade,
		routerboard=excluded.routerboard, packages=excluded.packages, health=excluded.health,
		features=excluded.features, uptime_seconds=excluded.uptime_seconds,
		ros_channel = CASE WHEN excluded.ros_channel = '' THEN device_info.ros_channel ELSE excluded.ros_channel END,
		temperature=excluded.temperature, voltage=excluded.voltage, collected_at=excluded.collected_at`,
		id, info.Identity, info.BoardName, info.Model, info.Serial, info.Architecture,
		info.CPUModel, info.CPUCount, info.CPUFrequency, info.RAMTotal, info.DiskTotal,
		info.ROSVersion, info.ROSChannel, info.RouterbootCurrent, info.RouterbootUpgrade,
		boolToInt(info.Routerboard), string(packages), string(health), string(features),
		info.UptimeSeconds, temp, volt, now)
	if err != nil {
		return err
	}
	return nil
}

// GetInfo returns stored static information (zero value when absent).
func (s *Service) GetInfo(ctx context.Context, id string) (Info, error) {
	var info Info
	var routerboard int
	var packages, health, features string
	var temp, volt sql.NullFloat64
	err := s.db.QueryRowContext(ctx, `SELECT identity, board_name, model, serial, architecture,
		cpu_model, cpu_count, cpu_frequency, ram_total, disk_total, ros_version, ros_channel,
		routerboot_current, routerboot_upgrade, routerboard, packages, health, features,
		uptime_seconds, temperature, voltage, collected_at
		FROM device_info WHERE device_id = ?`, id).Scan(
		&info.Identity, &info.BoardName, &info.Model, &info.Serial, &info.Architecture,
		&info.CPUModel, &info.CPUCount, &info.CPUFrequency, &info.RAMTotal, &info.DiskTotal,
		&info.ROSVersion, &info.ROSChannel, &info.RouterbootCurrent, &info.RouterbootUpgrade,
		&routerboard, &packages, &health, &features, &info.UptimeSeconds, &temp, &volt, &info.CollectedAt)
	if database.IsNoRows(err) {
		return Info{Health: map[string]string{}, Packages: []routeros.Package{}}, nil
	}
	if err != nil {
		return Info{}, err
	}
	info.Routerboard = routerboard != 0
	_ = json.Unmarshal([]byte(packages), &info.Packages)
	_ = json.Unmarshal([]byte(health), &info.Health)
	_ = json.Unmarshal([]byte(features), &info.Features)
	if info.Health == nil {
		info.Health = map[string]string{}
	}
	if info.Packages == nil {
		info.Packages = []routeros.Package{}
	}
	if temp.Valid {
		v := temp.Float64
		info.Temperature = &v
	}
	if volt.Valid {
		v := volt.Float64
		info.Voltage = &v
	}
	return info, nil
}

// SaveInterfaces replaces the current interface list, preserving first_seen.
func (s *Service) SaveInterfaces(ctx context.Context, id string, list []routeros.Interface) error {
	now := time.Now().Unix()
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		firstSeen := map[string]int64{}
		rows, err := tx.QueryContext(ctx, `SELECT name, first_seen FROM device_interfaces WHERE device_id = ?`, id)
		if err != nil {
			return err
		}
		for rows.Next() {
			var name string
			var fs int64
			if err := rows.Scan(&name, &fs); err != nil {
				rows.Close()
				return err
			}
			firstSeen[name] = fs
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()

		seen := map[string]bool{}
		for _, iface := range list {
			seen[iface.Name] = true
			fs := firstSeen[iface.Name]
			if fs == 0 {
				fs = now
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO device_interfaces (
				device_id, name, type, comment, mac, mtu, running, disabled, link_speed,
				rx_bytes, tx_bytes, rx_packets, tx_packets, rx_errors, tx_errors, rx_drops, tx_drops,
				first_seen, last_seen
			) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
			ON CONFLICT(device_id, name) DO UPDATE SET
				type=excluded.type, comment=excluded.comment, mac=excluded.mac, mtu=excluded.mtu,
				running=excluded.running, disabled=excluded.disabled, link_speed=excluded.link_speed,
				rx_bytes=excluded.rx_bytes, tx_bytes=excluded.tx_bytes,
				rx_packets=excluded.rx_packets, tx_packets=excluded.tx_packets,
				rx_errors=excluded.rx_errors, tx_errors=excluded.tx_errors,
				rx_drops=excluded.rx_drops, tx_drops=excluded.tx_drops, last_seen=excluded.last_seen`,
				id, iface.Name, iface.Type, iface.Comment, iface.MAC, iface.MTU,
				boolToInt(iface.Running), boolToInt(iface.Disabled), iface.LinkSpeed,
				// RouterOS omits counters for interfaces that have none. The
				// columns are NOT NULL, so a missing value is stored as 0 rather
				// than failing the whole poll.
				intOrZero(iface.RxBytes), intOrZero(iface.TxBytes),
				intOrZero(iface.RxPackets), intOrZero(iface.TxPackets),
				intOrZero(iface.RxErrors), intOrZero(iface.TxErrors),
				intOrZero(iface.RxDrops), intOrZero(iface.TxDrops), fs, now); err != nil {
				return err
			}
		}
		for name := range firstSeen {
			if !seen[name] {
				if _, err := tx.ExecContext(ctx, `DELETE FROM device_interfaces WHERE device_id = ? AND name = ?`, id, name); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

// ListInterfaces returns stored interfaces.
func (s *Service) ListInterfaces(ctx context.Context, id string) ([]Interface, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT name, type, comment, mac, mtu, running, disabled,
		link_speed, rx_bytes, tx_bytes, rx_packets, tx_packets, rx_errors, tx_errors,
		rx_drops, tx_drops, first_seen, last_seen
		FROM device_interfaces WHERE device_id = ? ORDER BY name`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Interface{}
	for rows.Next() {
		var i Interface
		var running, disabled int
		var rxBytes, txBytes, rxPackets, txPackets, rxErrors, txErrors, rxDrops, txDrops sql.NullInt64
		if err := rows.Scan(&i.Name, &i.Type, &i.Comment, &i.MAC, &i.MTU, &running, &disabled,
			&i.LinkSpeed, &rxBytes, &txBytes, &rxPackets, &txPackets, &rxErrors, &txErrors,
			&rxDrops, &txDrops, &i.FirstSeen, &i.LastSeen); err != nil {
			return nil, err
		}
		i.Running = running != 0
		i.Disabled = disabled != 0
		i.RxBytes = nullIntPtr(rxBytes)
		i.TxBytes = nullIntPtr(txBytes)
		i.RxPackets = nullIntPtr(rxPackets)
		i.TxPackets = nullIntPtr(txPackets)
		i.RxErrors = nullIntPtr(rxErrors)
		i.TxErrors = nullIntPtr(txErrors)
		i.RxDrops = nullIntPtr(rxDrops)
		i.TxDrops = nullIntPtr(txDrops)
		out = append(out, i)
	}
	return out, rows.Err()
}

// SaveCheckTargets is used by the import path when creating groups.
func nullIntPtr(v sql.NullInt64) *int64 {
	if !v.Valid {
		return nil
	}
	n := v.Int64
	return &n
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// intOrZero flattens an optional counter for the NOT NULL interface columns.
func intOrZero(v *int64) int64 {
	if v == nil {
		return 0
	}
	return *v
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

func isValidStatus(s string) bool {
	for _, v := range AllStatuses {
		if v == s {
			return true
		}
	}
	return false
}
