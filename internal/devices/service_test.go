package devices_test

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ashtik/ashtik-manager/internal/audit"
	"github.com/ashtik/ashtik-manager/internal/crypto"
	"github.com/ashtik/ashtik-manager/internal/database"
	"github.com/ashtik/ashtik-manager/internal/devices"
	"github.com/ashtik/ashtik-manager/internal/events"
	"github.com/ashtik/ashtik-manager/internal/routeros"
	"github.com/ashtik/ashtik-manager/internal/routeros/mock"
	"github.com/ashtik/ashtik-manager/internal/settings"
	"golang.org/x/crypto/ssh"
)

type dialer struct{ transport routeros.Transport }

func (d dialer) Dial(routeros.DeviceConn) (routeros.Transport, error) { return d.transport, nil }

func newService(t *testing.T) (*devices.Service, *database.DB) {
	return newServiceWith(t, mock.New())
}

func newServiceWith(t *testing.T, transport routeros.Transport) (*devices.Service, *database.DB) {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()

	db, err := database.Open(ctx, filepath.Join(dir, "devices.db"))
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
	return devices.New(devices.Deps{
		DB: db, Keyring: keyring, Settings: st, Audit: audit.New(db, logger),
		Events: events.PublisherNop, Dialer: dialer{transport: transport},
		MaxSSHConcurrency: 2,
	}), db
}

func strPtr(s string) *string { return &s }

func int64Ptr(n int64) *int64 { return &n }

// fingerprint mirrors how the application derives a host key fingerprint.
func fingerprint(t *testing.T, keyText string) string {
	t.Helper()
	key, _, _, _, err := ssh.ParseAuthorizedKey([]byte(keyText))
	if err != nil {
		t.Fatalf("parse host key: %v", err)
	}
	return ssh.FingerprintSHA256(key)
}

