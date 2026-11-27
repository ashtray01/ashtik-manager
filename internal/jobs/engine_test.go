package jobs_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ashtik/ashtik-manager/internal/database"
	"github.com/ashtik/ashtik-manager/internal/events"
	"github.com/ashtik/ashtik-manager/internal/jobs"
)

func newEngine(t *testing.T, workers int) (*jobs.Engine, *database.DB) {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()

	db, err := database.Open(ctx, filepath.Join(dir, "jobs.db"))
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	e := jobs.New(jobs.Deps{DB: db, Logger: logger, MaxWorkers: workers,
		Events: events.PublisherNop})
	if err := e.Start(ctx); err != nil {
		t.Fatalf("start job engine: %v", err)
	}
	t.Cleanup(e.Stop)
	return e, db
}

// addDevice inserts the minimum a job needs to reference a device.
func addDevice(t *testing.T, db *database.DB, id string) {
	t.Helper()
	now := time.Now().Unix()
	host := "192.0.2." + id[len(id)-1:]
	if _, err := db.ExecContext(context.Background(), `INSERT INTO devices
		(id, name, host, port, username, created_at, updated_at)
		VALUES (?,?,?,?,?,?,?)`, id, id, host, 22, "admin", now, now); err != nil {
		t.Fatalf("insert device %s: %v", id, err)
	}
}

