package updates

import (
	"testing"
	"time"

	"github.com/ashtik/ashtik-manager/internal/devices"
	"github.com/ashtik/ashtik-manager/internal/routeros"
)

func TestValidateUpgradePolicy(t *testing.T) {
	cases := []struct {
		name     string
		inst     string
		target   string
		policy   string
		actual   string
		wantErr  bool
	}{
		{"normal upgrade", "7.16.2", "7.16.4", "long-term", "long-term", false},
		{"downgrade", "7.17.1", "7.16.4", "long-term", "long-term", true},
		{"same version", "7.16.2", "7.16.2", "long-term", "long-term", true},
		{"major jump", "7.16.2", "8.0", "long-term", "long-term", true},
		{"prerelease on stable", "7.16.2", "7.17beta2", "long-term", "long-term", true},
		{"prerelease on testing", "7.16.2", "7.17beta2", "testing", "testing", false},
		{"channel mismatch", "7.16.2", "7.16.4", "long-term", "stable", true},
		{"actual channel unknown", "7.16.2", "7.16.4", "stable", "", false},
		{"bad target", "7.16.2", "nonsense", "stable", "", true},
	}
	for _, c := range cases {
		err := ValidateUpgradePolicy(c.inst, c.target, c.policy, c.actual)
		if (err != nil) != c.wantErr {
			t.Fatalf("%s: err=%v wantErr=%v", c.name, err, c.wantErr)
		}
	}
}

func TestVersionsEqual(t *testing.T) {
	if !versionsEqual("7.16.2", "7.16.2 (stable)") {
		t.Fatal("channel suffix must be ignored")
	}
	if versionsEqual("7.16.2", "7.16.3") {
		t.Fatal("different versions")
	}
}

func TestInstallReadyAt(t *testing.T) {
	loc := time.UTC
	firstSeen := time.Date(2026, 11, 20, 10, 0, 0, 0, loc).Unix()
	d := devices.Device{
		UpdateDelayDays:  3,
		MaintenanceStart: "03:00",
		MaintenanceEnd:   "05:00",
		AllowedWeekdays:  "1,2,3,4,5,6,7",
	}
	now := time.Date(2026, 11, 21, 12, 0, 0, 0, loc)
	got := InstallReadyAt(d, firstSeen, now)
	want := time.Date(2026, 11, 24, 3, 0, 0, 0, loc)
	if !got.Equal(want) {
		t.Fatalf("ready = %v, want %v", got, want)
	}

	// Delay already elapsed and we are inside the window: install now.
	inside := time.Date(2026, 11, 24, 3, 30, 0, 0, loc)
	if got := InstallReadyAt(d, firstSeen, inside); !got.Equal(inside) {
		t.Fatalf("inside window should return now, got %v", got)
	}

	// Midnight-crossing window.
	d.MaintenanceStart = "22:00"
	d.MaintenanceEnd = "02:00"
	outside := time.Date(2026, 11, 24, 12, 0, 0, 0, loc)
	got = InstallReadyAt(d, firstSeen, outside)
	want = time.Date(2026, 11, 24, 22, 0, 0, 0, loc)
	if !got.Equal(want) {
		t.Fatalf("cross-midnight ready = %v, want %v", got, want)
	}
}

func TestCheckDue(t *testing.T) {
	loc := time.UTC
	d := devices.Device{UpdateCheckTime: "10:00", UpdateCheckInterval: 86400}
	now := time.Date(2026, 11, 26, 11, 0, 0, 0, loc).In(loc)
	// Checked yesterday after 10:00 -> due today after 10:00.
	last := time.Date(2026, 11, 25, 10, 5, 0, 0, loc).Unix()
	if !CheckDue(d, last, now) {
		t.Fatal("check should be due")
	}
	// Checked today at 10:01 -> not due.
	if CheckDue(d, time.Date(2026, 11, 26, 10, 1, 0, 0, loc).Unix(), now) {
		t.Fatal("check should not be due")
	}
	// Before the scheduled time, yesterday's check still covers yesterday.
	before := time.Date(2026, 11, 26, 9, 0, 0, 0, loc)
	if CheckDue(d, last, before) {
		t.Fatal("check must wait for 10:00")
	}
}

func TestParseVersionPolicyEdges(t *testing.T) {
	// RouterOS long-term may be newer than a device on stable: no downgrade.
	if err := ValidateUpgradePolicy("7.20.1", "7.16.4", "long-term", "long-term"); err == nil {
		t.Fatal("expected downgrade rejection")
	}
	if _, err := routeros.ParseVersion("7.16.2 (long-term)"); err != nil {
		t.Fatalf("channel suffix parse: %v", err)
	}
}
