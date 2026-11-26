package tests

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// wsDial opens a WebSocket to the test server with the session cookie and a
// matching Origin header.
func wsDial(t *testing.T, srvURL string, cookies []*http.Cookie, origin string) (*websocket.Conn, *http.Response, error) {
	t.Helper()
	u, err := url.Parse(srvURL)
	if err != nil {
		t.Fatal(err)
	}
	wsURL := "ws://" + u.Host + "/api/ws"

	header := http.Header{}
	for _, c := range cookies {
		header.Add("Cookie", c.Name+"="+c.Value)
	}
	if origin != "" {
		header.Set("Origin", origin)
	}
	dialer := *websocket.DefaultDialer
	dialer.HandshakeTimeout = 5 * time.Second
	return dialer.Dial(wsURL, header)
}

func TestWebSocketRejectsAnonymousAndSendsHello(t *testing.T) {
	_, srv, client, _ := newTestApp(t)

	status, body, _ := doJSON(t, client, "POST", srv.URL+"/api/setup", "", map[string]any{
		"token": setupToken, "username": "admin", "password": "Integration-Pass-1",
	})
	if status != http.StatusCreated {
		t.Fatalf("setup: %d %v", status, body)
	}

	// Without a session cookie the upgrade must be refused, not silently accepted.
	_, resp, err := wsDial(t, srv.URL, nil, srv.URL)
	if err == nil {
		t.Fatal("anonymous WebSocket connection was accepted")
	}
	if resp != nil {
		resp.Body.Close()
	}
	if resp == nil || resp.StatusCode != http.StatusUnauthorized {
		code := 0
		if resp != nil {
			code = resp.StatusCode
		}
		t.Fatalf("expected 401 before the upgrade, got %d", code)
	}

	// A foreign origin is refused even with a valid session.
	u, _ := url.Parse(srv.URL)
	cookies := client.Jar.Cookies(u)
	if conn, resp, err := wsDial(t, srv.URL, cookies, "http://evil.example"); err == nil {
		_ = conn.Close()
		if resp != nil {
			resp.Body.Close()
		}
		t.Fatal("cross-origin WebSocket connection was accepted")
	} else if resp != nil {
		resp.Body.Close()
	}

	// The legitimate client gets the hello frame with the server state.
	conn, resp, err := wsDial(t, srv.URL, cookies, srv.URL)
	if resp != nil {
		resp.Body.Close()
	}
	if err != nil {
		t.Fatalf("authenticated WebSocket failed: %v", err)
	}
	defer func() { _ = conn.Close() }()

	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	_, data, err := conn.ReadMessage()
	if err != nil {
		t.Fatalf("reading hello: %v", err)
	}
	var msg struct {
		Type string         `json:"type"`
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(data, &msg); err != nil {
		t.Fatalf("hello is not JSON: %v", err)
	}
	if msg.Type != "hello" {
		t.Fatalf("expected hello, got %q", msg.Type)
	}
	if msg.Data["username"] != "admin" {
		t.Fatalf("hello does not identify the session: %v", msg.Data)
	}
	if !strings.Contains(string(data), "version") {
		t.Fatalf("hello is missing the version: %s", data)
	}
}
