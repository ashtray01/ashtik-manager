package tests

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ashtik/ashtik-manager/internal/app"
	"github.com/ashtik/ashtik-manager/internal/config"
)

const setupToken = "integration-setup-token-123456"

func newTestApp(t *testing.T) (*app.App, *httptest.Server, *http.Client, string) {
	t.Helper()
	dir := t.TempDir()
	cfg := config.Config{
		Addr:              "127.0.0.1:0",
		DataDir:           filepath.Join(dir, "data"),
		DBPath:            filepath.Join(dir, "data", "ashtik.db"),
		BackupsDir:        filepath.Join(dir, "backups"),
		SecretsDir:        filepath.Join(dir, "secrets"),
		MasterKeyPath:     filepath.Join(dir, "secrets", "master.key"),
		SetupToken:        setupToken,
		SetupTokenFile:    filepath.Join(dir, "data", "setup.token"),
		SessionTTL:        time.Hour,
		LogLevel:          slog.LevelError,
		MaxSSHConcurrency: 2,
		ICMPEnabled:       false,
		ShutdownTimeout:   5 * time.Second,
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{Level: slog.LevelError}))
	application, err := app.New(cfg, logger)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = application.Close() })
	srv := httptest.NewServer(application.ServerHandler())
	t.Cleanup(srv.Close)
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar, Timeout: 10 * time.Second}
	return application, srv, client, dir
}

func doJSON(t *testing.T, c *http.Client, method, url, csrf string, body any) (int, map[string]any, []byte) {
	t.Helper()
	var reader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		reader = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, url, reader)
	if err != nil {
		t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if csrf != "" {
		req.Header.Set("X-CSRF-Token", csrf)
	}
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	out := map[string]any{}
	_ = json.Unmarshal(raw, &out)
	return resp.StatusCode, out, raw
}

