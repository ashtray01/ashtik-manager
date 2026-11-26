package updates

import (
	"fmt"
	"strings"
	"time"

	"github.com/ashtik/ashtik-manager/internal/devices"
	"github.com/ashtik/ashtik-manager/internal/routeros"
	"github.com/ashtik/ashtik-manager/internal/scheduler"
)

// ValidateUpgradePolicy checks whether target may be installed on a device.
// It never allows a downgrade, a major version jump, a prerelease on a stable
// channel, or a silent channel change.
func ValidateUpgradePolicy(installed, target, policyChannel, deviceChannel string) error {
	if installed == "" || target == "" {
		return fmt.Errorf("installed and target versions are required")
	}
	vi, err := routeros.ParseVersion(installed)
	if err != nil {
		return fmt.Errorf("installed version: %w", err)
	}
	vt, err := routeros.ParseVersion(target)
	if err != nil {
		return fmt.Errorf("target version: %w", err)
	}
	if vt.Compare(vi) < 0 {
		return fmt.Errorf("downgrade from %s to %s is not allowed", installed, target)
	}
	if vt.Compare(vi) == 0 {
		return fmt.Errorf("device already runs %s", installed)
	}
	if vt.Major != vi.Major {
		return fmt.Errorf("major version change %d -> %d is not allowed automatically", vi.Major, vt.Major)
	}
	channel, err := routeros.NormalizeChannel(policyChannel)
	if err != nil {
		return err
	}
	if deviceChannel != "" {
		dc, err := routeros.NormalizeChannel(deviceChannel)
		if err != nil {
			return err
		}
		if dc != channel {
			return fmt.Errorf("device uses channel %q but policy requires %q; change it manually", dc, channel)
		}
	}
	if vt.PreKind != "" && channel != "testing" && channel != "development" {
		return fmt.Errorf("prerelease %s is not allowed on the %s channel", target, channel)
	}
	if channel == "long-term" && strings.Contains(strings.ToLower(target), "rc") {
		return fmt.Errorf("release candidate %s is not allowed on long-term", target)
	}
	return nil
}

// Window builds the maintenance window for a device.
func Window(d devices.Device) scheduler.Window {
	weekdays, err := scheduler.ParseWeekdays(d.AllowedWeekdays)
	if err != nil {
		weekdays = nil
	}
	return scheduler.Window{Start: d.MaintenanceStart, End: d.MaintenanceEnd, Weekdays: weekdays}
}

// InstallReadyAt calculates the earliest allowed automatic installation time,
// honouring the per-version delay counted from first detection and the
// maintenance window (including windows that cross midnight).
func InstallReadyAt(d devices.Device, firstSeen int64, now time.Time) time.Time {
	delay := d.UpdateDelayDays
	if delay < 0 {
		delay = 0
	}
	// All window arithmetic happens in the caller's timezone (the configured
	// installation timezone), never in the server's local zone.
	ready := time.Unix(firstSeen, 0).In(now.Location()).AddDate(0, 0, delay)
	candidate := ready
	if now.After(candidate) {
		candidate = now
	}
	w := Window(d)
	if w.Contains(candidate) {
		return candidate
	}
	return w.NextStart(candidate)
}

// CheckDue reports whether the daily update check is due.
func CheckDue(d devices.Device, lastCheck int64, now time.Time) bool {
	clock := d.UpdateCheckTime
	if clock == "" {
		clock = "10:00"
	}
	if _, _, err := scheduler.ParseClock(clock); err != nil {
		return false
	}
	interval := d.UpdateCheckInterval
	if interval <= 0 {
		interval = 86400
	}
	previous := scheduler.PreviousDaily(now, clock)
	if lastCheck >= previous.Unix() {
		return false
	}
	return now.Unix()-lastCheck >= int64(interval)
}

// versionsEqual compares two RouterOS version strings ignoring the channel
// suffix in parentheses.
func versionsEqual(a, b string) bool {
	va, errA := routeros.ParseVersion(a)
	vb, errB := routeros.ParseVersion(b)
	if errA != nil || errB != nil {
		return strings.TrimSpace(a) == strings.TrimSpace(b)
	}
	return va.Compare(vb) == 0
}

// AutoUpdateAllowed reports whether the automatic updater may act on a device.
func AutoUpdateAllowed(d devices.Device) bool {
	if !d.AutoUpdate || !d.MonitoringEnabled {
		return false
	}
	if d.Critical && !d.AllowCriticalAuto {
		return false
	}
	return true
}
