// Package updates implements RouterOS update checks, policies, the sequential
// update queue and RouterBOOT upgrades.
package updates

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/ashtik/ashtik-manager/internal/audit"
	"github.com/ashtik/ashtik-manager/internal/backups"
	"github.com/ashtik/ashtik-manager/internal/database"
	"github.com/ashtik/ashtik-manager/internal/devices"
	"github.com/ashtik/ashtik-manager/internal/events"
	"github.com/ashtik/ashtik-manager/internal/jobs"
	"github.com/ashtik/ashtik-manager/internal/monitoring"
	"github.com/ashtik/ashtik-manager/internal/notifications"
	"github.com/ashtik/ashtik-manager/internal/routeros"
	"github.com/ashtik/ashtik-manager/internal/settings"
)

// Candidate is an available RouterOS version for a device.
type Candidate struct {
	DeviceID         string `json:"device_id"`
	Channel          string `json:"channel"`
	Version          string `json:"version"`
	InstalledVersion string `json:"installed_version"`
	FirstSeenAt      int64  `json:"first_seen_at"`
	LastSeenAt       int64  `json:"last_seen_at"`
	NotifiedAt       int64  `json:"notified_at"`
}

// DeviceUpdateInfo is the update state of one device.
type DeviceUpdateInfo struct {
	DeviceID         string     `json:"device_id"`
	DeviceName       string     `json:"device_name"`
	Host             string     `json:"host"`
	InstalledVersion string     `json:"installed_version"`
	PolicyChannel    string     `json:"policy_channel"`
	ActualChannel    string     `json:"actual_channel"`
	Candidate        *Candidate `json:"candidate,omitempty"`
	AutoUpdate       bool       `json:"auto_update"`
	Critical         bool       `json:"critical"`
	ReadyAt          int64      `json:"ready_at"`
	InWindow         bool       `json:"in_window"`
	NextWindow       int64      `json:"next_window"`
	Status           string     `json:"status"`
}

// HistoryRow is one entry of the update history.
type HistoryRow struct {
	ID          int64  `json:"id"`
	DeviceID    string `json:"device_id"`
	DeviceName  string `json:"device_name"`
	JobID       string `json:"job_id"`
	Kind        string `json:"kind"`
	FromVersion string `json:"from_version"`
	ToVersion   string `json:"to_version"`
	Channel     string `json:"channel"`
	StartedAt   int64  `json:"started_at"`
	FinishedAt  int64  `json:"finished_at"`
	Result      string `json:"result"`
	Message     string `json:"message"`
}

// Overview summarises the update state of the fleet.
type Overview struct {
	Devices    []DeviceUpdateInfo `json:"devices"`
	Queue      []jobs.Job         `json:"queue"`
	QueueState jobs.QueueState    `json:"queue_state"`
	Timezone   string             `json:"timezone"`
}

// Deps are update service dependencies.
type Deps struct {
	DB            *database.DB
	Settings      *settings.Service
	Devices       *devices.Service
	Jobs          *jobs.Engine
	Backups       *backups.Service
	Notifications *notifications.Service
	Audit         *audit.Logger
	Events        events.Publisher
	Pinger        monitoring.Pinger
	Logger        *slog.Logger
}

// Service implements update checks and installations.
type Service struct {
	db            *database.DB
	settings      *settings.Service
	devices       *devices.Service
	jobs          *jobs.Engine
	backups       *backups.Service
	notifications *notifications.Service
	audit         *audit.Logger
	events        events.Publisher
	pinger        monitoring.Pinger
	logger        *slog.Logger

	ctx    context.Context
	cancel context.CancelFunc
}

// New creates the update service.
func New(d Deps) *Service {
	logger := d.Logger
	if logger == nil {
		logger = slog.Default()
	}
	if d.Events == nil {
		d.Events = events.PublisherNop
	}
	if d.Pinger == nil {
		d.Pinger = monitoring.NopPinger{}
	}
	return &Service{
		db: d.DB, settings: d.Settings, devices: d.Devices, jobs: d.Jobs,
		backups: d.Backups, notifications: d.Notifications, audit: d.Audit,
		events: d.Events, pinger: d.Pinger, logger: logger,
	}
}

// RegisterJobs registers update job handlers.
func (s *Service) RegisterJobs() {
	s.jobs.Register(jobs.TypeCheckUpdates, s.handleCheck)
	s.jobs.Register(jobs.TypeInstallRouterOS, s.handleInstall)
	s.jobs.Register(jobs.TypeUpgradeRouterBOOT, s.handleRouterboot)
	s.jobs.Register(jobs.TypeReboot, s.handleReboot)
}

