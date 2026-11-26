// Package notifications implements the in-app notification centre, external
// delivery channels (SMTP, Telegram, Webhook) and their retry queue.
package notifications

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/ashtik/ashtik-manager/internal/crypto"
	"github.com/ashtik/ashtik-manager/internal/database"
	"github.com/ashtik/ashtik-manager/internal/events"
	"github.com/ashtik/ashtik-manager/internal/settings"
)

// Levels, ordered by severity.
const (
	LevelInfo     = "info"
	LevelSuccess  = "success"
	LevelWarning  = "warning"
	LevelCritical = "critical"
)

// Notification types. The UI localises them from these stable identifiers.
const (
	TypeUpdateAvailable = "update_available"
	TypeUpdateScheduled = "update_scheduled"
	TypeUpdateStarted   = "update_started"
	TypeUpdateCompleted = "update_completed"
	TypeUpdateFailed    = "update_failed"
	TypeQueuePaused     = "queue_paused"
	TypeRouterbootDone  = "routerboot_updated"
	TypeRouterbootFail  = "routerboot_failed"
	TypeBackupCreated   = "backup_created"
	TypeBackupFailed    = "backup_failed"
	TypeRestoreDone     = "restore_completed"
	TypeRestoreFail     = "restore_failed"
	TypeDeviceOffline   = "device_offline"
	TypeDeviceOnline    = "device_online"
	TypeAuthFailed      = "auth_failed"
	TypeHostKeyChanged  = "host_key_changed"
	TypeDiskLow         = "disk_low"
	TypeDeliveryFailed  = "notification_delivery_failed"
	TypeTest            = "test"
)

// Notification is one in-app event.
type Notification struct {
	ID        int64          `json:"id"`
	CreatedAt int64          `json:"created_at"`
	Level     string         `json:"level"`
	Type      string         `json:"type"`
	Title     string         `json:"title"`
	Body      string         `json:"body"`
	Params    map[string]any `json:"params,omitempty"`
	DeviceID  string         `json:"device_id,omitempty"`
	JobID     string         `json:"job_id,omitempty"`
	ReadAt    int64          `json:"read_at"`
}

// NewNotification describes a notification to publish.
type NewNotification struct {
	Level     string
	Type      string
	Title     string
	Body      string
	Params    map[string]any
	DeviceID  string
	JobID     string
	DedupeKey string
}

