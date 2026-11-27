package updates

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/ashtik/ashtik-manager/internal/backups"
	"github.com/ashtik/ashtik-manager/internal/devices"
	"github.com/ashtik/ashtik-manager/internal/jobs"
	"github.com/ashtik/ashtik-manager/internal/monitoring"
	"github.com/ashtik/ashtik-manager/internal/notifications"
	"github.com/ashtik/ashtik-manager/internal/routeros"
	"github.com/ashtik/ashtik-manager/internal/settings"
)

// handleInstall performs the full, gated RouterOS update procedure.
func (s *Service) handleInstall(ctx context.Context, r *jobs.Runner) (err error) {
	job := r.Job()
	d, err := s.devices.Get(ctx, job.DeviceID)
	if err != nil {
		return err
	}
	if err := s.devices.EnsureOperable(d); err != nil {
		return err
	}
	target := stringPayload(job.Payload, "target_version")
	installed := stringPayload(job.Payload, "installed_version")
	manual, _ := job.Payload["manual"].(bool)
	if target == "" {
		return errors.New("target version is missing")
	}

	sent := false
	defer func() {
		if sent && err != nil {
			s.setStatus(d.ID, devices.StatusUnknown, "update_verify_failed")
		}
	}()

	now := time.Now().In(s.settings.Location())
	if !manual {
		if !AutoUpdateAllowed(d) {
			return fmt.Errorf("%w: automatic updates are disabled for this device", jobs.ErrSkipped)
		}
		cand, cerr := s.LatestCandidate(ctx, d.ID)
		if cerr != nil {
			return cerr
		}
		if cand == nil || cand.Version != target {
			return fmt.Errorf("%w: the update candidate changed; run a new check", jobs.ErrSkipped)
		}
		ready := InstallReadyAt(d, cand.FirstSeenAt, now)
		if ready.After(now) {
			return r.Defer(ready, "waiting for the update delay and maintenance window")
		}
		if !Window(d).Contains(now) {
			return r.Defer(Window(d).NextStart(now), "outside the maintenance window")
		}
	} else {
		if err := ValidateUpgradePolicy(installed, target, d.Channel, ""); err != nil {
			return err
		}
	}

	if err := r.Stage(ctx, "preflight", 0, "checking device state"); err != nil {
		return err
	}

	// ---- Preflight on the device -------------------------------------------
	client, cleanup, err := s.devices.Dial(ctx, d.ID)
	if err != nil {
		return err
	}
	state, err := client.UpdateStatus(ctx)
	if err != nil {
		cleanup()
		return err
	}
	res, err := client.Resource(ctx)
	if err != nil {
		cleanup()
		return err
	}
	cleanup()

	if state.InstalledVersion != installed {
		return fmt.Errorf("installed version changed from %s to %s since the check; a new update check is required", installed, state.InstalledVersion)
	}
	if state.LatestVersion != target {
		return fmt.Errorf("available version changed from %s to %s since the check; the delay must be recalculated", target, state.LatestVersion)
	}
	if err := ValidateUpgradePolicy(state.InstalledVersion, state.LatestVersion, d.Channel, state.Channel); err != nil {
		return err
	}
	if err := checkFreeSpace(res); err != nil {
		return err
	}
	if err := s.checkDependencies(ctx, r, d); err != nil {
		return err
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}

	// ---- Mandatory backup ---------------------------------------------------
	if s.backups == nil {
		return errors.New("backup service unavailable; installation cancelled")
	}
	if err := r.Stage(ctx, "backup", 0, "creating a mandatory backup before the update"); err != nil {
		return err
	}
	if _, err := s.backups.CreateNow(ctx, d.ID, backups.ReasonPreUpdate, job.ID, func(stage, msg string) {
		_ = r.Stage(ctx, "backup", 0, msg)
	}); err != nil {
		return fmt.Errorf("pre-update backup failed: %w", err)
	}

	// ---- Send the installation ---------------------------------------------
	client2, cleanup2, err := s.devices.Dial(ctx, d.ID)
	if err != nil {
		return err
	}
	// Re-read the state right before sending: the device must still match.
	state2, err := client2.UpdateStatus(ctx)
	if err != nil {
		cleanup2()
		return err
	}
	if state2.InstalledVersion != state.InstalledVersion || state2.LatestVersion != target {
		cleanup2()
		return fmt.Errorf("version changed between preflight and installation; the update was not started")
	}
	beforeUptime := res.UptimeSeconds

	s.setStatus(d.ID, devices.StatusUpdating, "routeros_update")
	historyID := s.historyStart(ctx, job.ID, d.ID, "routeros", state.InstalledVersion, target, state.Channel)
	if s.notifications != nil {
		s.notifications.NotifyDeviceEvent(ctx, notifications.TypeUpdateStarted, notifications.LevelInfo, d,
			map[string]any{"version": target}, "")
	}

	sent = true
	if err := r.Stage(ctx, "install_sent", 0, "installation command sent; waiting for the device to reboot"); err != nil {
		cleanup2()
		return err
	}
	if err := r.SetStatus(ctx, jobs.StatusWaitingForDevice, "waiting for the device to reboot"); err != nil {
		cleanup2()
		return err
	}
	if err := client2.InstallUpdate(ctx); err != nil {
		cleanup2()
		s.historyFinish(ctx, historyID, "failure", err.Error())
		return jobs.NeedsAttention(fmt.Errorf("install command failed: %w", err))
	}
	cleanup2()
	s.setStatus(d.ID, devices.StatusRebooting, "routeros_update")

	timeout := s.verifyTimeout()
	if err := r.Stage(ctx, "verifying", 0, "verifying the new RouterOS version"); err != nil {
		return err
	}
	if err := r.SetStatus(ctx, jobs.StatusVerifying, "verifying the new RouterOS version"); err != nil {
		return err
	}
	resAfter, err := s.waitForReturn(ctx, d, beforeUptime, target, timeout)
	if err != nil {
		s.historyFinish(ctx, historyID, "failure", err.Error())
		if versionsEqual(resAfter.Version, installed) {
			r.SetResult("returned_version", installed)
			sent = false
			s.setStatus(d.ID, devices.StatusOnline, "previous_version_running")
		}
		return jobs.NeedsAttention(err)
	}

	// ---- Verify -------------------------------------------------------------
	if !versionsEqual(resAfter.Version, target) {
		s.historyFinish(ctx, historyID, "failure", "version mismatch after reboot")
		return jobs.NeedsAttention(fmt.Errorf("device reports %s after the update, expected %s", resAfter.Version, target))
	}
	if err := s.verifyTargets(ctx, r, d); err != nil {
		s.historyFinish(ctx, historyID, "failure", "control targets unreachable")
		return jobs.NeedsAttention(err)
	}
	s.afterUpdate(ctx, d, target, resAfter)
	s.historyFinish(ctx, historyID, "success", "updated to "+target)
	r.SetResult("from_version", state.InstalledVersion)
	r.SetResult("to_version", target)
	r.SetResult("verified", true)

	// ---- Optional RouterBOOT upgrade ---------------------------------------
	if d.RouterbootAuto {
		if err := s.autoRouterboot(ctx, r, d); err != nil {
			return err
		}
	}

	s.setStatus(d.ID, devices.StatusOnline, "poll_ok")
	if err := r.Stage(ctx, "done", 100, "update completed and verified"); err != nil {
		return err
	}
	return nil
}