// Start launches the daily check and automatic update scheduler.
func (s *Service) Start(ctx context.Context) {
	s.ctx, s.cancel = context.WithCancel(ctx)
	go s.loop()
}

// Stop stops the scheduler.
func (s *Service) Stop() {
	if s.cancel != nil {
		s.cancel()
	}
}

func (s *Service) loop() {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	s.tick()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-ticker.C:
			s.tick()
		}
	}
}

func (s *Service) tick() {
	ctx, cancel := context.WithTimeout(s.ctx, 60*time.Second)
	defer cancel()
	now := time.Now().In(s.settings.Location())
	list, err := s.devices.All(ctx)
	if err != nil {
		s.logger.Error("update scheduler: load devices", "error", err)
		return
	}
	for _, d := range list {
		if d.HostKey == "" || d.HostKeyChangedAt != 0 {
			continue
		}
		if CheckDue(d, d.LastUpdateCheckAt, now) {
			if _, err := s.jobs.Enqueue(ctx, jobs.NewJob{
				Type: jobs.TypeCheckUpdates, DeviceID: d.ID, Initiator: "scheduler", Priority: 30,
				Payload: map[string]any{"actor": "scheduler"},
			}); err != nil && !strings.Contains(err.Error(), "already queued") {
				s.logger.Warn("enqueue update check", "device", d.ID, "error", err)
			}
		}
		if AutoUpdateAllowed(d) {
			if err := s.planAutomaticInstall(ctx, d, now); err != nil {
				s.logger.Warn("plan automatic update", "device", d.ID, "error", err)
			}
		}
	}
}

// planAutomaticInstall enqueues the install job at the earliest allowed time.
func (s *Service) planAutomaticInstall(ctx context.Context, d devices.Device, now time.Time) error {
	cand, err := s.LatestCandidate(ctx, d.ID)
	if err != nil || cand == nil {
		return err
	}
	info, _ := s.devices.GetInfo(ctx, d.ID)
	installed := info.ROSVersion
	if installed == "" {
		installed = cand.InstalledVersion
	}
	if err := ValidateUpgradePolicy(installed, cand.Version, d.Channel, info.ROSChannel); err != nil {
		return nil // policy deliberately blocks it; the UI shows the reason
	}
	ready := InstallReadyAt(d, cand.FirstSeenAt, now)
	priority := d.Priority
	if priority <= 0 {
		priority = 100
	}
	if d.Critical {
		priority += 1000
	}
	job, err := s.jobs.Enqueue(ctx, jobs.NewJob{
		Type: jobs.TypeInstallRouterOS, DeviceID: d.ID, Initiator: "scheduler",
		Priority: priority, ScheduledAt: ready.Unix(),
		Payload: map[string]any{
			"target_version":    cand.Version,
			"installed_version": installed,
			"manual":            false,
			"channel":           d.Channel,
		},
	})
	if err != nil {
		return err
	}
	if s.notifications != nil {
		dedupe := fmt.Sprintf("update_scheduled:%s:%s", d.ID, cand.Version)
		s.notifications.NotifyDeviceEvent(ctx, notifications.TypeUpdateScheduled, notifications.LevelInfo, d,
			map[string]any{"version": cand.Version, "at": ready.Format(time.RFC3339)}, dedupe)
	}
	_ = job
	return nil
}

// CheckNow enqueues a manual update check.
func (s *Service) CheckNow(ctx context.Context, deviceID, actor string) (jobs.Job, error) {
	return s.jobs.Enqueue(ctx, jobs.NewJob{
		Type: jobs.TypeCheckUpdates, DeviceID: deviceID, Initiator: actor, Priority: 10,
		Payload: map[string]any{"actor": actor},
	})
}

// CheckAll enqueues checks for all operable devices and returns the count.
func (s *Service) CheckAll(ctx context.Context, actor string) (int, error) {
	list, err := s.devices.All(ctx)
	if err != nil {
		return 0, err
	}
	queued := 0
	for _, d := range list {
		if d.HostKey == "" || d.HostKeyChangedAt != 0 || !d.MonitoringEnabled {
			continue
		}
		if _, err := s.CheckNow(ctx, d.ID, actor); err == nil {
			queued++
		}
	}
	s.audit.Log(ctx, actor, "update.check_all", "fleet", "success", "", map[string]int{"queued": queued})
	return queued, nil
}