// Service provides the notification centre and delivery queue.
type Service struct {
	db       *database.DB
	keyring  *crypto.Keyring
	settings *settings.Service
	events   events.Publisher
	logger   *slog.Logger

	mu     sync.Mutex
	wake   chan struct{}
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

// New creates the notification service.
func New(db *database.DB, keyring *crypto.Keyring, st *settings.Service, pub events.Publisher, logger *slog.Logger) *Service {
	if pub == nil {
		pub = events.PublisherNop
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Service{db: db, keyring: keyring, settings: st, events: pub, logger: logger, wake: make(chan struct{}, 1)}
}

// Start launches the delivery worker.
func (s *Service) Start(ctx context.Context) {
	s.ctx, s.cancel = context.WithCancel(ctx)
	s.wg.Add(1)
	go s.deliveryLoop()
}

// Stop stops the delivery worker.
func (s *Service) Stop() {
	if s.cancel != nil {
		s.cancel()
	}
	s.wg.Wait()
}

// Publish inserts a notification and queues external deliveries.
func (s *Service) Publish(ctx context.Context, n NewNotification) (Notification, bool, error) {
	if n.Level == "" {
		n.Level = LevelInfo
	}
	if n.Type == "" {
		n.Type = TypeTest
	}
	if n.Title == "" {
		return Notification{}, false, fmt.Errorf("notification title is required")
	}
	paramsJSON := "{}"
	if n.Params != nil {
		if b, err := json.Marshal(n.Params); err == nil {
			paramsJSON = string(b)
		}
	}
	var dedupe any
	if n.DedupeKey != "" {
		dedupe = n.DedupeKey
	}
	now := time.Now().Unix()
	res, err := s.db.ExecContext(ctx, `INSERT OR IGNORE INTO notifications
		(created_at, level, type, title, body, params, device_id, job_id, dedupe_key)
		VALUES (?,?,?,?,?,?,?,?,?)`,
		now, n.Level, n.Type, n.Title, n.Body, paramsJSON,
		nullIfEmpty(n.DeviceID), nullIfEmpty(n.JobID), dedupe)
	if err != nil {
		return Notification{}, false, err
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		return Notification{}, false, nil
	}
	id, _ := res.LastInsertId()
	nt := Notification{
		ID: id, CreatedAt: now, Level: n.Level, Type: n.Type, Title: n.Title,
		Body: n.Body, Params: n.Params, DeviceID: n.DeviceID, JobID: n.JobID,
	}
	if n.Type != TypeDeliveryFailed {
		if err := s.queueDeliveries(ctx, nt); err != nil {
			s.logger.Warn("queue notification deliveries", "error", err)
		}
	}
	s.events.Publish(events.TopicNotification, map[string]any{
		"id": nt.ID, "level": nt.Level, "type": nt.Type, "title": nt.Title,
		"body": nt.Body, "params": nt.Params, "device_id": nt.DeviceID,
		"job_id": nt.JobID, "created_at": nt.CreatedAt,
	})
	return nt, true, nil
}

// ListFilter narrows a notification listing.
type ListFilter struct {
	Level    string
	Type     string
	DeviceID string
	Unread   bool
	From     int64
	To       int64
	Limit    int
	Offset   int
}

// List returns notifications newest first and the total count.
func (s *Service) List(ctx context.Context, f ListFilter) ([]Notification, int, error) {
	where := []string{"1=1"}
	args := []any{}
	if f.Level != "" {
		where = append(where, "level = ?")
		args = append(args, f.Level)
	}
	if f.Type != "" {
		where = append(where, "type = ?")
		args = append(args, f.Type)
	}
	if f.DeviceID != "" {
		where = append(where, "device_id = ?")
		args = append(args, f.DeviceID)
	}
	if f.Unread {
		where = append(where, "read_at = 0")
	}
	if f.From > 0 {
		where = append(where, "created_at >= ?")
		args = append(args, f.From)
	}
	if f.To > 0 {
		where = append(where, "created_at <= ?")
		args = append(args, f.To)
	}
	clause := strings.Join(where, " AND ")
	var total int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM notifications WHERE `+clause, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	limit := f.Limit
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	if f.Offset < 0 {
		f.Offset = 0
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id, created_at, level, type, title, body, params,
		COALESCE(device_id,''), COALESCE(job_id,''), read_at
		FROM notifications WHERE `+clause+` ORDER BY id DESC LIMIT ? OFFSET ?`,
		append(args, limit, f.Offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []Notification{}
	for rows.Next() {
		var n Notification
		var params string
		if err := rows.Scan(&n.ID, &n.CreatedAt, &n.Level, &n.Type, &n.Title, &n.Body,
			&params, &n.DeviceID, &n.JobID, &n.ReadAt); err != nil {
			return nil, 0, err
		}
		_ = json.Unmarshal([]byte(params), &n.Params)
		out = append(out, n)
	}
	return out, total, rows.Err()
}

// UnreadCount returns the number of unread notifications.
func (s *Service) UnreadCount(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM notifications WHERE read_at = 0`).Scan(&n)
	return n, err
}

// MarkRead marks one notification as read.
func (s *Service) MarkRead(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `UPDATE notifications SET read_at = ? WHERE id = ? AND read_at = 0`,
		time.Now().Unix(), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		var exists int
		if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM notifications WHERE id = ?`, id).Scan(&exists); err != nil {
			return err
		}
		if exists == 0 {
			return sql.ErrNoRows
		}
	}
	return nil
}

// MarkAllRead marks all notifications as read and returns the count.
func (s *Service) MarkAllRead(ctx context.Context) (int64, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE notifications SET read_at = ? WHERE read_at = 0`, time.Now().Unix())
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// Purge deletes old notifications and their deliveries.
func (s *Service) Purge(ctx context.Context, days int) (int64, error) {
	if days <= 0 {
		return 0, nil
	}
	cutoff := time.Now().AddDate(0, 0, -days).Unix()
	res, err := s.db.ExecContext(ctx, `DELETE FROM notifications WHERE created_at < ?`, cutoff)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func nullIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}
