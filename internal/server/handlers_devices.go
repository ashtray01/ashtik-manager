package server

import (
	"context"
	"github.com/ashtik/ashtik-manager/internal/jobs"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/ashtik/ashtik-manager/internal/devices"
	"github.com/ashtik/ashtik-manager/internal/routeros"
)

func (s *Server) handleDeviceList(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	f := devices.Filter{
		Search: r.URL.Query().Get("search"),
		Status: r.URL.Query().Get("status"),
		Sort:   r.URL.Query().Get("sort"),
		Desc:   r.URL.Query().Get("dir") == "desc",
		Limit:  intQuery(r, "per_page", 100),
		Offset: (intQuery(r, "page", 1) - 1) * intQuery(r, "per_page", 100),
	}
	if groupRaw := r.URL.Query().Get("group_id"); groupRaw != "" {
		if id, err := parseInt64(groupRaw); err == nil && id > 0 {
			f.GroupID = &id
		}
	}
	if tagRaw := r.URL.Query().Get("tag_id"); tagRaw != "" {
		if id, err := parseInt64(tagRaw); err == nil && id > 0 {
			f.TagID = &id
		}
	}
	if crit := r.URL.Query().Get("critical"); crit == "true" || crit == "false" {
		v := crit == "true"
		f.Critical = &v
	}
	list, total, err := s.deps.Devices.List(ctx, f)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "cannot load devices")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items": s.buildRows(ctx, list), "total": total,
	})
}