// InstallNow enqueues a manual RouterOS install for the current candidate.
func (s *Service) InstallNow(ctx context.Context, deviceID, targetVersion, actor, ip string) (jobs.Job, error) {
	d, err := s.devices.Get(ctx, deviceID)
	if err != nil {
		return jobs.Job{}, err
	}
	if err := s.devices.EnsureOperable(d); err != nil {
		return jobs.Job{}, err
	}
	cand, err := s.LatestCandidate(ctx, deviceID)
	if err != nil {
		return jobs.Job{}, err
	}
	if cand == nil {
		return jobs.Job{}, errors.New("no update candidate: run an update check first")
	}
	if targetVersion == "" {
		targetVersion = cand.Version
	}
	if targetVersion != cand.Version {
		return jobs.Job{}, fmt.Errorf("target %s is not the checked candidate %s", targetVersion, cand.Version)
	}
	info, _ := s.devices.GetInfo(ctx, deviceID)
	installed := info.ROSVersion
	if installed == "" {
		installed = cand.InstalledVersion
	}
	if err := ValidateUpgradePolicy(installed, targetVersion, d.Channel, info.ROSChannel); err != nil {
		return jobs.Job{}, err
	}
	job, err := s.jobs.Enqueue(ctx, jobs.NewJob{
		Type: jobs.TypeInstallRouterOS, DeviceID: deviceID, Initiator: actor,
		Priority: d.Priority, ScheduledAt: time.Now().Unix(),
		Payload: map[string]any{
			"target_version":    targetVersion,
			"installed_version": installed,
			"manual":            true,
			"channel":           d.Channel,
		},
	})
	if err != nil {
		return jobs.Job{}, err
	}
	s.audit.Log(ctx, actor, "update.install", deviceID, "success", ip,
		map[string]string{"target": targetVersion, "job_id": job.ID})
	return job, nil
}

// RouterbootNow enqueues a manual RouterBOOT upgrade.
func (s *Service) RouterbootNow(ctx context.Context, deviceID, actor, ip string) (jobs.Job, error) {
	d, err := s.devices.Get(ctx, deviceID)
	if err != nil {
		return jobs.Job{}, err
	}
	if err := s.devices.EnsureOperable(d); err != nil {
		return jobs.Job{}, err
	}
	job, err := s.jobs.Enqueue(ctx, jobs.NewJob{
		Type: jobs.TypeUpgradeRouterBOOT, DeviceID: deviceID, Initiator: actor,
		Priority: d.Priority, Payload: map[string]any{"actor": actor},
	})
	if err != nil {
		return jobs.Job{}, err
	}
	s.audit.Log(ctx, actor, "routerboot.upgrade", deviceID, "success", ip, map[string]string{"job_id": job.ID})
	return job, nil
}

// RebootNow enqueues a device reboot job.
func (s *Service) RebootNow(ctx context.Context, deviceID, actor, ip string) (jobs.Job, error) {
	return s.queueReboot(ctx, deviceID, actor, ip, "", "")
}

func (s *Service) RollbackNow(ctx context.Context, deviceID, actor, ip, target string) (jobs.Job, error) {
	var previous, current string
	err := s.db.QueryRowContext(ctx, "SELECT from_version,to_version FROM update_history WHERE device_id=? AND kind='routeros' ORDER BY id DESC LIMIT 1", deviceID).Scan(&previous, &current)
	if err != nil || previous == "" || previous != target {
		return jobs.Job{}, fmt.Errorf("previous installation does not match the requested version")
	}
	return s.queueReboot(ctx, deviceID, actor, ip, previous, current)
}
func (s *Service) queueReboot(ctx context.Context, deviceID, actor, ip, rollback, current string) (jobs.Job, error) {
	d, err := s.devices.Get(ctx, deviceID)
	if err != nil {
		return jobs.Job{}, err
	}
	if err := s.devices.EnsureOperable(d); err != nil {
		return jobs.Job{}, err
	}
	job, err := s.jobs.Enqueue(ctx, jobs.NewJob{
		Type: jobs.TypeReboot, DeviceID: deviceID, Initiator: actor,
		Priority: d.Priority, Payload: map[string]any{"actor": actor, "confirm": "REBOOT", "rollback": rollback, "current": current},
	})
	if err != nil {
		return jobs.Job{}, err
	}
	s.audit.Log(ctx, actor, "device.reboot", deviceID, "success", ip, map[string]string{"job_id": job.ID})
	return job, nil
}

