package devices

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/ashtik/ashtik-manager/internal/audit"
	"github.com/ashtik/ashtik-manager/internal/database"
)

const deviceColumns = `d.id, d.name, d.host, d.port, d.username, d.group_id, d.description,
	d.monitoring_enabled, d.poll_interval, d.check_interval, d.info_interval, d.interface_interval,
	d.log_interval, d.update_check_interval, d.update_check_time, d.channel, d.auto_update,
	d.update_delay_days, d.maintenance_start, d.maintenance_end, d.allowed_weekdays, d.priority,
	d.critical, d.allow_critical_auto, d.routerboot_auto, d.backup_enabled, d.backup_schedule,
	d.backup_frequency, d.backup_weekday, d.backup_monthday,
	d.backup_retention_days, d.notifications_enabled, d.monitor_interfaces, d.check_targets,
	d.host_key, d.host_key_fingerprint, d.host_key_approved_at, d.host_key_changed_at,
	d.status, d.status_since, d.status_detail, d.last_seen_at, d.last_poll_at, d.last_poll_ok_at,
	d.last_update_check_at, d.last_error, d.consecutive_failures, d.next_poll_at,
	d.created_at, d.updated_at, COALESCE(g.name,''),
	EXISTS(SELECT 1 FROM device_credentials c WHERE c.device_id = d.id)`

type scanner interface {
	Scan(dest ...any) error
}

func scanDevice(s scanner) (Device, error) {
	var d Device
	var groupID sql.NullInt64
	var monitorInterfaces, checkTargets string
	var monitoring, autoUpdate, critical, allowCrit, rbAuto, backupEnabled, notifications int
	var hasPassword int
	err := s.Scan(
		&d.ID, &d.Name, &d.Host, &d.Port, &d.Username, &groupID, &d.Description,
		&monitoring, &d.PollInterval, &d.CheckInterval, &d.InfoInterval, &d.InterfaceInterval,
		&d.LogInterval, &d.UpdateCheckInterval, &d.UpdateCheckTime, &d.Channel, &autoUpdate,
		&d.UpdateDelayDays, &d.MaintenanceStart, &d.MaintenanceEnd, &d.AllowedWeekdays, &d.Priority,
		&critical, &allowCrit, &rbAuto, &backupEnabled, &d.BackupSchedule,
		&d.BackupFrequency, &d.BackupWeekday, &d.BackupMonthday,
		&d.BackupRetentionDays, &notifications, &monitorInterfaces, &checkTargets,
		&d.HostKey, &d.HostKeyFingerprint, &d.HostKeyApprovedAt, &d.HostKeyChangedAt,
		&d.Status, &d.StatusSince, &d.StatusDetail, &d.LastSeenAt, &d.LastPollAt, &d.LastPollOKAt,
		&d.LastUpdateCheckAt, &d.LastError, &d.ConsecutiveFailures, &d.NextPollAt,
		&d.CreatedAt, &d.UpdatedAt, &d.GroupName,
		&hasPassword,
	)
	if err != nil {
		return Device{}, err
	}
	if groupID.Valid {
		id := groupID.Int64
		d.GroupID = &id
	}
	d.MonitoringEnabled = monitoring != 0
	d.AutoUpdate = autoUpdate != 0
	d.Critical = critical != 0
	d.AllowCriticalAuto = allowCrit != 0
	d.RouterbootAuto = rbAuto != 0
	d.BackupEnabled = backupEnabled != 0
	d.NotificationsEnabled = notifications != 0
	d.HasPassword = hasPassword != 0
	d.MonitorInterfaces = unmarshalStrings(monitorInterfaces)
	d.CheckTargets = unmarshalStrings(checkTargets)
	d.Tags = []Tag{}
	d.TagIDs = []int64{}
	return d, nil
}

