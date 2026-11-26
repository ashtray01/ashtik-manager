package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/ashtik/ashtik-manager/internal/database"
	"github.com/ashtik/ashtik-manager/internal/events"
)

// Notifier receives job lifecycle events for the notification centre.
type Notifier interface {
	JobFinished(ctx context.Context, job Job)
	QueuePaused(ctx context.Context, reason string, job Job)
}

// Handler executes a job. It must update stages through the Runner and return
// nil on success.
type Handler func(ctx context.Context, r *Runner) error

// Deps are engine dependencies.
type Deps struct {
	DB         *database.DB
	Logger     *slog.Logger
	Events     events.Publisher
	Notifier   Notifier
	MaxWorkers int
}

// Engine runs persistent jobs with a bounded worker pool and a fleet-wide
// exclusive lock for update operations.
type Engine struct {
	db       *database.DB
	logger   *slog.Logger
	events   events.Publisher
	notifier Notifier

	handlers map[string]Handler

	mu         sync.Mutex
	running    map[string]context.CancelFunc
	deviceBusy map[string]string
	exclusive  bool

	wake chan struct{}
	sem  chan struct{}

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

// New creates a job engine.
func New(d Deps) *Engine {
	logger := d.Logger
	if logger == nil {
		logger = slog.Default()
	}
	pub := d.Events
	if pub == nil {
		pub = events.PublisherNop
	}
	workers := d.MaxWorkers
	if workers < 1 || workers > 16 {
		workers = 4
	}
	return &Engine{
		db: d.DB, logger: logger, events: pub, notifier: d.Notifier,
		handlers:   map[string]Handler{},
		running:    map[string]context.CancelFunc{},
		deviceBusy: map[string]string{},
		wake:       make(chan struct{}, 1),
		sem:        make(chan struct{}, workers),
	}
}

// Register attaches a handler to a job type.
func (e *Engine) Register(jobType string, h Handler) {
	e.handlers[jobType] = h
}

// Start recovers interrupted jobs and launches the dispatch loop.
func (e *Engine) Start(ctx context.Context) error {
	e.ctx, e.cancel = context.WithCancel(ctx)
	if err := e.Recover(e.ctx); err != nil {
		return fmt.Errorf("recover jobs: %w", err)
	}
	e.wg.Add(1)
	go e.loop()
	e.logger.Info("job engine started", "workers", cap(e.sem))
	return nil
}

// Stop cancels running jobs and waits for workers.
func (e *Engine) Stop() {
	if e.cancel != nil {
		e.cancel()
	}
	e.wg.Wait()
}

// Enqueue validates and persists a new job.
func (e *Engine) Enqueue(ctx context.Context, nj NewJob) (Job, error) {
	if nj.Type == "" {
		return Job{}, errors.New("job type is required")
	}
	if _, ok := e.handlers[nj.Type]; !ok {
		return Job{}, fmt.Errorf("unknown job type %q", nj.Type)
	}
	if nj.Initiator == "" {
		nj.Initiator = "admin"
	}
	if nj.Priority <= 0 {
		nj.Priority = 100
	}
	if nj.ScheduledAt == 0 {
		nj.ScheduledAt = time.Now().Unix()
	}
	if nj.DeviceID != "" {
		var exists int
		if err := e.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM devices WHERE id = ?`, nj.DeviceID).Scan(&exists); err != nil {
			return Job{}, err
		}
		if exists == 0 {
			return Job{}, fmt.Errorf("device does not exist")
		}
	}

	// Prevent conflicting active jobs.
	var activeSame int
	if err := e.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM jobs
		WHERE device_id = ? AND type = ? AND status IN ('pending','scheduled','running','waiting_for_device','verifying')`,
		nj.DeviceID, nj.Type).Scan(&activeSame); err != nil {
		return Job{}, err
	}
	if activeSame > 0 {
		return Job{}, fmt.Errorf("a %s job is already queued for this device", nj.Type)
	}
	if ExclusiveTypes[nj.Type] {
		var activeExclusive int
		if err := e.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM jobs
			WHERE device_id = ? AND status IN ('pending','scheduled','running','waiting_for_device','verifying')
			  AND type IN ('install_routeros','upgrade_routerboot','restore_backup')`, nj.DeviceID).Scan(&activeExclusive); err != nil {
			return Job{}, err
		}
		if activeExclusive > 0 {
			return Job{}, fmt.Errorf("another update operation is already queued for this device")
		}
	}

	id, err := newJobID()
	if err != nil {
		return Job{}, err
	}
	payload, _ := json.Marshal(nj.Payload)
	if len(payload) == 0 || string(payload) == "null" {
		payload = []byte("{}")
	}
	now := time.Now().Unix()
	_, err = e.db.ExecContext(ctx, `INSERT INTO jobs
		(id, type, device_id, initiator, status, stage, progress, priority, payload, scheduled_at, created_at, updated_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`,
		id, nj.Type, nullIfEmpty(nj.DeviceID), nj.Initiator, StatusScheduled, "queued", 0,
		nj.Priority, string(payload), nj.ScheduledAt, now, now)
	if err != nil {
		return Job{}, err
	}
	e.addEvent(ctx, id, "queued", "info", "job queued")
	j, err := e.Get(ctx, id)
	if err != nil {
		return Job{}, err
	}
	e.publish(ctx, id)
	select {
	case e.wake <- struct{}{}:
	default:
	}
	return j, nil
}

func (e *Engine) loop() {
	defer e.wg.Done()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	e.dispatch()
	for {
		select {
		case <-e.ctx.Done():
			return
		case <-ticker.C:
			e.dispatch()
		case <-e.wake:
			e.dispatch()
		}
	}
}

func (e *Engine) dispatch() {
	if e.ctx == nil {
		return
	}
	ctx, cancel := context.WithTimeout(e.ctx, 10*time.Second)
	defer cancel()

	state, err := e.QueueState(ctx)
	if err != nil {
		e.logger.Error("read queue state", "error", err)
		return
	}
	now := time.Now().Unix()
	rows, err := e.db.QueryContext(ctx, `SELECT `+jobColumns+`
		FROM jobs j LEFT JOIN devices d ON d.id = j.device_id
		WHERE j.status = ? AND j.scheduled_at <= ? AND j.cancel_requested = 0
		ORDER BY j.priority ASC, j.created_at ASC LIMIT 20`, StatusScheduled, now)
	if err != nil {
		e.logger.Error("select due jobs", "error", err)
		return
	}
	candidates := []Job{}
	for rows.Next() {
		j, err := scanJob(rows)
		if err != nil {
			rows.Close()
			e.logger.Error("scan job", "error", err)
			return
		}
		candidates = append(candidates, j)
	}
	rows.Close()

	for _, j := range candidates {
		if ExclusiveTypes[j.Type] && state.Paused {
			continue
		}
		if !e.reserve(j) {
			continue
		}
		ctx2, cancel2 := context.WithCancel(e.ctx)
		e.mu.Lock()
		e.running[j.ID] = cancel2
		e.mu.Unlock()
		e.wg.Add(1)
		go func(j Job) {
			defer e.wg.Done()
			e.run(ctx2, j)
		}(j)
	}
}

// reserve performs the concurrency checks, conditional status update and
// acquires the semaphore. It returns false when the job cannot start now.
func (e *Engine) reserve(j Job) bool {
	e.mu.Lock()
	if e.exclusive && ExclusiveTypes[j.Type] {
		e.mu.Unlock()
		return false
	}
	if j.DeviceID != "" {
		if _, busy := e.deviceBusy[j.DeviceID]; busy {
			e.mu.Unlock()
			return false
		}
	}
	select {
	case e.sem <- struct{}{}:
	default:
		e.mu.Unlock()
		return false
	}
	if ExclusiveTypes[j.Type] {
		e.exclusive = true
	}
	if j.DeviceID != "" {
		e.deviceBusy[j.DeviceID] = j.ID
	}
	e.mu.Unlock()

	res, err := e.db.ExecContext(e.ctx, `UPDATE jobs SET status = ?, started_at = ?, updated_at = ?
		WHERE id = ? AND status = ? AND cancel_requested = 0`,
		StatusRunning, time.Now().Unix(), time.Now().Unix(), j.ID, StatusScheduled)
	if err != nil {
		e.unreserve(j)
		e.logger.Error("mark job running", "job", j.ID, "error", err)
		return false
	}
	if n, _ := res.RowsAffected(); n == 0 {
		e.unreserve(j)
		return false
	}
	return true
}

func (e *Engine) unreserve(j Job) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if ExclusiveTypes[j.Type] {
		e.exclusive = false
	}
	if j.DeviceID != "" && e.deviceBusy[j.DeviceID] == j.ID {
		delete(e.deviceBusy, j.DeviceID)
	}
	delete(e.running, j.ID)
	select {
	case <-e.sem:
	default:
	}
}

func (e *Engine) run(ctx context.Context, j Job) {
	defer func() {
		if r := recover(); r != nil {
			e.logger.Error("job panic", "job", j.ID, "panic", fmt.Sprint(r))
			e.finish(ctx, j, &Runner{e: e, job: j}, fmt.Errorf("internal error: %v", r))
		}
	}()

	handler, ok := e.handlers[j.Type]
	if !ok {
		e.finish(ctx, j, &Runner{e: e, job: j}, fmt.Errorf("no handler registered for %s", j.Type))
		return
	}
	runner := &Runner{e: e, job: j}
	err := handler(ctx, runner)
	e.finish(ctx, j, runner, err)
}

func (e *Engine) finish(ctx context.Context, j Job, r *Runner, err error) {
	defer e.unreserve(j)

	// Use a background context: the job context may be cancelled.
	finishCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	now := time.Now().Unix()
	status := StatusCompleted
	errMsg := ""
	message := r.job.Message

	var deferred *Deferred
	switch {
	case err == nil:
		status = StatusCompleted
	case errors.As(err, &deferred):
		status = StatusScheduled
		message = deferred.Reason
		if !deferred.At.IsZero() {
			_, _ = e.db.ExecContext(finishCtx, `UPDATE jobs SET scheduled_at = ?, message = ?, updated_at = ? WHERE id = ?`,
				deferred.At.Unix(), message, now, j.ID)
		}
	case errors.Is(err, ErrSkipped):
		status = StatusCancelled
		errMsg = err.Error()
	case errors.Is(err, context.Canceled):
		if r.cancelRequested(finishCtx) {
			status = StatusCancelled
			errMsg = "cancelled by administrator"
		} else {
			status = StatusFailed
			errMsg = "job stopped"
		}
	case errors.Is(err, ErrRequiresAttention):
		status = StatusRequiresAttention
		errMsg = err.Error()
	default:
		status = StatusFailed
		errMsg = err.Error()
	}

	result, _ := json.Marshal(r.result)
	if len(result) == 0 || string(result) == "null" {
		result = []byte("{}")
	}
	finished := int64(0)
	if status == StatusCompleted || status == StatusFailed || status == StatusCancelled {
		finished = now
	}
	_, dbErr := e.db.ExecContext(finishCtx, `UPDATE jobs SET
		status = ?, stage = ?, message = ?, error = ?, result = ?, finished_at = ?, updated_at = ?
		WHERE id = ?`,
		status, r.job.Stage, message, errMsg, string(result), finished, now, j.ID)
	if dbErr != nil {
		e.logger.Error("finish job", "job", j.ID, "error", dbErr)
	}

	level := "info"
	switch status {
	case StatusFailed, StatusRequiresAttention:
		level = "error"
	case StatusCancelled:
		level = "warning"
	}
	text := "job " + status
	if errMsg != "" {
		text += ": " + errMsg
	}
	e.addEvent(finishCtx, j.ID, r.job.Stage, level, text)

	if status == StatusFailed || status == StatusRequiresAttention {
		if ExclusiveTypes[j.Type] {
			reason := fmt.Sprintf("%s failed for %s", j.Type, displayName(j))
			_ = e.SetQueuePaused(finishCtx, true, reason)
			if e.notifier != nil {
				e.notifier.QueuePaused(finishCtx, reason, j)
			}
		}
	}
	if e.notifier != nil && (status == StatusCompleted || status == StatusFailed ||
		status == StatusCancelled || status == StatusRequiresAttention) {
		jj, _ := e.Get(finishCtx, j.ID)
		e.notifier.JobFinished(finishCtx, jj)
	}
	e.publish(finishCtx, j.ID)
}

func (r *Runner) cancelRequested(ctx context.Context) bool {
	var n int
	err := r.e.db.QueryRowContext(ctx, `SELECT cancel_requested FROM jobs WHERE id = ?`, r.job.ID).Scan(&n)
	return err == nil && n != 0
}

// displayName returns the device name or id for messages.
func displayName(j Job) string {
	if j.DeviceName != "" {
		return j.DeviceName
	}
	if j.DeviceID != "" {
		return j.DeviceID
	}
	return "device"
}

// Purge deletes finished jobs older than retentionDays.
func (e *Engine) Purge(ctx context.Context, retentionDays int) (int64, error) {
	if retentionDays <= 0 {
		return 0, nil
	}
	cutoff := time.Now().AddDate(0, 0, -retentionDays).Unix()
	res, err := e.db.ExecContext(ctx, `DELETE FROM jobs
		WHERE status IN ('completed','failed','cancelled') AND finished_at < ?`, cutoff)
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

func newJobID() (string, error) {
	return database.NewID()
}
