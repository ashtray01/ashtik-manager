// Package config loads runtime configuration from environment variables.
// Persistent, administrator-editable options live in the settings table;
// this package only covers bootstrap options that must be known before the
// database is opened (paths, listener, master key location).
package config

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Config is the bootstrap configuration of the application.
type Config struct {
	// Addr is the HTTP listen address, e.g. ":8080".
	Addr string
	// BaseURL is the externally visible base URL used for Origin checks.
	// Empty means "derive from the request".
	BaseURL string
	// DataDir holds the SQLite database and other mutable state.
	DataDir string
	// DBPath is the SQLite database file path.
	DBPath string
	// BackupsDir holds downloaded backups and config exports.
	BackupsDir string
	// SecretsDir holds the master key when no external key file is set.
	SecretsDir string
	// MasterKeyPath is the file that stores the AES-256 master key.
	MasterKeyPath string
	// MasterKey is an optional base64/base64url encoded key from the environment.
	MasterKey string
	// SetupToken is an optional one-time setup token from the environment.
	SetupToken string
	// SetupTokenFile is where a generated setup token is stored.
	SetupTokenFile string
	// SecureCookies marks session cookies as Secure (use behind HTTPS).
	SecureCookies bool
	// SessionTTL is the default session lifetime.
	SessionTTL time.Duration
	// LogLevel is the minimum slog level.
	LogLevel slog.Level
	// ICMPEnabled allows ICMP availability checks when the environment permits it.
	ICMPEnabled bool
	// MaxSSHConcurrency caps simultaneous SSH sessions across all devices.
	MaxSSHConcurrency int
	// DevWebDir serves the frontend from disk instead of the embedded build.
	DevWebDir string
	// ShutdownTimeout bounds graceful shutdown.
	ShutdownTimeout time.Duration
	// AllowPrivateWebhooks permits webhook targets on private networks (admin setting).
	AllowPrivateWebhooks bool
}

// Load reads configuration from the environment, applying defaults.
func Load() (Config, error) {
	dataDir := env("ASHTIK_DATA_DIR", "/data")
	secretsDir := env("ASHTIK_SECRETS_DIR", "/secrets")

	c := Config{
		Addr:                 env("ASHTIK_ADDR", ":8080"),
		BaseURL:              strings.TrimRight(os.Getenv("ASHTIK_BASE_URL"), "/"),
		DataDir:              dataDir,
		DBPath:               env("ASHTIK_DB_PATH", filepath.Join(dataDir, "ashtik.db")),
		BackupsDir:           env("ASHTIK_BACKUPS_DIR", "/backups"),
		SecretsDir:           secretsDir,
		MasterKeyPath:        env("ASHTIK_MASTER_KEY_FILE", filepath.Join(secretsDir, "master.key")),
		MasterKey:            os.Getenv("ASHTIK_MASTER_KEY"),
		SetupToken:           os.Getenv("ASHTIK_SETUP_TOKEN"),
		SetupTokenFile:       env("ASHTIK_SETUP_TOKEN_FILE", filepath.Join(dataDir, "setup.token")),
		SecureCookies:        envBool("ASHTIK_SECURE_COOKIES", false),
		SessionTTL:           envDuration("ASHTIK_SESSION_TTL", 24*time.Hour),
		LogLevel:             parseLevel(env("ASHTIK_LOG_LEVEL", "info")),
		ICMPEnabled:          envBool("ASHTIK_ICMP", true),
		MaxSSHConcurrency:    envInt("ASHTIK_MAX_SSH_CONCURRENCY", 8),
		DevWebDir:            os.Getenv("ASHTIK_DEV_WEB_DIR"),
		ShutdownTimeout:      20 * time.Second,
		AllowPrivateWebhooks: envBool("ASHTIK_ALLOW_PRIVATE_WEBHOOKS", false),
	}

	if c.SessionTTL < 5*time.Minute {
		return c, fmt.Errorf("ASHTIK_SESSION_TTL must be at least 5m")
	}
	if c.MaxSSHConcurrency < 1 || c.MaxSSHConcurrency > 128 {
		return c, fmt.Errorf("ASHTIK_MAX_SSH_CONCURRENCY must be between 1 and 128")
	}
	return c, nil
}

// EnsureDirs creates the runtime directories with restrictive permissions.
func (c Config) EnsureDirs() error {
	for _, dir := range []string{c.DataDir, c.BackupsDir, c.SecretsDir} {
		if dir == "" {
			continue
		}
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return fmt.Errorf("create directory %s: %w", dir, err)
		}
	}
	return nil
}

func env(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

func envBool(key string, def bool) bool {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return def
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return def
	}
	return b
}

func envInt(key string, def int) int {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return def
	}
	return n
}

func envDuration(key string, def time.Duration) time.Duration {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return def
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return def
	}
	return d
}

func parseLevel(s string) slog.Level {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "debug":
		return slog.LevelDebug
	case "warn", "warning":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}
