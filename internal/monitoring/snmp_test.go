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