// Get loads a device by id with tags.
func (s *Service) Get(ctx context.Context, id string) (Device, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+deviceColumns+`
		FROM devices d LEFT JOIN device_groups g ON g.id = d.group_id
		WHERE d.id = ?`, id)
	d, err := scanDevice(row)
	if database.IsNoRows(err) {
		return Device{}, ErrNotFound
	}
	if err != nil {
		return Device{}, err
	}
	tags, err := s.loadTagsFor(ctx, []string{id})
	if err != nil {
		return Device{}, err
	}
	d.Tags = tags[id]
	if d.Tags == nil {
		d.Tags = []Tag{}
	}
	for _, t := range d.Tags {
		d.TagIDs = append(d.TagIDs, t.ID)
	}
	return d, nil
}

// Filter narrows a device list.
type Filter struct {
	Search   string
	GroupID  *int64
	TagID    *int64
	Status   string
	Critical *bool
	Sort     string
	Desc     bool
	Limit    int
	Offset   int
}

// List returns devices and the total count.
func (s *Service) List(ctx context.Context, f Filter) ([]Device, int, error) {
	where := []string{"1=1"}
	args := []any{}
	if f.Search != "" {
		like := "%" + f.Search + "%"
		where = append(where, "(d.name LIKE ? OR d.host LIKE ? OR d.description LIKE ? OR g.name LIKE ?)")
		args = append(args, like, like, like, like)
	}
	if f.GroupID != nil {
		where = append(where, "d.group_id = ?")
		args = append(args, *f.GroupID)
	}
	if f.TagID != nil {
		where = append(where, "EXISTS (SELECT 1 FROM device_tags dt WHERE dt.device_id = d.id AND dt.tag_id = ?)")
		args = append(args, *f.TagID)
	}
	if f.Status != "" {
		where = append(where, "d.status = ?")
		args = append(args, f.Status)
	}
	if f.Critical != nil {
		where = append(where, "d.critical = ?")
		args = append(args, boolToInt(*f.Critical))
	}
	clause := strings.Join(where, " AND ")

	var total int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM devices d
		LEFT JOIN device_groups g ON g.id = d.group_id WHERE `+clause, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	sortColumns := map[string]string{
		"name": "d.name", "host": "d.host", "status": "d.status",
		"priority": "d.priority", "last_seen": "d.last_seen_at",
		"created": "d.created_at", "updated": "d.updated_at",
		"group": "COALESCE(g.name,'')", "channel": "d.channel",
	}
	order, ok := sortColumns[f.Sort]
	if !ok {
		order = "d.name"
	}
	direction := "ASC"
	if f.Desc {
		direction = "DESC"
	}
	limit := f.Limit
	if limit <= 0 || limit > 1000 {
		limit = 500
	}
	if f.Offset < 0 {
		f.Offset = 0
	}

	rows, err := s.db.QueryContext(ctx, `SELECT `+deviceColumns+`
		FROM devices d LEFT JOIN device_groups g ON g.id = d.group_id
		WHERE `+clause+` ORDER BY `+order+` `+direction+`, d.name ASC LIMIT ? OFFSET ?`,
		append(args, limit, f.Offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	list := []Device{}
	ids := []string{}
	for rows.Next() {
		d, err := scanDevice(rows)
		if err != nil {
			return nil, 0, err
		}
		list = append(list, d)
		ids = append(ids, d.ID)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	tagMap, err := s.loadTagsFor(ctx, ids)
	if err != nil {
		return nil, 0, err
	}
	for i := range list {
		list[i].Tags = tagMap[list[i].ID]
		if list[i].Tags == nil {
			list[i].Tags = []Tag{}
		}
		for _, t := range list[i].Tags {
			list[i].TagIDs = append(list[i].TagIDs, t.ID)
		}
		if list[i].TagIDs == nil {
			list[i].TagIDs = []int64{}
		}
	}
	return list, total, nil
}

// Count returns the number of devices.
func (s *Service) Count(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM devices`).Scan(&n)
	return n, err
}

