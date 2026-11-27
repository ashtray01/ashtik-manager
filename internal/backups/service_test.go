package backups_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/ashtik/ashtik-manager/internal/audit"
	"github.com/ashtik/ashtik-manager/internal/backups"
	"github.com/ashtik/ashtik-manager/internal/crypto"
	"github.com/ashtik/ashtik-manager/internal/database"
	"github.com/ashtik/ashtik-manager/internal/devices"
	"github.com/ashtik/ashtik-manager/internal/events"
	"github.com/ashtik/ashtik-manager/internal/routeros"
	"github.com/ashtik/ashtik-manager/internal/routeros/mock"
	"github.com/ashtik/ashtik-manager/internal/settings"
)

type dialer struct{ transport routeros.Transport }

func (d dialer) Dial(routeros.DeviceConn) (routeros.Transport, error) { return d.transport, nil }

func testingContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	return ctx
}

const (
	binaryContent = "BINARY-BACKUP-CONTENT\x00\x01\x02"
	exportContent = "/interface bridge\nadd name=bridge1\n/system identity\nset name=gw-test\n"
)

// fileTransport makes the router answer the backup flow with the names the
// client itself generated, which the fixture cannot know in advance.
func fileTransport(t *testing.T, failSave bool) *mock.Mock {
	t.Helper()
	base := mock.HealthyDevice()
	m := mock.HealthyDevice()
	var binaryName, exportName string
	m.SetHandler(func(command string, call int) (string, error) {
		switch {
		case strings.HasPrefix(command, "/system backup save"):
			if failSave {
				return "", &routeros.Error{
					Kind: routeros.KindCommand, Op: "exec",
					Message: "failure: not enough space", Command: command,
				}
			}
			binaryName = fieldValue(command, "name=") + ".backup"
			m.AddFile(binaryName, []byte(binaryContent))
			return "", nil
		case strings.HasPrefix(command, "/export"):
			exportName = fieldValue(command, "file=") + ".rsc"
			m.AddFile(exportName, []byte(exportContent))
			return "", nil
		case strings.HasPrefix(command, "/file print"):
			var b strings.Builder
			if binaryName != "" {
				b.WriteString(` 0   name="` + binaryName +
					`" type="backup" size=` + itoa(len(binaryContent)) + "\n")
			}
			if exportName != "" {
				b.WriteString(` 1   name="` + exportName +
					`" type="script" size=` + itoa(len(exportContent)) + "\n")
			}
			return b.String(), nil
		}
		return base.Exec(context.Background(), command)
	})
	return m
}

func itoa(n int) string { return strconv.Itoa(n) }

func fieldValue(command, prefix string) string {
	for _, f := range strings.Fields(command) {
		if strings.HasPrefix(f, prefix) {
			return strings.TrimPrefix(f, prefix)
		}
	}
	return ""
}

func lastSaveName(m *mock.Mock) string {
	for _, c := range m.Executed() {
		if strings.HasPrefix(c, "/system backup save") {
			return fieldValue(c, "name=")
		}
	}
	return ""
}

// roundedBinaryContent is large enough that RouterOS prints it as "0.2KiB",
// which ParseSize turns back into 204 bytes - four more than the real file.
var roundedBinaryContent = []byte(strings.Repeat("B", 200))

// roundedFileTransport models RouterOS printing file sizes in rounded units: the
// byte count derived from the file list never equals the download length, and
// that difference must not fail the backup.
func roundedFileTransport(t *testing.T) *mock.Mock {
	t.Helper()
	base := mock.HealthyDevice()
	m := mock.HealthyDevice()
	var binaryName, exportName string
	displaySize := func(n int) string {
		return strconv.FormatFloat(float64(n)/1024, 'f', 1, 64) + "KiB"
	}
	m.SetHandler(func(command string, call int) (string, error) {
		switch {
		case strings.HasPrefix(command, "/system backup save"):
			binaryName = fieldValue(command, "name=") + ".backup"
			m.AddFile(binaryName, roundedBinaryContent)
			return "", nil
		case strings.HasPrefix(command, "/export"):
			exportName = fieldValue(command, "file=") + ".rsc"
			m.AddFile(exportName, []byte(exportContent))
			return "", nil
		case strings.HasPrefix(command, "/file print"):
			var b strings.Builder
			if binaryName != "" {
				b.WriteString(` 0   name="` + binaryName +
					`" type="backup" size=` + displaySize(len(roundedBinaryContent)) + "\n")
			}
			if exportName != "" {
				b.WriteString(` 1   name="` + exportName +
					`" type="script" size=` + displaySize(len(exportContent)) + "\n")
			}
			return b.String(), nil
		}
		return base.Exec(context.Background(), command)
	})
	return m
}

