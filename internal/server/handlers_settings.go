package server

import (
	"encoding/json"
	"net/http"
	"os"
	"time"

	"github.com/ashtik/ashtik-manager/internal/audit"
	"github.com/ashtik/ashtik-manager/internal/settings"
	"github.com/ashtik/ashtik-manager/internal/version"
)

func (s *Server) handleSettingsGet(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"values":   s.deps.Settings.All(),
		"defaults": settings.Defaults(),
		"timezone": timezoneName(s),
		"version":  version.Info(),
	})
}

func (s *Server) handleSettingsPut(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Values map[string]string `json:"values"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if len(req.Values) == 0 {
		writeError(w, http.StatusBadRequest, "invalid_request", "no settings provided")
		return
	}
	if err := s.deps.Settings.SetMany(r.Context(), req.Values); err != nil {
		writeError(w, http.StatusBadRequest, "settings_invalid", err.Error())
		return
	}
	keys := make([]string, 0, len(req.Values))
	for k := range req.Values {
		keys = append(keys, k)
	}
	s.deps.Audit.Log(r.Context(), metaFrom(r).Actor, "settings.update", "settings", "success", clientIP(r),
		map[string]any{"keys": keys})
	s.EventsTopic("settings", map[string]any{"changed": keys})
	writeJSON(w, http.StatusOK, map[string]any{"values": s.deps.Settings.All()})
}

func (s *Server) handleSettingsExport(w http.ResponseWriter, r *http.Request) {
	export := map[string]any{
		"app":         "ashtik-manager",
		"version":     version.Info().Version,
		"exported_at": time.Now().UTC().Format(time.RFC3339),
		"values":      s.deps.Settings.Export(),
	}
	s.deps.Audit.Log(r.Context(), metaFrom(r).Actor, "settings.export", "settings", "success", clientIP(r), nil)
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="ashtik-settings.json"`)
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(export)
}

func (s *Server) handleSettingsImport(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Values map[string]string `json:"values"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	applied, skipped, err := s.deps.Settings.Import(r.Context(), req.Values)
	if err != nil {
		writeError(w, http.StatusBadRequest, "settings_import_failed", err.Error())
		return
	}
	s.deps.Audit.Log(r.Context(), metaFrom(r).Actor, "settings.import", "settings", "success", clientIP(r),
		map[string]any{"applied": applied, "skipped": skipped})
	writeJSON(w, http.StatusOK, map[string]any{
		"applied": applied, "skipped": skipped, "values": s.deps.Settings.All(),
	})
}

func (s *Server) handleSystemInfo(w http.ResponseWriter, r *http.Request) {
	queue, _ := s.deps.Jobs.QueueState(r.Context())
	active, _ := s.deps.Jobs.ActiveJobs(r.Context())
	usage, backupCount, _ := s.deps.Backups.Usage(r.Context())
	sessions := struct {
		TTLHours string `json:"ttl_hours"`
		Secure   bool   `json:"secure_cookies"`
	}{
		TTLHours: s.deps.Settings.Get(settings.SessionTTLHours),
		Secure:   s.secureCookies(),
	}
	host, _ := os.Hostname()
	writeJSON(w, http.StatusOK, map[string]any{
		"version":                   version.Info(),
		"hostname":                  host,
		"started_at":                s.startedAt.Unix(),
		"uptime_seconds":            int64(time.Since(s.startedAt).Seconds()),
		"timezone":                  timezoneName(s),
		"database":                  s.deps.DB.Stats(),
		"backups":                   map[string]any{"total_bytes": usage, "count": backupCount},
		"icmp_available":            s.deps.Poller.ICMPAvailable(),
		"queue":                     queue,
		"active_jobs":               active,
		"sessions":                  sessions,
		"session_cookies_http_only": true,
		"setup_completed":           true,
		"listen_addr":               s.deps.Config.Addr,
		"paths": map[string]any{
			"data": s.deps.Config.DataDir, "backups": s.deps.Config.BackupsDir,
		},
	})
}

func (s *Server) handleAudit(w http.ResponseWriter, r *http.Request) {
	page := intQuery(r, "page", 1)
	perPage := intQuery(r, "per_page", 100)
	if page < 1 {
		page = 1
	}
	if perPage < 1 || perPage > 500 {
		perPage = 100
	}
	f := audit.Filter{
		Action: r.URL.Query().Get("action"),
		Result: r.URL.Query().Get("result"),
		Search: r.URL.Query().Get("search"),
		Limit:  perPage, Offset: (page - 1) * perPage,
	}
	if raw := r.URL.Query().Get("from"); raw != "" {
		if ts, err := parseInt64(raw); err == nil {
			f.From = ts
		}
	}
	if raw := r.URL.Query().Get("to"); raw != "" {
		if ts, err := parseInt64(raw); err == nil {
			f.To = ts
		}
	}
	items, total, err := s.deps.Audit.List(r.Context(), f)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "total": total, "page": page, "per_page": perPage})
}
