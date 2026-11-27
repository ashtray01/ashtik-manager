// Package app wires all services together and controls their lifecycle.
package app

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/ashtik/ashtik-manager/internal/audit"
	"github.com/ashtik/ashtik-manager/internal/auth"
	"github.com/ashtik/ashtik-manager/internal/backups"
	"github.com/ashtik/ashtik-manager/internal/config"
	"github.com/ashtik/ashtik-manager/internal/crypto"
	"github.com/ashtik/ashtik-manager/internal/database"
	"github.com/ashtik/ashtik-manager/internal/devices"
	"github.com/ashtik/ashtik-manager/internal/jobs"
	"github.com/ashtik/ashtik-manager/internal/monitoring"
	"github.com/ashtik/ashtik-manager/internal/notifications"
	"github.com/ashtik/ashtik-manager/internal/server"
	"github.com/ashtik/ashtik-manager/internal/settings"
	"github.com/ashtik/ashtik-manager/internal/updates"
)

const keyVerifierValue = "ashtik-manager-key-verifier-v1"

// App holds the wired application.
type App struct {
	cfg      config.Config
	log      *slog.Logger
	keyring  *crypto.Keyring
	db       *database.DB
	settings *settings.Service
	hub      *server.Hub

	auth          *auth.Store
	audit         *audit.Logger
	devices       *devices.Service
	metrics       *monitoring.Store
	cache         *monitoring.Cache
	logCache      *monitoring.LogCache
	pinger        monitoring.Pinger
	poller        *monitoring.Poller
	jobs          *jobs.Engine
	notifications *notifications.Service
	backups       *backups.Service
	updates       *updates.Service
	server        *server.Server

	setupToken string
	setupFile  string
}

