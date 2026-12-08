package monitoring

import (
	"testing"
	"time"
)

func TestNextPollInterval(t *testing.T) {
	cases := []struct {
		name       string
		configured time.Duration
		snmp       bool
		want       time.Duration
	}{
		{"default keeps 30s without SNMP", 30 * time.Second, false, 30 * time.Second},
		{"zero falls back to 30s", 0, false, 30 * time.Second},
		{"SNMP slows the SSH poll", 30 * time.Second, true, 30 * time.Minute},
		{"SNMP does not speed up a slow poll", time.Hour, true, time.Hour},
		{"configured value above the cap is kept", 45 * time.Minute, false, 45 * time.Minute},
	}
	for _, tc := range cases {
		if got := nextPollInterval(tc.configured, tc.snmp); got != tc.want {
			t.Fatalf("%s: nextPollInterval(%v, %v) = %v, want %v", tc.name, tc.configured, tc.snmp, got, tc.want)
		}
	}
}
