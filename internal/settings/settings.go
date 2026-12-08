// Package settings stores administrator-editable application settings.
// Secrets are deliberately excluded: they live encrypted in their own tables.
package settings

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ashtik/ashtik-manager/internal/database"
)

// Keys used by the application. Grouped by prefix for readability.
const (
	InstanceName     = "instance.name"
	InstanceTimezone = "instance.timezone"
	UILocale         = "ui.locale"
	UITheme          = "ui.theme"

	SessionTTLHours = "security.session_ttl_hours"
	SecureCookies   = "security.secure_cookies"

	PollInterval      = "monitoring.poll_interval"
	CheckInterval     = "monitoring.check_interval"
	InfoInterval      = "monitoring.info_interval"
	InterfaceInterval = "monitoring.interface_interval"
	LogInterval       = "monitoring.log_interval"
	MaxParallelPolls  = "monitoring.max_parallel_polls"
	RetentionDays     = "monitoring.retention_days"

	SSHDialTimeoutSeconds    = "ssh.dial_timeout_seconds"
	SSHCommandTimeoutSeconds = "ssh.command_timeout_seconds"

	DefaultChannel       = "updates.default_channel"
	DefaultCheckTime     = "updates.check_time"
	DefaultCheckInterval = "updates.check_interval"
	DefaultDelayDays     = "updates.update_delay_days"
	DefaultWindowStart   = "updates.maintenance_start"
	DefaultWindowEnd     = "updates.maintenance_end"
	DefaultWeekdays      = "updates.allowed_weekdays"
	VerifyTimeoutMinutes = "updates.verify_timeout_minutes"

	BackupRetentionDays     = "backups.default_retention_days"
	BackupKeepLastSuccess   = "backups.keep_last_successful"
	BackupScheduleFrequency = "backups.schedule_frequency"
	BackupScheduleWeekday   = "backups.schedule_weekday"
	BackupScheduleMonthday  = "backups.schedule_monthday"

	NotificationRetentionDays  = "notifications.retention_days"
	AllowPrivateWebhookTargets = "notifications.allow_private_webhooks"

	JobRetentionDays   = "jobs.retention_days"
	AuditRetentionDays = "audit.retention_days"

	ICMPEnabled = "icmp.enabled"
)

var defaults = map[string]string{
	InstanceName:     "AshTik Manager",
	InstanceTimezone: "UTC",
	UILocale:         "ru",
	UITheme:          "system",

	SessionTTLHours: "24",
	SecureCookies:   "false",

	PollInterval:      "30",
	CheckInterval:     "15",
	InfoInterval:      "600",
	InterfaceInterval: "60",
	LogInterval:       "60",
	MaxParallelPolls:  "5",
	RetentionDays:     "30",

	SSHDialTimeoutSeconds:    "10",
	SSHCommandTimeoutSeconds: "15",

	DefaultChannel:       "long-term",
	DefaultCheckTime:     "10:00",
	DefaultCheckInterval: "86400",
	DefaultDelayDays:     "3",
	DefaultWindowStart:   "03:00",
	DefaultWindowEnd:     "05:00",
	DefaultWeekdays:      "1,2,3,4,5,6,7",
	VerifyTimeoutMinutes: "10",

	BackupRetentionDays:     "30",
	BackupKeepLastSuccess:   "3",
	BackupScheduleFrequency: "daily",
	BackupScheduleWeekday:   "1",
	BackupScheduleMonthday:  "1",

	NotificationRetentionDays:  "90",
	AllowPrivateWebhookTargets: "false",

	JobRetentionDays:   "90",
	AuditRetentionDays: "365",

	ICMPEnabled: "true",
}

// Service provides cached access to settings.
type Service struct {
	db  *database.DB
	mu  sync.RWMutex
	all map[string]string
}

