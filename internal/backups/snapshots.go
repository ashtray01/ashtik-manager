package backups

import (
	"context"
	"fmt"
	"strings"

	"github.com/ashtik/ashtik-manager/internal/database"
)

// ListSnapshots returns configuration snapshots without their content.
func (s *Service) ListSnapshots(ctx context.Context, deviceID string, limit, offset int) ([]Snapshot, int, error) {
	where := "cs.device_id = ?"
	args := []any{deviceID}
	var total int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM config_snapshots cs WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	rows, err := s.db.QueryContext(ctx, `SELECT cs.id, cs.device_id, cs.backup_id, cs.size, cs.sha256,
		cs.reason, cs.created_at FROM config_snapshots cs
		WHERE `+where+` ORDER BY cs.created_at DESC LIMIT ? OFFSET ?`, append(args, limit, offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []Snapshot{}
	for rows.Next() {
		var sn Snapshot
		if err := rows.Scan(&sn.ID, &sn.DeviceID, &sn.BackupID, &sn.Size, &sn.SHA256, &sn.Reason, &sn.CreatedAt); err != nil {
			return nil, 0, err
		}
		out = append(out, sn)
	}
	return out, total, rows.Err()
}

// GetSnapshot returns a snapshot including its content.
func (s *Service) GetSnapshot(ctx context.Context, id string) (Snapshot, error) {
	var sn Snapshot
	err := s.db.QueryRowContext(ctx, `SELECT id, device_id, backup_id, size, sha256, reason, created_at, content
		FROM config_snapshots WHERE id = ?`, id).
		Scan(&sn.ID, &sn.DeviceID, &sn.BackupID, &sn.Size, &sn.SHA256, &sn.Reason, &sn.CreatedAt, &sn.Content)
	if database.IsNoRows(err) {
		return Snapshot{}, ErrNotFound
	}
	return sn, err
}

// DiffSnapshots returns a unified diff between two snapshots of the same device.
func (s *Service) DiffSnapshots(ctx context.Context, idA, idB string) (string, error) {
	a, err := s.GetSnapshot(ctx, idA)
	if err != nil {
		return "", err
	}
	b, err := s.GetSnapshot(ctx, idB)
	if err != nil {
		return "", err
	}
	if a.DeviceID != b.DeviceID {
		return "", fmt.Errorf("cannot compare snapshots of different devices")
	}
	nameA := fmt.Sprintf("%s (%s)", idA[:8], formatTime(a.CreatedAt))
	nameB := fmt.Sprintf("%s (%s)", idB[:8], formatTime(b.CreatedAt))
	return UnifiedDiff(nameA, nameB, NormalizeExport(a.Content), NormalizeExport(b.Content), 3), nil
}

// NormalizeExport removes only the dynamic header lines RouterOS writes at the
// beginning of an export (date, RouterOS version in the comment, software id).
// Nothing else is normalised: firewall rule order and all other lines are kept
// exactly as exported.
func NormalizeExport(content string) string {
	content = strings.ReplaceAll(content, "\r\n", "\n")
	lines := strings.Split(content, "\n")
	start := 0
	for start < len(lines) && start < 10 {
		line := strings.TrimSpace(lines[start])
		if line == "" {
			start++
			continue
		}
		if strings.HasPrefix(line, "#") &&
			(strings.Contains(line, "by RouterOS") || strings.Contains(line, "software id =")) {
			start++
			continue
		}
		break
	}
	if start > 0 && start < len(lines) && strings.TrimSpace(lines[start]) == "" {
		start++
	}
	return strings.Join(lines[start:], "\n")
}

func formatTime(unix int64) string {
	return timeUnixUTC(unix)
}
