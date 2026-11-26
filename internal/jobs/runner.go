package jobs

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// Runner is passed to job handlers to report progress and stages.
type Runner struct {
	e      *Engine
	job    Job
	result map[string]any
}

// Job returns the current job snapshot.
func (r *Runner) Job() Job { return r.job }

// Stage records the current stage. Installation progress is stage based: the
// UI must not show a fabricated percentage for RouterOS installs.
func (r *Runner) Stage(ctx context.Context, stage string, progress int, message string) error {
	if progress < 0 {
		progress = 0
	}
	if progress > 100 {
		progress = 100
	}
	r.job.Stage = stage
	r.job.Progress = progress
	r.job.Message = message
	_, err := r.e.db.ExecContext(ctx, `UPDATE jobs SET stage = ?, progress = ?, message = ?, status = ?, updated_at = ?
		WHERE id = ?`, stage, progress, message, StatusRunning, time.Now().Unix(), r.job.ID)
	if err != nil {
		return err
	}
	r.e.addEvent(ctx, r.job.ID, stage, "info", message)
	r.e.publish(ctx, r.job.ID)
	return nil
}

// SetStatus changes the job status while it is still being executed (for
// example waiting_for_device or verifying).
func (r *Runner) SetStatus(ctx context.Context, status, message string) error {
	r.job.Status = status
	r.job.Message = message
	_, err := r.e.db.ExecContext(ctx, `UPDATE jobs SET status = ?, message = ?, updated_at = ? WHERE id = ?`,
		status, message, time.Now().Unix(), r.job.ID)
	if err != nil {
		return err
	}
	r.e.addEvent(ctx, r.job.ID, r.job.Stage, "info", message)
	r.e.publish(ctx, r.job.ID)
	return nil
}

// Log writes a job event without changing the stage.
func (r *Runner) Log(ctx context.Context, level, message string) {
	r.e.addEvent(ctx, r.job.ID, r.job.Stage, level, message)
	r.e.publish(ctx, r.job.ID)
}

// SetResult stores a key in the job result.
func (r *Runner) SetResult(key string, value any) {
	if r.result == nil {
		r.result = map[string]any{}
	}
	r.result[key] = value
}

// Defer asks the engine to retry the job at the given time.
func (r *Runner) Defer(at time.Time, reason string) error {
	return &Deferred{At: at, Reason: reason}
}

// Sleep waits while respecting cancellation.
func (r *Runner) Sleep(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

// NeedsAttention wraps err so the job is parked instead of retried.
func NeedsAttention(err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%w: %v", ErrRequiresAttention, err)
}

// IsCancelled reports whether the job context was cancelled.
func (r *Runner) IsCancelled(ctx context.Context) bool {
	return errors.Is(ctx.Err(), context.Canceled)
}