// New builds the application without starting background workers.
func New(cfg config.Config, logger *slog.Logger) (*App, error) {
	if logger == nil {
		logger = slog.Default()
	}
	if err := cfg.EnsureDirs(); err != nil {
		return nil, err
	}

	keyring, err := loadKeyring(cfg, logger)
	if err != nil {
		return nil, err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	db, err := database.Open(ctx, cfg.DBPath)
	if err != nil {
		return nil, err
	}
	if err := verifyMasterKey(ctx, db, keyring); err != nil {
		db.Close()
		return nil, err
	}
	st, err := settings.New(ctx, db)
	if err != nil {
		db.Close()
		return nil, err
	}

	app := &App{
		cfg: cfg, log: logger, keyring: keyring, db: db, settings: st,
		auth:  auth.NewStore(db),
		audit: audit.New(db, logger),
		hub:   server.NewHub(logger),
	}

	app.devices = devices.New(devices.Deps{
		DB: db, Keyring: keyring, Settings: st, Audit: app.audit,
		Events: app.hub, MaxSSHConcurrency: cfg.MaxSSHConcurrency,
	})
	app.metrics = monitoring.NewStore(db)
	app.cache = monitoring.NewCache()
	app.logCache = monitoring.NewLogCache()
	app.pinger = monitoring.NewICMPPinger(cfg.ICMPEnabled && st.GetBool(settings.ICMPEnabled))

	app.notifications = notifications.New(db, keyring, st, app.hub, logger)
	app.poller = monitoring.New(monitoring.Deps{
		Keyring: keyring,
		Devices: app.devices, Settings: st, Store: app.metrics, Cache: app.cache,
		Logs: app.logCache, Pinger: app.pinger, Events: app.hub,
		Notifier: app.notifications, Logger: logger,
	})
	app.jobs = jobs.New(jobs.Deps{
		DB: db, Logger: logger, Events: app.hub, Notifier: app.notifications, MaxWorkers: 4,
	})
	app.backups = backups.New(backups.Deps{
		DB: db, Keyring: keyring, Settings: st, Devices: app.devices, Jobs: app.jobs,
		Audit: app.audit, Events: app.hub, Dir: cfg.BackupsDir, Logger: logger,
	})
	app.updates = updates.New(updates.Deps{
		DB: db, Settings: st, Devices: app.devices, Jobs: app.jobs, Backups: app.backups,
		Notifications: app.notifications, Audit: app.audit, Events: app.hub,
		Pinger: app.pinger, Logger: logger,
	})
	app.backups.RegisterJobs()
	app.updates.RegisterJobs()

	users, err := app.auth.CountUsers(ctx)
	if err != nil {
		db.Close()
		return nil, err
	}
	token, tokenFile, err := ensureSetupToken(cfg, users, logger)
	if err != nil {
		db.Close()
		return nil, err
	}
	app.setupToken = token
	app.setupFile = tokenFile

	app.server = server.New(server.Deps{
		Config: cfg, DB: db, Auth: app.auth, Keyring: keyring, Settings: st,
		Devices: app.devices, Poller: app.poller, Metrics: app.metrics, Cache: app.cache,
		Jobs: app.jobs, Backups: app.backups, Updates: app.updates,
		Notifications: app.notifications, Audit: app.audit,
		SetupToken: token, SetupTokenFile: tokenFile, Hub: app.hub,
		Logger: logger, StartedAt: time.Now(),
	})
	return app, nil
}

// Run starts background workers and the HTTP server until ctx is cancelled.
func (a *App) Run(ctx context.Context) error {
	a.notifications.Start(ctx)
	if err := a.jobs.Start(ctx); err != nil {
		return err
	}
	a.backups.Start(ctx)
	a.updates.Start(ctx)
	a.poller.Start(ctx)

	go a.retentionLoop(ctx)

	err := a.server.Start(ctx)

	// Shutdown order: stop HTTP first (server.Start returns after shutdown),
	// then background workers.
	a.poller.Stop()
	a.updates.Stop()
	a.backups.Stop()
	a.jobs.Stop()
	a.notifications.Stop()
	_ = a.db.Close()
	return err
}

// DB exposes the database for CLI commands.
func (a *App) DB() *database.DB { return a.db }

// Keyring exposes the master keyring for CLI commands.
func (a *App) Keyring() *crypto.Keyring { return a.keyring }

// ServerHandler exposes the HTTP handler for integration tests.
func (a *App) ServerHandler() http.Handler { return a.server.Handler() }

// Close releases the database when workers were never started.
func (a *App) Close() error { return a.db.Close() }

func (a *App) retentionLoop(ctx context.Context) {
	run := func() {
		c, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		if n, err := a.jobs.Purge(c, a.settings.GetInt(settings.JobRetentionDays)); err != nil {
			a.log.Error("purge jobs", "error", err)
		} else if n > 0 {
			a.log.Info("purged old jobs", "count", n)
		}
		if n, err := a.notifications.Purge(c, a.settings.GetInt(settings.NotificationRetentionDays)); err != nil {
			a.log.Error("purge notifications", "error", err)
		} else if n > 0 {
			a.log.Info("purged old notifications", "count", n)
		}
		if n, err := a.audit.Purge(c, a.settings.GetInt(settings.AuditRetentionDays)); err != nil {
			a.log.Error("purge audit log", "error", err)
		} else if n > 0 {
			a.log.Info("purged old audit records", "count", n)
		}
	}
	// Initial run after a short delay so startup is not blocked.
	select {
	case <-ctx.Done():
		return
	case <-time.After(time.Minute):
	}
	run()
	ticker := time.NewTicker(6 * time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			run()
		}
	}
}

func loadKeyring(cfg config.Config, logger *slog.Logger) (*crypto.Keyring, error) {
	if cfg.MasterKey != "" {
		key, err := crypto.ParseKey(cfg.MasterKey)
		if err != nil {
			return nil, fmt.Errorf("ASHTIK_MASTER_KEY: %w", err)
		}
		k, err := crypto.FromKey(key)
		if err != nil {
			return nil, err
		}
		logger.Info("master key loaded from environment")
		return k, nil
	}
	if cfg.MasterKeyPath == "" {
		return nil, crypto.ErrNotInitialized
	}
	_, statErr := os.Stat(cfg.MasterKeyPath)
	k, err := crypto.LoadOrCreate(cfg.MasterKeyPath)
	if err != nil {
		return nil, fmt.Errorf("load master key: %w", err)
	}
	if os.IsNotExist(statErr) {
		logger.Warn("new master key generated; back it up separately from the database",
			"path", cfg.MasterKeyPath)
	} else {
		logger.Info("master key loaded", "path", cfg.MasterKeyPath)
	}
	return k, nil
}

