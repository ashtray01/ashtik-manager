package server

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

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
	"github.com/ashtik/ashtik-manager/internal/settings"
	"github.com/ashtik/ashtik-manager/internal/updates"
	"github.com/ashtik/ashtik-manager/internal/version"
)

// Deps are the HTTP server dependencies.
type Deps struct {
	Config         config.Config
	DB             *database.DB
	Auth           *auth.Store
	Keyring        *crypto.Keyring
	Settings       *settings.Service
	Devices        *devices.Service
	Poller         *monitoring.Poller
	Metrics        *monitoring.Store
	Cache          *monitoring.Cache
	Jobs           *jobs.Engine
	Backups        *backups.Service
	Updates        *updates.Service
	Notifications  *notifications.Service
	Audit          *audit.Logger
	SetupToken     string
	SetupTokenFile string
	Hub            *Hub
	Logger         *slog.Logger
	StartedAt      time.Time
}

// Server serves the REST API, WebSocket and the embedded SPA.
type Server struct {
	deps Deps
	log  *slog.Logger

	router    chi.Router
	hub       *Hub
	http      *http.Server
	limiter   *ipLimiter
	login     *auth.LoginLimiter
	startedAt time.Time
}

const sessionCookie = "ashtik_session"

// New builds the HTTP server and its routes.
func New(d Deps) *Server {
	logger := d.Logger
	if logger == nil {
		logger = slog.Default()
	}
	s := &Server{
		deps: d, log: logger, limiter: newIPLimiter(300, time.Minute),
		login: auth.NewLoginLimiter(), startedAt: d.StartedAt,
	}
	s.hub = newHub(logger)
	if d.Hub != nil {
		s.hub = d.Hub
	}
	s.router = s.routes()
	s.http = &http.Server{
		Addr:              d.Config.Addr,
		Handler:           s.router,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	return s
}

// Hub returns the WebSocket publisher so services wired before the server can
// broadcast through it.
func (s *Server) Hub() *Hub { return s.hub }

// EventsTopic publishes an ad-hoc real-time event.
func (s *Server) EventsTopic(topic string, payload any) { s.hub.Publish(topic, payload) }

// Handler returns the HTTP handler (used by tests).
func (s *Server) Handler() http.Handler { return s.router }

// Start serves HTTP until the context is cancelled.
func (s *Server) Start(ctx context.Context) error {
	go s.cleanupLoop(ctx)
	errCh := make(chan error, 1)
	go func() {
		s.log.Info("http server listening", "addr", s.deps.Config.Addr)
		if err := s.http.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()
	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), s.deps.Config.ShutdownTimeout)
		defer cancel()
		s.hub.CloseAll()
		return s.http.Shutdown(shutdownCtx)
	case err := <-errCh:
		return err
	}
}

func (s *Server) cleanupLoop(ctx context.Context) {
	ticker := time.NewTicker(10 * time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			c, cancel := context.WithTimeout(ctx, 10*time.Second)
			_, _ = s.deps.Auth.DeleteExpiredSessions(c)
			s.login.Cleanup()
			cancel()
		}
	}
}