// New loads settings from the database, applying defaults for missing keys.
func New(ctx context.Context, db *database.DB) (*Service, error) {
	s := &Service{db: db, all: map[string]string{}}
	for k, v := range defaults {
		s.all[k] = v
	}
	rows, err := db.QueryContext(ctx, `SELECT key, value FROM settings`)
	if err != nil {
		return nil, fmt.Errorf("load settings: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		s.all[k] = v
	}
	return s, rows.Err()
}

// Defaults returns a copy of the built-in defaults.
func Defaults() map[string]string {
	out := make(map[string]string, len(defaults))
	for k, v := range defaults {
		out[k] = v
	}
	return out
}

// IsKnown reports whether the key is a known setting.
func IsKnown(key string) bool {
	_, ok := defaults[key]
	return ok
}

// internalKeys are stored in the settings table but are not part of the
// editable configuration: the application writes them for its own use. They
// must never be returned to a client, and a client that sends one back must not
// turn a save into an error.
var internalKeys = map[string]struct{}{
	// crypto.verifier lets the application detect a master key that does not
	// belong to this database.
	"crypto.verifier": {},
}

// IsInternal reports whether the key is server-side state kept with the
// settings rather than a setting an administrator may edit.
func IsInternal(key string) bool {
	_, ok := internalKeys[key]
	return ok
}

// Get returns the current value of a setting.
func (s *Service) Get(key string) string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if v, ok := s.all[key]; ok {
		return v
	}
	return defaults[key]
}

// GetInt returns an integer setting.
func (s *Service) GetInt(key string) int {
	n, err := strconv.Atoi(strings.TrimSpace(s.Get(key)))
	if err != nil {
		n, _ = strconv.Atoi(defaults[key])
	}
	return n
}

// GetBool returns a boolean setting.
func (s *Service) GetBool(key string) bool {
	b, err := strconv.ParseBool(s.Get(key))
	if err != nil {
		b, _ = strconv.ParseBool(defaults[key])
	}
	return b
}

// GetDuration parses a duration setting in seconds.
func (s *Service) GetDuration(key string) time.Duration {
	return time.Duration(s.GetInt(key)) * time.Second
}

// Location resolves the configured IANA timezone.
func (s *Service) Location() *time.Location {
	loc, err := time.LoadLocation(s.Get(InstanceTimezone))
	if err != nil {
		return time.UTC
	}
	return loc
}

// All returns a copy of every setting value.
func (s *Service) All() map[string]string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make(map[string]string, len(s.all))
	for k, v := range s.all {
		if IsInternal(k) {
			continue
		}
		out[k] = v
	}
	return out
}

