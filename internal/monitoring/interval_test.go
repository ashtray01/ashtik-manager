package monitoring

import (
	"testing"
	"time"
)

func TestSampleCadence(t *testing.T) {
	start := time.Unix(100, 0)
	interval := 30 * time.Second
	if nextSample(start, start.Add(3*time.Second), interval) != start.Add(interval) {
		t.Fatal("poll delay shifted the schedule")
	}
	late := start.Add(time.Minute)
	if nextSample(start, late, interval) != late.Add(interval) {
		t.Fatal("missed samples should not cause bursts")
	}
}
