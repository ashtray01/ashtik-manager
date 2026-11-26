package backups

import (
	"context"
	crand "crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/ashtik/ashtik-manager/internal/devices"
	"github.com/ashtik/ashtik-manager/internal/jobs"
	"github.com/ashtik/ashtik-manager/internal/routeros"
	"github.com/ashtik/ashtik-manager/internal/settings"
)

// Restore uploads a binary backup and loads it on the device. This is a
// deliberately manual, single-device operation: the backup must belong to the
// same device (matching model and serial), a safety backup is created first,
// and the result is verified after the reboot.
func (s *Service) Restore(ctx context.Context, backupID, actor string, r *jobs.Runner) error {
	b, err := s.Get(ctx, backupID)
	if err != nil {
		return err
	}
	if b.Result != "success" || !b.HasBinary {
		return jobs.NeedsAttention(errors.New("binary backup file is not available"))
	}
	if stringPayload(r.Job().Payload, "confirm") != "RESTORE" {
		return errors.New("restore was not explicitly confirmed")
	}
	d, err := s.devices.Get(ctx, b.DeviceID)
	if err != nil {
		return err
	}
	if err := s.devices.EnsureOperable(d); err != nil {
		return err
	}
	info, err := s.devices.GetInfo(ctx, d.ID)
	if err != nil {
		return err
	}

	// Compatibility checks: never restore a backup from another device.
	if b.Model != "" && info.Model != "" && b.Model != info.Model {
		return jobs.NeedsAttention(fmt.Errorf("backup model %q does not match device model %q", b.Model, info.Model))
	}
	if b.Serial != "" && info.Serial != "" && b.Serial != info.Serial {
		return jobs.NeedsAttention(fmt.Errorf("backup serial number does not match the device; restoring another device's backup is not allowed"))
	}
	if b.ROSVersion != "" && info.ROSVersion != "" {
		bmaj := strings.SplitN(strings.TrimSpace(b.ROSVersion), ".", 2)[0]
		cmaj := strings.SplitN(strings.TrimSpace(info.ROSVersion), ".", 2)[0]
		if bmaj != cmaj {
			return jobs.NeedsAttention(fmt.Errorf("backup RouterOS major version %s does not match device version %s", bmaj, cmaj))
		}
	}

	if err := r.Stage(ctx, "preflight", 0, "checking device before restore"); err != nil {
		return err
	}

	// A safety backup of the current state is mandatory.
	if err := r.Stage(ctx, "safety_backup", 0, "creating a safety backup of the current state"); err != nil {
		return err
	}
	if _, err := s.createWithProgress(ctx, d.ID, ReasonPreRestore, r.Job().ID, func(stage, msg string) {
		_ = r.Stage(ctx, "safety_"+stage, 0, msg)
	}); err != nil {
		return fmt.Errorf("safety backup failed: %w", err)
	}

	password, err := s.backupPassword(ctx, b.ID)
	if err != nil {
		return jobs.NeedsAttention(fmt.Errorf("cannot decrypt the backup password: %w", err))
	}

	abs, err := s.safeDir(b.Path)
	if err != nil {
		return err
	}
	sourcePath := filepath.Join(abs, "config.backup")
	src, err := os.Open(sourcePath)
	if err != nil {
		return jobs.NeedsAttention(fmt.Errorf("backup file is missing: %w", err))
	}
	defer src.Close()
	fi, err := src.Stat()
	if err != nil {
		return err
	}

	if err := r.Stage(ctx, "upload", 0, "uploading the backup to the device"); err != nil {
		return err
	}
	remoteBase := "ash-restore-" + randomSuffix(6)
	remoteName := remoteBase + ".backup"

	before, err := s.uploadAndSendRestore(ctx, d, src, fi.Size(), remoteBase, remoteName, password, r)
	if err != nil {
		return err
	}

	timeout := time.Duration(s.settings.GetInt(settings.VerifyTimeoutMinutes)) * time.Minute
	if timeout <= 0 {
		timeout = 10 * time.Minute
	}
	if err := r.Stage(ctx, "verifying", 0, "waiting for the device to come back"); err != nil {
		return err
	}
	if err := r.SetStatus(ctx, jobs.StatusVerifying, "verifying the device after restore"); err != nil {
		return err
	}
	if err := s.waitForReboot(ctx, d, before.UptimeSeconds, timeout); err != nil {
		return jobs.NeedsAttention(err)
	}

	// Best-effort cleanup of the uploaded file.
	if c, clean, derr := s.devices.Dial(ctx, d.ID); derr == nil {
		_ = c.RemoveFiles(ctx, remoteName)
		clean()
	}

	r.SetResult("backup_id", b.ID)
	r.SetResult("restored_at", time.Now().UTC().Format(time.RFC3339))
	if err := r.Stage(ctx, "done", 100, "restore completed"); err != nil {
		return err
	}
	s.audit.Log(ctx, actor, "backup.restore", d.ID, "success", "",
		map[string]string{"backup_id": b.ID, "reason": b.Reason})
	return nil
}

