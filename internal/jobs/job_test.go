package jobs

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/ashtik/ashtik-manager/internal/database"
	"github.com/ashtik/ashtik-manager/internal/events"
)

func newTestEngine(t *testing.T) (*Engine, *database.DB) {
	t.Helper()
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "jobs.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })

	e := New(Deps{
		DB:     db,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Events: events.PublisherNop,
	})
	return e, db
}

// insertJob writes a job row directly so a restart can be simulated without
// running a handler.
func insertJob(t *testing.T, db *database.DB, id, jobType, status, stage string, cancel bool) {
	t.Helper()
	now := time.Now().Unix()
	cancelInt := 0
	if cancel {
		cancelInt = 1
	}
	_, err := db.ExecContext(context.Background(), `
		INSERT INTO jobs (id, type, initiator, status, stage, priority, message, payload,
			result, scheduled_at, created_at, started_at, finished_at, updated_at, cancel_requested)
		VALUES (?, ?, 'test', ?, ?, 100, '', '{}', '{}', ?, ?, ?, 0, ?, ?)`,
		id, jobType, status, stage, now, now, now, now, cancelInt)
	if err != nil {
		t.Fatal(err)
	}
}

func jobStatus(t *testing.T, db *database.DB, id string) (string, string) {
	t.Helper()
	var status, errText string
	err := db.QueryRowContext(context.Background(),
		`SELECT status, error FROM jobs WHERE id = ?`, id).Scan(&status, &errText)
	if err != nil {
		t.Fatal(err)
	}
	return status, errText
}

func TestRecoverFlagsJobThatMayHaveReachedDevice(t *testing.T) {
	e, db := newTestEngine(t)
	insertJob(t, db, "job-install", TypeInstallRouterOS, StatusRunning, "install", false)

	if err := e.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}

	status, errText := jobStatus(t, db, "job-install")
	if status != StatusRequiresAttention {
		t.Fatalf("expected %s, got %s", StatusRequiresAttention, status)
	}
	if errText == "" {
		t.Fatal("expected an explanation of why the job stopped")
	}

	state, err := e.QueueState(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !state.Paused {
		t.Fatal("queue must pause after an interrupted dangerous step")
	}
}

func TestRecoverResubmitsSafeStage(t *testing.T) {
	e, db := newTestEngine(t)
	insertJob(t, db, "job-preflight", TypeInstallRouterOS, StatusRunning, "preflight", false)

	if err := e.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}

	status, _ := jobStatus(t, db, "job-preflight")
	if status != StatusScheduled {
		t.Fatalf("a job interrupted before any command was sent should be rescheduled, got %s", status)
	}

	state, _ := e.QueueState(context.Background())
	if state.Paused {
		t.Fatal("queue must stay running when nothing reached the device")
	}
}

func TestRecoverHonoursCancelRequest(t *testing.T) {
	e, db := newTestEngine(t)
	insertJob(t, db, "job-cancel", TypeInstallRouterOS, StatusRunning, "install", true)

	if err := e.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}

	status, _ := jobStatus(t, db, "job-cancel")
	if status != StatusCancelled {
		t.Fatalf("expected %s, got %s", StatusCancelled, status)
	}
}

func TestRecoverLeavesFinishedJobsAlone(t *testing.T) {
	e, db := newTestEngine(t)
	insertJob(t, db, "job-done", TypeCreateBackup, StatusCompleted, "done", false)
	insertJob(t, db, "job-failed", TypeInstallRouterOS, StatusFailed, "verify", false)

	if err := e.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}

	if status, _ := jobStatus(t, db, "job-done"); status != StatusCompleted {
		t.Fatalf("completed job changed to %s", status)
	}
	if status, _ := jobStatus(t, db, "job-failed"); status != StatusFailed {
		t.Fatalf("failed job changed to %s", status)
	}
}

func TestStageMayHaveSent(t *testing.T) {
	safe := []string{"", "queued", "preflight", "backup", "ready"}
	for _, stage := range safe {
		if stageMayHaveSent(stage) {
			t.Fatalf("stage %q must be safe to repeat", stage)
		}
	}
	unsafe := []string{"install", "wait", "verify", "routerboot", "restore"}
	for _, stage := range unsafe {
		if !stageMayHaveSent(stage) {
			t.Fatalf("stage %q may have reached the device", stage)
		}
	}
}

func TestCancellableStatuses(t *testing.T) {
	if !Cancellable(Job{Status: StatusPending}) {
		t.Fatal("a pending job can be cancelled")
	}
	if !Cancellable(Job{Status: StatusScheduled}) {
		t.Fatal("a scheduled job can be cancelled")
	}
	if Cancellable(Job{Status: StatusRunning, Stage: "install"}) {
		t.Fatal("a job that already sent the install command must not be cancellable")
	}
	if Cancellable(Job{Status: StatusCompleted}) {
		t.Fatal("a completed job is not cancellable")
	}
}
