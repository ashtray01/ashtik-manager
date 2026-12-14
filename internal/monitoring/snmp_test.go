package monitoring

import (
	"context"
	"github.com/ashtik/ashtik-manager/internal/routeros"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/ashtik/ashtik-manager/internal/database"
	"github.com/ashtik/ashtik-manager/internal/devices"
	"github.com/ashtik/ashtik-manager/internal/events"
)

// Exercise the Net-SNMP output boundary and the persisted sample together.
func TestSNMPSample(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	script := `#!/bin/sh
for oid do :; done
case "$oid" in
.1.3.6.1.2.1.25.3.3.1.2) echo "$oid.1 = 20"; echo "$oid.2 = 40";;
.1.3.6.1.2.1.25.2.3.1.2) echo "$oid.7 = .1.3.6.1.2.1.25.2.1.2";;
.1.3.6.1.2.1.25.2.3.1.6.7) printf '4096 Bytes\n200\n100\n';;
.1.3.6.1.2.1.1.3.0) echo 12300;;
.1.3.6.1.4.1.14988.1.1.4.4.0) echo '"7.24.8"';;
.1.3.6.1.2.1.2.2.1.2) echo "$oid.1 = ether1";;
.1.3.6.1.2.1.2.2.1.8) echo "$oid.1 = 1";;
.1.3.6.1.2.1.2.2.1.10|.1.3.6.1.2.1.2.2.1.16) echo "$oid.1 = 600";;
*) exit 1;;
esac
`
	for _, tool := range []string{"snmpwalk", "snmpget"} {
		if err := os.WriteFile(filepath.Join(dir, tool), []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir)
	db, err := database.Open(ctx, filepath.Join(dir, "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec("INSERT INTO devices(id,name,host,port,username,created_at,updated_at) VALUES('r1','test','192.0.2.1',22,'admin',0,0)")
	if err != nil {
		t.Fatal(err)
	}
	p := Poller{traffic: NewTrafficTracker(), deps: Deps{Store: NewStore(db), Cache: NewCache(), Events: events.PublisherNop, Pinger: fixedPinger{}}}
	var old int64
	p.traffic.Compute("snmp:r1", 90, []routeros.Interface{{Name: "ether1", RxBytes: &old, TxBytes: &old}}, time.Now().Add(-30*time.Second), time.Minute)
	if err = p.pollSNMP(ctx, devices.Device{ID: "r1", Host: "192.0.2.1"}, dir, "1"); err != nil {
		t.Fatal(err)
	}
	var version string
	if err := db.QueryRow("SELECT ros_version FROM device_info WHERE device_id='r1'").Scan(&version); err != nil || version != "7.24.8" {
		t.Fatalf("RouterOS version %q: %v", version, err)
	}
	s, ok := p.deps.Cache.Get("r1")
	if !ok || s.Source != "SNMP v1" || s.CPULoad == nil || *s.CPULoad != 30 || s.RAMUsed == nil || *s.RAMUsed != 409600 || s.Uptime == nil || *s.Uptime != 123 {
		t.Fatalf("sample: %+v", s)
	}
	var speed float64
	if err := db.QueryRow("SELECT rx_bps FROM interface_metrics WHERE name='ether1'").Scan(&speed); err != nil || speed <= 0 || s.RxBps != nil {
		t.Fatalf("expected per-port traffic only: %v %v", speed, err)
	}
	if s.PingRTT == nil || *s.PingRTT != 42 {
		t.Fatalf("SNMP sample must carry latency: %+v", s)
	}
}

type fixedPinger struct{}

func (fixedPinger) Available() bool { return true }

func (fixedPinger) Ping(context.Context, string, int) (*float64, float64, error) {
	rtt := 42.0
	return &rtt, 0, nil
}

func TestSNMPManualUpgrade(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "upgrade.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec(`INSERT INTO devices(id,name,host,port,username,created_at,updated_at) VALUES('r1','test','192.0.2.1',22,'admin',0,0);
 INSERT INTO device_info(device_id,ros_version,routerboot_current,model,collected_at) VALUES('r1','7.24.7 (long-term)','7.19','rb',42);
 INSERT INTO update_candidates(device_id,channel,version,installed_version,first_seen_at,last_seen_at) VALUES
 ('r1','long-term','7.24.8','7.24.7',1,2),('r1','long-term','7.24.10','7.24.7',1,2)`)
	if err != nil {
		t.Fatal(err)
	}
	store := NewStore(db)
	for _, tc := range []struct {
		version string
		changed bool
	}{{"7.24.7", false}, {"7.24.8", true}, {"7.24.8", false}} {
		if changed, err := store.syncRouterOS(ctx, "r1", tc.version); err != nil || changed != tc.changed {
			t.Fatalf("%s changed=%v err=%v", tc.version, changed, err)
		}
	}
	var n int
	err = db.QueryRow(`SELECT count(*) FROM device_info WHERE ros_version='7.24.8' AND routerboot_current='7.19' AND model='rb' AND collected_at=42`).Scan(&n)
	if err != nil || n != 1 {
		t.Fatalf("inventory changed: %d %v", n, err)
	}
	err = db.QueryRow(`SELECT count(*) FROM update_candidates WHERE version='7.24.10' AND installed_version='7.24.8' AND first_seen_at=1 AND (SELECT count(*) FROM update_candidates)=1`).Scan(&n)
	if err != nil || n != 1 {
		t.Fatalf("wrong update candidates: %d %v", n, err)
	}
}

func TestSNMPVersionParsing(t *testing.T) {
	for raw, want := range map[string]string{"": "", "No Such Object": "", "unknown": "", "7.24.8 (long-term)": "7.24.8", `"7.25rc2"`: "7.25rc2"} {
		if got := parseSNMPVersion(raw); got != want {
			t.Errorf("%q got %q want %q", raw, got, want)
		}
	}
}