// waitForReturn waits for SSH to work again, the uptime to reset and (when a
// target is given) the version to match.
func (s *Service) waitForReturn(ctx context.Context, d devices.Device, oldUptime int64, target string, timeout time.Duration) (routeros.ResourceInfo, error) {
	deadline := time.Now().Add(timeout)
	timer := time.NewTimer(10 * time.Second)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return routeros.ResourceInfo{}, ctx.Err()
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
				rebooted := oldUptime <= 0 || res.UptimeSeconds < oldUptime
				match := target == "" || versionsEqual(res.Version, target)
				if rebooted && oldUptime > 0 && !match {
					return res, fmt.Errorf("router rebooted and is reachable with RouterOS %s (expected %s)", res.Version, target)
				}
				if rebooted && match {
					return res, nil
				}
				if !match {
					lastErr = fmt.Errorf("device reports %s, expected %s", res.Version, target)
				} else {
					lastErr = errors.New("device is reachable but has not rebooted yet")
				}
			} else {
				lastErr = rerr
			}
		} else {
			cancel()
			lastErr = err
		}
		select {
		case <-ctx.Done():
			return routeros.ResourceInfo{}, ctx.Err()
		case <-time.After(10 * time.Second):
		}
	}
	if lastErr == nil {
		lastErr = errors.New("timeout")
	}
	return routeros.ResourceInfo{}, fmt.Errorf("device did not return within %s: %w", timeout, lastErr)
}

