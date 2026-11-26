package notifications_test

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"time"
	"testing"

	"github.com/ashtik/ashtik-manager/internal/crypto"
	"github.com/ashtik/ashtik-manager/internal/database"
	"github.com/ashtik/ashtik-manager/internal/events"
	"github.com/ashtik/ashtik-manager/internal/notifications"
	"github.com/ashtik/ashtik-manager/internal/settings"
)

func newService(t *testing.T) (*notifications.Service, *database.DB, *settings.Service) {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()

	db, err := database.Open(ctx, filepath.Join(dir, "notify.db"))
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	keyring, err := crypto.LoadOrCreate(filepath.Join(dir, "master.key"))
	if err != nil {
		t.Fatalf("keyring: %v", err)
	}
	st, err := settings.New(ctx, db)
	if err != nil {
		t.Fatalf("settings: %v", err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	svc := notifications.New(db, keyring, st, events.PublisherNop, logger)
	return svc, db, st
}

// The same detection must not produce a second notification; a different one
// must.
func TestDedupeSuppressesRepeatedEvent(t *testing.T) {
	ctx := context.Background()
	svc, _, _ := newService(t)

	n := notifications.NewNotification{
		Level: notifications.LevelInfo, Type: notifications.TypeUpdateAvailable,
		Title: "RouterOS 7.16.4 is available", Body: "gw-1",
		DedupeKey: "update_available:dev-1:7.16.4",
	}
	if _, created, err := svc.Publish(ctx, n); err != nil || !created {
		t.Fatalf("first publish: created=%v err=%v", created, err)
	}
	if _, created, err := svc.Publish(ctx, n); err != nil {
		t.Fatalf("second publish: %v", err)
	} else if created {
		t.Fatal("a repeated event was published twice")
	}

	n.DedupeKey = "update_available:dev-1:7.16.5"
	n.Title = "RouterOS 7.16.5 is available"
	if _, created, err := svc.Publish(ctx, n); err != nil || !created {
		t.Fatalf("new version was suppressed: created=%v err=%v", created, err)
	}

	items, total, err := svc.List(ctx, notifications.ListFilter{Limit: 10})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if total != 2 || len(items) != 2 {
		t.Fatalf("notifications = %d (total %d), want 2", len(items), total)
	}
}

// Unread accounting and the two ways of clearing it must agree.
func TestUnreadCountAndMarkRead(t *testing.T) {
	ctx := context.Background()
	svc, _, _ := newService(t)

	first, _, err := svc.Publish(ctx, notifications.NewNotification{
		Level: notifications.LevelInfo, Type: notifications.TypeBackupCreated,
		Title: "Backup created",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.Publish(ctx, notifications.NewNotification{
		Level: notifications.LevelCritical, Type: notifications.TypeDeviceOffline,
		Title: "Device offline",
	}); err != nil {
		t.Fatal(err)
	}

	if n, err := svc.UnreadCount(ctx); err != nil || n != 2 {
		t.Fatalf("unread = %d (err %v), want 2", n, err)
	}
	if err := svc.MarkRead(ctx, first.ID); err != nil {
		t.Fatalf("mark read: %v", err)
	}
	if n, _ := svc.UnreadCount(ctx); n != 1 {
		t.Fatalf("unread after marking one = %d, want 1", n)
	}
	marked, err := svc.MarkAllRead(ctx)
	if err != nil {
		t.Fatalf("mark all read: %v", err)
	}
	if marked != 1 {
		t.Fatalf("marked %d notifications, want 1", marked)
	}
	if n, _ := svc.UnreadCount(ctx); n != 0 {
		t.Fatalf("unread after marking all = %d, want 0", n)
	}
}

// Only channels whose level and event filters match may receive a delivery.
func TestDeliveriesRespectLevelAndEventFilters(t *testing.T) {
	ctx := context.Background()
	svc, db, _ := newService(t)

	enabled := true
	// Wants critical events only.
	if _, err := svc.CreateChannel(ctx, notifications.ChannelInput{
		Kind: "webhook", Name: "critical only", Enabled: &enabled,
		MinLevel: notifications.LevelCritical, Config: map[string]any{
			"url": "https://hooks.example.com/ashtik",
		},
	}); err != nil {
		t.Fatalf("create critical channel: %v", err)
	}
	// Wants info and above but only backup events.
	if _, err := svc.CreateChannel(ctx, notifications.ChannelInput{
		Kind: "webhook", Name: "backups only", Enabled: &enabled,
		MinLevel: notifications.LevelInfo,
		Events:   []string{notifications.TypeBackupCreated},
		Config: map[string]any{
			"url": "https://hooks.example.com/backups",
		},
	}); err != nil {
		t.Fatalf("create backup channel: %v", err)
	}

	// Info + backup event matches only the second channel.
	if _, _, err := svc.Publish(ctx, notifications.NewNotification{
		Level: notifications.LevelInfo, Type: notifications.TypeBackupCreated,
		Title: "Backup created",
	}); err != nil {
		t.Fatal(err)
	}
	// Critical + offline matches only the first.
	if _, _, err := svc.Publish(ctx, notifications.NewNotification{
		Level: notifications.LevelCritical, Type: notifications.TypeDeviceOffline,
		Title: "Device offline",
	}); err != nil {
		t.Fatal(err)
	}
	// Info + offline matches neither.
	if _, _, err := svc.Publish(ctx, notifications.NewNotification{
		Level: notifications.LevelInfo, Type: notifications.TypeDeviceOffline,
		Title: "Device came back",
	}); err != nil {
		t.Fatal(err)
	}

	var deliveries int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM notification_deliveries`).
		Scan(&deliveries); err != nil {
		t.Fatalf("count deliveries: %v", err)
	}
	if deliveries != 2 {
		t.Fatalf("deliveries = %d, want 2", deliveries)
	}
}

// The webhook payload must carry the HMAC signature the receiver verifies, and
// must not leak the secret itself.
func TestWebhookDeliverySignsPayload(t *testing.T) {
	ctx := context.Background()
	svc, _, st := newService(t)

	type captured struct {
		signature   string
		contentType string
		body        []byte
	}
	got := make(chan captured, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		select {
		case got <- captured{
			signature:   r.Header.Get("X-Ashtik-Signature"),
			contentType: r.Header.Get("Content-Type"),
			body:        body,
		}:
		default:
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	// The receiver is on the loopback address, which is refused unless the
	// administrator allows private targets.
	if err := st.Set(ctx, settings.AllowPrivateWebhookTargets, "true"); err != nil {
		t.Fatalf("allow private targets: %v", err)
	}

	if _, err := svc.CreateChannel(ctx, notifications.ChannelInput{
		Kind: "webhook", Name: "local", MinLevel: notifications.LevelInfo,
		Config: map[string]any{
			"url": srv.URL, "hmac_secret": "top-secret-value",
		},
	}); err != nil {
		t.Fatalf("create channel: %v", err)
	}

	svc.Start(ctx)
	t.Cleanup(svc.Stop)

	if _, _, err := svc.Publish(ctx, notifications.NewNotification{
		Level: notifications.LevelInfo, Type: notifications.TypeTest,
		Title: "Signed delivery", Body: "body",
	}); err != nil {
		t.Fatal(err)
	}

	var c captured
	select {
	case c = <-got:
	case <-time.After(10 * time.Second):
		t.Fatal("the webhook was never called")
	}

	if c.signature == "" {
		t.Fatal("webhook payload was not signed")
	}
	// The receiver must be able to reproduce the signature from the body.
	mac := hmac.New(sha256.New, []byte("top-secret-value"))
	mac.Write(c.body)
	want := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	if c.signature != want {
		t.Fatalf("signature = %q, want %q", c.signature, want)
	}
	if !strings.Contains(c.contentType, "application/json") {
		t.Fatalf("content type = %q", c.contentType)
	}
	if strings.Contains(string(c.body), "top-secret-value") {
		t.Fatal("the webhook secret was sent with the payload")
	}
	var payload map[string]any
	if err := json.Unmarshal(c.body, &payload); err != nil {
		t.Fatalf("payload is not JSON: %v", err)
	}
	if payload["title"] != "Signed delivery" {
		t.Fatalf("payload title = %v", payload["title"])
	}
}