// uploadAndSendRestore finishes all SSH work and releases the connection
// before the long reboot wait, freeing the global SSH semaphore.
func (s *Service) uploadAndSendRestore(ctx context.Context, d devices.Device, src *os.File, size int64,
	remoteBase, remoteName, password string, r *jobs.Runner) (routeros.ResourceInfo, error) {
	client, cleanup, err := s.devices.Dial(ctx, d.ID)
	if err != nil {
		return routeros.ResourceInfo{}, err
	}
	defer cleanup()

	if err := client.UploadFile(ctx, remoteName, src, size); err != nil {
		return routeros.ResourceInfo{}, fmt.Errorf("upload backup: %w", err)
	}
	stat, err := client.FileStat(ctx, remoteName)
	if err != nil || stat.Size != size {
		return routeros.ResourceInfo{}, jobs.NeedsAttention(fmt.Errorf("uploaded backup verification failed"))
	}
	before, err := client.Resource(ctx)
	if err != nil {
		return routeros.ResourceInfo{}, err
	}
	if err := r.Stage(ctx, "restore_sent", 0, "loading the backup; the device will reboot"); err != nil {
		return routeros.ResourceInfo{}, err
	}
	if err := r.SetStatus(ctx, jobs.StatusWaitingForDevice, "waiting for the device to reboot after restore"); err != nil {
		return routeros.ResourceInfo{}, err
	}
	if err := client.RestoreBackup(ctx, remoteBase, password); err != nil {
		return routeros.ResourceInfo{}, jobs.NeedsAttention(fmt.Errorf("restore command failed: %w", err))
	}
	return before, nil
}

// waitForReboot waits until the device is reachable via SSH again and its
// uptime is lower than before, proving an actual reboot took place.
func (s *Service) waitForReboot(ctx context.Context, d devices.Device, previousUptime int64, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	timer := time.NewTimer(10 * time.Second)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
	}

	var lastErr error
	for time.Now().Before(deadline) {
		dialCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		client, cleanup, err := s.devices.Dial(dialCtx, d.ID)
		if err == nil {
			res, rerr := client.Resource(dialCtx)
			cleanup()
			cancel()
			if rerr == nil {
				if previousUptime <= 0 || res.UptimeSeconds < previousUptime {
					return nil
				}
				lastErr = fmt.Errorf("device is reachable but has not rebooted yet")
			} else {
				lastErr = rerr
			}
		} else {
			cancel()
			lastErr = err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(5 * time.Second):
		}
	}
	if lastErr == nil {
		lastErr = errors.New("timeout")
	}
	return fmt.Errorf("device did not return after restore within %s: %w", timeout, lastErr)
}

func (s *Service) backupPassword(ctx context.Context, backupID string) (string, error) {
	var enc []byte
	if err := s.db.QueryRowContext(ctx, `SELECT password_enc FROM backups WHERE id = ?`, backupID).Scan(&enc); err != nil {
		return "", err
	}
	if len(enc) == 0 {
		return "", errors.New("backup password is not stored")
	}
	return s.keyring.DecryptString(enc)
}

func randomSuffix(n int) string {
	const charset = "abcdefghijklmnopqrstuvwxyz0123456789"
	b := make([]byte, n)
	if _, err := crand.Read(b); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 36)
	}
	for i := range b {
		b[i] = charset[int(b[i])%len(charset)]
	}
	return string(b)
}
