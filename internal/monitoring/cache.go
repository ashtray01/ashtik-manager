package monitoring

import (
	"sync"
)

// Snapshot is the latest known metrics of a device, kept in memory for the
// dashboard and WebSocket clients.
type Snapshot struct {
	Source      string   `json:"source,omitempty"`
	DeviceID    string   `json:"device_id"`
	TS          int64    `json:"ts"`
	CPULoad     *float64 `json:"cpu_load"`
	RAMUsed     *int64   `json:"ram_used"`
	RAMTotal    *int64   `json:"ram_total"`
	DiskUsed    *int64   `json:"disk_used"`
	DiskTotal   *int64   `json:"disk_total"`
	Temperature *float64 `json:"temperature"`
	Uptime      *int64   `json:"uptime"`
	PingRTT     *float64 `json:"ping_rtt"`
	PingLoss    *float64 `json:"ping_loss"`
	RxBps       *float64 `json:"rx_bps"`
	TxBps       *float64 `json:"tx_bps"`
	RxPps       *float64 `json:"rx_pps"`
	TxPps       *float64 `json:"tx_pps"`
}

// Cache keeps the newest snapshot per device.
type Cache struct {
	mu sync.RWMutex
	m  map[string]Snapshot
}

// NewCache creates an empty cache.
func NewCache() *Cache { return &Cache{m: map[string]Snapshot{}} }

// Set stores a snapshot.
func (c *Cache) Set(s Snapshot) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.m[s.DeviceID] = s
}

// Get returns a snapshot.
func (c *Cache) Get(deviceID string) (Snapshot, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	s, ok := c.m[deviceID]
	return s, ok
}

// All returns all snapshots as a map.
func (c *Cache) All() map[string]Snapshot {
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make(map[string]Snapshot, len(c.m))
	for k, v := range c.m {
		out[k] = v
	}
	return out
}

// Delete removes a snapshot.
func (c *Cache) Delete(deviceID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.m, deviceID)
}
