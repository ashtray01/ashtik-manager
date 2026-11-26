// Package jobs implements the persistent background job system and the
// sequential update queue.
package jobs

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/ashtik/ashtik-manager/internal/database"
)

// Job types.
const (
	TypeCheckUpdates       = "check_updates"
	TypeInstallRouterOS    = "install_routeros"
	TypeUpgradeRouterBOOT  = "upgrade_routerboot"
	TypeCreateBackup       = "create_backup"
	TypeRestoreBackup      = "restore_backup"
	TypeReboot             = "reboot"
	TypeRefreshInfo        = "refresh_info"
)

// Job statuses.
const (
	StatusPending           = "pending"
	StatusScheduled         = "scheduled"
	StatusRunning           = "running"
	StatusWaitingForDevice  = "waiting_for_device"
	StatusVerifying         = "verifying"
	StatusCompleted         = "completed"
	StatusFailed            = "failed"
	StatusCancelled         = "cancelled"
	StatusRequiresAttention = "requires_attention"
)

// Active statuses occupy the device lock.
var activeStatuses = []string{
	StatusPending, StatusScheduled, StatusRunning,
	StatusWaitingForDevice, StatusVerifying,
}

// Exclusive job types may only run one at a time across the whole fleet.
var ExclusiveTypes = map[string]bool{
	TypeInstallRouterOS:   true,
	TypeUpgradeRouterBOOT: true,
	TypeRestoreBackup:     true,
}

// SafeToResumeOnRestart lists idempotent job types that can be re-run after an
// application restart without risk.
var SafeToResumeOnRestart = map[string]bool{
	TypeCheckUpdates: true,
	TypeRefreshInfo:  true,
	TypeCreateBackup: true,
}

// Job is one persistent task.
type Job struct {
	ID              string         `json:"id"`
	Type            string         `json:"type"`
	DeviceID        string         `json:"device_id,omitempty"`
	DeviceName      string         `json:"device_name,omitempty"`
	Initiator       string         `json:"initiator"`
	Status          string         `json:"status"`
	Stage           string         `json:"stage"`
	Progress        int            `json:"progress"`
	Priority        int            `json:"priority"`
	Message         string         `json:"message"`
	Error           string         `json:"error"`
	Payload         map[string]any `json:"payload,omitempty"`
	Result          map[string]any `json:"result,omitempty"`
	ScheduledAt     int64          `json:"scheduled_at"`
	CreatedAt       int64          `json:"created_at"`
	StartedAt       int64          `json:"started_at"`
	FinishedAt      int64          `json:"finished_at"`
	UpdatedAt       int64          `json:"updated_at"`
	CancelRequested bool           `json:"cancel_requested"`
}

// Event is one job log line.
type Event struct {
	ID      int64  `json:"id"`
	TS      int64  `json:"ts"`
	Stage   string `json:"stage"`
	Level   string `json:"level"`
	Message string `json:"message"`
}

// NewJob describes a job to enqueue.
type NewJob struct {
	Type        string
	DeviceID    string
	Initiator   string
	Priority    int
	ScheduledAt int64
	Payload     map[string]any
}

// Deferred returns from a handler when the job must wait (for example for a
// maintenance window) and should be retried at At.
type Deferred struct {
	At     time.Time
	Reason string
}

func (d *Deferred) Error() string {
	if d.Reason != "" {
		return d.Reason
	}
	return "deferred"
}

// ErrRequiresAttention marks a failure that must not be retried automatically.
var ErrRequiresAttention = errors.New("job requires administrator attention")

// ErrSkipped ends a job without treating it as a failure (for example when the
// automatic update was disabled while the job was queued). The queue is not
// paused for a skipped job.
var ErrSkipped = errors.New("job skipped")

const jobColumns = `j.id, j.type, COALESCE(j.device_id,''), COALESCE(d.name,''), j.initiator,
	j.status, j.stage, j.progress, j.priority, j.message, j.error, j.payload, j.result,
	j.scheduled_at, j.created_at, j.started_at, j.finished_at, j.updated_at, j.cancel_requested`

func scanJob(s interface{ Scan(...any) error }) (Job, error) {
	var j Job
	var payload, result string
	var cancel int
	err := s.Scan(&j.ID, &j.Type, &j.DeviceID, &j.DeviceName, &j.Initiator, &j.Status,
		&j.Stage, &j.Progress, &j.Priority, &j.Message, &j.Error, &payload, &result,
		&j.ScheduledAt, &j.CreatedAt, &j.StartedAt, &j.FinishedAt, &j.UpdatedAt, &cancel)
	if err != nil {
		return Job{}, err
	}
	j.CancelRequested = cancel != 0
	_ = json.Unmarshal([]byte(payload), &j.Payload)
	_ = json.Unmarshal([]byte(result), &j.Result)
	return j, nil
}