func (s *Service) loadTagsFor(ctx context.Context, ids []string) (map[string][]Tag, error) {
	out := map[string][]Tag{}
	if len(ids) == 0 {
		return out, nil
	}
	placeholders := make([]string, len(ids))
	args := make([]any, len(ids))
	for i, id := range ids {
		placeholders[i] = "?"
		args[i] = id
	}
	rows, err := s.db.QueryContext(ctx, `SELECT dt.device_id, t.id, t.name, t.color
		FROM device_tags dt JOIN tags t ON t.id = dt.tag_id
		WHERE dt.device_id IN (`+strings.Join(placeholders, ",")+`) ORDER BY t.name`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var deviceID string
		var t Tag
		if err := rows.Scan(&deviceID, &t.ID, &t.Name, &t.Color); err != nil {
			return nil, err
		}
		out[deviceID] = append(out[deviceID], t)
	}
	return out, rows.Err()
}

func (s *Service) validateGroup(ctx context.Context, id *int64) error {
	if id == nil || *id == 0 {
		return nil
	}
	var exists int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM device_groups WHERE id = ?`, *id).Scan(&exists)
	if err != nil {
		return err
	}
	if exists == 0 {
		return fmt.Errorf("group %d does not exist", *id)
	}
	return nil
}

func (s *Service) validateTags(ctx context.Context, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	uniq := map[int64]bool{}
	args := []any{}
	placeholders := []string{}
	for _, id := range ids {
		if uniq[id] {
			continue
		}
		uniq[id] = true
		placeholders = append(placeholders, "?")
		args = append(args, id)
	}
	var count int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM tags WHERE id IN (`+
		strings.Join(placeholders, ",")+`)`, args...).Scan(&count); err != nil {
		return err
	}
	if count != len(uniq) {
		return fmt.Errorf("one or more tags do not exist")
	}
	return nil
}

