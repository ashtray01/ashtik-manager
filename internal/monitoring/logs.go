package monitoring

import (
	"sync"

	"github.com/ashtik/ashtik-manager/internal/routeros"
)

const (
	maxLogEntries = 500
	maxLogHashes  = 4000
)

// LogCache keeps recent log lines per device and deduplicates lines between
// polls. RouterOS log is a circular buffer, so lines are identified by their
// time, topics and message.
type LogCache struct {
	mu      sync.Mutex
	entries map[string][]routeros.LogEntry
	hashes  map[string]map[string]struct{}
	order   map[string][]string
}

// NewLogCache creates an empty log cache.
func NewLogCache() *LogCache {
	return &LogCache{
		entries: map[string][]routeros.LogEntry{},
		hashes:  map[string]map[string]struct{}{},
		order:   map[string][]string{},
	}
}

// Merge adds unseen entries and returns only the new ones.
func (c *LogCache) Merge(deviceID string, entries []routeros.LogEntry) []routeros.LogEntry {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.hashes[deviceID] == nil {
		c.hashes[deviceID] = map[string]struct{}{}
	}
	newEntries := []routeros.LogEntry{}
	for _, e := range entries {
		key := e.Time + "|" + e.Topics + "|" + e.Message
		if _, seen := c.hashes[deviceID][key]; seen {
			continue
		}
		c.hashes[deviceID][key] = struct{}{}
		c.order[deviceID] = append(c.order[deviceID], key)
		newEntries = append(newEntries, e)
		c.entries[deviceID] = append(c.entries[deviceID], e)
	}
	if len(c.entries[deviceID]) > maxLogEntries {
		c.entries[deviceID] = c.entries[deviceID][len(c.entries[deviceID])-maxLogEntries:]
	}
	if len(c.order[deviceID]) > maxLogHashes {
		drop := len(c.order[deviceID]) - maxLogHashes
		for _, key := range c.order[deviceID][:drop] {
			delete(c.hashes[deviceID], key)
		}
		c.order[deviceID] = c.order[deviceID][drop:]
	}
	return newEntries
}

// List returns cached entries, newest last, limited to limit.
func (c *LogCache) List(deviceID string, limit int) []routeros.LogEntry {
	c.mu.Lock()
	defer c.mu.Unlock()
	all := c.entries[deviceID]
	if limit > 0 && len(all) > limit {
		all = all[len(all)-limit:]
	}
	out := make([]routeros.LogEntry, len(all))
	copy(out, all)
	return out
}

// Clear removes cached logs for a device.
func (c *LogCache) Clear(deviceID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.entries, deviceID)
	delete(c.hashes, deviceID)
	delete(c.order, deviceID)
}