// routes builds the router. Middleware order matters: recovery first, then
// logging, security headers, body limit, origin checks, rate limit, auth.
func (s *Server) routes() chi.Router {
	r := chi.NewRouter()
	r.Use(s.recoverer)
	r.Use(s.requestLogger)
	r.Use(s.securityHeaders)
	r.Use(s.bodyLimit(4 << 20))
	r.Use(s.originGuard)
	r.Use(s.rateLimit)

	r.Get("/healthz", s.handleHealth)
	r.Get("/api/version", s.handleVersion)

	r.Route("/api", func(api chi.Router) {
		api.Use(s.apiAuth)
		api.Use(s.csrfGuard)

		// Public / setup
		api.Get("/setup/status", s.handleSetupStatus)
		api.Post("/setup", s.handleSetup)
		api.Get("/auth/session", s.handleSessionInfo)
		api.Post("/auth/login", s.handleLogin)
		api.Post("/auth/logout", s.handleLogout)
		api.Post("/auth/password", s.handleChangePassword)

		// Dashboard
		api.Get("/dashboard", s.handleDashboard)

		// Devices
		api.Get("/devices", s.handleDeviceList)
		api.Post("/devices", s.handleDeviceCreate)
		api.Post("/devices/test-connection", s.handleTestConnection)
		api.Get("/devices/import/template", s.handleCSVTemplate)
		api.Post("/devices/import/preview", s.handleCSVPreview)
		api.Post("/devices/import", s.handleCSVImport)
		api.Get("/devices/{id}", s.handleDeviceGet)
		api.Put("/devices/{id}", s.handleDeviceUpdate)
		api.Delete("/devices/{id}", s.handleDeviceDelete)
		api.Post("/devices/{id}/scan-hostkey", s.handleScanHostKey)
		api.Post("/devices/{id}/approve-hostkey", s.handleApproveHostKey)
		api.Post("/devices/{id}/password", s.handleDevicePassword)
		api.Post("/devices/{id}/refresh", s.handleDeviceRefresh)
		api.Post("/devices/{id}/check-updates", s.handleDeviceCheckUpdates)
		api.Post("/devices/{id}/install-update", s.handleDeviceInstallUpdate)
		api.Post("/devices/{id}/routerboot-upgrade", s.handleRouterbootUpgrade)
		api.Get("/devices/{id}/snmp", s.handleSNMP)
		api.Put("/devices/{id}/snmp", s.handleSNMP)
		api.Post("/devices/{id}/reboot", s.handleDeviceReboot)
		api.Post("/devices/{id}/backups", s.handleBackupCreate)
		api.Get("/devices/{id}/interfaces", s.handleDeviceInterfaces)
		api.Get("/devices/{id}/ip", s.handleDeviceIP)
		api.Get("/devices/{id}/dhcp", s.handleDeviceDHCP)
		api.Get("/devices/{id}/vpn", s.handleDeviceVPN)
		api.Get("/devices/{id}/logs", s.handleDeviceLogs)
		api.Get("/devices/{id}/metrics", s.handleDeviceMetrics)
		api.Get("/devices/{id}/update", s.handleDeviceUpdateInfo)
		api.Get("/devices/{id}/updates/history", s.handleDeviceUpdateHistory)
		api.Get("/devices/{id}/snapshots", s.handleDeviceSnapshots)
		api.Get("/devices/{id}/dependencies", s.handleDependenciesGet)
		api.Put("/devices/{id}/dependencies", s.handleDependenciesPut)

		// Groups and tags
		api.Get("/groups", s.handleGroupsList)
		api.Post("/groups", s.handleGroupCreate)
		api.Put("/groups/{id}", s.handleGroupUpdate)
		api.Delete("/groups/{id}", s.handleGroupDelete)
		api.Get("/tags", s.handleTagsList)
		api.Post("/tags", s.handleTagCreate)
		api.Put("/tags/{id}", s.handleTagUpdate)
		api.Delete("/tags/{id}", s.handleTagDelete)

		// Updates
		api.Get("/updates/overview", s.handleUpdatesOverview)
		api.Post("/updates/check-all", s.handleCheckAll)
		api.Post("/updates/queue/pause", s.handleQueuePause)
		api.Post("/updates/queue/resume", s.handleQueueResume)
		api.Get("/updates/history", s.handleUpdatesHistory)

		// Backups and snapshots
		api.Get("/backups", s.handleBackupList)
		api.Get("/backups/usage", s.handleBackupUsage)
		api.Get("/backups/{id}/download", s.handleBackupDownload)
		api.Delete("/backups/{id}", s.handleBackupDelete)
		api.Post("/backups/{id}/restore", s.handleBackupRestore)
		api.Get("/snapshots/{id}", s.handleSnapshotGet)
		api.Get("/snapshots/diff", s.handleSnapshotDiff)

		// Jobs
		api.Get("/jobs", s.handleJobList)
		api.Get("/jobs/{id}", s.handleJobGet)
		api.Post("/jobs/{id}/cancel", s.handleJobCancel)
		api.Post("/jobs/{id}/acknowledge", s.handleJobAcknowledge)

		// Notifications
		api.Get("/notifications", s.handleNotificationList)
		api.Get("/notifications/unread-count", s.handleUnreadCount)
		api.Post("/notifications/read-all", s.handleMarkAllRead)
		api.Post("/notifications/{id}/read", s.handleMarkRead)
		api.Get("/notification-channels", s.handleChannelList)
		api.Post("/notification-channels", s.handleChannelCreate)
		api.Put("/notification-channels/{id}", s.handleChannelUpdate)
		api.Delete("/notification-channels/{id}", s.handleChannelDelete)
		api.Post("/notification-channels/test", s.handleChannelTest)
		api.Post("/notification-channels/{id}/test", s.handleChannelTest)

		// Settings
		api.Get("/settings", s.handleSettingsGet)
		api.Put("/settings", s.handleSettingsPut)
		api.Get("/settings/export", s.handleSettingsExport)
		api.Post("/settings/import", s.handleSettingsImport)
		api.Get("/system", s.handleSystemInfo)

		// Audit
		api.Get("/audit", s.handleAudit)

		// WebSocket
		api.Get("/ws", s.handleWebSocket)
	})

	r.NotFound(s.handleStatic)
	return r
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	if err := s.deps.DB.PingContext(ctx); err != nil {
		writeError(w, http.StatusServiceUnavailable, "database_unavailable", "database is not available")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
}

func (s *Server) handleVersion(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, version.Info())
}