// afterUpdate stores the new version immediately so the UI reflects it before
// the next regular poll.
func (s *Service) afterUpdate(ctx context.Context, d devices.Device, target string, res routeros.ResourceInfo) {
	_, _ = s.db.ExecContext(ctx, `UPDATE device_info SET ros_version = ?, uptime_seconds = ?, collected_at = ?
		WHERE device_id = ?`, res.Version, res.UptimeSeconds, time.Now().Unix(), d.ID)
	_, _ = s.db.ExecContext(ctx, `DELETE FROM update_candidates WHERE device_id = ?`, d.ID)
	_ = s.devices.MarkPollSuccess(ctx, d.ID, time.Now().Unix())
	_ = s.devices.SetNextPoll(ctx, d.ID, time.Now().Unix())
	s.events.Publish(eventsTopicUpdate, map[string]any{"device_id": d.ID, "version": target})
}

// autoRouterboot upgrades RouterBOOT after a successful RouterOS update when
// the device policy enables it.
func (s *Service) autoRouterboot(ctx context.Context, r *jobs.Runner, d devices.Device) error {
	if err := r.Stage(ctx, "routerboot_preflight", 0, "checking RouterBOOT firmware"); err != nil {
		return err
	}
	client, cleanup, err := s.devices.Dial(ctx, d.ID)
	if err != nil {
		return err
	}
	rb, err := client.RouterBoard(ctx)
	res, rerr := client.Resource(ctx)
	cleanup()
	if err != nil || rerr != nil {
		return nil // capability unknown: do not touch RouterBOOT
	}
	if rb == nil || !rb.Routerboard || rb.UpgradeFirmware == "" ||
		versionsEqual(rb.CurrentFirmware, rb.UpgradeFirmware) {
		return nil
	}
	historyID := s.historyStart(ctx, r.Job().ID, d.ID, "routerboot", rb.CurrentFirmware, rb.UpgradeFirmware, "")
	if err := r.Stage(ctx, "routerboot_upgrade", 0, "upgrading RouterBOOT firmware"); err != nil {
		return err
	}
	client2, cleanup2, err := s.devices.Dial(ctx, d.ID)
	if err != nil {
		return err
	}
	if err := client2.RouterBootUpgrade(ctx); err != nil {
		cleanup2()
		s.historyFinish(ctx, historyID, "failure", err.Error())
		return jobs.NeedsAttention(fmt.Errorf("RouterBOOT upgrade command failed: %w", err))
	}
	if err := client2.Reboot(ctx); err != nil {
		cleanup2()
		s.historyFinish(ctx, historyID, "failure", err.Error())
		return jobs.NeedsAttention(fmt.Errorf("reboot after RouterBOOT upgrade failed: %w", err))
	}
	cleanup2()

	s.setStatus(d.ID, devices.StatusRebooting, "routerboot_update")
	if err := r.SetStatus(ctx, jobs.StatusVerifying, "verifying RouterBOOT after reboot"); err != nil {
		return err
	}
	if err := s.waitForRouterboot(ctx, d, res.UptimeSeconds, rb.UpgradeFirmware, s.verifyTimeout()); err != nil {
		s.historyFinish(ctx, historyID, "failure", err.Error())
		if s.notifications != nil {
			s.notifications.NotifyDeviceEvent(ctx, notifications.TypeRouterbootFail, notifications.LevelCritical, d,
				map[string]any{"error": err.Error(), "version": rb.UpgradeFirmware}, "")
		}
		return jobs.NeedsAttention(err)
	}
	s.historyFinish(ctx, historyID, "success", "RouterBOOT updated to "+rb.UpgradeFirmware)
	if s.notifications != nil {
		s.notifications.NotifyDeviceEvent(ctx, notifications.TypeRouterbootDone, notifications.LevelSuccess, d,
			map[string]any{"version": rb.UpgradeFirmware}, "")
	}
	r.SetResult("routerboot_version", rb.UpgradeFirmware)
	return nil
}

