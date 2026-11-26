package server

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/ashtik/ashtik-manager/internal/auth"
	"github.com/ashtik/ashtik-manager/internal/settings"
)

type ctxKey string

const (
	ctxUser    ctxKey = "user"
	ctxSession ctxKey = "session"
)

func userFromContext(ctx context.Context) (auth.User, auth.Session, bool) {
	u, okU := ctx.Value(ctxUser).(auth.User)
	s, okS := ctx.Value(ctxSession).(auth.Session)
	return u, s, okU && okS
}

// recoverer converts panics into a structured 500 response.
func (s *Server) recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				s.log.Error("panic in http handler", "panic", rec, "path", r.URL.Path, "stack", string(debug.Stack()))
				writeError(w, http.StatusInternalServerError, "internal_error", "internal server error")
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// requestLogger logs API requests. WebSocket upgrades are logged once; the
// underlying chi wrapper keeps Hijacker support for the upgrade itself.
func (s *Server) requestLogger(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" {
			next.ServeHTTP(w, r)
			return
		}
		ww := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
		start := time.Now()
		next.ServeHTTP(ww, r)
		level := "debug"
		if ww.Status() >= 500 {
			level = "error"
		} else if ww.Status() >= 400 {
			level = "warn"
		}
		s.logMessage(level, "http request", "method", r.Method, "path", r.URL.Path,
			"status", ww.Status(), "duration_ms", time.Since(start).Milliseconds(),
			"ip", clientIP(r))
	})
}

func (s *Server) logMessage(level, msg string, args ...any) {
	switch level {
	case "error":
		s.log.Error(msg, args...)
	case "warn":
		s.log.Warn(msg, args...)
	case "info":
		s.log.Info(msg, args...)
	default:
		s.log.Debug(msg, args...)
	}
}

func (s *Server) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Permissions-Policy", "geolocation=(), microphone=(), camera=()")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		h.Set("Content-Security-Policy",
			"default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; "+
				"img-src 'self' data: blob:; font-src 'self' data:; connect-src 'self'; "+
				"object-src 'none'; base-uri 'self'; form-action 'self'; frame-ancestors 'none'")
		if s.secureCookies() || r.TLS != nil {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		if strings.HasPrefix(r.URL.Path, "/api/") {
			h.Set("Cache-Control", "no-store")
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) bodyLimit(limit int64) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Body != nil {
				r.Body = http.MaxBytesReader(w, r.Body, limit)
			}
			next.ServeHTTP(w, r)
		})
	}
}

func isMutating(method string) bool {
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	}
	return false
}

// originGuard blocks cross-site state-changing requests, including requests
// that omit the CSRF header. Same-origin requests and non-browser clients
// (which send no Origin) are allowed.
func (s *Server) originGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isMutating(r.Method) {
			next.ServeHTTP(w, r)
			return
		}
		if r.Header.Get("Sec-Fetch-Site") == "cross-site" {
			writeError(w, http.StatusForbidden, "cross_origin_blocked", "cross-site request blocked")
			return
		}
		if !s.originAllowed(r) {
			writeError(w, http.StatusForbidden, "cross_origin_blocked", "cross-origin request blocked")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) originAllowed(r *http.Request) bool {
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" {
		return false
	}
	if base := strings.TrimRight(s.deps.Config.BaseURL, "/"); base != "" {
		b, err := url.Parse(base)
		if err != nil {
			return false
		}
		return strings.EqualFold(u.Scheme, b.Scheme) && strings.EqualFold(u.Host, b.Host)
	}
	return strings.EqualFold(u.Host, r.Host)
}

// rateLimit applies a generous per-IP budget to the whole API. Authentication
// attempts have their own stricter limiter in the login handler.
func (s *Server) rateLimit(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" {
			next.ServeHTTP(w, r)
			return
		}
		if !s.limiter.Allow(clientIP(r)) {
			writeError(w, http.StatusTooManyRequests, "rate_limited", "too many requests")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) publicAPI(path string) bool {
	switch path {
	case "/api/setup/status", "/api/setup", "/api/auth/login",
		"/api/auth/logout", "/api/auth/session":
		return true
	}
	return false
}

