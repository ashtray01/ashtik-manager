package server

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/ashtik/ashtik-manager/internal/backups"
	"github.com/ashtik/ashtik-manager/internal/jobs"
)

func (s *Server) handleBackupList(w http.ResponseWriter, r *http.Request) {
	deviceID := r.URL.Query().Get("device_id")
	page := intQuery(r, "page", 1)
	perPage := intQuery(r, "per_page", 50)
	if page < 1 {
		page = 1
	}
	if perPage < 1 || perPage > 200 {
		perPage = 50
	}
	items, total, err := s.deps.Backups.List(r.Context(), deviceID, perPage, (page-1)*perPage)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "total": total, "page": page, "per_page": perPage})
}

func (s *Server) handleBackupUsage(w http.ResponseWriter, r *http.Request) {
	total, count, err := s.deps.Backups.Usage(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	lastSuccess, err := s.deps.Backups.LastSuccess(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"total_bytes": total, "count": count, "last_success_at": lastSuccess,
	})
}

func (s *Server) handleBackupDownload(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	format := r.URL.Query().Get("format")
	path, mime, err := s.deps.Backups.FilePath(r.Context(), id, format)
	if err != nil {
		if err == backups.ErrNotFound {
			writeError(w, http.StatusNotFound, "backup_not_found", "backup not found")
			return
		}
		writeError(w, http.StatusBadRequest, "download_failed", err.Error())
		return
	}
	b, _ := s.deps.Backups.Get(r.Context(), id)
	name := "config.backup"
	if mime == "text/plain; charset=utf-8" {
		name = "config.rsc"
	}
	short := id
	if len(short) > 8 {
		short = short[:8]
	}
	filename := fmt.Sprintf("ashtik-%s-%s", short, name)
	w.Header().Set("Content-Type", mime)
	w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`"`)
	w.Header().Set("Cache-Control", "no-store")
	s.deps.Audit.Log(r.Context(), metaFrom(r).Actor, "backup.download", b.DeviceID, "success", clientIP(r),
		map[string]string{"backup_id": id, "format": name})
	http.ServeFile(w, r, path)
}

func (s *Server) handleBackupDelete(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	b, err := s.deps.Backups.Get(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusNotFound, "backup_not_found", "backup not found")
		return
	}
	if err := s.deps.Backups.Delete(r.Context(), id, metaFrom(r)); err != nil {
		writeError(w, http.StatusInternalServerError, "delete_failed", err.Error())
		return
	}
	s.deps.Audit.Log(r.Context(), metaFrom(r).Actor, "backup.delete", b.DeviceID, "success", clientIP(r),
		map[string]string{"backup_id": id})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

type restoreRequest struct {
	Confirm string `json:"confirm"`
	Reboot  bool   `json:"reboot"`
}

func (s *Server) handleBackupRestore(w http.ResponseWriter, r *http.Request) {
	var req restoreRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.Confirm) != "RESTORE" || !req.Reboot {
		writeError(w, http.StatusBadRequest, "confirmation_required",
			"type RESTORE and confirm the reboot to continue")
		return
	}
	id := chi.URLParam(r, "id")
	b, err := s.deps.Backups.Get(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusNotFound, "backup_not_found", "backup not found")
		return
	}
	d, err := s.deps.Devices.Get(r.Context(), b.DeviceID)
	if err != nil {
		writeError(w, http.StatusNotFound, "device_not_found", "device not found")
		return
	}
	actor := metaFrom(r).Actor
	job, err := s.deps.Jobs.Enqueue(r.Context(), jobs.NewJob{
		Type: jobs.TypeRestoreBackup, DeviceID: b.DeviceID, Initiator: actor, Priority: 50,
		Payload: map[string]any{
			"backup_id": id, "confirm": "RESTORE", "actor": actor,
		},
	})
	if err != nil {
		writeError(w, http.StatusConflict, "restore_failed", err.Error())
		return
	}
	s.deps.Audit.Log(r.Context(), actor, "backup.restore.request", d.ID, "success", clientIP(r),
		map[string]string{"backup_id": id, "job_id": job.ID})
	writeJSON(w, http.StatusAccepted, job)
}

func (s *Server) handleDeviceSnapshots(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	page := intQuery(r, "page", 1)
	perPage := intQuery(r, "per_page", 50)
	if page < 1 {
		page = 1
	}
	if perPage < 1 || perPage > 100 {
		perPage = 50
	}
	items, total, err := s.deps.Backups.ListSnapshots(r.Context(), id, perPage, (page-1)*perPage)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "total": total, "page": page, "per_page": perPage})
}

func (s *Server) handleSnapshotGet(w http.ResponseWriter, r *http.Request) {
	sn, err := s.deps.Backups.GetSnapshot(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusNotFound, "snapshot_not_found", "snapshot not found")
		return
	}
	writeJSON(w, http.StatusOK, sn)
}

func (s *Server) handleSnapshotDiff(w http.ResponseWriter, r *http.Request) {
	a := r.URL.Query().Get("a")
	b := r.URL.Query().Get("b")
	if a == "" || b == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "two snapshot ids are required")
		return
	}
	text, err := s.deps.Backups.DiffSnapshots(r.Context(), a, b)
	if err != nil {
		writeError(w, http.StatusBadRequest, "diff_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"diff": text, "lines": backups.DiffLinesJSON(text),
	})
}