func TestSetupLoginAndAdministration(t *testing.T) {
	_, srv, client, _ := newTestApp(t)
	base := srv.URL

	status, body, _ := doJSON(t, client, "GET", base+"/api/setup/status", "", nil)
	if status != 200 || body["required"] != true {
		t.Fatalf("setup status: %d %v", status, body)
	}

	// Wrong token is rejected.
	status, _, _ = doJSON(t, client, "POST", base+"/api/setup", "", map[string]any{
		"username": "admin", "password": "strong-password-123", "token": "wrong",
	})
	if status != http.StatusForbidden {
		t.Fatalf("expected 403 for wrong token, got %d", status)
	}

	// Weak password is rejected.
	status, _, _ = doJSON(t, client, "POST", base+"/api/setup", "", map[string]any{
		"username": "admin", "password": "short", "token": setupToken,
	})
	if status != http.StatusBadRequest {
		t.Fatalf("expected 400 for weak password, got %d", status)
	}

	status, body, _ = doJSON(t, client, "POST", base+"/api/setup", "", map[string]any{
		"username": "admin", "password": "strong-password-123", "token": setupToken,
	})
	if status != http.StatusCreated {
		t.Fatalf("setup failed: %d %v", status, body)
	}
	csrf, _ := body["csrf_token"].(string)
	if csrf == "" {
		t.Fatal("csrf token missing")
	}

	// A second setup attempt is rejected.
	status, _, _ = doJSON(t, client, "POST", base+"/api/setup", "", map[string]any{
		"username": "other", "password": "strong-password-456", "token": setupToken,
	})
	if status != http.StatusConflict {
		t.Fatalf("expected 409 on second setup, got %d", status)
	}

	status, body, _ = doJSON(t, client, "GET", base+"/api/auth/session", "", nil)
	if status != 200 || body["authenticated"] != true {
		t.Fatalf("session: %d %v", status, body)
	}

	// Mutations without CSRF must fail.
	status, _, _ = doJSON(t, client, "POST", base+"/api/groups", "", map[string]any{"name": "Office"})
	if status != http.StatusForbidden {
		t.Fatalf("expected CSRF failure, got %d", status)
	}
	status, _, _ = doJSON(t, client, "POST", base+"/api/groups", csrf, map[string]any{"name": "Office", "color": "#3b82f6"})
	if status != http.StatusCreated {
		t.Fatalf("group create: %d", status)
	}
	status, body, _ = doJSON(t, client, "GET", base+"/api/groups", "", nil)
	if status != 200 || !strings.Contains(string(mustJSON(body)), "Office") {
		t.Fatalf("group list: %d %v", status, body)
	}

	// Settings update and persistence.
	status, _, _ = doJSON(t, client, "PUT", base+"/api/settings", csrf, map[string]any{
		"values": map[string]string{"instance.name": "Test AshTik", "monitoring.poll_interval": "45"},
	})
	if status != 200 {
		t.Fatalf("settings update: %d", status)
	}
	_, body, _ = doJSON(t, client, "GET", base+"/api/settings", "", nil)
	values, _ := body["values"].(map[string]any)
	if values["instance.name"] != "Test AshTik" {
		t.Fatalf("setting not persisted: %v", values)
	}
	// Invalid setting value is rejected.
	status, _, _ = doJSON(t, client, "PUT", base+"/api/settings", csrf, map[string]any{
		"values": map[string]string{"monitoring.poll_interval": "1"},
	})
	if status != 400 {
		t.Fatalf("expected 400 for invalid interval, got %d", status)
	}

	// Device creation without host key remains unapproved but is stored.
	status, body, _ = doJSON(t, client, "POST", base+"/api/devices", csrf, map[string]any{
		"name": "gw-test", "host": "192.0.2.10", "port": 22, "username": "admin",
		"description": "integration", "monitoring_enabled": false,
	})
	if status != http.StatusCreated {
		t.Fatalf("device create: %d %v", status, body)
	}
	deviceID, _ := body["id"].(string)
	listStatus, listBody, _ := doJSON(t, client, "GET", base+"/api/devices", "", nil)
	if listStatus != 200 || !strings.Contains(string(mustJSON(listBody)), "gw-test") {
		t.Fatalf("device list: %d", listStatus)
	}

	// CSV preview accepts BOM and flags duplicates.
	csv := "\uFEFFname,host,port,username,group,tags,description\n" +
		"csv-a,192.0.2.20,22,admin,Office,core;vpn,first\n" +
		"csv-a,192.0.2.20,22,admin,Office,,duplicate\n"
	status, body, _ = doJSON(t, client, "POST", base+"/api/devices/import/preview", csrf, map[string]any{"csv": csv})
	if status != 200 {
		t.Fatalf("csv preview: %d %v", status, body)
	}
	if body["duplicates"].(float64) != 1 {
		t.Fatalf("expected 1 duplicate: %v", body)
	}

	// Validation rejects an invalid host.
	status, _, _ = doJSON(t, client, "POST", base+"/api/devices", csrf, map[string]any{
		"name": "bad", "host": "not a host!", "port": 22, "username": "admin",
	})
	if status != 400 {
		t.Fatalf("expected 400 for invalid host, got %d", status)
	}

	// Audit log contains security-relevant actions.
	status, body, _ = doJSON(t, client, "GET", base+"/api/audit", "", nil)
	raw := string(mustJSON(body))
	if status != 200 || !strings.Contains(raw, "auth.setup") || !strings.Contains(raw, "device.create") {
		t.Fatalf("audit log missing actions: %s", raw)
	}

	// Logout then login again.
	status, _, _ = doJSON(t, client, "POST", base+"/api/auth/logout", "", nil)
	if status != 200 {
		t.Fatalf("logout: %d", status)
	}
	status, body, _ = doJSON(t, client, "GET", base+"/api/auth/session", "", nil)
	if status != 200 || body["authenticated"] != false {
		t.Fatalf("session after logout: %d %v", status, body)
	}
	status, _, _ = doJSON(t, client, "POST", base+"/api/auth/login", "", map[string]any{
		"username": "admin", "password": "wrong-password",
	})
	if status != http.StatusUnauthorized {
		t.Fatalf("wrong password accepted: %d", status)
	}
	status, body, _ = doJSON(t, client, "POST", base+"/api/auth/login", "", map[string]any{
		"username": "admin", "password": "strong-password-123",
	})
	if status != 200 {
		t.Fatalf("login: %d %v", status, body)
	}
	csrf, _ = body["csrf_token"].(string)

	// Delete the device: associated rows are cascade-deleted.
	status, _, _ = doJSON(t, client, "DELETE", base+"/api/devices/"+deviceID, csrf, nil)
	if status != 200 {
		t.Fatalf("device delete: %d", status)
	}
	listStatus, listBody, _ = doJSON(t, client, "GET", base+"/api/devices", "", nil)
	if listStatus != 200 {
		t.Fatalf("device list after delete: %d", listStatus)
	}
	if strings.Contains(string(mustJSON(listBody)), "gw-test") {
		t.Fatal("device still present after delete")
	}
}

func TestSetupRequiresCompletionBeforeAPI(t *testing.T) {
	_, srv, client, _ := newTestApp(t)
	status, body, _ := doJSON(t, client, "GET", srv.URL+"/api/devices", "", nil)
	if status != http.StatusPreconditionRequired {
		t.Fatalf("expected 428, got %d %v", status, body)
	}
}

func mustJSON(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}
