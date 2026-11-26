package devices

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/ashtik/ashtik-manager/internal/audit"
)

// Dependencies returns the devices that must stay healthy while this device is
// updated or rebooted.
func (s *Service) Dependencies(ctx context.Context, deviceID string) ([]Device, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT depends_on_id FROM device_dependencies
		WHERE device_id = ? ORDER BY depends_on_id`, deviceID)
	if err != nil {
		return nil, err
	}
	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	out := []Device{}
	for _, id := range ids {
		d, err := s.Get(ctx, id)
		if err != nil {
			continue
		}
		out = append(out, d)
	}
	return out, nil
}

// SetDependencies replaces the dependency list after validating existence and
// rejecting cycles.
func (s *Service) SetDependencies(ctx context.Context, deviceID string, dependsOn []string, meta audit.Meta) error {
	if _, err := s.Get(ctx, deviceID); err != nil {
		return err
	}
	seen := map[string]bool{}
	clean := []string{}
	for _, id := range dependsOn {
		if id == "" || id == deviceID || seen[id] {
			if id == deviceID {
				return fmt.Errorf("a device cannot depend on itself")
			}
			continue
		}
		seen[id] = true
		var exists int
		if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM devices WHERE id = ?`, id).Scan(&exists); err != nil {
			return err
		}
		if exists == 0 {
			return fmt.Errorf("device %s does not exist", id)
		}
		clean = append(clean, id)
	}

	// Load all edges (except the ones being replaced) to reject cycles.
	edges := map[string][]string{}
	rows, err := s.db.QueryContext(ctx, `SELECT device_id, depends_on_id FROM device_dependencies WHERE device_id <> ?`, deviceID)
	if err != nil {
		return err
	}
	for rows.Next() {
		var from, to string
		if err := rows.Scan(&from, &to); err != nil {
			rows.Close()
			return err
		}
		edges[from] = append(edges[from], to)
	}
	rows.Close()
	for _, dep := range clean {
		edges[deviceID] = append(edges[deviceID], dep)
	}
	if hasCycle(deviceID, edges) {
		return fmt.Errorf("dependency cycle detected")
	}

	if err := s.db.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM device_dependencies WHERE device_id = ?`, deviceID); err != nil {
			return err
		}
		for _, id := range clean {
			if _, err := tx.ExecContext(ctx, `INSERT INTO device_dependencies (device_id, depends_on_id) VALUES (?, ?)`,
				deviceID, id); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return err
	}
	s.audit.Log(ctx, meta.Actor, "device.dependencies.update", deviceID, "success", meta.IP,
		map[string]any{"count": len(clean)})
	return nil
}

func hasCycle(start string, edges map[string][]string) bool {
	visited := map[string]bool{}
	stack := map[string]bool{}
	var dfs func(string) bool
	dfs = func(node string) bool {
		if stack[node] {
			return true
		}
		if visited[node] {
			return false
		}
		visited[node] = true
		stack[node] = true
		for _, next := range edges[node] {
			if dfs(next) {
				return true
			}
		}
		stack[node] = false
		return false
	}
	return dfs(start)
}

var _ = time.Now
