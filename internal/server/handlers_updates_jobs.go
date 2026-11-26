package server

import (
	"net/http"

	"github.com/ashtik/ashtik-manager/internal/jobs"
)

func (s *Server) handleUpdatesOverview(w http.ResponseWriter, r *http.Request) {
	overview, err := s.deps.Updates.Overview(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, overview)
}

func (s *Server) handleCheckAll(w http.ResponseWriter, r *http.Request) {
	queued, err := s.deps.Updates.CheckAll(r.Context(), metaFrom(r).Actor)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"queued": queued})
}

func (s *Server) handleQueuePause(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Reason string `json:"reason"`
	}
	if r.ContentLength != 0 && !decodeJSON(w, r, &req) {
		return
	}
	reason := req.Reason
	if reason == "" {
		reason = "paused by administrator"
	}
	if err := s.deps.Jobs.SetQueuePaused(r.Context(), true, reason); err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	s.deps.Audit.Log(r.Context(), metaFrom(r).Actor, "update.queue.pause", "fleet", "success", clientIP(r),
		map[string]string{"reason": reason})
	state, _ := s.deps.Jobs.QueueState(r.Context())
	writeJSON(w, http.StatusOK, state)
}

func (s *Server) handleQueueResume(w http.ResponseWriter, r *http.Request) {
	if err := s.deps.Jobs.SetQueuePaused(r.Context(), false, ""); err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	s.deps.Audit.Log(r.Context(), metaFrom(r).Actor, "update.queue.resume", "fleet", "success", clientIP(r), nil)
	state, _ := s.deps.Jobs.QueueState(r.Context())
	writeJSON(w, http.StatusOK, state)
}

func (s *Server) handleUpdatesHistory(w http.ResponseWriter, r *http.Request) {
	deviceID := r.URL.Query().Get("device_id")
	history, err := s.deps.Updates.History(r.Context(), deviceID, intQuery(r, "limit", 100))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": history})
}

func (s *Server) handleJobList(w http.ResponseWriter, r *http.Request) {
	page := intQuery(r, "page", 1)
	perPage := intQuery(r, "per_page", 50)
	if page < 1 {
		page = 1
	}
	if perPage < 1 || perPage > 200 {
		perPage = 50
	}
	items, total, err := s.deps.Jobs.List(r.Context(), jobs.ListFilter{
		DeviceID: r.URL.Query().Get("device_id"),
		Type:     r.URL.Query().Get("type"),
		Status:   r.URL.Query().Get("status"),
		Active:   boolQuery(r, "active"),
		Limit:    perPage,
		Offset:   (page - 1) * perPage,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "total": total, "page": page, "per_page": perPage})
}

func (s *Server) handleJobGet(w http.ResponseWriter, r *http.Request) {
	job, err := s.deps.Jobs.Get(r.Context(), rPathID(r))
	if err != nil {
		writeError(w, http.StatusNotFound, "job_not_found", "job not found")
		return
	}
	events, _ := s.deps.Jobs.Events(r.Context(), job.ID, 500)
	writeJSON(w, http.StatusOK, map[string]any{"job": job, "events": events})
}

func (s *Server) handleJobCancel(w http.ResponseWriter, r *http.Request) {
	id := rPathID(r)
	if err := s.deps.Jobs.Cancel(r.Context(), id); err != nil {
		writeError(w, http.StatusConflict, "cancel_failed", err.Error())
		return
	}
	s.deps.Audit.Log(r.Context(), metaFrom(r).Actor, "job.cancel", id, "success", clientIP(r), nil)
	job, _ := s.deps.Jobs.Get(r.Context(), id)
	writeJSON(w, http.StatusOK, job)
}

func (s *Server) handleJobAcknowledge(w http.ResponseWriter, r *http.Request) {
	id := rPathID(r)
	if err := s.deps.Jobs.Acknowledge(r.Context(), id); err != nil {
		writeError(w, http.StatusConflict, "acknowledge_failed", err.Error())
		return
	}
	s.deps.Audit.Log(r.Context(), metaFrom(r).Actor, "job.acknowledge", id, "success", clientIP(r), nil)
	job, _ := s.deps.Jobs.Get(r.Context(), id)
	writeJSON(w, http.StatusOK, job)
}
