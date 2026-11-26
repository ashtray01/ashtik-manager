package database

import (
	"context"
	"path/filepath"
	"testing"
)

func TestMigrateIdempotent(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "test.db")

	db, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM schema_migrations`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n < 1 {
		t.Fatalf("expected at least one migration, got %d", n)
	}

	// Re-running migrations must not fail or duplicate.
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}

	// Every table from the specification must exist.
	tables := []string{
		"users", "sessions", "devices", "device_groups", "tags", "device_tags",
		"device_credentials", "device_interfaces", "device_metrics", "interface_metrics",
		"update_candidates", "update_history", "backups", "config_snapshots",
		"jobs", "job_events", "notifications", "notification_channels",
		"notification_deliveries", "audit_log", "settings",
	}
	for _, table := range tables {
		var name string
		err := db.QueryRow(`SELECT name FROM sqlite_master WHERE type='table' AND name=?`, table).Scan(&name)
		if err != nil {
			t.Fatalf("table %s missing: %v", table, err)
		}
	}
}

func TestForeignKeysEnforced(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "fk.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	_, err = db.Exec(`INSERT INTO device_tags (device_id, tag_id) VALUES ('missing', 999)`)
	if err == nil {
		t.Fatal("expected foreign key violation")
	}
}

func TestBackupTo(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	db, err := Open(ctx, filepath.Join(dir, "source.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	if _, err := db.Exec(`INSERT INTO settings (key, value, updated_at) VALUES ('x','y',1)`); err != nil {
		t.Fatal(err)
	}

	dest := filepath.Join(dir, "backup.db")
	if err := db.BackupTo(ctx, dest); err != nil {
		t.Fatal(err)
	}

	replica, err := Open(ctx, dest)
	if err != nil {
		t.Fatal(err)
	}
	defer replica.Close()

	var v string
	if err := replica.QueryRow(`SELECT value FROM settings WHERE key='x'`).Scan(&v); err != nil {
		t.Fatal(err)
	}
	if v != "y" {
		t.Fatalf("unexpected value %q", v)
	}
}
