package monitoring_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/ashtik/ashtik-manager/internal/database"
	"github.com/ashtik/ashtik-manager/internal/monitoring"
)

func newTestStore(t *testing.T) (*monitoring.Store, *database.DB, string) {
	t.Helper()
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "metrics.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })

	deviceID := "test-device"
	now := time.Now().Unix()
	if _, err := db.ExecContext(ctx, `INSERT INTO devices (id, name, host, port, username, created_at, updated_at)
		VALUES (?, 'gw', '192.0.2.1', 22, 'admin', ?, ?)`, deviceID, now, now); err != nil {
		t.Fatal(err)
	}
	return monitoring.NewStore(db), db, deviceID
}

func f(v float64) *float64 { return &v }
func i(v int64) *int64     { return &v }

func TestQueryAggregatesAndKeepsGaps(t *testing.T) {
	ctx := context.Background()
	store, _, deviceID := newTestStore(t)

	const step = int64(60)
	base := time.Now().Truncate(time.Minute).Add(-10 * time.Minute).Unix()

	// Two samples in the first bucket (average 20), one in the second, nothing in
	// the third, one in the fourth.
	if err := store.InsertDevice(ctx, deviceID, monitoring.DeviceSample{TS: base + 5, CPULoad: f(10)}); err != nil {
		t.Fatal(err)
	}
	if err := store.InsertDevice(ctx, deviceID, monitoring.DeviceSample{TS: base + 25, CPULoad: f(30)}); err != nil {
		t.Fatal(err)
	}
	if err := store.InsertDevice(ctx, deviceID, monitoring.DeviceSample{TS: base + 60, CPULoad: f(50)}); err != nil {
		t.Fatal(err)
	}
	if err := store.InsertDevice(ctx, deviceID, monitoring.DeviceSample{TS: base + 180, CPULoad: f(70), RAMUsed: i(1024)}); err != nil {
		t.Fatal(err)
	}

	from := time.Unix(base, 0)
	to := time.Unix(base+step*3, 0)
	series, err := store.Query(ctx, deviceID, from, to, step, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(series.Points) != 4 {
		t.Fatalf("expected 4 buckets, got %d: %+v", len(series.Points), series.Points)
	}

	if series.Points[0].CPULoad == nil || *series.Points[0].CPULoad != 20 {
		t.Fatalf("first bucket should average 20, got %v", series.Points[0].CPULoad)
	}
	if series.Points[1].CPULoad == nil || *series.Points[1].CPULoad != 50 {
		t.Fatalf("second bucket should be 50, got %v", series.Points[1].CPULoad)
	}
	if series.Points[2].CPULoad != nil || series.Points[2].RAMUsed != nil {
		t.Fatalf("missing bucket must stay empty, got %+v", series.Points[2])
	}
	if series.Points[3].RAMUsed == nil || *series.Points[3].RAMUsed != 1024 {
		t.Fatalf("last bucket lost its RAM value: %+v", series.Points[3])
	}
}

func TestQueryEnforcesMinimumStep(t *testing.T) {
	ctx := context.Background()
	store, _, deviceID := newTestStore(t)

	series, err := store.Query(ctx, deviceID, time.Now().Add(-time.Hour), time.Now(), 5, "")
	if err != nil {
		t.Fatal(err)
	}
	if series.Step < 30 {
		t.Fatalf("step below 30 s would return too many points: %d", series.Step)
	}
}

func TestInterfaceMetricsAndGaps(t *testing.T) {
	ctx := context.Background()
	store, _, deviceID := newTestStore(t)

	base := time.Now().Truncate(time.Minute).Add(-5 * time.Minute).Unix()
	const step = int64(60)

	err := store.InsertInterfaces(ctx, deviceID, []monitoring.InterfaceSample{
		{Name: "ether1", TS: base + 1, RxBps: f(1000), TxBps: f(2000), RxErrors: i(2)},
		{Name: "ether1", TS: base + 61, RxBps: f(3000), TxBps: f(4000), RxErrors: i(5)},
		{Name: "ether1", TS: base + 181, RxBps: f(5000), TxBps: f(6000)},
	})
	if err != nil {
		t.Fatal(err)
	}

	series, err := store.Query(ctx, deviceID, time.Unix(base, 0), time.Unix(base+step*3, 0), step, "ether1")
	if err != nil {
		t.Fatal(err)
	}
	points := series.Interfaces["ether1"]
	if len(points) == 0 {
		t.Fatal("no interface points returned")
	}

	// The gap at base+120 must remain visible: the resolver returns a bucket with
	// no value instead of a zero that would look like idle traffic.
	gapFound := false
	for _, p := range points {
		if p.TS == base+120 && p.RxBps == nil {
			gapFound = true
		}
	}
	if !gapFound {
		t.Fatalf("gap was not preserved: %+v", points)
	}

	if names, err := store.ProcessedInterfaces(ctx, deviceID); err != nil {
		t.Fatal(err)
	} else if len(names) != 1 || names[0] != "ether1" {
		t.Fatalf("unexpected processed interfaces: %v", names)
	}
}

func TestPurgeRemovesOldMetrics(t *testing.T) {
	ctx := context.Background()
	store, _, deviceID := newTestStore(t)

	old := time.Now().Add(-40 * 24 * time.Hour).Unix()
	if err := store.InsertDevice(ctx, deviceID, monitoring.DeviceSample{TS: old, CPULoad: f(5)}); err != nil {
		t.Fatal(err)
	}
	if err := store.InsertDevice(ctx, deviceID, monitoring.DeviceSample{TS: time.Now().Unix(), CPULoad: f(6)}); err != nil {
		t.Fatal(err)
	}

	if err := store.Purge(ctx, 30); err != nil {
		t.Fatal(err)
	}

	series, err := store.Query(ctx, deviceID, time.Unix(old-60, 0), time.Unix(old+3600, 0), 60, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range series.Points {
		if p.CPULoad != nil {
			t.Fatalf("expired metric survived the purge: %+v", p)
		}
	}
}
