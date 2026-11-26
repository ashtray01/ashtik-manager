package server

import (
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	"github.com/ashtik/ashtik-manager/internal/notifications"
)

func (s *Server) handleNotificationList(w http.ResponseWriter, r *http.Request) {
	page := intQuery(r, "page", 1)
	perPage := intQuery(r, "per_page", 50)
	if page < 1 {
		page = 1
	}
	if perPage < 1 || perPage > 200 {
		perPage = 50
	}
	f := notifications.ListFilter{
		Level: r.URL.Query().Get("level"), Type: r.URL.Query().Get("type"),
		DeviceID: r.URL.Query().Get("device_id"), Unread: boolQuery(r, "unread"),
		Limit: perPage, Offset: (page - 1) * perPage,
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
	items, total, err := s.deps.Notifications.List(r.Context(), f)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	unread, _ := s.deps.Notifications.UnreadCount(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{
		"items": items, "total": total, "unread": unread, "page": page, "per_page": perPage,
	})
}

func (s *Server) handleUnreadCount(w http.ResponseWriter, r *http.Request) {
	n, err := s.deps.Notifications.UnreadCount(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"unread": n})
}

func (s *Server) handleMarkRead(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "invalid_id", "invalid notification id")
		return
	}
	if err := s.deps.Notifications.MarkRead(r.Context(), id); err != nil {
		writeError(w, http.StatusNotFound, "notification_not_found", "notification not found")
		return
	}
	unread, _ := s.deps.Notifications.UnreadCount(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "unread": unread})
}

func (s *Server) handleMarkAllRead(w http.ResponseWriter, r *http.Request) {
	n, err := s.deps.Notifications.MarkAllRead(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"marked": n, "unread": 0})
}

func (s *Server) handleChannelList(w http.ResponseWriter, r *http.Request) {
	items, err := s.deps.Notifications.ListChannels(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleChannelCreate(w http.ResponseWriter, r *http.Request) {
	var in notifications.ChannelInput
	if !decodeJSON(w, r, &in) {
		return
	}
	ch, err := s.deps.Notifications.CreateChannel(r.Context(), in)
	if err != nil {
		writeError(w, http.StatusBadRequest, "channel_create_failed", err.Error())
		return
	}
	s.deps.Audit.Log(r.Context(), metaFrom(r).Actor, "notification.channel.create", ch.ID, "success", clientIP(r),
		map[string]string{"kind": ch.Kind, "name": ch.Name})
	writeJSON(w, http.StatusCreated, ch)
}

func (s *Server) handleChannelUpdate(w http.ResponseWriter, r *http.Request) {
	var in notifications.ChannelInput
	if !decodeJSON(w, r, &in) {
		return
	}
	ch, err := s.deps.Notifications.UpdateChannel(r.Context(), chi.URLParam(r, "id"), in)
	if err != nil {
		writeError(w, http.StatusBadRequest, "channel_update_failed", err.Error())
		return
	}
	s.deps.Audit.Log(r.Context(), metaFrom(r).Actor, "notification.channel.update", ch.ID, "success", clientIP(r),
		map[string]string{"kind": ch.Kind, "name": ch.Name})
	writeJSON(w, http.StatusOK, ch)
}

func (s *Server) handleChannelDelete(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if err := s.deps.Notifications.DeleteChannel(r.Context(), id); err != nil {
		writeError(w, http.StatusNotFound, "channel_not_found", "channel not found")
		return
	}
	s.deps.Audit.Log(r.Context(), metaFrom(r).Actor, "notification.channel.delete", id, "success", clientIP(r), nil)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleChannelTest(w http.ResponseWriter, r *http.Request) {
	var in notifications.ChannelInput
	if !decodeJSON(w, r, &in) {
		return
	}
	id := chi.URLParam(r, "id")
	ctx := r.Context()
	if err := s.deps.Notifications.TestChannel(ctx, id, in.Kind, in.Config); err != nil {
		s.deps.Audit.Log(ctx, metaFrom(r).Actor, "notification.channel.test", id, "failure", clientIP(r),
			map[string]string{"error": err.Error()})
		writeError(w, http.StatusBadGateway, "channel_test_failed", err.Error())
		return
	}
	s.deps.Audit.Log(ctx, metaFrom(r).Actor, "notification.channel.test", id, "success", clientIP(r), nil)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