// verifyMasterKey proves the key matches the database before any secret is
// decrypted. It never replaces an existing key.
func verifyMasterKey(ctx context.Context, db *database.DB, keyring *crypto.Keyring) error {
	var value string
	err := db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = 'crypto.verifier'`).Scan(&value)
	if database.IsNoRows(err) {
		var encrypted int
		if qerr := db.QueryRowContext(ctx, `SELECT
			(SELECT COUNT(*) FROM device_snmp) + (SELECT COUNT(*) FROM device_credentials) + (SELECT COUNT(*) FROM notification_channels) +
			(SELECT COUNT(*) FROM backups WHERE password_enc IS NOT NULL)`).Scan(&encrypted); qerr != nil {
			return qerr
		}
		if encrypted > 0 {
			return errors.New("encrypted secrets exist but the master key verifier is missing: restore the original master key; refusing to generate a new one")
		}
		enc, err := keyring.EncryptString(keyVerifierValue)
		if err != nil {
			return err
		}
		_, err = db.ExecContext(ctx, `INSERT INTO settings (key, value, updated_at) VALUES ('crypto.verifier', ?, ?)`,
			base64.StdEncoding.EncodeToString(enc), time.Now().Unix())
		return err
	}
	if err != nil {
		return err
	}
	raw, err := base64.StdEncoding.DecodeString(value)
	if err != nil {
		return fmt.Errorf("master key verifier is corrupted: %w", err)
	}
	plain, err := keyring.DecryptString(raw)
	if err != nil || plain != keyVerifierValue {
		return errors.New("the master key does not match this database; restore the original key file (refusing to overwrite)")
	}
	return nil
}

// ensureSetupToken returns the one-time setup token for a fresh installation.
func ensureSetupToken(cfg config.Config, users int, logger *slog.Logger) (string, string, error) {
	if users > 0 {
		if cfg.SetupTokenFile != "" {
			_ = os.Remove(cfg.SetupTokenFile)
		}
		return "", "", nil
	}
	if cfg.SetupToken != "" {
		return cfg.SetupToken, cfg.SetupTokenFile, nil
	}
	if cfg.SetupTokenFile == "" {
		return "", "", errors.New("no setup token path configured")
	}
	if data, err := os.ReadFile(cfg.SetupTokenFile); err == nil {
		token := string(bytesTrimSpace(data))
		if token != "" {
			logger.Info("setup token loaded", "path", cfg.SetupTokenFile)
			return token, cfg.SetupTokenFile, nil
		}
	}
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		return "", "", err
	}
	token := base64.RawURLEncoding.EncodeToString(buf)
	if err := os.MkdirAll(filepath.Dir(cfg.SetupTokenFile), 0o750); err != nil {
		return "", "", err
	}
	if err := os.WriteFile(cfg.SetupTokenFile, []byte(token+"\n"), 0o600); err != nil {
		return "", "", err
	}
	logger.Warn("initial setup token generated; read it from the file to complete setup",
		"path", cfg.SetupTokenFile)
	return token, cfg.SetupTokenFile, nil
}

func bytesTrimSpace(b []byte) []byte {
	start, end := 0, len(b)
	for start < end && (b[start] == ' ' || b[start] == '\n' || b[start] == '\r' || b[start] == '\t') {
		start++
	}
	for end > start && (b[end-1] == ' ' || b[end-1] == '\n' || b[end-1] == '\r' || b[end-1] == '\t') {
		end--
	}
	return b[start:end]
}
