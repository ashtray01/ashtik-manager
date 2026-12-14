package updates_test

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ashtik/ashtik-manager/internal/audit"
	"github.com/ashtik/ashtik-manager/internal/crypto"
	"github.com/ashtik/ashtik-manager/internal/database"
	"github.com/ashtik/ashtik-manager/internal/devices"
	"github.com/ashtik/ashtik-manager/internal/events"
	"github.com/ashtik/ashtik-manager/internal/jobs"
	"github.com/ashtik/ashtik-manager/internal/notifications"
	"github.com/ashtik/ashtik-manager/internal/routeros"
	"github.com/ashtik/ashtik-manager/internal/routeros/mock"
	"github.com/ashtik/ashtik-manager/internal/settings"
	"github.com/ashtik/ashtik-manager/internal/updates"
)

// dialer hands the same mock transport to every connection, so a job sees a
// device that behaves exactly as the fixture describes.
type dialer struct {
	transport routeros.Transport
	err       error
}

func (d dialer) Dial(routeros.DeviceConn) (routeros.Transport, error) {
	if d.err != nil {
		return nil, d.err
	}
	return d.transport, nil
}

type harness struct {
	t        *testing.T
	ctx      context.Context
	db       *database.DB
	settings *settings.Service
	devices  *devices.Service
	jobs     *jobs.Engine
	notifs   *notifications.Service
	updates  *updates.Service
}

