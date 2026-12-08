package backups

import (
	"context"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ashtik/ashtik-manager/internal/audit"
	"github.com/ashtik/ashtik-manager/internal/devices"
	"github.com/ashtik/ashtik-manager/internal/jobs"
	"github.com/ashtik/ashtik-manager/internal/scheduler"
	"github.com/ashtik/ashtik-manager/internal/settings"
)

// Start launches the backup scheduler and the retention loop.
func (s *Service) Start(ctx context.Context) {
	s.ctx, s.cancel = context.WithCancel(ctx)
	s.wg.Add(2)
	go s.schedulerLoop()
	go s.retentionLoop()
}

// Stop waits for scheduler goroutines.
func (s *Service) Stop() {
	if s.cancel != nil {
		s.cancel()
	}
	s.wg.Wait()
}

func (s *Service) schedulerLoop() {
	defer s.wg.Done()
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	s.enqueueDueBackups()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-ticker.C:
			s.enqueueDueBackups()
		}
	}
}

// enqueueDueBackups creates one backup job per device for the current daily,
// weekly or monthly schedule period, after the configured local time.
func (s *Service) enqueueDueBackups() {
	ctx, cancel := context.WithTimeout(s.ctx, 30*time.Second)
	defer cancel()

	now := time.Now().In(s.settings.Location())
	list, err := s.devices.All(ctx)
	if err != nil {
		s.logger.Error("backup scheduler: load devices", "error", err)
		return
	}
	for _, d := range list {
		if !d.BackupEnabled {
			continue
		}
		if d.HostKey == "" || d.HostKeyChangedAt != 0 {
			continue
		}
		if !d.MonitoringEnabled {
			continue
		}
		schedule := d.BackupSchedule
		if schedule == "" {
			schedule = s.settings.Get(settings.DefaultWindowStart)
		}
		if _, _, err := scheduler.ParseClock(schedule); err != nil {
			continue
		}
		frequency, weekday, monthday, ok := s.backupSchedule(d)
		if !ok {
			continue
		}
		previous := scheduler.PreviousOccurrence(now, frequency, weekday, monthday, schedule)
		done, err := s.hasRecentBackup(ctx, d.ID, previous.Unix())
		if err != nil {
			s.logger.Error("backup scheduler: check recent", "device", d.ID, "error", err)
			continue
		}
		if done {
			continue
		}
		jitter := time.Duration(rand.IntN(120)) * time.Second
		_, err = s.jobs.Enqueue(ctx, jobs.NewJob{
			Type:        jobs.TypeCreateBackup,
			DeviceID:    d.ID,
			Initiator:   "scheduler",
			Priority:    500,
			ScheduledAt: now.Add(jitter).Unix(),
			Payload:     map[string]any{"reason": ReasonScheduled},
		})
		if err != nil {
			// A job already queued for this device is not an error worth logging
			// loudly; it will run and satisfy today's schedule.
			if !strings.Contains(err.Error(), "already queued") {
				s.logger.Warn("backup scheduler: enqueue", "device", d.ID, "error", err)
			}
		}
	}
}

// backupSchedule resolves the per-device schedule. Empty fields inherit the
// global defaults from Settings.
func (s *Service) backupSchedule(d devices.Device) (frequency string, weekday, monthday int, ok bool) {
	frequency = strings.TrimSpace(d.BackupFrequency)
	if frequency == "" {
		frequency = s.settings.Get(settings.BackupScheduleFrequency)
	}
	frequency, err := scheduler.NormalizeFrequency(frequency)
	if err != nil {
		return "", 0, 0, false
	}
	weekday = d.BackupWeekday
	if weekday == 0 {
		weekday = s.settings.GetInt(settings.BackupScheduleWeekday)
	}
	monthday = d.BackupMonthday
	if monthday == 0 {
		monthday = s.settings.GetInt(settings.BackupScheduleMonthday)
	}
	if weekday < 1 || weekday > 7 {
		weekday = 1
	}
	if monthday < 1 || monthday > 31 {
		monthday = 1
	}
	return frequency, weekday, monthday, true
}

func (s *Service) hasRecentBackup(ctx context.Context, deviceID string, since int64) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM backups
		WHERE device_id = ? AND result = 'success' AND created_at >= ? AND reason IN ('scheduled','manual')`,
		deviceID, since).Scan(&n)
	return n > 0, err
}

func (s *Service) retentionLoop() {
	defer s.wg.Done()
	s.prune()
	ticker := time.NewTicker(6 * time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-ticker.C:
			s.prune()
		}
	}
}

// prune applies the retention policy: per-device retention days and always
// keeping the latest successful backups.
func (s *Service) prune() {
	ctx, cancel := context.WithTimeout(s.ctx, 5*time.Minute)
	defer cancel()

	keep := s.settings.GetInt(settings.BackupKeepLastSuccess)
	defaultDays := s.settings.GetInt(settings.BackupRetentionDays)
	list, err := s.devices.All(ctx)
	if err != nil {
		s.logger.Error("backup retention: load devices", "error", err)
		return
	}
	for _, d := range list {
		days := d.BackupRetentionDays
		if days <= 0 {
			days = defaultDays
		}
		if days <= 0 {
			continue
		}
		cutoff := time.Now().AddDate(0, 0, -days).Unix()

		rows, err := s.db.QueryContext(ctx, `SELECT id, created_at, result FROM backups
			WHERE device_id = ? ORDER BY created_at DESC`, d.ID)
		if err != nil {
			s.logger.Error("backup retention: query", "device", d.ID, "error", err)
			continue
		}
		type row struct {
			id        string
			createdAt int64
			result    string
		}
		var all []row
		for rows.Next() {
			var r row
			if err := rows.Scan(&r.id, &r.createdAt, &r.result); err != nil {
				rows.Close()
				s.logger.Error("backup retention: scan", "error", err)
				break
			}
			all = append(all, r)
		}
		rows.Close()

		protected := 0
		for _, r := range all {
			if r.result == "success" && protected < keep {
				protected++
				continue
			}
			if r.createdAt >= cutoff {
				continue
			}
			if err := s.Delete(ctx, r.id, audit.Meta{Actor: "scheduler"}); err != nil {
				s.logger.Warn("backup retention: delete", "backup", r.id, "error", err)
			}
		}
	}
	s.removeOrphanParts()
}

// removeOrphanParts deletes incomplete downloads older than one day.
func (s *Service) removeOrphanParts() {
	cutoff := time.Now().Add(-24 * time.Hour)
	_ = filepath.WalkDir(s.dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".part") && !strings.HasSuffix(d.Name(), ".tmp") {
			return nil
		}
		if info, err := d.Info(); err == nil && info.ModTime().Before(cutoff) {
			_ = os.Remove(path)
		}
		return nil
	})
}