// Get loads a job.
func (e *Engine) Get(ctx context.Context, id string) (Job, error) {
	row := e.db.QueryRowContext(ctx, `SELECT `+jobColumns+`
		FROM jobs j LEFT JOIN devices d ON d.id = j.device_id WHERE j.id = ?`, id)
	j, err := scanJob(row)
	if database.IsNoRows(err) {
		return Job{}, ErrNotFound
	}
	return j, err
}

// ErrNotFound is returned for unknown jobs.
var ErrNotFound = errors.New("job not found")

// ListFilter narrows a job listing.
type ListFilter struct {
	DeviceID string
	Type     string
	Status   string
	Active   bool
	Limit    int
	Offset   int
}

// List returns jobs and the total count.
func (e *Engine) List(ctx context.Context, f ListFilter) ([]Job, int, error) {
	where := []string{"1=1"}
	args := []any{}
	if f.DeviceID != "" {
		where = append(where, "j.device_id = ?")
		args = append(args, f.DeviceID)
	}
	if f.Type != "" {
		where = append(where, "j.type = ?")
		args = append(args, f.Type)
	}
	if f.Status != "" {
		where = append(where, "j.status = ?")
		args = append(args, f.Status)
	}
	if f.Active {
		where = append(where, "j.status IN ('pending','scheduled','running','waiting_for_device','verifying')")
	}
	clause := joinAnd(where)
	var total int
	if err := e.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM jobs j WHERE `+clause, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	limit := f.Limit
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	if f.Offset < 0 {
		f.Offset = 0
	}
	rows, err := e.db.QueryContext(ctx, `SELECT `+jobColumns+`
		FROM jobs j LEFT JOIN devices d ON d.id = j.device_id
		WHERE `+clause+` ORDER BY j.created_at DESC LIMIT ? OFFSET ?`,
		append(args, limit, f.Offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []Job{}
	for rows.Next() {
		j, err := scanJob(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, j)
	}
	return out, total, rows.Err()
}

// Queue returns exclusive jobs in execution order.
func (e *Engine) Queue(ctx context.Context) ([]Job, error) {
	rows, err := e.db.QueryContext(ctx, `SELECT `+jobColumns+`
		FROM jobs j LEFT JOIN devices d ON d.id = j.device_id
		WHERE j.type IN ('install_routeros','upgrade_routerboot','restore_backup')
		  AND j.status IN ('pending','scheduled','running','waiting_for_device','verifying')
		ORDER BY j.priority ASC, j.created_at ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Job{}
	for rows.Next() {
		j, err := scanJob(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

// Events returns job log lines.
func (e *Engine) Events(ctx context.Context, jobID string, limit int) ([]Event, error) {
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	rows, err := e.db.QueryContext(ctx, `SELECT id, ts, stage, level, message
		FROM job_events WHERE job_id = ? ORDER BY id ASC LIMIT ?`, jobID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Event{}
	for rows.Next() {
		var ev Event
		if err := rows.Scan(&ev.ID, &ev.TS, &ev.Stage, &ev.Level, &ev.Message); err != nil {
			return nil, err
		}
		out = append(out, ev)
	}
	return out, rows.Err()
}

// QueueState describes the update queue pause flag.
type QueueState struct {
	Paused     bool   `json:"paused"`
	Reason     string `json:"reason"`
	PausedAt   int64  `json:"paused_at"`
}

// QueueState returns the persisted queue state.
func (e *Engine) QueueState(ctx context.Context) (QueueState, error) {
	var st QueueState
	var paused int
	err := e.db.QueryRowContext(ctx, `SELECT paused, paused_reason, paused_at FROM update_queue_state WHERE id = 1`).
		Scan(&paused, &st.Reason, &st.PausedAt)
	if err != nil {
		return st, err
	}
	st.Paused = paused != 0
	return st, nil
}

// SetQueuePaused persists the pause flag.
func (e *Engine) SetQueuePaused(ctx context.Context, paused bool, reason string) error {
	now := time.Now().Unix()
	if !paused {
		reason = ""
	} else if reason == "" {
		reason = "paused by administrator"
	}
	_, err := e.db.ExecContext(ctx, `UPDATE update_queue_state SET paused = ?, paused_reason = ?, paused_at = ? WHERE id = 1`,
		boolToInt(paused), reason, now)
	return err
}

// ActiveJobs returns the number of jobs in active states.
func (e *Engine) ActiveJobs(ctx context.Context) (int, error) {
	var n int
	err := e.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM jobs
		WHERE status IN ('pending','scheduled','running','waiting_for_device','verifying')`).Scan(&n)
	return n, err
}

// Recover marks interrupted jobs on startup. Dangerous jobs whose command may
// have reached the router are not retried automatically.
func (e *Engine) Recover(ctx context.Context) error {
	rows, err := e.db.QueryContext(ctx, `SELECT id, type, stage, status, cancel_requested FROM jobs
		WHERE status IN ('running','waiting_for_device','verifying')`)
	if err != nil {
		return err
	}
	type interrupted struct {
		id, jobType, stage, status string
		cancel                     int
	}
	var list []interrupted
	for rows.Next() {
		var i interrupted
		if err := rows.Scan(&i.id, &i.jobType, &i.stage, &i.status, &i.cancel); err != nil {
			rows.Close()
			return err
		}
		list = append(list, i)
	}
	rows.Close()

	now := time.Now().Unix()
	for _, i := range list {
		if i.cancel != 0 {
			_, _ = e.db.ExecContext(ctx, `UPDATE jobs SET status = ?, error = ?, finished_at = ?, updated_at = ? WHERE id = ?`,
				StatusCancelled, "cancelled before restart", now, now, i.id)
			e.addEvent(ctx, i.id, i.stage, "warning", "job cancelled during restart")
			continue
		}
		if SafeToResumeOnRestart[i.jobType] || !stageMayHaveSent(i.stage) {
			_, _ = e.db.ExecContext(ctx, `UPDATE jobs SET status = ?, scheduled_at = ?, message = ?, updated_at = ? WHERE id = ?`,
				StatusScheduled, now, "resuming after restart", now, i.id)
			e.addEvent(ctx, i.id, i.stage, "info", "job rescheduled after restart")
			continue
		}
		_, _ = e.db.ExecContext(ctx, `UPDATE jobs SET status = ?, error = ?, message = ?, finished_at = ?, updated_at = ? WHERE id = ?`,
			StatusRequiresAttention, "interrupted by application restart; device state must be verified",
			"interrupted by restart", now, now, i.id)
		e.addEvent(ctx, i.id, i.stage, "error", "job interrupted by restart and may have been sent to the device")
		_ = e.SetQueuePaused(ctx, true, "job interrupted by restart; verify device state")
	}
	return nil
}

// stageMayHaveSent reports whether a stage means a command could have reached
// the router.
func stageMayHaveSent(stage string) bool {
	switch stage {
	case "", "queued", "preflight", "backup", "ready":
		return false
	}
	return true
}

// Cancellable reports whether a job can be cancelled without risk.
func Cancellable(j Job) bool {
	switch j.Status {
	case StatusPending, StatusScheduled:
		return true
	case StatusRunning:
		return j.Stage == "" || j.Stage == "queued" || j.Stage == "preflight"
	}
	return false
}

// Cancel cancels a job when it is still safe to do so.
func (e *Engine) Cancel(ctx context.Context, id string) error {
	j, err := e.Get(ctx, id)
	if err != nil {
		return err
	}
	if !Cancellable(j) {
		return fmt.Errorf("job can no longer be cancelled safely")
	}
	res, err := e.db.ExecContext(ctx, `UPDATE jobs SET
		status = CASE WHEN status IN ('pending','scheduled') THEN ? ELSE status END,
		cancel_requested = 1, updated_at = ?
		WHERE id = ? AND status IN ('pending','scheduled','running')`,
		StatusCancelled, time.Now().Unix(), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("job already finished")
	}
	e.mu.Lock()
	cancel := e.running[id]
	e.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	e.addEvent(ctx, id, j.Stage, "warning", "cancellation requested")
	e.publish(ctx, id)
	return nil
}

// Acknowledge resolves a job in requires_attention state so the queue can be
// resumed. The job is kept in history with result=failed.
func (e *Engine) Acknowledge(ctx context.Context, id string) error {
	res, err := e.db.ExecContext(ctx, `UPDATE jobs SET status = ?, error = CASE WHEN error = '' THEN 'acknowledged by administrator' ELSE error END,
		finished_at = ?, updated_at = ? WHERE id = ? AND status = ?`,
		StatusFailed, time.Now().Unix(), time.Now().Unix(), id, StatusRequiresAttention)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("job is not waiting for attention")
	}
	e.addEvent(ctx, id, "", "warning", "acknowledged by administrator")
	e.publish(ctx, id)
	return nil
}

func (e *Engine) publish(ctx context.Context, id string) {
	j, err := e.Get(ctx, id)
	if err != nil {
		return
	}
	e.events.Publish("job", j)
}

func (e *Engine) addEvent(ctx context.Context, jobID, stage, level, message string) {
	_, _ = e.db.ExecContext(ctx, `INSERT INTO job_events (job_id, ts, stage, level, message) VALUES (?,?,?,?,?)`,
		jobID, time.Now().Unix(), stage, level, message)
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func joinAnd(parts []string) string {
	out := ""
	for i, p := range parts {
		if i > 0 {
			out += " AND "
		}
		out += p
	}
	return out
}

var _ = sql.ErrNoRows