func (s *Service) setTagsTx(ctx context.Context, tx *sql.Tx, deviceID string, tagIDs []int64) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM device_tags WHERE device_id = ?`, deviceID); err != nil {
		return err
	}
	seen := map[int64]bool{}
	for _, tagID := range tagIDs {
		if seen[tagID] {
			continue
		}
		seen[tagID] = true
		if _, err := tx.ExecContext(ctx, `INSERT INTO device_tags (device_id, tag_id) VALUES (?, ?)`, deviceID, tagID); err != nil {
			return err
		}
	}
	return nil
}

func parseHostKey(keyText, expectedFingerprint string) (string, string, error) {
	key, _, _, _, err := ssh.ParseAuthorizedKey([]byte(strings.TrimSpace(keyText)))
	if err != nil {
		return "", "", fmt.Errorf("invalid SSH host key: %w", err)
	}
	fp := ssh.FingerprintSHA256(key)
	if expectedFingerprint != "" && strings.TrimSpace(expectedFingerprint) != fp {
		return "", "", fmt.Errorf("%w: expected %s, computed %s", ErrHostKeyMismatch, expectedFingerprint, fp)
	}
	normalized := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key)))
	return normalized, fp, nil
}

func newID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("generate id: %w", err)
	}
	h := hex.EncodeToString(b)
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:32], nil
}

// Groups

// ListGroups returns groups with device counts.
func (s *Service) ListGroups(ctx context.Context) ([]Group, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT g.id, g.name, g.description, g.color,
		COUNT(d.id), g.created_at, g.updated_at
		FROM device_groups g LEFT JOIN devices d ON d.group_id = g.id
		GROUP BY g.id ORDER BY g.name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Group{}
	for rows.Next() {
		var g Group
		if err := rows.Scan(&g.ID, &g.Name, &g.Description, &g.Color, &g.DeviceCount, &g.CreatedAt, &g.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// CreateGroup creates a group.
func (s *Service) CreateGroup(ctx context.Context, name, description, color string, meta audit.Meta) (Group, error) {
	name = strings.TrimSpace(name)
	if !tagNameRe.MatchString(name) {
		return Group{}, fmt.Errorf("invalid group name")
	}
	now := time.Now().Unix()
	res, err := s.db.ExecContext(ctx, `INSERT INTO device_groups (name, description, color, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?)`, name, strings.TrimSpace(description), color, now, now)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			return Group{}, fmt.Errorf("group %q already exists", name)
		}
		return Group{}, err
	}
	id, _ := res.LastInsertId()
	s.audit.Log(ctx, meta.Actor, "group.create", name, "success", meta.IP, nil)
	return Group{ID: id, Name: name, Description: description, Color: color, CreatedAt: now, UpdatedAt: now}, nil
}

// UpdateGroup updates a group.
func (s *Service) UpdateGroup(ctx context.Context, id int64, name, description, color string, meta audit.Meta) error {
	name = strings.TrimSpace(name)
	if !tagNameRe.MatchString(name) {
		return fmt.Errorf("invalid group name")
	}
	res, err := s.db.ExecContext(ctx, `UPDATE device_groups SET name = ?, description = ?, color = ?, updated_at = ?
		WHERE id = ?`, name, strings.TrimSpace(description), color, time.Now().Unix(), id)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			return fmt.Errorf("group %q already exists", name)
		}
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	s.audit.Log(ctx, meta.Actor, "group.update", name, "success", meta.IP, nil)
	return nil
}

// DeleteGroup removes a group; devices keep existing with no group.
func (s *Service) DeleteGroup(ctx context.Context, id int64, meta audit.Meta) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM device_groups WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	s.audit.Log(ctx, meta.Actor, "group.delete", fmt.Sprint(id), "success", meta.IP, nil)
	return nil
}

// Tags

// ListTags returns tags with usage counts.
func (s *Service) ListTags(ctx context.Context) ([]Tag, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT t.id, t.name, t.color FROM tags t ORDER BY t.name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Tag{}
	for rows.Next() {
		var t Tag
		if err := rows.Scan(&t.ID, &t.Name, &t.Color); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// CreateTag creates a tag.
func (s *Service) CreateTag(ctx context.Context, name, color string, meta audit.Meta) (Tag, error) {
	name = strings.TrimSpace(name)
	if !tagNameRe.MatchString(name) {
		return Tag{}, fmt.Errorf("invalid tag name")
	}
	res, err := s.db.ExecContext(ctx, `INSERT INTO tags (name, color, created_at) VALUES (?, ?, ?)`,
		name, color, time.Now().Unix())
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			return Tag{}, fmt.Errorf("tag %q already exists", name)
		}
		return Tag{}, err
	}
	id, _ := res.LastInsertId()
	s.audit.Log(ctx, meta.Actor, "tag.create", name, "success", meta.IP, nil)
	return Tag{ID: id, Name: name, Color: color}, nil
}

// UpdateTag updates a tag.
func (s *Service) UpdateTag(ctx context.Context, id int64, name, color string, meta audit.Meta) error {
	name = strings.TrimSpace(name)
	if !tagNameRe.MatchString(name) {
		return fmt.Errorf("invalid tag name")
	}
	res, err := s.db.ExecContext(ctx, `UPDATE tags SET name = ?, color = ? WHERE id = ?`, name, color, id)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			return fmt.Errorf("tag %q already exists", name)
		}
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	s.audit.Log(ctx, meta.Actor, "tag.update", name, "success", meta.IP, nil)
	return nil
}

// DeleteTag removes a tag from all devices.
func (s *Service) DeleteTag(ctx context.Context, id int64, meta audit.Meta) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM tags WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	s.audit.Log(ctx, meta.Actor, "tag.delete", fmt.Sprint(id), "success", meta.IP, nil)
	return nil
}

// ExistsByHost reports whether host:port already exists.
func (s *Service) ExistsByHost(ctx context.Context, host string, port int) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM devices WHERE host = ? AND port = ?`, host, port).Scan(&n)
	return n > 0, err
}

// All returns every device (used by schedulers). Limit is high but bounded.
func (s *Service) All(ctx context.Context) ([]Device, error) {
	list, _, err := s.List(ctx, Filter{Limit: 1000})
	return list, err
}
