package server

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"github.com/ashtik/ashtik-manager/internal/version"
)

// Hub broadcasts events to authenticated WebSocket clients.
type Hub struct {
	mu      sync.Mutex
	clients map[*wsClient]struct{}
	log     *slog.Logger
}

type wsClient struct {
	conn *websocket.Conn
	send chan []byte

	closeOnce sync.Once
	done      chan struct{}
}

type wsMessage struct {
	Type string `json:"type"`
	Data any    `json:"data"`
	TS   int64  `json:"ts"`
}

func newHub(log *slog.Logger) *Hub {
	return &Hub{clients: map[*wsClient]struct{}{}, log: log}
}

// NewHub creates a standalone event hub that can be wired into services before
// the HTTP server is constructed.
func NewHub(log *slog.Logger) *Hub {
	if log == nil {
		log = slog.Default()
	}
	return newHub(log)
}

// Publish implements events.Publisher. Slow clients are disconnected instead
// of blocking services or growing memory without bound.
func (h *Hub) Publish(topic string, payload any) {
	msg := wsMessage{Type: topic, Data: payload, TS: time.Now().Unix()}
	data, err := json.Marshal(msg)
	if err != nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for c := range h.clients {
		select {
		case c.send <- data:
		case <-c.done:
		default:
			h.log.Warn("disconnecting slow websocket client")
			h.removeLocked(c)
		}
	}
}

func (h *Hub) add(c *wsClient) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.clients[c] = struct{}{}
}

func (h *Hub) remove(c *wsClient) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.removeLocked(c)
}

func (h *Hub) removeLocked(c *wsClient) {
	if _, ok := h.clients[c]; !ok {
		return
	}
	delete(h.clients, c)
	c.closeOnce.Do(func() {
		close(c.done)
		_ = c.conn.Close()
	})
}

// CloseAll closes every connection during shutdown.
func (h *Hub) CloseAll() {
	h.mu.Lock()
	defer h.mu.Unlock()
	for c := range h.clients {
		h.removeLocked(c)
	}
}

var upgrader = websocket.Upgrader{
	ReadBufferSize:  1024,
	WriteBufferSize: 8192,
}

// handleWebSocket authenticates via the session cookie (apiAuth already ran)
// and upgrades the connection.
func (s *Server) handleWebSocket(w http.ResponseWriter, r *http.Request) {
	user, _, ok := userFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return
	}
	up := upgrader
	up.CheckOrigin = s.originAllowed
	conn, err := up.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	conn.SetReadLimit(4096)
	c := &wsClient{conn: conn, send: make(chan []byte, 128), done: make(chan struct{})}
	s.hub.add(c)

	unread, _ := s.deps.Notifications.UnreadCount(r.Context())
	hello := wsMessage{Type: "hello", TS: time.Now().Unix(), Data: map[string]any{
		"version":        version.Info().Version,
		"username":       user.Username,
		"unread":         unread,
		"icmp_available": s.deps.Poller.ICMPAvailable(),
		"server_time":    time.Now().Unix(),
	}}
	if data, err := json.Marshal(hello); err == nil {
		select {
		case c.send <- data:
		default:
		}
	}

	go s.wsWriter(c)
	s.wsReader(c)
}

func (s *Server) wsReader(c *wsClient) {
	defer s.hub.remove(c)
	_ = c.conn.SetReadDeadline(time.Now().Add(75 * time.Second))
	c.conn.SetPongHandler(func(string) error {
		_ = c.conn.SetReadDeadline(time.Now().Add(75 * time.Second))
		return nil
	})
	for {
		if _, _, err := c.conn.ReadMessage(); err != nil {
			return
		}
		// The protocol is server-to-client only; unexpected messages are ignored.
	}
}

func (s *Server) wsWriter(c *wsClient) {
	ping := time.NewTicker(25 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-c.done:
			return
		case <-ping.C:
			_ = c.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if err := c.conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				s.hub.remove(c)
				return
			}
		case data := <-c.send:
			_ = c.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if err := c.conn.WriteMessage(websocket.TextMessage, data); err != nil {
				s.hub.remove(c)
				return
			}
		}
	}
}
