package server

import (
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/ashtik/ashtik-manager/internal/monitoring"
	"github.com/ashtik/ashtik-manager/internal/settings"
)

// handleDeviceMetrics serves downsampled history with explicit gaps.
func (s *Server) handleDeviceMetrics(w http.ResponseWriter, r *http.Request) {
	from, to, ok := windowRange(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_range", "range must be 15m, 1h, 6h, 24h, 7d or 30d")
		return
	}
	// Never return more than the configured retention.
	retention := s.deps.Settings.GetInt(settings.RetentionDays)
	if retention > 0 {
		oldest := time.Now().AddDate(0, 0, -retention)
		if from.Before(oldest) {
			from = oldest
		}
	}
	step := int64(intQuery(r, "step", 0))
	if step < 30 || step > 86400 {
		step = monitoring.ChooseStep(from, to, 400)
	}
	iface := strings.TrimSpace(r.URL.Query().Get("interface"))
	if len(iface) > 64 {
		writeError(w, http.StatusBadRequest, "invalid_interface", "interface name is too long")
		return
	}
	id := chi.URLParam(r, "id")
	series, err := s.deps.Metrics.Query(r.Context(), id, from, to, step, iface)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	available, _ := s.deps.Metrics.ProcessedInterfaces(r.Context(), id)
	writeJSON(w, http.StatusOK, map[string]any{
		"series": series, "available_interfaces": available,
	})
}