// apiAuth authenticates session cookies for all API routes except the setup and
// login allowlist. Until setup is complete only those routes are available.
func (s *Server) apiAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		users, err := s.deps.Auth.CountUsers(ctx)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "internal_error", "cannot read users")
			return
		}
		public := s.publicAPI(r.URL.Path)
		if users == 0 {
			if public {
				next.ServeHTTP(w, r)
				return
			}
			writeError(w, http.StatusPreconditionRequired, "setup_required", "initial setup is required")
			return
		}
		if public {
			// Still attach a session if present, so /auth/session can answer.
			if c, err := r.Cookie(sessionCookie); err == nil {
				if sess, serr := s.deps.Auth.GetSession(ctx, c.Value); serr == nil {
					if user, uerr := s.deps.Auth.GetByID(ctx, sess.UserID); uerr == nil {
						ctx = context.WithValue(ctx, ctxUser, user)
						ctx = context.WithValue(ctx, ctxSession, sess)
						r = r.WithContext(ctx)
					}
				}
			}
			next.ServeHTTP(w, r)
			return
		}
		c, err := r.Cookie(sessionCookie)
		if err != nil {
			writeError(w, http.StatusUnauthorized, "unauthorized", "authentication required")
			return
		}
		sess, err := s.deps.Auth.GetSession(ctx, c.Value)
		if err != nil {
			s.clearSessionCookie(w)
			writeError(w, http.StatusUnauthorized, "unauthorized", "session expired")
			return
		}
		user, err := s.deps.Auth.GetByID(ctx, sess.UserID)
		if err != nil {
			writeError(w, http.StatusUnauthorized, "unauthorized", "session user not found")
			return
		}
		ctx = context.WithValue(ctx, ctxUser, user)
		ctx = context.WithValue(ctx, ctxSession, sess)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// csrfGuard requires the session-bound CSRF token on mutating authenticated
// requests. Public endpoints (login/setup/logout) are exempt and rely on the
// origin guard instead.
func (s *Server) csrfGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isMutating(r.Method) || s.publicAPI(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		_, sess, ok := userFromContext(r.Context())
		if !ok {
			writeError(w, http.StatusUnauthorized, "unauthorized", "authentication required")
			return
		}
		token := r.Header.Get("X-CSRF-Token")
		if subtle.ConstantTimeCompare([]byte(token), []byte(sess.CSRFToken)) != 1 {
			writeError(w, http.StatusForbidden, "csrf_failed", "missing or invalid CSRF token")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// ipLimiter is a fixed-window limiter per client address.
type ipLimiter struct {
	mu      sync.Mutex
	window  time.Duration
	limit   int
	entries map[string]*ipEntry
}

type ipEntry struct {
	count int
	reset time.Time
}

func newIPLimiter(limit int, window time.Duration) *ipLimiter {
	return &ipLimiter{limit: limit, window: window, entries: map[string]*ipEntry{}}
}

func (l *ipLimiter) Allow(ip string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	e := l.entries[ip]
	if e == nil || now.After(e.reset) {
		l.entries[ip] = &ipEntry{count: 1, reset: now.Add(l.window)}
		if len(l.entries) > 10000 {
			for k, v := range l.entries {
				if now.After(v.reset) {
					delete(l.entries, k)
				}
			}
		}
		return true
	}
	e.count++
	return e.count <= l.limit
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	_ = enc.Encode(v)
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]any{"error": map[string]any{"code": code, "message": message}})
}

func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	if r.Body == nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "request body is required")
		return false
	}
	ct := r.Header.Get("Content-Type")
	if ct != "" && !strings.Contains(strings.ToLower(ct), "application/json") {
		writeError(w, http.StatusUnsupportedMediaType, "unsupported_media_type", "content type must be application/json")
		return false
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<20))
	if err := dec.Decode(dst); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeError(w, http.StatusRequestEntityTooLarge, "request_too_large", "request body is too large")
			return false
		}
		writeError(w, http.StatusBadRequest, "invalid_json", "invalid JSON body")
		return false
	}
	return true
}

func stringID(r *http.Request, name string) (int64, bool) {
	raw := chi.URLParam(r, name)
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 {
		return 0, false
	}
	return id, true
}

func intQuery(r *http.Request, name string, def int) int {
	raw := r.URL.Query().Get(name)
	if raw == "" {
		return def
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return def
	}
	return n
}

func boolQuery(r *http.Request, name string) bool {
	v := strings.ToLower(r.URL.Query().Get(name))
	return v == "1" || v == "true" || v == "yes"
}

func timezoneName(s *Server) string {
	return s.deps.Settings.Get(settings.InstanceTimezone)
}