func (s *Service) waitForRouterboot(ctx context.Context, d devices.Device, oldUptime int64, expected string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(5 * time.Second):
	}
	var lastErr error
	for time.Now().Before(deadline) {
		dialCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		client, cleanup, err := s.devices.Dial(dialCtx, d.ID)
		if err == nil {
			rb, rbErr := client.RouterBoard(dialCtx)
			res, resErr := client.Resource(dialCtx)
			cleanup()
			cancel()
			if rbErr == nil && resErr == nil && rb != nil {
				rebooted := oldUptime <= 0 || res.UptimeSeconds < oldUptime
				if versionsEqual(rb.CurrentFirmware, expected) && rebooted {
					return nil
				}
				lastErr = fmt.Errorf("RouterBOOT reports %s, expected %s", rb.CurrentFirmware, expected)
			} else if rbErr != nil {
				lastErr = rbErr
			} else {
				lastErr = resErr
			}
		} else {
			cancel()
			lastErr = err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(10 * time.Second):
		}
	}
	if lastErr == nil {
		lastErr = errors.New("timeout")
	}
	return fmt.Errorf("RouterBOOT verification did not complete within %s: %w", timeout, lastErr)
}

// handleRouterboot performs a manual RouterBOOT upgrade.
func (s *Service) handleRouterboot(ctx context.Context, r *jobs.Runner) (err error) {
	job := r.Job()
	d, err := s.devices.Get(ctx, job.DeviceID)
	if err != nil {
		return err
	}
	if err := s.devices.EnsureOperable(d); err != nil {
		return err
	}
	sent := false
	defer func() {
		if sent && err != nil {
			s.setStatus(d.ID, devices.StatusUnknown, "routerboot_verify_failed")
		}
	}()

	if err := r.Stage(ctx, "preflight", 0, "checking RouterBOOT support"); err != nil {
		return err
	}
	client, cleanup, err := s.devices.Dial(ctx, d.ID)
	if err != nil {
		return err
	}
	rb, rbErr := client.RouterBoard(ctx)
	res, resErr := client.Resource(ctx)
	cleanup()
	if rbErr != nil || resErr != nil {
		return fmt.Errorf("cannot read device state: %v %v", rbErr, resErr)
	}
	if rb == nil || !rb.Routerboard {
		return errors.New("this device does not support RouterBOOT upgrades")
	}
	if rb.UpgradeFirmware == "" || versionsEqual(rb.CurrentFirmware, rb.UpgradeFirmware) {
		return fmt.Errorf("%w: RouterBOOT is already up to date", jobs.ErrSkipped)
	}
	if err := s.checkDependencies(ctx, r, d); err != nil {
		return err
	}

	s.setStatus(d.ID, devices.StatusUpdating, "routerboot_update")
	historyID := s.historyStart(ctx, job.ID, d.ID, "routerboot", rb.CurrentFirmware, rb.UpgradeFirmware, "")
	sent = true
	if err := r.Stage(ctx, "routerboot_sent", 0, "RouterBOOT upgrade command sent"); err != nil {
		return err
	}
	client2, cleanup2, err := s.devices.Dial(ctx, d.ID)
	if err != nil {
		s.historyFinish(ctx, historyID, "failure", err.Error())
		return err
	}
	if err := client2.RouterBootUpgrade(ctx); err != nil {
		cleanup2()
		s.historyFinish(ctx, historyID, "failure", err.Error())
		return jobs.NeedsAttention(fmt.Errorf("RouterBOOT upgrade failed: %w", err))
	}
	if err := client2.Reboot(ctx); err != nil {
		cleanup2()
		s.historyFinish(ctx, historyID, "failure", err.Error())
		return jobs.NeedsAttention(fmt.Errorf("reboot after RouterBOOT upgrade failed: %w", err))
	}
	cleanup2()

	s.setStatus(d.ID, devices.StatusRebooting, "routerboot_update")
	if err := r.SetStatus(ctx, jobs.StatusVerifying, "verifying RouterBOOT after reboot"); err != nil {
		return err
	}
	if err := s.waitForRouterboot(ctx, d, res.UptimeSeconds, rb.UpgradeFirmware, s.verifyTimeout()); err != nil {
		s.historyFinish(ctx, historyID, "failure", err.Error())
		return jobs.NeedsAttention(err)
	}
	s.historyFinish(ctx, historyID, "success", "RouterBOOT updated to "+rb.UpgradeFirmware)
	s.setStatus(d.ID, devices.StatusOnline, "poll_ok")
	r.SetResult("from_version", rb.CurrentFirmware)
	r.SetResult("to_version", rb.UpgradeFirmware)
	return r.Stage(ctx, "done", 100, "RouterBOOT updated and verified")
}