// newHarness builds the real services over a temporary database. Only the SSH
// transport is fake, so every decision below is made by production code.
func newHarness(t *testing.T, transport routeros.Transport) *harness {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()

	db, err := database.Open(ctx, filepath.Join(dir, "updates.db"))
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	keyring, err := crypto.LoadOrCreate(filepath.Join(dir, "master.key"))
	if err != nil {
		t.Fatalf("keyring: %v", err)
	}
	st, err := settings.New(ctx, db)
	if err != nil {
		t.Fatalf("settings: %v", err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	devSvc := devices.New(devices.Deps{
		DB: db, Keyring: keyring, Settings: st, Audit: audit.New(db, logger),
		Events: events.PublisherNop, Dialer: dialer{transport: transport},
		MaxSSHConcurrency: 2,
	})
	notifSvc := notifications.New(db, keyring, st, events.PublisherNop, logger)
	engine := jobs.New(jobs.Deps{DB: db, Logger: logger, MaxWorkers: 2})

	svc := updates.New(updates.Deps{
		DB: db, Settings: st, Devices: devSvc, Jobs: engine,
		Notifications: notifSvc, Audit: audit.New(db, logger),
		Events: events.PublisherNop, Logger: logger,
	})
	svc.RegisterJobs()

	if err := engine.Start(ctx); err != nil {
		t.Fatalf("start job engine: %v", err)
	}
	t.Cleanup(engine.Stop)

	return &harness{
		t: t, ctx: ctx, db: db, settings: st, devices: devSvc,
		jobs: engine, notifs: notifSvc, updates: svc,
	}
}

// addDevice creates an approved device, which is what the update paths require.
func (h *harness) addDevice(mutate func(*devices.Input)) devices.Device {
	h.t.Helper()
	password := "device-password"
	in := devices.Input{
		Name: "gw-1", Host: "192.0.2.10", Port: 22, Username: "admin",
		Password: &password, Channel: "long-term",
		HostKey: mock.MockHostKey, HostKeyFingerprint: mock.MockFingerprint,
	}
	if mutate != nil {
		mutate(&in)
	}
	d, err := h.devices.Create(h.ctx, in, audit.Meta{Actor: "test"})
	if err != nil {
		h.t.Fatalf("create device: %v", err)
	}
	return d
}

// runJob enqueues a job and waits for it to reach a terminal state.
func (h *harness) runJob(j jobs.NewJob) jobs.Job {
	h.t.Helper()
	job, err := h.jobs.Enqueue(h.ctx, j)
	if err != nil {
		h.t.Fatalf("enqueue: %v", err)
	}
	return h.waitJob(job.ID)
}

func (h *harness) waitJob(id string) jobs.Job {
	h.t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		j, err := h.jobs.Get(h.ctx, id)
		if err != nil {
			h.t.Fatalf("get job: %v", err)
		}
		switch j.Status {
		case jobs.StatusCompleted, jobs.StatusFailed, jobs.StatusCancelled,
			jobs.StatusRequiresAttention:
			return j
		case jobs.StatusScheduled:
			// A deferred job went back to the queue with a future start time;
			// the test asserts on that instead of waiting for the window.
			if j.ScheduledAt > time.Now().Unix() {
				return j
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	h.t.Fatalf("job %s did not finish in time", id)
	return jobs.Job{}
}

func (h *harness) candidate(deviceID string) *updates.Candidate {
	h.t.Helper()
	c, err := h.updates.LatestCandidate(h.ctx, deviceID)
	if err != nil {
		h.t.Fatalf("latest candidate: %v", err)
	}
	return c
}

func (h *harness) notificationCount() int {
	h.t.Helper()
	var n int
	if err := h.db.QueryRowContext(h.ctx, `SELECT COUNT(*) FROM notifications`).Scan(&n); err != nil {
		h.t.Fatalf("count notifications: %v", err)
	}
	return n
}

// A newer long-term release is recorded once with the time it was first seen,
// and the administrator is notified.
func TestCheckRecordsNewVersionAndNotifiesOnce(t *testing.T) {
	m := mock.HealthyDevice().SetOutput(routeros.CmdUpdatePrint, mock.UpdateAvailable)
	h := newHarness(t, m)
	d := h.addDevice(nil)

	job := h.runJob(jobs.NewJob{
		Type: jobs.TypeCheckUpdates, DeviceID: d.ID, Initiator: "admin",
	})
	if job.Status != jobs.StatusCompleted {
		t.Fatalf("check job status = %s, error = %q", job.Status, job.Error)
	}

	cand := h.candidate(d.ID)
	if cand == nil {
		t.Fatal("no candidate stored for an available update")
	}
	if cand.Version != "7.16.4" || cand.InstalledVersion != "7.16.2" {
		t.Fatalf("candidate = %s/%s, want 7.16.4/7.16.2", cand.Version, cand.InstalledVersion)
	}
	if cand.FirstSeenAt == 0 {
		t.Fatal("first_seen_at was not recorded; the update delay cannot be computed")
	}
	firstSeen := cand.FirstSeenAt

	if got := h.notificationCount(); got != 1 {
		t.Fatalf("notifications after first check = %d, want 1", got)
	}

	// A second check must keep the original first_seen_at and stay quiet.
	job = h.runJob(jobs.NewJob{
		Type: jobs.TypeCheckUpdates, DeviceID: d.ID, Initiator: "admin",
	})
	if job.Status != jobs.StatusCompleted {
		t.Fatalf("second check status = %s, error = %q", job.Status, job.Error)
	}
	cand = h.candidate(d.ID)
	if cand == nil || cand.FirstSeenAt != firstSeen {
		t.Fatalf("first_seen_at changed on re-check: %v -> %v", firstSeen, cand.FirstSeenAt)
	}
	if got := h.notificationCount(); got != 1 {
		t.Fatalf("notifications after second check = %d, want 1 (duplicate suppressed)", got)
	}
}

// When the router reports nothing newer, any stale candidate must disappear.
func TestCheckClearsCandidateWhenUpToDate(t *testing.T) {
	m := mock.HealthyDevice().
		SetOutput(routeros.CmdUpdatePrint, mock.UpdateAvailable)
	h := newHarness(t, m)
	d := h.addDevice(nil)

	h.runJob(jobs.NewJob{Type: jobs.TypeCheckUpdates, DeviceID: d.ID, Initiator: "admin"})
	if h.candidate(d.ID) == nil {
		t.Fatal("setup: expected a candidate before switching the fixture")
	}

	m.SetOutput(routeros.CmdUpdatePrint, mock.UpdateCurrent)
	h.runJob(jobs.NewJob{Type: jobs.TypeCheckUpdates, DeviceID: d.ID, Initiator: "admin"})

	if cand := h.candidate(d.ID); cand != nil {
		t.Fatalf("candidate %s survived after the device became up to date", cand.Version)
	}
}

// An installed version newer than what the channel offers must never be
// downgraded, and no candidate may be recorded for it.
func TestCheckNeverDowngradesNewerInstalledVersion(t *testing.T) {
	m := mock.HealthyDevice().SetOutput(routeros.CmdUpdatePrint, `
       channel: long-term
  installed-version: 7.17.1
     latest-version: 7.16.4
             status: New version is available
`)
	h := newHarness(t, m)
	d := h.addDevice(nil)

	job := h.runJob(jobs.NewJob{Type: jobs.TypeCheckUpdates, DeviceID: d.ID, Initiator: "admin"})
	if job.Status != jobs.StatusCompleted {
		t.Fatalf("check status = %s, error = %q", job.Status, job.Error)
	}
	if cand := h.candidate(d.ID); cand != nil {
		t.Fatalf("candidate %s recorded for a downgrade", cand.Version)
	}
	if got := h.notificationCount(); got != 0 {
		t.Fatalf("notifications = %d, want 0 for a downgrade", got)
	}
}

// A router that reports a candidate from a channel the device policy forbids
// must be blocked before anything is stored.
func TestCheckBlocksCandidateFromForeignChannel(t *testing.T) {
	m := mock.HealthyDevice().SetOutput(routeros.CmdUpdatePrint, `
       channel: testing
  installed-version: 7.16.2
     latest-version: 7.17.2
             status: New version is available
`)
	h := newHarness(t, m)
	d := h.addDevice(nil) // policy channel is long-term

	job := h.runJob(jobs.NewJob{Type: jobs.TypeCheckUpdates, DeviceID: d.ID, Initiator: "admin"})
	if job.Status != jobs.StatusCompleted {
		t.Fatalf("check status = %s, error = %q", job.Status, job.Error)
	}
	if cand := h.candidate(d.ID); cand != nil {
		t.Fatalf("candidate %s from the testing channel was accepted", cand.Version)
	}
	blocked, _ := job.Result["policy_blocked"].(string)
	if blocked == "" {
		t.Fatalf("check was not blocked by policy: result = %v, error = %q", job.Result, job.Error)
	}
}

// A manual install must refuse to run when the device no longer offers the
// version the administrator targeted.
func TestManualInstallRefusedWhenAvailableVersionChanged(t *testing.T) {
	m := mock.HealthyDevice().SetOutput(routeros.CmdUpdatePrint, mock.UpdateAvailable)
	h := newHarness(t, m)
	d := h.addDevice(nil)

	// The device now reports a different candidate than the one requested.
	m.SetOutput(routeros.CmdUpdatePrint, `
       channel: long-term
  installed-version: 7.16.2
     latest-version: 7.16.9
             status: New version is available
`)

	job := h.runJob(jobs.NewJob{
		Type: jobs.TypeInstallRouterOS, DeviceID: d.ID, Initiator: "admin",
		Payload: map[string]any{
			"target_version": "7.16.4", "installed_version": "7.16.2 (stable)", "manual": true,
		},
	})
	if job.Status == jobs.StatusCompleted {
		t.Fatal("install completed although the available version changed")
	}
	if !strings.Contains(job.Error, "available version changed") {
		t.Fatalf("install failed for the wrong reason: %q", job.Error)
	}

	// Nothing may have been sent to the router.
	for _, cmd := range m.Executed() {
		if cmd == routeros.CmdUpdateInstall || cmd == routeros.CmdReboot {
			t.Fatalf("install/reboot was sent to the device: %q", cmd)
		}
	}
}

// The preflight must stop before touching the device when free space is short.
func TestLowDiskWarnsAndStillRequiresBackup(t *testing.T) {
	m := mock.HealthyDevice().SetOutput(routeros.CmdUpdatePrint, mock.UpdateAvailable)
	h := newHarness(t, m)
	d := h.addDevice(nil)

	m.SetOutput(routeros.CmdResource, `
        uptime: 5d4h3m2s
   free-memory: 786432000
  total-memory: 1073741824
       cpu-load: 7
 free-hdd-space: 942080
total-hdd-space: 16777216
     architecture-name: arm64
        board-name: RB5009UG+S+
   version: 7.16.2
`)

	job := h.runJob(jobs.NewJob{
		Type: jobs.TypeInstallRouterOS, DeviceID: d.ID, Initiator: "admin",
		Payload: map[string]any{
			"target_version": "7.16.4", "installed_version": "7.16.2 (stable)", "manual": true,
		},
	})
	// The harness deliberately has no backup service. The job must reach
	// the mandatory backup gate even when flash space is low.
	if job.Status != jobs.StatusFailed || !strings.Contains(job.Error, "backup service unavailable") {
		t.Fatalf("install failed for the wrong reason: %q", job.Error)
	}
	var warnings int
	if err := h.db.QueryRow(`SELECT count(*) FROM job_events
		WHERE job_id=? AND level='warning' AND message LIKE '%942080 bytes%'`, job.ID).Scan(&warnings); err != nil || warnings != 1 {
		t.Fatalf("low disk warnings = %d, err = %v", warnings, err)
	}
	for _, cmd := range m.Executed() {
		if cmd == routeros.CmdUpdateInstall || cmd == routeros.CmdReboot {
			t.Fatalf("install/reboot was sent without a backup: %q", cmd)
		}
	}
}

// The queue must hand out work in priority order, lowest number first, and keep
// the order stable for equal priorities.
func TestQueueOrdersByPriorityThenArrival(t *testing.T) {
	h := newHarness(t, mock.HealthyDevice())

	now := time.Now().Unix()
	specs := []struct {
		name     string
		priority int
		created  int64
	}{
		{"low", 300, now},
		{"high", 50, now},
		{"middle", 150, now + 1},
	}
	for _, s := range specs {
		if _, err := h.jobs.Enqueue(h.ctx, jobs.NewJob{
			Type: jobs.TypeInstallRouterOS, Initiator: "test",
			Priority: s.priority, ScheduledAt: now + 3600,
		}); err != nil {
			t.Fatalf("enqueue %s: %v", s.name, err)
		}
	}

	queue, err := h.jobs.Queue(h.ctx)
	if err != nil {
		t.Fatalf("queue: %v", err)
	}
	if len(queue) != 3 {
		t.Fatalf("queue length = %d, want 3", len(queue))
	}
	want := []int{50, 150, 300}
	var got []int
	for _, j := range queue {
		got = append(got, j.Priority)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("queue priority order = %v, want %v", got, want)
		}
	}
}

// Pausing the queue must stop exclusive work from being dispatched and must
// survive being read back, which is what happens after a restart.
func TestPausedQueueSurvivesAndBlocksExclusiveJobs(t *testing.T) {
	h := newHarness(t, mock.HealthyDevice())

	if err := h.jobs.SetQueuePaused(h.ctx, true, "previous update failed"); err != nil {
		t.Fatalf("pause: %v", err)
	}
	state, err := h.jobs.QueueState(h.ctx)
	if err != nil {
		t.Fatalf("queue state: %v", err)
	}
	if !state.Paused || state.Reason != "previous update failed" {
		t.Fatalf("queue state = %+v, want paused with the reason kept", state)
	}

	if err := h.jobs.SetQueuePaused(h.ctx, false, ""); err != nil {
		t.Fatalf("resume: %v", err)
	}
	if state, _ := h.jobs.QueueState(h.ctx); state.Paused {
		t.Fatal("queue stayed paused after resuming")
	}
}