func TestCreateDownloadsBothFilesAndRecordsMetadata(t *testing.T) {
	ctx := testingContext(t)
	dir := t.TempDir()
	backupDir := filepath.Join(dir, "backups")
	if err := os.MkdirAll(backupDir, 0o750); err != nil {
		t.Fatal(err)
	}

	db, err := database.Open(ctx, filepath.Join(dir, "backups.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	keyring, err := crypto.LoadOrCreate(filepath.Join(dir, "master.key"))
	if err != nil {
		t.Fatal(err)
	}
	st, err := settings.New(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	transport := fileTransport(t, false)

	devSvc := devices.New(devices.Deps{
		DB: db, Keyring: keyring, Settings: st, Audit: audit.New(db, logger),
		Events: events.PublisherNop, Dialer: dialer{transport: transport},
		MaxSSHConcurrency: 2,
	})
	password := "device-password"
	d, err := devSvc.Create(ctx, devices.Input{
		Name: "gw-test", Host: "192.0.2.10", Port: 22, Username: "admin",
		Password: &password, HostKey: mock.MockHostKey,
		HostKeyFingerprint: mock.MockFingerprint,
	}, audit.Meta{Actor: "test"})
	if err != nil {
		t.Fatal(err)
	}

	svc := backups.New(backups.Deps{
		DB: db, Keyring: keyring, Devices: devSvc, Settings: st,
		Audit: audit.New(db, logger), Events: events.PublisherNop,
		Dir: backupDir, Logger: logger,
	})

	b, err := svc.CreateNow(ctx, d.ID, backups.ReasonManual, "", nil)
	if err != nil {
		t.Fatalf("create backup: %v", err)
	}
	if b.Result != "success" {
		t.Fatalf("backup result = %q (error %q)", b.Result, b.Error)
	}

	// Both files must be on disk under the device directory.
	binPath := filepath.Join(backupDir, b.Path, "config.backup")
	exportPath := filepath.Join(backupDir, b.Path, "config.rsc")

	got, err := os.ReadFile(binPath)
	if err != nil {
		t.Fatalf("read binary backup: %v", err)
	}
	if string(got) != binaryContent {
		t.Fatalf("binary backup content = %q", string(got))
	}
	if _, err := os.ReadFile(exportPath); err != nil {
		t.Fatalf("read text export: %v", err)
	}

	// The recorded hash must match the stored bytes.
	sum := sha256.Sum256(got)
	if b.SHA256 != hex.EncodeToString(sum[:]) {
		t.Fatalf("sha256 = %q, want %q", b.SHA256, hex.EncodeToString(sum[:]))
	}

	// metadata.json must describe the backup and carry both hashes.
	raw, err := os.ReadFile(filepath.Join(backupDir, b.Path, "metadata.json"))
	if err != nil {
		t.Fatalf("read metadata: %v", err)
	}
	var meta map[string]any
	if err := json.Unmarshal(raw, &meta); err != nil {
		t.Fatalf("parse metadata: %v", err)
	}
	if meta["binary_sha256"] != b.SHA256 {
		t.Fatalf("metadata hash = %v, want %v", meta["binary_sha256"], b.SHA256)
	}
	if meta["reason"] != backups.ReasonManual {
		t.Fatalf("metadata reason = %v, want %v", meta["reason"], backups.ReasonManual)
	}

	// Temporary files are removed from the router only after a verified copy.
	remaining := transport.Executed()
	for _, cmd := range remaining {
		if strings.HasPrefix(cmd, "/file remove") {
			t.Fatalf("unexpected exec-based remove: %q", cmd)
		}
	}

	// The backup password must never be stored in plain form.
	var stored []byte
	if err := db.QueryRowContext(ctx,
		`SELECT password_enc FROM backups WHERE id = ?`, b.ID).Scan(&stored); err != nil {
		t.Fatalf("read stored password: %v", err)
	}
	if len(stored) == 0 {
		t.Fatal("backup password was not stored")
	}
	plain, err := keyring.DecryptString(stored)
	if err != nil {
		t.Fatalf("decrypt stored password: %v", err)
	}
	if plain == "" {
		t.Fatal("decrypted backup password is empty")
	}
	if strings.Contains(string(stored), plain) {
		t.Fatal("stored password contains the plaintext")
	}

	// A configuration snapshot is stored for the diff view.
	var snapCount int
	if err := db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM config_snapshots WHERE backup_id = ?`, b.ID).Scan(&snapCount); err != nil {
		t.Fatalf("count snapshots: %v", err)
	}
	if snapCount != 1 {
		t.Fatalf("snapshots = %d, want 1", snapCount)
	}

	// The stored volume accounting must see the backup, which is what the
	// retention policy and the dashboard rely on.
	total, count, err := svc.Usage(ctx)
	if err != nil {
		t.Fatalf("usage: %v", err)
	}
	if count != 1 || total != b.Size {
		t.Fatalf("usage = %d bytes/%d backups, want %d/1", total, count, b.Size)
	}
}

func TestCreateAcceptsRoundedFileListSize(t *testing.T) {
	ctx := testingContext(t)
	dir := t.TempDir()
	backupDir := filepath.Join(dir, "backups")
	if err := os.MkdirAll(backupDir, 0o750); err != nil {
		t.Fatal(err)
	}

	db, err := database.Open(ctx, filepath.Join(dir, "rounded.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	keyring, err := crypto.LoadOrCreate(filepath.Join(dir, "master.key"))
	if err != nil {
		t.Fatal(err)
	}
	st, err := settings.New(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	transport := roundedFileTransport(t)

	devSvc := devices.New(devices.Deps{
		DB: db, Keyring: keyring, Settings: st, Audit: audit.New(db, logger),
		Events: events.PublisherNop, Dialer: dialer{transport: transport},
		MaxSSHConcurrency: 2,
	})
	password := "device-password"
	d, err := devSvc.Create(ctx, devices.Input{
		Name: "gw-test", Host: "192.0.2.10", Port: 22, Username: "admin",
		Password: &password, HostKey: mock.MockHostKey,
		HostKeyFingerprint: mock.MockFingerprint,
	}, audit.Meta{Actor: "test"})
	if err != nil {
		t.Fatal(err)
	}

	svc := backups.New(backups.Deps{
		DB: db, Keyring: keyring, Devices: devSvc, Settings: st,
		Audit: audit.New(db, logger), Events: events.PublisherNop,
		Dir: backupDir, Logger: logger,
	})

	b, err := svc.CreateNow(ctx, d.ID, backups.ReasonManual, "", nil)
	if err != nil {
		t.Fatalf("create backup: %v", err)
	}
	if b.Result != "success" {
		t.Fatalf("backup result = %q (error %q)", b.Result, b.Error)
	}

	// The stored file must be the exact download, even though the file list
	// printed a rounded size for it.
	got, err := os.ReadFile(filepath.Join(backupDir, b.Path, "config.backup"))
	if err != nil {
		t.Fatalf("read binary backup: %v", err)
	}
	if string(got) != string(roundedBinaryContent) {
		t.Fatalf("binary backup content = %q", string(got))
	}
}

func TestCreateRecordsFailureWithoutLosingTheDevice(t *testing.T) {
	ctx := testingContext(t)
	dir := t.TempDir()
	backupDir := filepath.Join(dir, "backups")
	if err := os.MkdirAll(backupDir, 0o750); err != nil {
		t.Fatal(err)
	}

	db, err := database.Open(ctx, filepath.Join(dir, "fail.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	keyring, err := crypto.LoadOrCreate(filepath.Join(dir, "master.key"))
	if err != nil {
		t.Fatal(err)
	}
	st, err := settings.New(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	devSvc := devices.New(devices.Deps{
		DB: db, Keyring: keyring, Settings: st, Audit: audit.New(db, logger),
		Events: events.PublisherNop, Dialer: dialer{transport: fileTransport(t, true)},
		MaxSSHConcurrency: 2,
	})
	password := "device-password"
	d, err := devSvc.Create(ctx, devices.Input{
		Name: "gw-fail", Host: "192.0.2.11", Port: 22, Username: "admin",
		Password: &password, HostKey: mock.MockHostKey,
		HostKeyFingerprint: mock.MockFingerprint,
	}, audit.Meta{Actor: "test"})
	if err != nil {
		t.Fatal(err)
	}

	svc := backups.New(backups.Deps{
		DB: db, Keyring: keyring, Devices: devSvc, Settings: st,
		Audit: audit.New(db, logger), Events: events.PublisherNop,
		Dir: backupDir, Logger: logger,
	})

	if _, err := svc.CreateNow(ctx, d.ID, backups.ReasonManual, "", nil); err == nil {
		t.Fatal("create backup succeeded although the device refused the save")
	}

	// The attempt is recorded as failed, with the reason, and no password.
	var result string
	var storedPassword []byte
	err = db.QueryRowContext(ctx,
		`SELECT result, password_enc FROM backups WHERE device_id = ? ORDER BY created_at DESC`,
		d.ID).Scan(&result, &storedPassword)
	if err != nil {
		t.Fatalf("read failed backup row: %v", err)
	}
	if result != "failed" {
		t.Fatalf("recorded result = %q, want failed", result)
	}
	if len(storedPassword) != 0 {
		t.Fatal("a failed backup stored a password")
	}
}