// handleReboot performs a confirmed reboot and verifies it actually happened.
func (s *Service) handleReboot(ctx context.Context, r *jobs.Runner) (err error) {
	job := r.Job()
	if stringPayload(job.Payload, "confirm") != "REBOOT" {
		return errors.New("reboot was not explicitly confirmed")
	}
	d, err := s.devices.Get(ctx, job.DeviceID)
	if err != nil {
		return err
	}
	if err := s.devices.EnsureOperable(d); err != nil {
		return err
	}
	sent := false
	defer func() {
		if sent && err != nil {
			s.setStatus(d.ID, devices.StatusUnknown, "reboot_unverified")
		}
	}()

	if err := r.Stage(ctx, "preflight", 0, "checking dependencies before reboot"); err != nil {
		return err
	}
	if err := s.checkDependencies(ctx, r, d); err != nil {
		return err
	}
	client, cleanup, err := s.devices.Dial(ctx, d.ID)
	if err != nil {
		return err
	}
	res, err := client.Resource(ctx)
	if err != nil {
		cleanup()
		return err
	}
	rollback := stringPayload(job.Payload, "rollback")
	kind, target := "reboot", res.Version
	if rollback != "" {
		if !versionsEqual(res.Version, stringPayload(job.Payload, "current")) {
			cleanup()
			return errors.New("running version changed before rollback")
		}

		kind, target = "rollback", rollback
	}
	s.setStatus(d.ID, devices.StatusRebooting, "manual_reboot")
	historyID := s.historyStart(ctx, job.ID, d.ID, kind, res.Version, target, "")
	sent = true
	if err := r.Stage(ctx, "reboot_sent", 0, "reboot command sent"); err != nil {
		cleanup()
		return err
	}
	if rollback != "" {
		if err := client.ActivateRollback(ctx, rollback); err != nil {
			cleanup()
			s.historyFinish(ctx, historyID, "failure", err.Error())
			return jobs.NeedsAttention(err)
		}
	}
	if err := client.Reboot(ctx); err != nil {
		cleanup()
		s.historyFinish(ctx, historyID, "failure", err.Error())
		return jobs.NeedsAttention(fmt.Errorf("reboot command failed: %w", err))
	}
	cleanup()

	if err := r.SetStatus(ctx, jobs.StatusVerifying, "verifying the device after reboot"); err != nil {
		return err
	}
	if _, err := s.waitForReturn(ctx, d, res.UptimeSeconds, target, s.verifyTimeout()); err != nil {
		s.historyFinish(ctx, historyID, "failure", err.Error())
		return jobs.NeedsAttention(err)
	}
	s.historyFinish(ctx, historyID, "success", "device rebooted")
	s.setStatus(d.ID, devices.StatusOnline, "poll_ok")
	return r.Stage(ctx, "done", 100, "device rebooted")
}

