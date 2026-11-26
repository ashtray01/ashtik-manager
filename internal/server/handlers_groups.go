package server

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/ashtik/ashtik-manager/internal/devices"
	"github.com/ashtik/ashtik-manager/internal/jobs"
)

func (s *Server) handleGroupsList(w http.ResponseWriter, r *http.Request) {
	groups, err := s.deps.Devices.ListGroups(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": groups})
}

type groupRequest struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Color       string `json:"color"`
}

func (s *Server) handleGroupCreate(w http.ResponseWriter, r *http.Request) {
	var req groupRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	g, err := s.deps.Devices.CreateGroup(r.Context(), req.Name, req.Description, req.Color, metaFrom(r))
	if err != nil {
		writeError(w, http.StatusBadRequest, "group_create_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, g)
}

func (s *Server) handleGroupUpdate(w http.ResponseWriter, r *http.Request) {
	id, ok := stringID(r, "id")
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_id", "invalid group id")
		return
	}
	var req groupRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if err := s.deps.Devices.UpdateGroup(r.Context(), id, req.Name, req.Description, req.Color, metaFrom(r)); err != nil {
		writeError(w, http.StatusBadRequest, "group_update_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleGroupDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := stringID(r, "id")
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_id", "invalid group id")
		return
	}
	if err := s.deps.Devices.DeleteGroup(r.Context(), id, metaFrom(r)); err != nil {
		writeError(w, http.StatusBadRequest, "group_delete_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleTagsList(w http.ResponseWriter, r *http.Request) {
	tags, err := s.deps.Devices.ListTags(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": tags})
}

type tagRequest struct {
	Name  string `json:"name"`
	Color string `json:"color"`
}

func (s *Server) handleTagCreate(w http.ResponseWriter, r *http.Request) {
	var req tagRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	t, err := s.deps.Devices.CreateTag(r.Context(), req.Name, req.Color, metaFrom(r))
	if err != nil {
		writeError(w, http.StatusBadRequest, "tag_create_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, t)
}

func (s *Server) handleTagUpdate(w http.ResponseWriter, r *http.Request) {
	id, ok := stringID(r, "id")
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_id", "invalid tag id")
		return
	}
	var req tagRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if err := s.deps.Devices.UpdateTag(r.Context(), id, req.Name, req.Color, metaFrom(r)); err != nil {
		writeError(w, http.StatusBadRequest, "tag_update_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleTagDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := stringID(r, "id")
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_id", "invalid tag id")
		return
	}
	if err := s.deps.Devices.DeleteTag(r.Context(), id, metaFrom(r)); err != nil {
		writeError(w, http.StatusBadRequest, "tag_delete_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleCSVTemplate(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="ashtik-devices-template.csv"`)
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte(devices.CSVTemplates()))
}

type csvRequest struct {
	CSV string `json:"csv"`
}

func (s *Server) handleCSVPreview(w http.ResponseWriter, r *http.Request) {
	var req csvRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	rows, err := s.deps.Devices.PreviewCSV(r.Context(), []byte(req.CSV))
	valid := 0
	duplicates := 0
	for _, row := range rows {
		if row.Valid {
			valid++
		}
		if row.Duplicate {
			duplicates++
		}
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, "csv_invalid", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items": rows, "total": len(rows), "valid": valid, "duplicates": duplicates,
	})
}

type csvImportRequest struct {
	CSV          string  `json:"csv"`
	Selected     []int   `json:"selected"`
	Password     string  `json:"password"`
	CreateGroups bool    `json:"create_groups"`
	CreateTags   bool    `json:"create_tags"`
}

func (s *Server) handleCSVImport(w http.ResponseWriter, r *http.Request) {
	var req csvImportRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	result, err := s.deps.Devices.ImportCSV(r.Context(), []byte(req.CSV), devices.ImportOptions{
		Selected: req.Selected, Password: req.Password,
		CreateGroups: req.CreateGroups, CreateTags: req.CreateTags,
	}, metaFrom(r))
	if err != nil {
		writeError(w, http.StatusBadRequest, "csv_import_failed", err.Error())
		return
	}
	for _, d := range result.Devices {
		if d.HostKey != "" && d.HasPassword {
			s.triggerPoll(d.ID)
		}
	}
	writeJSON(w, http.StatusOK, result)
}

// handleBackupCreate enqueues a manual backup job.
func (s *Server) handleBackupCreate(w http.ResponseWriter, r *http.Request) {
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
	job, err := s.deps.Jobs.Enqueue(r.Context(), jobs.NewJob{
		Type: jobs.TypeCreateBackup, DeviceID: id, Initiator: metaFrom(r).Actor,
		Priority: 200, Payload: map[string]any{"reason": "manual", "actor": metaFrom(r).Actor},
	})
	if err != nil {
		writeError(w, http.StatusConflict, "backup_enqueue_failed", err.Error())
		return
	}
	s.deps.Audit.Log(r.Context(), metaFrom(r).Actor, "backup.request", id, "success", clientIP(r),
		map[string]string{"job_id": job.ID})
	writeJSON(w, http.StatusAccepted, job)
}

// preflightRestore is a small helper used by the restore handler.
func (s *Server) restoreDeviceLabel(name, host string) string {
	if strings.TrimSpace(name) == "" {
		return host
	}
	return fmt.Sprintf("%s (%s)", name, host)
}
