package monitoring_test

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/ashtik/ashtik-manager/internal/audit"
	"github.com/ashtik/ashtik-manager/internal/crypto"
	"github.com/ashtik/ashtik-manager/internal/database"
	"github.com/ashtik/ashtik-manager/internal/devices"
	"github.com/ashtik/ashtik-manager/internal/events"
	"github.com/ashtik/ashtik-manager/internal/monitoring"
	"github.com/ashtik/ashtik-manager/internal/routeros"
	"github.com/ashtik/ashtik-manager/internal/routeros/mock"
	"github.com/ashtik/ashtik-manager/internal/settings"
)

type mockDialer struct {
	transport routeros.Transport
	err       error
}

func (m mockDialer) Dial(routeros.DeviceConn) (routeros.Transport, error) {
	if m.err != nil {
		return nil, m.err
	}
	return m.transport, nil
}

type fakePinger struct {
	rtt *float64
}

func (f fakePinger) Ping(context.Context, string, int) (*float64, float64, error) {
	return f.rtt, 0, nil
}
func (f fakePinger) Available() bool { return true }

func testSetup(t *testing.T, transport routeros.Transport, dialErr error) (*devices.Service, *monitoring.Poller, *monitoring.Store, *database.DB, devices.Device) {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	db, err := database.Open(ctx, filepath.Join(dir, "poll.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	keyring, err := crypto.LoadOrCreate(filepath.Join(dir, "master.key"))
	if err != nil {
		t.Fatal(err)
	}
	st, err := settings.New(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	devSvc := devices.New(devices.Deps{
		DB: db, Keyring: keyring, Settings: st, Audit: audit.New(db, logger),
		Events: events.PublisherNop, Dialer: mockDialer{transport: transport, err: dialErr},
		MaxSSHConcurrency: 2,
	})
	password := "device-password"
	d, err := devSvc.Create(ctx, devices.Input{
		Name: "gw-test", Host: "192.0.2.1", Port: 22, Username: "admin",
		Password: &password, HostKey: mock.MockHostKey, HostKeyFingerprint: mock.MockFingerprint,
	}, audit.Meta{Actor: "test"})
	if err != nil {
		t.Fatal(err)
	}
	store := monitoring.NewStore(db)
	rtt := 5.5
	poller := monitoring.New(monitoring.Deps{
		Devices: devSvc, Settings: st, Store: store, Cache: monitoring.NewCache(),
		Logs: monitoring.NewLogCache(), Pinger: fakePinger{rtt: &rtt},
		Events: events.PublisherNop, Logger: logger,
	})
	return devSvc, poller, store, db, d
}

func TestPollSuccessStoresMetrics(t *testing.T) {
	ctx := context.Background()
	transport := mock.HealthyDevice()
	devSvc, poller, store, db, d := testSetup(t, transport, nil)

	if err := poller.PollNow(ctx, d.ID); err != nil {
		t.Fatal(err)
	}
	after, err := devSvc.Get(ctx, d.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Status != devices.StatusOnline {
		t.Fatalf("status = %s, want online (detail %s)", after.Status, after.StatusDetail)
	}
	if after.LastPollOKAt == 0 {
		t.Fatal("last successful poll was not recorded")
	}

	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM device_metrics WHERE device_id = ?`, d.ID).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("device metrics rows = %d", count)
	}
	var cpu float64
	var ramUsed int64
	if err := db.QueryRow(`SELECT cpu_load, ram_used FROM device_metrics WHERE device_id = ?`, d.ID).
		Scan(&cpu, &ramUsed); err != nil {
		t.Fatal(err)
	}
	if cpu != 7 {
		t.Fatalf("cpu = %v", cpu)
	}
	if ramUsed != (1<<30)-(7423*1024*1024/10) && ramUsed <= 0 {
		t.Fatalf("ram used = %d", ramUsed)
	}

	info, err := devSvc.GetInfo(ctx, d.ID)
	if err != nil {
		t.Fatal(err)
	}
	if info.ROSVersion == "" || info.Model != "RB5009UG+S+" {
		t.Fatalf("info = %+v", info)
	}
	ifaces, err := devSvc.ListInterfaces(ctx, d.ID)
	if err != nil || len(ifaces) != 4 {
		t.Fatalf("interfaces = %d, err=%v", len(ifaces), err)
	}
	logs := poller.Logs(d.ID, 10)
	if len(logs) != 2 {
		t.Fatalf("logs = %d", len(logs))
	}

	now := time.Now()
	series, err := store.Query(ctx, d.ID, now.Add(-time.Minute), now, 30, "")
	if err != nil {
		t.Fatal(err)
	}
	foundCPU := false
	for _, p := range series.Points {
		if p.CPULoad != nil && *p.CPULoad == 7 {
			foundCPU = true
		}
		if p.TS%30 != 0 {
			t.Fatalf("bucket %d is not aligned", p.TS)
		}
	}
	if !foundCPU {
		t.Fatalf("cpu point missing: %+v", series.Points)
	}
}

func TestPollAuthFailureStatus(t *testing.T) {
	authErr := &routeros.Error{Kind: routeros.KindAuth, Op: "handshake", Message: "SSH authentication failed"}
	devSvc, poller, _, _, d := testSetup(t, nil, authErr)
	err := poller.PollNow(context.Background(), d.ID)
	if err == nil {
		t.Fatal("expected poll error")
	}
	after, _ := devSvc.Get(context.Background(), d.ID)
	if after.Status != devices.StatusAuthFailed {
		t.Fatalf("status = %s, want auth_failed", after.Status)
	}
	if after.ConsecutiveFailures != 1 {
		t.Fatalf("failures = %d", after.ConsecutiveFailures)
	}
}

func TestPollHostKeyChangeBlocksDevice(t *testing.T) {
	hostErr := &routeros.Error{
		Kind: routeros.KindHostKey, Op: "host-key",
		Message: "SSH host key has changed", Fingerprint: "SHA256:new",
	}
	devSvc, poller, _, _, d := testSetup(t, nil, hostErr)
	_ = poller.PollNow(context.Background(), d.ID)
	after, _ := devSvc.Get(context.Background(), d.ID)
	if after.Status != devices.StatusHostKeyChanged {
		t.Fatalf("status = %s, want host_key_changed", after.Status)
	}
	if after.HostKeyChangedAt == 0 {
		t.Fatalf("host key change not recorded: changed=%d approved=%d", after.HostKeyChangedAt, after.HostKeyApprovedAt)
	}
}

func TestTrafficTrackerIgnoresResetsAndGaps(t *testing.T) {
	tracker := monitoring.NewTrafficTracker()
	now := time.Unix(1_700_000_000, 0)
	ptr := func(v int64) *int64 { return &v }

	iface := func(rx, tx, rxp, txp int64) routeros.Interface {
		return routeros.Interface{Name: "ether1", RxBytes: ptr(rx), TxBytes: ptr(tx), RxPackets: ptr(rxp), TxPackets: ptr(txp)}
	}

	// First sample only seeds the state.
	if s := tracker.Compute("dev", 1000, []routeros.Interface{iface(1000, 2000, 10, 20)}, now, 5*time.Minute); len(s) != 0 {
		t.Fatalf("first sample must not produce a rate: %+v", s)
	}
	// 30 seconds later: 3000 bytes more in each direction -> 800/1600 bps.
	samples := tracker.Compute("dev", 1030, []routeros.Interface{iface(4000, 5000, 40, 60)}, now.Add(30*time.Second), 5*time.Minute)
	if len(samples) != 1 {
		t.Fatalf("samples = %+v", samples)
	}
	if samples[0].RxBps == nil || *samples[0].RxBps != 800 {
		t.Fatalf("rx bps = %v, want 800", samples[0].RxBps)
	}
	if samples[0].TxBps == nil || *samples[0].TxBps != 800 {
		t.Fatalf("tx bps = %v", samples[0].TxBps)
	}

	// Counter reset: no artificial spike.
	samples = tracker.Compute("dev", 1060, []routeros.Interface{iface(10, 20, 1, 2)}, now.Add(60*time.Second), 5*time.Minute)
	if len(samples) != 0 {
		t.Fatalf("reset produced a rate: %+v", samples)
	}

	// Router reboot: lower uptime than the previous sample is skipped.
	iface2 := iface(5000, 6000, 50, 60)
	tracker.Compute("dev", 100, []routeros.Interface{iface2}, now.Add(90*time.Second), 5*time.Minute)
	samples = tracker.Compute("dev", 20, []routeros.Interface{iface(6000, 7000, 60, 70)}, now.Add(120*time.Second), 5*time.Minute)
	if len(samples) != 0 {
		t.Fatalf("sample after reboot produced a rate: %+v", samples)
	}

	// A missed measurement (gap > maxGap) is skipped.
	iface3 := iface(9000, 10000, 90, 100)
	tracker.Compute("dev", 100, []routeros.Interface{iface3}, now.Add(180*time.Second), 30*time.Second)
	samples = tracker.Compute("dev", 130, []routeros.Interface{iface(12000, 13000, 120, 130)}, now.Add(240*time.Second), 30*time.Second)
	if len(samples) != 0 {
		t.Fatalf("gap produced a rate: %+v", samples)
	}

	// Normal path still works after valid intervals.
	iface4 := iface(13000, 14000, 130, 140)
	tracker.Compute("dev", 160, []routeros.Interface{iface4}, now.Add(270*time.Second), time.Minute)
	samples = tracker.Compute("dev", 190, []routeros.Interface{iface(14000, 15000, 140, 150)}, now.Add(300*time.Second), time.Minute)
	if len(samples) != 1 {
		t.Fatalf("normal sample missing: %+v", samples)
	}
}

type countingTransport struct {
	routeros.Transport
	closes int
}

func (t *countingTransport) Close() error { t.closes++; return t.Transport.Close() }

func TestMonitorSessionLifetime(t *testing.T) {
	transport := &countingTransport{Transport: mock.HealthyDevice()}
	_, p, _, _, d := testSetup(t, transport, nil)
	for range 2 {
		if err := p.PollNow(context.Background(), d.ID); err != nil {
			t.Fatal(err)
		}
		if transport.closes != 0 {
			t.Fatal("SSH closed between polls")
		}
	}
	p.Stop()
	if transport.closes != 1 {
		t.Fatalf("shutdown closed transport %d times", transport.closes)
	}
}
