package server

import (
	"net/http"
	"sort"
	"time"

	"github.com/ashtik/ashtik-manager/internal/devices"
	"github.com/ashtik/ashtik-manager/internal/notifications"
	"github.com/ashtik/ashtik-manager/internal/routeros"
	"github.com/ashtik/ashtik-manager/internal/settings"
)

func (s *Server) handleDashboard(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	list, err := s.deps.Devices.All(ctx)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "cannot load devices")
		return
	}
	rows := s.buildRows(ctx, list)
	counts := map[string]int{
		"devices": len(list),
	}
	for _, row := range rows {
		switch row.Status {
		case devices.StatusOnline:
			counts["online"]++
		case devices.StatusOffline:
			counts["offline"]++
		case devices.StatusDegraded:
			counts["degraded"]++
		case devices.StatusAuthFailed:
			counts["auth_failed"]++
		case devices.StatusHostKeyChanged:
			counts["host_key_changed"]++
		case devices.StatusMonitoringDisabled:
			counts["monitoring_disabled"]++
		}
		if row.Candidate != nil {
			counts["updates_available"]++
		}
		if row.Info.Routerboard && row.Info.RouterbootUpgrade != "" &&
			!routerosVersionEqual(row.Info.RouterbootCurrent, row.Info.RouterbootUpgrade) {
			counts["routerboot_available"]++
		}
	}
	counts["errors"] = counts["auth_failed"] + counts["host_key_changed"] + counts["degraded"]
	activeJobs, _ := s.deps.Jobs.ActiveJobs(ctx)
	counts["active_jobs"] = activeJobs

	queue, _ := s.deps.Jobs.Queue(ctx)
	state, _ := s.deps.Jobs.QueueState(ctx)

	recent, _, _ := s.deps.Notifications.List(ctx, notifications.ListFilter{Limit: 12})
	usage, backupCount, _ := s.deps.Backups.Usage(ctx)
	var lastBackup int64
	_ = s.deps.DB.QueryRowContext(ctx, `SELECT COALESCE(MAX(created_at),0) FROM backups WHERE result='success'`).Scan(&lastBackup)

	type upcoming struct {
		DeviceID string `json:"device_id"`
		Name     string `json:"device_name"`
		Version  string `json:"version"`
		At       int64  `json:"at"`
		JobID    string `json:"job_id,omitempty"`
	}
	ups := []upcoming{}
	for _, j := range queue {
		v, _ := j.Payload["target_version"].(string)
		ups = append(ups, upcoming{DeviceID: j.DeviceID, Name: j.DeviceName, Version: v, At: j.ScheduledAt, JobID: j.ID})
	}
	sort.Slice(ups, func(i, j int) bool { return ups[i].At < ups[j].At })
	if len(ups) > 10 {
		ups = ups[:10]
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"counts":        counts,
		"devices":       rows,
		"recent_events": recent,
		"queue":         map[string]any{"items": queue, "state": state},
		"backups": map[string]any{
			"total_bytes": usage, "count": backupCount, "last_created_at": lastBackup,
		},
		"upcoming":       ups,
		"icmp_available": s.deps.Poller.ICMPAvailable(),
		"timezone":       s.deps.Settings.Get(settings.InstanceTimezone),
		"server_time":    time.Now().Unix(),
	})
}

func routerosVersionEqual(a, b string) bool {
	if a == b {
		return true
	}
	cmp, err := routeros.CompareVersions(a, b)
	return err == nil && cmp == 0
}