// SortedKeys returns all known keys in stable order.
func SortedKeys() []string {
	keys := make([]string, 0, len(defaults))
	for k := range defaults {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// Validate checks a key/value pair before it is stored.
func Validate(key, value string) error {
	if !IsKnown(key) {
		return fmt.Errorf("unknown setting %q", key)
	}
	value = strings.TrimSpace(value)
	if len(value) > 4096 {
		return fmt.Errorf("setting %q is too long", key)
	}
	isInt := func(min, max int) error {
		n, err := strconv.Atoi(value)
		if err != nil {
			return fmt.Errorf("%s must be a number", key)
		}
		if n < min || n > max {
			return fmt.Errorf("%s must be between %d and %d", key, min, max)
		}
		return nil
	}
	isBool := func() error {
		if _, err := strconv.ParseBool(value); err != nil {
			return fmt.Errorf("%s must be true or false", key)
		}
		return nil
	}
	isTime := func() error {
		if !validClock(value) {
			return fmt.Errorf("%s must be HH:MM", key)
		}
		return nil
	}
	switch key {
	case InstanceName:
		if value == "" {
			return fmt.Errorf("instance name must not be empty")
		}
	case InstanceTimezone:
		if _, err := time.LoadLocation(value); err != nil {
			return fmt.Errorf("unknown timezone %q", value)
		}
	case UILocale:
		if value != "ru" && value != "en" {
			return fmt.Errorf("locale must be ru or en")
		}
	case UITheme:
		if value != "light" && value != "dark" && value != "system" {
			return fmt.Errorf("theme must be light, dark or system")
		}
	case SessionTTLHours:
		return isInt(1, 24*30)
	case SecureCookies, AllowPrivateWebhookTargets, ICMPEnabled:
		return isBool()
	case PollInterval:
		return isInt(5, 3600)
	case CheckInterval:
		return isInt(5, 3600)
	case InfoInterval, InterfaceInterval, LogInterval:
		return isInt(30, 86400)
	case MaxParallelPolls:
		return isInt(1, 64)
	case RetentionDays:
		return isInt(1, 3650)
	case SSHDialTimeoutSeconds:
		return isInt(2, 120)
	case SSHCommandTimeoutSeconds:
		return isInt(2, 300)
	case DefaultChannel:
		switch value {
		case "long-term", "stable", "testing", "development":
		default:
			return fmt.Errorf("unsupported release channel %q", value)
		}
	case DefaultCheckTime, DefaultWindowStart, DefaultWindowEnd:
		return isTime()
	case DefaultCheckInterval:
		return isInt(300, 604800)
	case DefaultDelayDays:
		return isInt(0, 90)
	case DefaultWeekdays:
		if _, err := ParseWeekdays(value); err != nil {
			return err
		}
	case VerifyTimeoutMinutes:
		return isInt(1, 120)
	case BackupRetentionDays:
		return isInt(1, 3650)
	case BackupKeepLastSuccess:
		return isInt(0, 100)
	case BackupScheduleFrequency:
		switch value {
		case "daily", "weekly", "monthly":
		default:
			return fmt.Errorf("%s must be daily, weekly or monthly", key)
		}
	case BackupScheduleWeekday:
		return isInt(1, 7)
	case BackupScheduleMonthday:
		return isInt(1, 31)
	case NotificationRetentionDays:
		return isInt(1, 3650)
	case JobRetentionDays, AuditRetentionDays:
		return isInt(1, 3650)
	}
	return nil
}

// Set stores a validated setting.
func (s *Service) Set(ctx context.Context, key, value string) error {
	value = strings.TrimSpace(value)
	if err := Validate(key, value); err != nil {
		return err
	}
	now := time.Now().Unix()
	if err := s.db.Tx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx,
			`INSERT INTO settings (key, value, updated_at) VALUES (?, ?, ?)
			 ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
			key, value, now)
		return err
	}); err != nil {
		return err
	}
	s.mu.Lock()
	s.all[key] = value
	s.mu.Unlock()
	return nil
}

// SetMany validates all pairs first, then stores them in one transaction.
func (s *Service) SetMany(ctx context.Context, values map[string]string) error {
	if len(values) == 0 {
		return nil
	}
	clean := make(map[string]string, len(values))
	for k, v := range values {
		// A client that still holds a value the server keeps for itself (an
		// older page or an exported file) must not fail the whole save.
		if IsInternal(k) {
			continue
		}
		v = strings.TrimSpace(v)
		if err := Validate(k, v); err != nil {
			return err
		}
		clean[k] = v
	}
	now := time.Now().Unix()
	if err := s.db.Tx(ctx, func(tx *sql.Tx) error {
		for k, v := range clean {
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO settings (key, value, updated_at) VALUES (?, ?, ?)
				 ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
				k, v, now); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return err
	}
	s.mu.Lock()
	for k, v := range clean {
		s.all[k] = v
	}
	s.mu.Unlock()
	return nil
}

// Export returns settings safe for the administrator to download (no secrets).
func (s *Service) Export() map[string]string { return s.All() }

// Import applies a settings export, ignoring unknown keys and validating values.
func (s *Service) Import(ctx context.Context, values map[string]string) (applied int, skipped []string, err error) {
	toSet := map[string]string{}
	for k, v := range values {
		if !IsKnown(k) {
			skipped = append(skipped, k)
			continue
		}
		if verr := Validate(k, v); verr != nil {
			skipped = append(skipped, k)
			continue
		}
		toSet[k] = v
	}
	if err := s.SetMany(ctx, toSet); err != nil {
		return 0, skipped, err
	}
	return len(toSet), skipped, nil
}

// ParseWeekdays parses a comma-separated ISO weekday list (1=Monday..7=Sunday).
func ParseWeekdays(value string) (map[int]bool, error) {
	out := map[int]bool{}
	for _, part := range strings.Split(value, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		n, err := strconv.Atoi(part)
		if err != nil || n < 1 || n > 7 {
			return nil, fmt.Errorf("weekdays must be numbers 1..7")
		}
		out[n] = true
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("at least one weekday is required")
	}
	return out, nil
}

// ValidClock reports whether s is a HH:MM wall-clock time.
func ValidClock(s string) bool { return validClock(s) }

func validClock(s string) bool {
	if len(s) != 5 || s[2] != ':' {
		return false
	}
	h, err1 := strconv.Atoi(s[0:2])
	m, err2 := strconv.Atoi(s[3:5])
	return err1 == nil && err2 == nil && h >= 0 && h <= 23 && m >= 0 && m <= 59
}

// MarshalJSON returns the settings map, used by the API.
func (s *Service) MarshalJSON() ([]byte, error) { return json.Marshal(s.All()) }