// LatestCandidate returns the newest candidate for a device.
func (s *Service) LatestCandidate(ctx context.Context, deviceID string) (*Candidate, error) {
	var c Candidate
	err := s.db.QueryRowContext(ctx, `SELECT device_id, channel, version, installed_version,
		first_seen_at, last_seen_at, notified_at FROM update_candidates
		WHERE device_id = ? ORDER BY last_seen_at DESC, version DESC LIMIT 1`, deviceID).
		Scan(&c.DeviceID, &c.Channel, &c.Version, &c.InstalledVersion, &c.FirstSeenAt, &c.LastSeenAt, &c.NotifiedAt)
	if database.IsNoRows(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &c, nil
}

// Info returns the update state of one device.
func (s *Service) Info(ctx context.Context, d devices.Device) (DeviceUpdateInfo, error) {
	info, err := s.devices.GetInfo(ctx, d.ID)
	if err != nil {
		return DeviceUpdateInfo{}, err
	}
	cand, err := s.LatestCandidate(ctx, d.ID)
	if err != nil {
		return DeviceUpdateInfo{}, err
	}
	out := DeviceUpdateInfo{
		DeviceID: d.ID, DeviceName: d.Name, Host: d.Host,
		InstalledVersion: info.ROSVersion, PolicyChannel: d.Channel,
		ActualChannel: info.ROSChannel, Candidate: cand,
		AutoUpdate: d.AutoUpdate, Critical: d.Critical, Status: d.Status,
	}
	now := time.Now().In(s.settings.Location())
	w := Window(d)
	out.InWindow = w.Contains(now)
	out.NextWindow = w.NextStart(now).Unix()
	if cand != nil {
		out.ReadyAt = InstallReadyAt(d, cand.FirstSeenAt, now).Unix()
	}
	return out, nil
}

// Overview builds the updates page payload.
func (s *Service) Overview(ctx context.Context) (Overview, error) {
	out := Overview{Devices: []DeviceUpdateInfo{}, Queue: []jobs.Job{}, Timezone: s.settings.Get(settings.InstanceTimezone)}
	list, err := s.devices.All(ctx)
	if err != nil {
		return out, err
	}
	for _, d := range list {
		info, err := s.Info(ctx, d)
		if err == nil {
			out.Devices = append(out.Devices, info)
		}
	}
	queue, err := s.jobs.Queue(ctx)
	if err != nil {
		return out, err
	}
	state, err := s.jobs.QueueState(ctx)
	if err != nil {
		return out, err
	}
	out.Queue = queue
	out.QueueState = state
	return out, nil
}

// History returns update history entries.
func (s *Service) History(ctx context.Context, deviceID string, limit int) ([]HistoryRow, error) {
	where := "1=1"
	args := []any{}
	if deviceID != "" {
		where = "h.device_id = ?"
		args = append(args, deviceID)
	}
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := s.db.QueryContext(ctx, `SELECT h.id, h.device_id, COALESCE(d.name,''), h.job_id, h.kind,
		h.from_version, h.to_version, h.channel, h.started_at, h.finished_at, h.result, h.message
		FROM update_history h LEFT JOIN devices d ON d.id = h.device_id
		WHERE `+where+` ORDER BY h.id DESC LIMIT ?`, append(args, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []HistoryRow{}
	for rows.Next() {
		var h HistoryRow
		if err := rows.Scan(&h.ID, &h.DeviceID, &h.DeviceName, &h.JobID, &h.Kind, &h.FromVersion,
			&h.ToVersion, &h.Channel, &h.StartedAt, &h.FinishedAt, &h.Result, &h.Message); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

func (s *Service) historyStart(ctx context.Context, jobID, deviceID, kind, from, to, channel string) int64 {
	res, err := s.db.ExecContext(ctx, `INSERT INTO update_history
		(device_id, job_id, kind, from_version, to_version, channel, started_at, result)
		VALUES (?,?,?,?,?,?,?, 'running')`, deviceID, jobID, kind, from, to, channel, time.Now().Unix())
	if err != nil {
		s.logger.Warn("update history start", "error", err)
		return 0
	}
	id, _ := res.LastInsertId()
	return id
}

func (s *Service) historyFinish(ctx context.Context, id int64, result, message string) {
	if id == 0 {
		return
	}
	_, _ = s.db.ExecContext(ctx, `UPDATE update_history SET finished_at = ?, result = ?, message = ? WHERE id = ?`,
		time.Now().Unix(), result, message, id)
}

// handleCheck performs one RouterOS update check and stores the candidate.
func (s *Service) handleCheck(ctx context.Context, r *jobs.Runner) error {
	job := r.Job()
	d, err := s.devices.Get(ctx, job.DeviceID)
	if err != nil {
		return err
	}
	if err := s.devices.EnsureOperable(d); err != nil {
		return err
	}
	if err := r.Stage(ctx, "preflight", 0, "connecting to the device"); err != nil {
		return err
	}
	_ = s.devices.TouchUpdateCheck(ctx, d.ID, time.Now().Unix())

	client, cleanup, err := s.devices.Dial(ctx, d.ID)
	if err != nil {
		return err
	}
	defer cleanup()

	timeout := 60 * time.Second
	st, err := client.CheckForUpdates(ctx, timeout)
	if err != nil {
		return err
	}
	r.SetResult("installed_version", st.InstalledVersion)
	r.SetResult("latest_version", st.LatestVersion)
	r.SetResult("device_channel", st.Channel)
	r.SetResult("status", st.Status)

	// Persist the channel the device actually uses, without changing it.
	now := time.Now().Unix()
	_, _ = s.db.ExecContext(ctx, `INSERT INTO device_info (device_id, ros_channel, collected_at)
		VALUES (?, ?, ?) ON CONFLICT(device_id) DO UPDATE SET
		ros_channel = excluded.ros_channel, collected_at = excluded.collected_at`,
		d.ID, st.Channel, now)

	if st.LatestVersion == "" {
		_, _ = s.db.ExecContext(ctx, `DELETE FROM update_candidates WHERE device_id = ?`, d.ID)
		if err := r.Stage(ctx, "done", 100, "no newer version reported"); err != nil {
			return err
		}
		return nil
	}

	info, _ := s.devices.GetInfo(ctx, d.ID)
	installed := st.InstalledVersion
	if installed == "" {
		installed = info.ROSVersion
	}
	cmp, err := routeros.CompareVersions(st.LatestVersion, installed)
	if err != nil {
		return fmt.Errorf("compare versions: %w", err)
	}
	if cmp <= 0 {
		_, _ = s.db.ExecContext(ctx, `DELETE FROM update_candidates WHERE device_id = ?`, d.ID)
		msg := "system is up to date"
		if cmp < 0 {
			msg = "installed version is newer than the channel; downgrade is not performed"
		}
		r.SetResult("result", msg)
		return r.Stage(ctx, "done", 100, msg)
	}
	if err := ValidateUpgradePolicy(installed, st.LatestVersion, d.Channel, st.Channel); err != nil {
		_, _ = s.db.ExecContext(ctx, `DELETE FROM update_candidates WHERE device_id = ?`, d.ID)
		r.SetResult("policy_blocked", err.Error())
		return r.Stage(ctx, "done", 100, "update blocked by policy: "+err.Error())
	}

	if _, err := s.db.ExecContext(ctx, `INSERT INTO update_candidates
		(device_id, channel, version, installed_version, first_seen_at, last_seen_at)
		VALUES (?,?,?,?,?,?)
		ON CONFLICT(device_id, version) DO UPDATE SET
			channel = excluded.channel, installed_version = excluded.installed_version,
			last_seen_at = excluded.last_seen_at`,
		d.ID, st.Channel, st.LatestVersion, installed, now, now); err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM update_candidates WHERE device_id = ? AND version <> ?`,
		d.ID, st.LatestVersion); err != nil {
		return err
	}
	cand, err := s.LatestCandidate(ctx, d.ID)
	if err != nil {
		return err
	}
	if cand != nil && cand.NotifiedAt == 0 && s.notifications != nil {
		dedupe := fmt.Sprintf("update_available:%s:%s", d.ID, cand.Version)
		s.notifications.NotifyDeviceEvent(ctx, notifications.TypeUpdateAvailable, notifications.LevelInfo, d,
			map[string]any{
				"version": cand.Version, "installed": installed,
				"channel": st.Channel, "first_seen_at": cand.FirstSeenAt,
			}, dedupe)
		_, _ = s.db.ExecContext(ctx, `UPDATE update_candidates SET notified_at = ? WHERE device_id = ? AND version = ?`,
			time.Now().Unix(), d.ID, cand.Version)
	}
	ready := InstallReadyAt(d, cand.FirstSeenAt, time.Now().In(s.settings.Location()))
	r.SetResult("candidate", cand.Version)
	r.SetResult("first_seen_at", cand.FirstSeenAt)
	r.SetResult("auto_install_at", ready.Unix())
	r.SetResult("auto_update", d.AutoUpdate)
	return r.Stage(ctx, "done", 100, "update available: "+cand.Version)
}

// stringPayload reads a string value from a job payload.
func stringPayload(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	s, _ := m[key].(string)
	return s
}
