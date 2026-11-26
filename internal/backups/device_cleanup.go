package backups

import (
	"context"

	"github.com/ashtik/ashtik-manager/internal/audit"
)

// DeleteForDevice removes every backup of a device, including files, before the
// device row itself is deleted. Without this, deleting a device would leave
// orphaned files on the backup volume.
func (s *Service) DeleteForDevice(ctx context.Context, deviceID string, meta audit.Meta) error {
	rows, err := s.db.QueryContext(ctx, `SELECT id FROM backups WHERE device_id = ?`, deviceID)
	if err != nil {
		return err
	}
	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	rows.Close()
	for _, id := range ids {
		if err := s.Delete(ctx, id, meta); err != nil {
			return err
		}
	}
	return nil
}