func (s *Server) handleSetupStatus(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	users, err := s.deps.Auth.CountUsers(ctx)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "cannot read setup state")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"required":       users == 0,
		"instance_name":  s.deps.Settings.Get(settings.InstanceName),
		"version":        version.Info().Version,
		"token_required": users == 0,
	})
}

type setupRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
	Token    string `json:"token"`
}

func (s *Server) handleSetup(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	users, err := s.deps.Auth.CountUsers(ctx)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "cannot read setup state")
		return
	}
	if users > 0 {
		writeError(w, http.StatusConflict, "setup_already_completed", "setup has already been completed")
		return
	}
	var req setupRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if s.deps.SetupToken == "" || subtle.ConstantTimeCompare([]byte(req.Token), []byte(s.deps.SetupToken)) != 1 {
		s.deps.Audit.Log(ctx, "setup", "auth.setup", "admin", "failure", clientIP(r), nil)
		writeError(w, http.StatusForbidden, "setup_token_invalid", "the setup token is invalid")
		return
	}
	req.Username = strings.TrimSpace(req.Username)
	if req.Username == "" || len(req.Username) > 64 {
		writeError(w, http.StatusBadRequest, "invalid_username", "username is invalid")
		return
	}
	if err := auth.ValidatePassword(req.Password); err != nil {
		writeError(w, http.StatusBadRequest, "weak_password", err.Error())
		return
	}
	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "cannot hash the password")
		return
	}
	user, err := s.deps.Auth.CreateAdmin(ctx, req.Username, hash)
	if err != nil {
		writeError(w, http.StatusConflict, "setup_failed", err.Error())
		return
	}
	if s.deps.SetupTokenFile != "" {
		_ = os.Remove(s.deps.SetupTokenFile)
	}
	token, sess, err := s.deps.Auth.NewSession(ctx, user.ID, s.sessionTTL(), clientIP(r), r.UserAgent())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "cannot create a session")
		return
	}
	s.setSessionCookie(w, token, s.sessionTTL())
	s.deps.Audit.Log(ctx, user.Username, "auth.setup", "admin", "success", clientIP(r), nil)
	s.log.Info("initial administrator created", "username", user.Username)
	writeJSON(w, http.StatusCreated, map[string]any{
		"user": user, "csrf_token": sess.CSRFToken, "expires_at": sess.ExpiresAt.Unix(),
	})
}

func (s *Server) sessionTTL() time.Duration {
	hours := s.deps.Settings.GetInt(settings.SessionTTLHours)
	if hours <= 0 {
		hours = 24
	}
	return time.Duration(hours) * time.Hour
}

func (s *Server) secureCookies() bool {
	if s.deps.Config.SecureCookies {
		return true
	}
	return s.deps.Settings.GetBool(settings.SecureCookies)
}

func (s *Server) setSessionCookie(w http.ResponseWriter, token string, ttl time.Duration) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		Secure:   s.secureCookies(),
		SameSite: http.SameSiteLaxMode,
		Expires:  time.Now().Add(ttl),
		MaxAge:   int(ttl.Seconds()),
	})
}

func (s *Server) clearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   s.secureCookies(),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
		Expires:  time.Unix(0, 0),
	})
}

type loginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	users, err := s.deps.Auth.CountUsers(ctx)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "cannot read users")
		return
	}
	if users == 0 {
		writeError(w, http.StatusConflict, "setup_required", "initial setup is required")
		return
	}
	var req loginRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	ip := clientIP(r)
	key := ip + "|" + strings.ToLower(strings.TrimSpace(req.Username))
	if ok, wait := s.login.Allow(key); !ok {
		w.Header().Set("Retry-After", fmt.Sprint(int(wait.Seconds())))
		writeError(w, http.StatusTooManyRequests, "login_locked", "too many failed attempts; try again later")
		return
	}
	user, err := s.deps.Auth.GetByUsername(ctx, req.Username)
	if err != nil {
		auth.VerifyDummy(req.Password)
		s.login.Fail(key)
		s.deps.Audit.Log(ctx, req.Username, "auth.login", "admin", "failure", ip, nil)
		writeError(w, http.StatusUnauthorized, "invalid_credentials", "invalid username or password")
		return
	}
	ok, err := auth.VerifyPassword(user.PasswordHash, req.Password)
	if err != nil || !ok {
		s.login.Fail(key)
		s.deps.Audit.Log(ctx, user.Username, "auth.login", "admin", "failure", ip, nil)
		writeError(w, http.StatusUnauthorized, "invalid_credentials", "invalid username or password")
		return
	}
	s.login.Reset(key)
	token, sess, err := s.deps.Auth.NewSession(ctx, user.ID, s.sessionTTL(), ip, r.UserAgent())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "cannot create a session")
		return
	}
	s.setSessionCookie(w, token, s.sessionTTL())
	s.deps.Audit.Log(ctx, user.Username, "auth.login", "admin", "success", ip, nil)
	writeJSON(w, http.StatusOK, map[string]any{
		"user": user, "csrf_token": sess.CSRFToken, "expires_at": sess.ExpiresAt.Unix(),
	})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if c, err := r.Cookie(sessionCookie); err == nil {
		sess, serr := s.deps.Auth.GetSession(ctx, c.Value)
		if serr == nil {
			_ = s.deps.Auth.DeleteSession(ctx, sess.ID)
			if user, uerr := s.deps.Auth.GetByID(ctx, sess.UserID); uerr == nil {
				s.deps.Audit.Log(ctx, user.Username, "auth.logout", "admin", "success", clientIP(r), nil)
			}
		}
	}
	s.clearSessionCookie(w)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleSessionInfo(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	users, err := s.deps.Auth.CountUsers(ctx)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "cannot read users")
		return
	}
	if users == 0 {
		writeJSON(w, http.StatusOK, map[string]any{
			"authenticated": false, "setup_required": true,
			"instance_name": s.deps.Settings.Get(settings.InstanceName),
			"version":       version.Info().Version,
			"locale":        s.deps.Settings.Get(settings.UILocale),
			"theme":         s.deps.Settings.Get(settings.UITheme),
			"timezone":      s.deps.Settings.Get(settings.InstanceTimezone),
		})
		return
	}
	user, sess, ok := userFromContext(ctx)
	if !ok {
		writeJSON(w, http.StatusOK, map[string]any{
			"authenticated": false, "setup_required": false,
			"instance_name": s.deps.Settings.Get(settings.InstanceName),
			"version":       version.Info().Version,
			"locale":        s.deps.Settings.Get(settings.UILocale),
			"theme":         s.deps.Settings.Get(settings.UITheme),
			"timezone":      s.deps.Settings.Get(settings.InstanceTimezone),
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"authenticated":  true,
		"user":           user,
		"csrf_token":     sess.CSRFToken,
		"expires_at":     sess.ExpiresAt.Unix(),
		"setup_required": false,
		"instance_name":  s.deps.Settings.Get(settings.InstanceName),
		"version":        version.Info().Version,
		"locale":         s.deps.Settings.Get(settings.UILocale),
		"theme":          s.deps.Settings.Get(settings.UITheme),
		"timezone":       s.deps.Settings.Get(settings.InstanceTimezone),
	})
}

type changePasswordRequest struct {
	CurrentPassword string `json:"current_password"`
	NewPassword     string `json:"new_password"`
}

func (s *Server) handleChangePassword(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	user, sess, ok := userFromContext(ctx)
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthorized", "authentication required")
		return
	}
	var req changePasswordRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	verified, err := auth.VerifyPassword(user.PasswordHash, req.CurrentPassword)
	if err != nil || !verified {
		s.deps.Audit.Log(ctx, user.Username, "auth.password.change", "admin", "failure", clientIP(r), nil)
		writeError(w, http.StatusForbidden, "invalid_credentials", "current password is incorrect")
		return
	}
	if err := auth.ValidatePassword(req.NewPassword); err != nil {
		writeError(w, http.StatusBadRequest, "weak_password", err.Error())
		return
	}
	hash, err := auth.HashPassword(req.NewPassword)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "cannot hash the password")
		return
	}
	if err := s.deps.Auth.UpdatePassword(ctx, user.ID, hash, sess.ID); err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "cannot update the password")
		return
	}
	s.deps.Audit.Log(ctx, user.Username, "auth.password.change", "admin", "success", clientIP(r), nil)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