func (s *Server) handleDeviceGet(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := chi.URLParam(r, "id")
	d, err := s.deps.Devices.Get(ctx, id)
	if err != nil {
		s.writeDeviceError(w, err)
		return
	}
	if r.URL.Query().Get("view") == "1" {
		s.deps.Poller.View(id)
	}
	info, _ := s.deps.Devices.GetInfo(ctx, id)
	ifaces, _ := s.deps.Devices.ListInterfaces(ctx, id)
	updateInfo, _ := s.deps.Updates.Info(ctx, d)
	resp := map[string]any{
		"device": d, "info": info, "interfaces": ifaces, "update": updateInfo,
	}
	if snap, ok := s.deps.Cache.Get(id); ok {
		resp["metrics"] = snap
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleDeviceCreate(w http.ResponseWriter, r *http.Request) {
	var in devices.Input
	if !decodeJSON(w, r, &in) {
		return
	}
	meta := metaFrom(r)
	d, err := s.deps.Devices.Create(r.Context(), in, meta)
	if err != nil {
		writeError(w, http.StatusBadRequest, "device_create_failed", err.Error())
		return
	}
	if d.MonitoringEnabled && d.HasPassword && d.HostKey != "" {
		s.triggerPoll(d.ID)
	}
	writeJSON(w, http.StatusCreated, d)
}

func (s *Server) handleDeviceUpdate(w http.ResponseWriter, r *http.Request) {
	var in devices.Input
	if !decodeJSON(w, r, &in) {
		return
	}
	d, err := s.deps.Devices.Update(r.Context(), chi.URLParam(r, "id"), in, metaFrom(r))
	if err != nil {
		writeError(w, http.StatusBadRequest, "device_update_failed", err.Error())
		return
	}
	if d.MonitoringEnabled && d.HasPassword && d.HostKey != "" {
		s.triggerPoll(d.ID)
	}
	writeJSON(w, http.StatusOK, d)
}

func (s *Server) handleDeviceDelete(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := chi.URLParam(r, "id")
	d, err := s.deps.Devices.Get(ctx, id)
	if err != nil {
		s.writeDeviceError(w, err)
		return
	}
	if err := s.deps.Backups.DeleteForDevice(ctx, id, metaFrom(r)); err != nil {
		writeError(w, http.StatusInternalServerError, "backup_cleanup_failed", err.Error())
		return
	}
	if err := s.deps.Devices.Delete(ctx, id, metaFrom(r)); err != nil {
		s.writeDeviceError(w, err)
		return
	}
	s.deps.Poller.Forget(id)
	s.deps.Audit.Log(ctx, metaFrom(r).Actor, "device.delete", id, "success", clientIP(r),
		map[string]string{"name": d.Name})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

type testConnectionRequest struct {
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Username string `json:"username"`
	Password string `json:"password"`
}

func (s *Server) handleTestConnection(w http.ResponseWriter, r *http.Request) {
	var req testConnectionRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	preview, err := s.deps.Devices.TestConnection(r.Context(), req.Host, req.Port, req.Username, req.Password)
	if err != nil {
		s.deps.Audit.Log(r.Context(), metaFrom(r).Actor, "device.test_connection", req.Host, "failure", clientIP(r),
			map[string]string{"error": "connection failed"})
		s.writeDeviceError(w, err)
		return
	}
	s.deps.Audit.Log(r.Context(), metaFrom(r).Actor, "device.test_connection", req.Host, "success", clientIP(r),
		map[string]string{"version": preview.Version, "fingerprint": preview.Fingerprint})
	writeJSON(w, http.StatusOK, preview)
}

func (s *Server) handleScanHostKey(w http.ResponseWriter, r *http.Request) {
	preview, err := s.deps.Devices.Scan(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		s.writeDeviceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, preview)
}

func (s *Server) handleApproveHostKey(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Fingerprint string `json:"fingerprint"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	ctx := r.Context()
	id := chi.URLParam(r, "id")
	if err := s.deps.Devices.ApproveHostKey(ctx, id, req.Fingerprint, metaFrom(r)); err != nil {
		s.writeDeviceError(w, err)
		return
	}
	s.deps.Audit.Log(ctx, metaFrom(r).Actor, "device.host_key.approve", id, "success", clientIP(r),
		map[string]string{"fingerprint": req.Fingerprint})
	s.triggerPoll(id)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleDevicePassword(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Password string `json:"password"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	ctx := r.Context()
	id := chi.URLParam(r, "id")
	if err := s.deps.Devices.SetPassword(ctx, id, req.Password, metaFrom(r)); err != nil {
		s.writeDeviceError(w, err)
		return
	}
	s.triggerPoll(id)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleDeviceRefresh(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	d, err := s.deps.Devices.Get(r.Context(), id)
	if err != nil {
		s.writeDeviceError(w, err)
		return
	}
	if err := s.deps.Devices.EnsureOperable(d); err != nil {
		s.writeDeviceError(w, err)
		return
	}
	s.deps.Audit.Log(r.Context(), metaFrom(r).Actor, "device.refresh", id, "success", clientIP(r), nil)
	s.triggerPoll(id)
	writeJSON(w, http.StatusAccepted, map[string]any{"status": "queued"})
}

func (s *Server) handleDeviceInterfaces(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	ifaces, err := s.deps.Devices.ListInterfaces(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "cannot load interfaces")
		return
	}
	available, _ := s.deps.Metrics.ProcessedInterfaces(r.Context(), id)
	writeJSON(w, http.StatusOK, map[string]any{"items": ifaces, "with_history": available})
}

func (s *Server) withDeviceClient(ctx context.Context, deviceID string, fn func(*routeros.Client) error) error {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	client, cleanup, err := s.deps.Devices.Dial(ctx, deviceID)
	if err != nil {
		return err
	}
	defer cleanup()
	return fn(client)
}

func (s *Server) handleDeviceIP(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var v4, v6 []routeros.IPAddress
	var routes, routes6 []routeros.Route
	err := s.withDeviceClient(r.Context(), id, func(c *routeros.Client) error {
		var err error
		if v4, err = c.Addresses(r.Context(), false); err != nil {
			return err
		}
		if v6, err = c.Addresses(r.Context(), true); err != nil {
			return err
		}
		if routes, err = c.Routes(r.Context(), false); err != nil {
			return err
		}
		if routes6, err = c.Routes(r.Context(), true); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		s.writeDeviceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ipv4": v4, "ipv6": v6, "routes": routes, "routes6": routes6,
	})
}

func (s *Server) handleDeviceDHCP(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var servers []routeros.DHCPServer
	var leases []routeros.DHCPLease
	err := s.withDeviceClient(r.Context(), id, func(c *routeros.Client) error {
		var err error
		if servers, err = c.DHCPServers(r.Context()); err != nil {
			return err
		}
		leases, err = c.DHCPLeases(r.Context())
		return err
	})
	if err != nil {
		s.writeDeviceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"servers": servers, "leases": leases})
}

func (s *Server) handleDeviceVPN(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var peers []routeros.VPNPeer
	err := s.withDeviceClient(r.Context(), id, func(c *routeros.Client) error {
		var err error
		peers, err = c.VPN(r.Context())
		return err
	})
	if err != nil {
		s.writeDeviceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": peers})
}

func (s *Server) handleDeviceLogs(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	limit := intQuery(r, "limit", 300)
	if limit <= 0 || limit > 500 {
		limit = 300
	}
	if r.URL.Query().Get("live") == "1" {
		var entries []routeros.LogEntry
		err := s.withDeviceClient(r.Context(), id, func(c *routeros.Client) error {
			var err error
			entries, err = c.Logs(r.Context())
			return err
		})
		if err != nil {
			s.writeDeviceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": entries, "source": "live"})
		return
	}
	entries := s.deps.Poller.Logs(id, limit)
	writeJSON(w, http.StatusOK, map[string]any{"items": entries, "source": "cache"})
}

func (s *Server) handleDeviceCheckUpdates(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	job, err := s.deps.Updates.CheckNow(r.Context(), id, metaFrom(r).Actor)
	if err != nil {
		writeError(w, http.StatusConflict, "check_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, job)
}

func (s *Server) handleDeviceInstallUpdate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		TargetVersion string `json:"target_version"`
		Confirm       bool   `json:"confirm"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if !req.Confirm {
		writeError(w, http.StatusBadRequest, "confirmation_required", "the update must be confirmed")
		return
	}
	id := chi.URLParam(r, "id")
	job, err := s.deps.Updates.InstallNow(r.Context(), id, req.TargetVersion, metaFrom(r).Actor, clientIP(r))
	if err != nil {
		writeError(w, http.StatusConflict, "install_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, job)
}

func (s *Server) handleRouterbootUpgrade(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Confirm bool `json:"confirm"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if !req.Confirm {
		writeError(w, http.StatusBadRequest, "confirmation_required", "the upgrade must be confirmed")
		return
	}
	id := chi.URLParam(r, "id")
	job, err := s.deps.Updates.RouterbootNow(r.Context(), id, metaFrom(r).Actor, clientIP(r))
	if err != nil {
		writeError(w, http.StatusConflict, "upgrade_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, job)
}

func (s *Server) handleDeviceReboot(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Confirm string `json:"confirm"`
		Version string `json:"rollback_version"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if (req.Version == "" && req.Confirm != "REBOOT") || (req.Version != "" && req.Confirm != "ROLLBACK") {
		writeError(w, http.StatusBadRequest, "confirmation_required", "type REBOOT to confirm")
		return
	}
	id := chi.URLParam(r, "id")
	var job jobs.Job
	var err error
	if req.Version != "" {
		job, err = s.deps.Updates.RollbackNow(r.Context(), id, metaFrom(r).Actor, clientIP(r), req.Version)
	} else {
		job, err = s.deps.Updates.RebootNow(r.Context(), id, metaFrom(r).Actor, clientIP(r))
	}
	if err != nil {
		writeError(w, http.StatusConflict, "reboot_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, job)
}

func (s *Server) handleDeviceUpdateInfo(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	d, err := s.deps.Devices.Get(r.Context(), id)
	if err != nil {
		s.writeDeviceError(w, err)
		return
	}
	info, err := s.deps.Updates.Info(r.Context(), d)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, info)
}

func (s *Server) handleDeviceUpdateHistory(w http.ResponseWriter, r *http.Request) {
	history, err := s.deps.Updates.History(r.Context(), chi.URLParam(r, "id"), intQuery(r, "limit", 50))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": history})
}

func (s *Server) handleDependenciesGet(w http.ResponseWriter, r *http.Request) {
	deps, err := s.deps.Devices.Dependencies(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": deps})
}

func (s *Server) handleDependenciesPut(w http.ResponseWriter, r *http.Request) {
	var req struct {
		DependsOn []string `json:"depends_on"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if err := s.deps.Devices.SetDependencies(r.Context(), chi.URLParam(r, "id"), req.DependsOn, metaFrom(r)); err != nil {
		writeError(w, http.StatusBadRequest, "dependencies_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// unused import guards
var _ = time.Now
