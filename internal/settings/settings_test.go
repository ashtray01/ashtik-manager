package settings_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/ashtik/ashtik-manager/internal/database"
	"github.com/ashtik/ashtik-manager/internal/settings"
)

// newService opens a fresh database. The verifier row is written before the
// service reads the table, which is how the application starts up.
func newService(t *testing.T, withVerifier bool) (*settings.Service, *database.DB) {
	t.Helper()
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "settings.db"))
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	if withVerifier {
		if _, err := db.ExecContext(ctx,
			`INSERT INTO settings (key, value, updated_at) VALUES ('crypto.verifier', ?, ?)`,
			"deadbeef", time.Now().Unix()); err != nil {
			t.Fatalf("insert verifier: %v", err)
		}
	}
	st, err := settings.New(ctx, db)
	if err != nil {
		t.Fatalf("settings: %v", err)
	}
	return st, db
}

// The master-key verifier is stored next to the settings but is not one of
// them. Returning it to the browser made every save fail with
// `unknown setting "crypto.verifier"` and also exposed a value derived from the
// master key.
func TestInternalKeysAreNeverExposed(t *testing.T) {
	st, _ := newService(t, true)

	if _, ok := st.All()["crypto.verifier"]; ok {
		t.Fatal("All() exposes the internal verifier")
	}
	if _, ok := st.Export()["crypto.verifier"]; ok {
		t.Fatal("Export() exposes the internal verifier")
	}
	if !settings.IsInternal("crypto.verifier") {
		t.Fatal("crypto.verifier is not marked internal")
	}
	// The value must still be readable by the application itself.
	if got := st.Get("crypto.verifier"); got != "deadbeef" {
		t.Fatalf("Get(crypto.verifier) = %q, want the stored verifier", got)
	}
	// Every key the client does receive must be an editable setting.
	for key := range st.All() {
		if !settings.IsKnown(key) {
			t.Fatalf("All() returned %q, which is not an editable setting", key)
		}
	}
}

// A client that sends the value back — an older page, an exported file — must
// still be able to save its real changes.
func TestSetManyIgnoresInternalKeys(t *testing.T) {
	ctx := context.Background()
	st, db := newService(t, true)

	err := st.SetMany(ctx, map[string]string{
		"crypto.verifier":         "forged",
		settings.InstanceName:     "Renamed installation",
		settings.InstanceTimezone: "Europe/Moscow",
	})
	if err != nil {
		t.Fatalf("SetMany rejected the internal key: %v", err)
	}

	if got := st.Get(settings.InstanceName); got != "Renamed installation" {
		t.Fatalf("instance name = %q, want the new value", got)
	}
	if got := st.Get(settings.InstanceTimezone); got != "Europe/Moscow" {
		t.Fatalf("timezone = %q, want the new value", got)
	}

	// The internal value must not be overwritten by the client.
	var stored string
	if err := db.QueryRowContext(ctx,
		`SELECT value FROM settings WHERE key = 'crypto.verifier'`).Scan(&stored); err != nil {
		t.Fatalf("read verifier: %v", err)
	}
	if stored != "deadbeef" {
		t.Fatalf("verifier = %q, want it untouched", stored)
	}
}

// A genuinely unknown key is still a mistake and must be reported.
func TestSetManyStillRejectsUnknownKeys(t *testing.T) {
	ctx := context.Background()
	st, _ := newService(t, false)

	if err := st.SetMany(ctx, map[string]string{"instance.nope": "x"}); err == nil {
		t.Fatal("an unknown setting was accepted")
	}
}

func TestBackupScheduleSettingsValidation(t *testing.T) {
	cases := []struct {
		key   string
		value string
		ok    bool
	}{
		{settings.BackupScheduleFrequency, "daily", true},
		{settings.BackupScheduleFrequency, "weekly", true},
		{settings.BackupScheduleFrequency, "monthly", true},
		{settings.BackupScheduleFrequency, "hourly", false},
		{settings.BackupScheduleWeekday, "1", true},
		{settings.BackupScheduleWeekday, "7", true},
		{settings.BackupScheduleWeekday, "0", false},
		{settings.BackupScheduleWeekday, "8", false},
		{settings.BackupScheduleMonthday, "1", true},
		{settings.BackupScheduleMonthday, "31", true},
		{settings.BackupScheduleMonthday, "0", false},
		{settings.BackupScheduleMonthday, "32", false},
	}
	for _, tc := range cases {
		err := settings.Validate(tc.key, tc.value)
		if tc.ok && err != nil {
			t.Fatalf("Validate(%s, %q) = %v, want nil", tc.key, tc.value, err)
		}
		if !tc.ok && err == nil {
			t.Fatalf("Validate(%s, %q) = nil, want an error", tc.key, tc.value)
		}
	}
}