// The stored password must be readable only through the keyring, and an update
// that omits the password must keep the previous one.
func TestPasswordEncryptedAndPreservedOnUpdate(t *testing.T) {
	ctx := context.Background()
	svc, db := newService(t)

	d, err := svc.Create(ctx, devices.Input{
		Name: "gw", Host: "192.0.2.10", Port: 22, Username: "admin",
		Password: strPtr("first-password"),
	}, audit.Meta{Actor: "admin"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if !d.HasPassword {
		t.Fatal("created device does not report a stored password")
	}

	var raw []byte
	if err := db.QueryRowContext(ctx,
		`SELECT password_enc FROM device_credentials WHERE device_id = ?`, d.ID).Scan(&raw); err != nil {
		t.Fatalf("read encrypted password: %v", err)
	}
	if bytes.Contains(raw, []byte("first-password")) {
		t.Fatal("the password is stored in clear text")
	}
	if got, err := svc.Password(ctx, d.ID); err != nil || got != "first-password" {
		t.Fatalf("stored password = %q (err %v)", got, err)
	}

	// An update without a password keeps the stored one.
	if _, err := svc.Update(ctx, d.ID, devices.Input{
		Name: "gw renamed", Host: "192.0.2.10", Port: 22, Username: "admin",
	}, audit.Meta{Actor: "admin"}); err != nil {
		t.Fatalf("update: %v", err)
	}
	if got, err := svc.Password(ctx, d.ID); err != nil || got != "first-password" {
		t.Fatalf("password after update = %q (err %v), want it unchanged", got, err)
	}

	// A new password replaces the old one.
	if err := svc.SetPassword(ctx, d.ID, "second-password", audit.Meta{Actor: "admin"}); err != nil {
		t.Fatalf("set password: %v", err)
	}
	if got, _ := svc.Password(ctx, d.ID); got != "second-password" {
		t.Fatalf("password = %q, want the new one", got)
	}
}

// A changed host key must park the device and block every operation until an
// administrator approves the new fingerprint.
func TestHostKeyChangeBlocksOperationsUntilApproved(t *testing.T) {
	ctx := context.Background()
	transport := mock.HealthyDevice()
	svc, _ := newServiceWith(t, transport)

	d, err := svc.Create(ctx, devices.Input{
		Name: "gw", Host: "192.0.2.11", Port: 22, Username: "admin",
		Password: strPtr("device-password"),
		HostKey:  mock.MockHostKey, HostKeyFingerprint: transport.Fingerprint(),
	}, audit.Meta{Actor: "admin"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := svc.EnsureOperable(d); err != nil {
		t.Fatalf("approved device is not operable: %v", err)
	}

	// The router now presents a different key.
	newKey := "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIHzn3+sXyQf6mDNK9obnJ+8hHQ9YQ4X1iJDm2J7VGkKe different@host"
	transport.SetHostKey(newKey)
	newFP := fingerprint(t, newKey)
	transport.SetFingerprint(newFP)
	if err := svc.MarkHostKeyChanged(ctx, d.ID, newFP); err != nil {
		t.Fatalf("mark changed: %v", err)
	}
	changed, err := svc.Get(ctx, d.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if err := svc.EnsureOperable(changed); err == nil {
		t.Fatal("a device with a changed host key is still operable")
	}
	if changed.Status != devices.StatusHostKeyChanged {
		t.Fatalf("status = %q, want %q", changed.Status, devices.StatusHostKeyChanged)
	}

	// Approving the observed fingerprint makes it operable again.
	if err := svc.ApproveHostKey(ctx, d.ID, transport.Fingerprint(), audit.Meta{Actor: "admin"}); err != nil {
		t.Fatalf("approve: %v", err)
	}
	approved, err := svc.Get(ctx, d.ID)
	if err != nil {
		t.Fatalf("get after approve: %v", err)
	}
	if err := svc.EnsureOperable(approved); err != nil {
		t.Fatalf("device is not operable after approval: %v", err)
	}
	if approved.HostKeyChangedAt != 0 {
		t.Fatal("host_key_changed_at was not cleared by approval")
	}
}

// Deleting a group must not delete its routers.
func TestDeletingGroupKeepsDevices(t *testing.T) {
	ctx := context.Background()
	svc, _ := newService(t)

	g, err := svc.CreateGroup(ctx, "Branch 1", "", "#3366cc", audit.Meta{Actor: "admin"})
	if err != nil {
		t.Fatalf("create group: %v", err)
	}

	d, err := svc.Create(ctx, devices.Input{
		Name: "gw", Host: "192.0.2.12", Port: 22, Username: "admin",
		Password: strPtr("device-password"), GroupID: &g.ID,
	}, audit.Meta{Actor: "admin"})
	if err != nil {
		t.Fatalf("create device: %v", err)
	}
	if d.GroupID == nil || *d.GroupID != g.ID {
		t.Fatalf("device group = %v, want %d", d.GroupID, g.ID)
	}

	if err := svc.DeleteGroup(ctx, g.ID, audit.Meta{Actor: "admin"}); err != nil {
		t.Fatalf("delete group: %v", err)
	}

	kept, err := svc.Get(ctx, d.ID)
	if err != nil {
		t.Fatalf("device disappeared with its group: %v", err)
	}
	if kept.GroupID != nil {
		t.Fatalf("device still references the deleted group %d", *kept.GroupID)
	}
}

// CSV import must validate row by row, report the offending line and import
// only what is valid.
func TestCSVImportReportsInvalidRowsAndImportsTheRest(t *testing.T) {
	ctx := context.Background()
	svc, _ := newService(t)

	csv := strings.Join([]string{
		"name,host,port,username,group,tags,description",
		"MT-Gateway,192.0.2.20,22,ashtik,Office,core;vpn,Main gateway",
		"MT-Bad,bad host,22,ashtik,Office,,Broken host",
		"MT-Branch,192.0.2.21,,ashtik,Branch 1,,Branch router",
	}, "\n")

	report, err := svc.ImportCSV(ctx, []byte(csv),
		devices.ImportOptions{CreateGroups: true, CreateTags: true},
		audit.Meta{Actor: "admin"})
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if report.Created != 2 {
		t.Fatalf("created = %d, want 2 (the invalid row is skipped)", report.Created)
	}
	if len(report.Failed) != 1 {
		t.Fatalf("failures = %d, want 1: %+v", len(report.Failed), report.Failed)
	}
	if !strings.Contains(strings.ToLower(report.Failed[0].Error), "host") {
		t.Fatalf("failure message does not name the field: %q", report.Failed[0].Error)
	}

	list, total, err := svc.List(ctx, devices.Filter{Limit: 10})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if total != 2 || len(list) != 2 {
		t.Fatalf("devices in database = %d (total %d), want 2", len(list), total)
	}
	for _, d := range list {
		if d.Name == "MT-Bad" {
			t.Fatal("an invalid CSV row was imported")
		}
		if d.HasPassword {
			t.Fatalf("device %s has a password although none was supplied", d.Name)
		}
	}
	// Default port is applied to a row that omits it.
	for _, d := range list {
		if d.Name == "MT-Branch" && d.Port != 22 {
			t.Fatalf("default port = %d, want 22", d.Port)
		}
	}
}

// Importing the same file twice must not duplicate devices.
func TestCSVImportDetectsDuplicates(t *testing.T) {
	ctx := context.Background()
	svc, _ := newService(t)

	csv := []byte(strings.Join([]string{
		"name,host,port,username",
		"MT-Gateway,192.0.2.30,22,ashtik",
	}, "\n"))

	if _, err := svc.ImportCSV(ctx, csv, devices.ImportOptions{}, audit.Meta{Actor: "admin"}); err != nil {
		t.Fatalf("first import: %v", err)
	}
	second, err := svc.ImportCSV(ctx, csv, devices.ImportOptions{}, audit.Meta{Actor: "admin"})
	if err != nil {
		t.Fatalf("second import: %v", err)
	}
	if second.Created != 0 {
		t.Fatalf("second import added %d devices, want 0", second.Created)
	}
	if len(second.Failed) == 0 {
		t.Fatal("the duplicate was neither imported nor reported")
	}
}

// The interface list must keep its history: a counter reset is not a gap, and a
// disappearing interface is removed rather than left stale.
func TestInterfaceListingReflectsTheDevice(t *testing.T) {
	ctx := context.Background()
	svc, _ := newService(t)

	d, err := svc.Create(ctx, devices.Input{
		Name: "gw", Host: "192.0.2.40", Port: 22, Username: "admin",
		Password: strPtr("device-password"),
	}, audit.Meta{Actor: "admin"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	first := []routeros.Interface{
		{Name: "ether1", Type: "ether", Running: true, RxBytes: int64Ptr(1000), TxBytes: int64Ptr(500), MTU: 1500},
		{Name: "bridge1", Type: "bridge", Running: true, MTU: 1500},
	}
	if err := svc.SaveInterfaces(ctx, d.ID, first); err != nil {
		t.Fatalf("save interfaces: %v", err)
	}
	list, err := svc.ListInterfaces(ctx, d.ID)
	if err != nil {
		t.Fatalf("list interfaces: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("interfaces = %d, want 2", len(list))
	}

	// ether1 disappears from the router; only bridge1 is reported now.
	if err := svc.SaveInterfaces(ctx, d.ID, []routeros.Interface{
		{Name: "bridge1", Type: "bridge", Running: true, MTU: 1500},
	}); err != nil {
		t.Fatalf("save interfaces again: %v", err)
	}
	list, err = svc.ListInterfaces(ctx, d.ID)
	if err != nil {
		t.Fatalf("list interfaces: %v", err)
	}
	if len(list) != 1 || list[0].Name != "bridge1" {
		t.Fatalf("interfaces after removal = %+v, want only bridge1", list)
	}
}