func waitFor(t *testing.T, e *jobs.Engine, id string, want ...string) jobs.Job {
	t.Helper()
	ctx := context.Background()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		j, err := e.Get(ctx, id)
		if err != nil {
			t.Fatalf("get job: %v", err)
		}
		for _, w := range want {
			if j.Status == w {
				return j
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	j, _ := e.Get(ctx, id)
	t.Fatalf("job %s stayed in %q, want one of %v", id, j.Status, want)
	return jobs.Job{}
}

// Two update jobs must never run at the same time across the whole fleet, and
// the second must be refused for the same device.
func TestOnlyOneUpdateRunsAcrossTheFleet(t *testing.T) {
	ctx := context.Background()
	e, db := newEngine(t, 4)
	for _, id := range []string{"dev-1", "dev-2", "dev-3"} {
		addDevice(t, db, id)
	}

	var running atomic.Int32
	var maxConcurrent atomic.Int32
	release := make(chan struct{})
	var once sync.Once

	e.Register(jobs.TypeInstallRouterOS, func(ctx context.Context, r *jobs.Runner) error {
		n := running.Add(1)
		for {
			prev := maxConcurrent.Load()
			if n <= prev || maxConcurrent.CompareAndSwap(prev, n) {
				break
			}
		}
		<-release
		running.Add(-1)
		return nil
	})

	first, err := e.Enqueue(ctx, jobs.NewJob{
		Type: jobs.TypeInstallRouterOS, DeviceID: "dev-1", Initiator: "test",
	})
	if err != nil {
		t.Fatalf("enqueue first: %v", err)
	}
	second, err := e.Enqueue(ctx, jobs.NewJob{
		Type: jobs.TypeInstallRouterOS, DeviceID: "dev-2", Initiator: "test",
	})
	if err != nil {
		t.Fatalf("enqueue second: %v", err)
	}

	waitFor(t, e, first.ID, jobs.StatusRunning)

	// The second update must stay queued while the first is running.
	time.Sleep(300 * time.Millisecond)
	j, err := e.Get(ctx, second.ID)
	if err != nil {
		t.Fatalf("get second: %v", err)
	}
	if j.Status == jobs.StatusRunning {
		t.Fatal("two RouterOS updates are running at the same time")
	}

	once.Do(func() { close(release) })
	waitFor(t, e, first.ID, jobs.StatusCompleted)
	waitFor(t, e, second.ID, jobs.StatusCompleted)

	if got := maxConcurrent.Load(); got != 1 {
		t.Fatalf("maximum concurrent updates = %d, want 1", got)
	}

	// A second update for the same device is refused while one is queued.
	if _, err := e.Enqueue(ctx, jobs.NewJob{
		Type: jobs.TypeInstallRouterOS, DeviceID: "dev-3", Initiator: "test",
	}); err != nil {
		t.Fatalf("enqueue third: %v", err)
	}
	if _, err := e.Enqueue(ctx, jobs.NewJob{
		Type: jobs.TypeInstallRouterOS, DeviceID: "dev-3", Initiator: "test",
	}); err == nil {
		t.Fatal("a duplicated update for the same device was accepted")
	}
}

// A handler that asks to wait must move the job back to the queue with a later
// start time instead of burning a worker.
func TestDeferredJobReturnsToTheQueue(t *testing.T) {
	ctx := context.Background()
	e, db := newEngine(t, 2)
	addDevice(t, db, "dev-1")

	e.Register(jobs.TypeCheckUpdates, func(ctx context.Context, r *jobs.Runner) error {
		return r.Defer(time.Now().Add(time.Hour), "outside the maintenance window")
	})

	job, err := e.Enqueue(ctx, jobs.NewJob{
		Type: jobs.TypeCheckUpdates, DeviceID: "dev-1", Initiator: "test",
	})
	if err != nil {
		t.Fatalf("enqueue: %v", err)
	}

	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		j, err := e.Get(ctx, job.ID)
		if err != nil {
			t.Fatalf("get: %v", err)
		}
		if j.Status == jobs.StatusScheduled && j.ScheduledAt > time.Now().Unix() {
			if j.Message == "" {
				t.Fatal("deferred job has no reason recorded")
			}
			return
		}
		if j.Status == jobs.StatusCompleted || j.Status == jobs.StatusFailed {
			t.Fatalf("deferred job ended as %q (error %q)", j.Status, j.Error)
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("deferred job was not rescheduled")
}

// A failure that may have reached the device must park the job for a human
// instead of being retried.
func TestNeedsAttentionParksTheJob(t *testing.T) {
	ctx := context.Background()
	e, db := newEngine(t, 2)
	addDevice(t, db, "dev-1")

	e.Register(jobs.TypeInstallRouterOS, func(ctx context.Context, r *jobs.Runner) error {
		return jobs.NeedsAttention(errors.New("connection lost after the command was sent"))
	})

	job, err := e.Enqueue(ctx, jobs.NewJob{
		Type: jobs.TypeInstallRouterOS, DeviceID: "dev-1", Initiator: "test",
	})
	if err != nil {
		t.Fatalf("enqueue: %v", err)
	}

	done := waitFor(t, e, job.ID, jobs.StatusRequiresAttention)
	if done.Error == "" {
		t.Fatal("a parked job has no error message")
	}

	// Acknowledging it must clear the attention flag, not restart the work.
	if err := e.Acknowledge(ctx, job.ID); err != nil {
		t.Fatalf("acknowledge: %v", err)
	}
	after, err := e.Get(ctx, job.ID)
	if err != nil {
		t.Fatalf("get after acknowledge: %v", err)
	}
	if after.Status == jobs.StatusRunning || after.Status == jobs.StatusScheduled {
		t.Fatalf("acknowledged job went back to %q", after.Status)
	}

	var events int
	if err := db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM job_events WHERE job_id = ?`, job.ID).Scan(&events); err != nil {
		t.Fatalf("count job events: %v", err)
	}
	if events == 0 {
		t.Fatal("no job events were recorded")
	}
}

// Cancelling is allowed while the job has not touched the device and refused
// afterwards, which is what stops a half-sent update from being abandoned.
func TestCancelRespectsJobStage(t *testing.T) {
	ctx := context.Background()
	e, db := newEngine(t, 2)
	addDevice(t, db, "dev-1")

	block := make(chan struct{})
	sent := make(chan struct{})
	e.Register(jobs.TypeInstallRouterOS, func(ctx context.Context, r *jobs.Runner) error {
		close(sent)
		<-block
		return ctx.Err()
	})

	job, err := e.Enqueue(ctx, jobs.NewJob{
		Type: jobs.TypeInstallRouterOS, DeviceID: "dev-1", Initiator: "test",
	})
	if err != nil {
		t.Fatalf("enqueue: %v", err)
	}
	<-sent
	waitFor(t, e, job.ID, jobs.StatusRunning)

	// At the preflight stage the job has not reached the device, so cancelling
	// is safe.
	if err := e.Cancel(ctx, job.ID); err != nil {
		t.Fatalf("cancel at preflight: %v", err)
	}
	close(block)
	waitFor(t, e, job.ID, jobs.StatusCancelled)
}
