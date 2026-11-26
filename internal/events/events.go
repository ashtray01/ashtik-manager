// Package events defines the real-time event topics shared by services and
// the WebSocket hub. It has no dependencies to avoid import cycles.
package events

// Topics delivered over WebSocket.
const (
	TopicMetrics      = "metrics"
	TopicStatus       = "status"
	TopicNotification = "notification"
	TopicJob          = "job"
	TopicUpdate       = "update"
	TopicLogs         = "logs"
	TopicEvent        = "event"
)

// Publisher publishes a payload to all connected clients.
type Publisher interface {
	Publish(topic string, payload any)
}

// Func adapts a function to Publisher.
type Func func(topic string, payload any)

// Publish implements Publisher.
func (f Func) Publish(topic string, payload any) { f(topic, payload) }

// Event is a generic activity feed item.
type Event struct {
	TS       int64  `json:"ts"`
	Kind     string `json:"kind"`
	Level    string `json:"level"`
	Message  string `json:"message"`
	DeviceID string `json:"device_id,omitempty"`
	JobID    string `json:"job_id,omitempty"`
}

// PublisherNop ignores events; used in tests.
var PublisherNop Publisher = Func(func(string, any) {})
