package server

import (
	"fmt"
	"net/http"
	"regexp"
	"strings"

	"github.com/ashtik/ashtik-manager/internal/database"
	"github.com/go-chi/chi/v5"
)

var snmpToken = regexp.MustCompile(`^[A-Za-z0-9_@.!%+=:/,-]{1,128}$`)

func (s *Server) handleSNMP(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	d, err := s.deps.Devices.Get(r.Context(), id)
	if err != nil {
		s.writeDeviceError(w, err)
		return
	}
	if r.Method == "GET" {
		var version string
		err := s.deps.DB.QueryRowContext(r.Context(), "SELECT version FROM device_snmp WHERE device_id=?", id).Scan(&version)
		if err != nil && !database.IsNoRows(err) {
			writeError(w, 500, "snmp_read", "cannot read SNMP settings")
			return
		}
		state, last := s.deps.Poller.SNMPStatus(id)
		if version == "" {
			state = "disabled"
			last = 0
		} else if !d.MonitoringEnabled || d.HostKey == "" || d.HostKeyChangedAt != 0 || d.Status == "updating" || d.Status == "rebooting" {
			state = "paused"
		} else if state == "" {
			state = "pending"
		}
		writeJSON(w, 200, map[string]any{"version": version, "state": state, "last_success": last})
		return
	}
	var req struct{ Version, Community, Username, Auth, Privacy string }
	if !decodeJSON(w, r, &req) {
		return
	}
	var config string
	keepCommunity := req.Community == "" && (req.Version == "1" || req.Version == "2c")
	switch req.Version {
	case "":
	case "1", "2c":
		if req.Community == "" {
			req.Community = "public"
		}
		if !snmpToken.MatchString(req.Community) {
			writeError(w, 400, "snmp_community", "invalid SNMP community")
			return
		}
		config = fmt.Sprintf("defVersion %s\ndefCommunity %s\n", req.Version, req.Community)
	case "3":
		if !snmpToken.MatchString(req.Username) || !snmpToken.MatchString(req.Auth) || !snmpToken.MatchString(req.Privacy) || len(req.Auth) < 8 || len(req.Privacy) < 8 {
			writeError(w, 400, "snmp_credentials", "invalid SNMPv3 credentials (minimum passphrase length 8)")
			return
		}
		config = strings.Join([]string{"defVersion 3", "defSecurityLevel authPriv", "defSecurityName " + req.Username, "defAuthType SHA", "defPrivType AES", "defAuthPassphrase " + req.Auth, "defPrivPassphrase " + req.Privacy, ""}, "\n")
	default:
		writeError(w, 400, "snmp_version", "unknown SNMP version")
		return
	}
	if config == "" {
		_, err = s.deps.DB.ExecContext(r.Context(), "DELETE FROM device_snmp WHERE device_id=?", id)
	} else {
		var enc []byte
		enc, err = s.deps.Keyring.EncryptString(config)
		if err == nil {
			_, err = s.deps.DB.ExecContext(r.Context(), "INSERT INTO device_snmp(device_id,version,config_enc) VALUES(?,?,?) ON CONFLICT(device_id) DO UPDATE SET version=excluded.version,config_enc=excluded.config_enc WHERE NOT (? AND device_snmp.version=excluded.version)", id, req.Version, enc, keepCommunity)
		}
	}
	if err != nil {
		writeError(w, 500, "snmp_save", "cannot save SNMP settings")
		return
	}
	s.deps.Poller.RetrySNMP(id)
	writeJSON(w, 200, map[string]string{"version": req.Version})
}