func (s *Service) waitForRebootOnly(ctx context.Context, d devices.Device, oldUptime int64, timeout time.Duration) error {
	_, err := s.waitForReturn(ctx, d, oldUptime, "", timeout)
	return err
}

// checkDependencies enforces device dependencies and control targets.
func (s *Service) checkDependencies(ctx context.Context, r *jobs.Runner, d devices.Device) error {
	rows, err := s.db.QueryContext(ctx, `SELECT depends_on_id FROM device_dependencies WHERE device_id = ?`, d.ID)
	if err != nil {
		return err
	}
	deps := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		deps = append(deps, id)
	}
	rows.Close()

	for _, id := range deps {
		dep, err := s.devices.Get(ctx, id)
		if err != nil {
			return fmt.Errorf("dependent device is missing: %w", err)
		}
		if dep.Status != devices.StatusOnline {
			return fmt.Errorf("dependent device %s is %s; update postponed", dep.Name, dep.Status)
		}
		var active int
		if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM jobs WHERE device_id = ?
			AND status IN ('pending','scheduled','running','waiting_for_device','verifying')`, id).Scan(&active); err != nil {
			return err
		}
		if active > 0 {
			return fmt.Errorf("dependent device %s has active jobs; update postponed", dep.Name)
		}
	}
	return s.verifyTargets(ctx, r, d)
}

// verifyTargets pings the configured control addresses. When ICMP is not
// available in the environment the check is skipped with a job log entry.
func (s *Service) verifyTargets(ctx context.Context, r *jobs.Runner, d devices.Device) error {
	if len(d.CheckTargets) == 0 {
		return nil
	}
	if !s.pinger.Available() {
		r.Log(ctx, "warning", "ICMP is unavailable; control target checks were skipped")
		return nil
	}
	for _, target := range d.CheckTargets {
		_, loss, err := s.pinger.Ping(ctx, target, 2)
		if err != nil && errors.Is(err, monitoring.ErrICMPUnavailable) {
			r.Log(ctx, "warning", "ICMP became unavailable; control target checks were skipped")
			return nil
		}
		if err != nil || loss > 0 {
			return fmt.Errorf("control target %s is unreachable; update postponed", target)
		}
	}
	return nil
}

func checkFreeSpace(res routeros.ResourceInfo) error {
	if res.TotalDisk <= 0 || res.FreeDisk <= 0 {
		return nil
	}
	min := int64(8 << 20)
	if res.TotalDisk/20 > min {
		min = res.TotalDisk / 20
	}
	if res.FreeDisk < min {
		return fmt.Errorf("not enough free disk space: %d bytes free, need at least %d", res.FreeDisk, min)
	}
	return nil
}

func (s *Service) verifyTimeout() time.Duration {
	minutes := s.settings.GetInt(settings.VerifyTimeoutMinutes)
	if minutes <= 0 {
		minutes = 10
	}
	return time.Duration(minutes) * time.Minute
}

func (s *Service) setStatus(deviceID, status, detail string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.devices.SetStatus(ctx, deviceID, status, detail); err != nil {
		s.logger.Warn("set device status", "device", deviceID, "status", status, "error", err)
	}
}

// eventsTopicUpdate marks the WebSocket topic for update events.
const eventsTopicUpdate = "update"
