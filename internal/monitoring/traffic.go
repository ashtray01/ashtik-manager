package monitoring

import (
	"sync"
	"time"

	"github.com/ashtik/ashtik-manager/internal/routeros"
)

// counterState stores the previous counters for rate calculation.
type counterState struct {
	TS         int64
	Uptime     int64
	Rx, Tx     int64
	RxP, TxP   int64
}

// TrafficTracker converts monotonically increasing interface counters into
// rates. It explicitly handles router reboots, counter resets and missed
// measurements: in those cases the sample is skipped rather than reported as
// an artificial traffic spike.
type TrafficTracker struct {
	mu    sync.Mutex
	state map[string]map[string]counterState
}

// NewTrafficTracker creates an empty tracker.
func NewTrafficTracker() *TrafficTracker {
	return &TrafficTracker{state: map[string]map[string]counterState{}}
}

// Compute calculates rates for every interface that has complete counters.
// maxGap is the longest interval between samples that still yields a rate.
func (t *TrafficTracker) Compute(deviceID string, uptime int64, list []routeros.Interface, now time.Time, maxGap time.Duration) []InterfaceSample {
	t.mu.Lock()
	defer t.mu.Unlock()

	if t.state[deviceID] == nil {
		t.state[deviceID] = map[string]counterState{}
	}
	devState := t.state[deviceID]
	nowTS := now.Unix()
	out := []InterfaceSample{}

	for _, iface := range list {
		if iface.RxBytes == nil || iface.TxBytes == nil {
			continue
		}
		cur := counterState{
			TS:     nowTS,
			Uptime: uptime,
			Rx:     *iface.RxBytes,
			Tx:     *iface.TxBytes,
		}
		if iface.RxPackets != nil {
			cur.RxP = *iface.RxPackets
		}
		if iface.TxPackets != nil {
			cur.TxP = *iface.TxPackets
		}
		prev, ok := devState[iface.Name]
		devState[iface.Name] = cur
		if !ok {
			continue
		}

		elapsed := nowTS - prev.TS
		if elapsed <= 0 {
			continue
		}
		if uptime > 0 && prev.Uptime > 0 && uptime < prev.Uptime {
			continue // router rebooted
		}
		if cur.Rx < prev.Rx || cur.Tx < prev.Tx || cur.RxP < prev.RxP || cur.TxP < prev.TxP {
			continue // counters were reset
		}
		if maxGap > 0 && time.Duration(elapsed)*time.Second > maxGap {
			continue // missed measurements: a gap, not a spike
		}

		rxBps := float64(cur.Rx-prev.Rx) * 8 / float64(elapsed)
		txBps := float64(cur.Tx-prev.Tx) * 8 / float64(elapsed)
		rxPps := float64(cur.RxP-prev.RxP) / float64(elapsed)
		txPps := float64(cur.TxP-prev.TxP) / float64(elapsed)

		s := InterfaceSample{
			Name:     iface.Name,
			TS:       nowTS,
			RxBps:    &rxBps,
			TxBps:    &txBps,
			RxPps:    &rxPps,
			TxPps:    &txPps,
			RxErrors: iface.RxErrors,
			TxErrors: iface.TxErrors,
			RxDrops:  iface.RxDrops,
			TxDrops:  iface.TxDrops,
		}
		out = append(out, s)
	}
	return out
}

// Forget drops state for a device (e.g. after deletion).
func (t *TrafficTracker) Forget(deviceID string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.state, deviceID)
}
