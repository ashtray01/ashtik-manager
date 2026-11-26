package server

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/ashtik/ashtik-manager/internal/audit"
	"github.com/ashtik/ashtik-manager/internal/devices"
	"github.com/ashtik/ashtik-manager/internal/monitoring"
	"github.com/ashtik/ashtik-manager/internal/routeros"
	"github.com/ashtik/ashtik-manager/internal/updates"
)

func metaFrom(r *http.Request) audit.Meta {
	actor := "system"
	if u, _, ok := userFromContext(r.Context()); ok {
		actor = u.Username
	}
	return audit.Meta{Actor: actor, IP: clientIP(r)}
}

type deviceRow struct {
	devices.Device
	Info      devices.Info           `json:"info"`
	Metrics   *monitoring.Snapshot   `json:"metrics,omitempty"`
	Candidate *updates.Candidate     `json:"candidate,omitempty"`
}

func (s *Server) buildRows(ctx context.Context, list []devices.Device) []deviceRow {
	cache := s.deps.Cache.All()
	rows := make([]deviceRow, 0, len(list))
	for _, d := range list {
		row := deviceRow{Device: d}
		if info, err := s.deps.Devices.GetInfo(ctx, d.ID); err == nil {
			row.Info = info
		}
		if snap, ok := cache[d.ID]; ok {
			c := snap
			row.Metrics = &c
		}
		if cand, err := s.deps.Updates.LatestCandidate(ctx, d.ID); err == nil {
			row.Candidate = cand
		}
		rows = append(rows, row)
	}
	return rows
}

func (s *Server) writeDeviceError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, devices.ErrNotFound):
		writeError(w, http.StatusNotFound, "device_not_found", "device not found")
	case errors.Is(err, devices.ErrNoCredentials):
		writeError(w, http.StatusConflict, "device_no_credentials", "the device has no SSH password")
	case errors.Is(err, devices.ErrHostKeyNotApproved):
		writeError(w, http.StatusConflict, "host_key_not_approved", "the SSH host key must be approved first")
	case errors.Is(err, devices.ErrHostKeyMismatch):
		writeError(w, http.StatusConflict, "host_key_changed", "the SSH host key does not match the approved key")
	case routeros.IsKind(err, routeros.KindHostKey):
		writeError(w, http.StatusConflict, "host_key_changed", "the SSH host key changed; approve the new fingerprint")
	case routeros.IsKind(err, routeros.KindAuth):
		writeError(w, http.StatusBadGateway, "device_auth_failed", "SSH authentication failed")
	case routeros.IsKind(err, routeros.KindTimeout):
		writeError(w, http.StatusGatewayTimeout, "device_timeout", "the device did not respond in time")
	case routeros.IsKind(err, routeros.KindUnsupported):
		writeError(w, http.StatusBadGateway, "device_unsupported", "the device does not support this operation")
	case routeros.IsKind(err, routeros.KindNetwork):
		writeError(w, http.StatusBadGateway, "device_unreachable", "cannot reach the device")
	default:
		writeError(w, http.StatusBadRequest, "device_error", err.Error())
	}
}

// triggerPoll starts an asynchronous poll after an administrative action.
func (s *Server) triggerPoll(deviceID string) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		_ = s.deps.Poller.PollNow(ctx, deviceID)
	}()
}

func windowRange(r *http.Request) (time.Time, time.Time, bool) {
	now := time.Now()
	rng := strings.TrimSpace(r.URL.Query().Get("range"))
	var from time.Time
	switch rng {
	case "", "1h":
		from = now.Add(-time.Hour)
	case "15m":
		from = now.Add(-15 * time.Minute)
	case "6h":
		from = now.Add(-6 * time.Hour)
	case "24h":
		from = now.Add(-24 * time.Hour)
	case "7d":
		from = now.Add(-7 * 24 * time.Hour)
	case "30d":
		from = now.Add(-30 * 24 * time.Hour)
	default:
		return time.Time{}, time.Time{}, false
	}
	if raw := r.URL.Query().Get("from"); raw != "" {
		if ts, err := parseInt64(raw); err == nil {
			from = time.Unix(ts, 0)
		}
	}
	to := now
	if raw := r.URL.Query().Get("to"); raw != "" {
		if ts, err := parseInt64(raw); err == nil {
			to = time.Unix(ts, 0)
		}
	}
	if to.Before(from) {
		from, to = to, from
	}
	return from, to, true
}

func parseInt64(s string) (int64, error) {
	return strconv.ParseInt(strings.TrimSpace(s), 10, 64)
}
