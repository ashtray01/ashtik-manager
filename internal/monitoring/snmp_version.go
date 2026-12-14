package monitoring

import (
	"context"
	"database/sql"
	"strings"

	"github.com/ashtik/ashtik-manager/internal/database"
	"github.com/ashtik/ashtik-manager/internal/events"
	"github.com/ashtik/ashtik-manager/internal/routeros"
)

// mtxrLicVersion describes RouterOS, not the RouterBOOT firmware.
const routerOSVersionOID = ".1.3.6.1.4.1.14988.1.1.4.4.0"

func parseSNMPVersion(raw string) string {
	fields := strings.Fields(strings.Trim(strings.TrimSpace(raw), `"`))
	if len(fields) == 0 {
		return ""
	}
	token := fields[0]
	if strings.Contains(token, "(") || len(token) > 32 {
		return ""
	}
	v, err := routeros.ParseVersion(token)
	if err != nil || v.Major < 1 {
		return ""
	}
	return token
}

func (p *Poller) recordSNMPVersion(ctx context.Context, id, raw string) {
	version := parseSNMPVersion(raw)
	if version == "" {
		return
	}
	changed, err := p.deps.Store.syncRouterOS(ctx, id, version)
	if err != nil {
		p.deps.Logger.Warn("store SNMP RouterOS version", "device", id, "error", err)
	} else if changed {
		p.deps.Events.Publish(events.TopicUpdate, map[string]any{"device_id": id, "version": version})
	}
}

// Keep the SSH inventory and its timestamp intact. Reconcile outstanding
// updates in the same transaction so the UI cannot offer an installed build.
func (s *Store) syncRouterOS(ctx context.Context, id, version string) (bool, error) {
	changed := false
	err := s.db.Tx(ctx, func(tx *sql.Tx) error {
		var old string
		err := tx.QueryRowContext(ctx, "SELECT ros_version FROM device_info WHERE device_id=?", id).Scan(&old)
		if err != nil && !database.IsNoRows(err) {
			return err
		}
		if cmp, e := routeros.CompareVersions(old, version); e == nil && cmp == 0 {
			version = old // Keep the channel suffix reported by SSH.
		} else {
			_, err = tx.ExecContext(ctx, `INSERT INTO device_info(device_id,ros_version) VALUES(?,?)
 ON CONFLICT(device_id) DO UPDATE SET ros_version=excluded.ros_version`, id, version)
			if err != nil {
				return err
			}
			changed = true
		}
		rows, err := tx.QueryContext(ctx, "SELECT version,installed_version FROM update_candidates WHERE device_id=?", id)
		if err != nil {
			return err
		}
		defer rows.Close()
		var obsolete []string
		refresh := false
		for rows.Next() {
			var target, installed string
			if err := rows.Scan(&target, &installed); err != nil {
				return err
			}
			cmp, e := routeros.CompareVersions(target, version)
			if e != nil {
				continue
			}
			if cmp <= 0 {
				obsolete = append(obsolete, target)
			} else if diff, err := routeros.CompareVersions(installed, version); err != nil || diff != 0 {
				refresh = true
			}
		}
		if err := rows.Err(); err != nil {
			return err
		}
		for _, target := range obsolete {
			if _, err := tx.ExecContext(ctx, "DELETE FROM update_candidates WHERE device_id=? AND version=?", id, target); err != nil {
				return err
			}
			changed = true
		}
		if refresh {
			_, err = tx.ExecContext(ctx, "UPDATE update_candidates SET installed_version=? WHERE device_id=?", version, id)
			changed = true
		}
		return err
	})
	return changed, err
}
