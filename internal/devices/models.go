package devices

import (
	"encoding/json"
	"fmt"
	"net"
	"regexp"
	"strings"

	"github.com/ashtik/ashtik-manager/internal/routeros"
	"github.com/ashtik/ashtik-manager/internal/scheduler"
)

// Device status values used across the UI and scheduler.
const (
	StatusUnknown            = "unknown"
	StatusOnline             = "online"
	StatusOffline            = "offline"
	StatusDegraded           = "degraded"
	StatusAuthFailed         = "auth_failed"
	StatusHostKeyChanged     = "host_key_changed"
	StatusUpdating           = "updating"
	StatusRebooting          = "rebooting"
	StatusMonitoringDisabled = "monitoring_disabled"
)

// AllStatuses is the complete set of valid statuses.
var AllStatuses = []string{
	StatusUnknown, StatusOnline, StatusOffline, StatusDegraded,
	StatusAuthFailed, StatusHostKeyChanged, StatusUpdating,
	StatusRebooting, StatusMonitoringDisabled,
}

// Device is one managed router.
type Device struct {
	ID                   string   `json:"id"`
	Name                 string   `json:"name"`
	Host                 string   `json:"host"`
	Port                 int      `json:"port"`
	Username             string   `json:"username"`
	GroupID              *int64   `json:"group_id,omitempty"`
	GroupName            string   `json:"group_name,omitempty"`
	Description          string   `json:"description"`
	MonitoringEnabled    bool     `json:"monitoring_enabled"`
	PollInterval         int      `json:"poll_interval"`
	CheckInterval        int      `json:"check_interval"`
	InfoInterval         int      `json:"info_interval"`
	InterfaceInterval    int      `json:"interface_interval"`
	LogInterval          int      `json:"log_interval"`
	UpdateCheckInterval  int      `json:"update_check_interval"`
	UpdateCheckTime      string   `json:"update_check_time"`
	Channel              string   `json:"channel"`
	AutoUpdate           bool     `json:"auto_update"`
	UpdateDelayDays      int      `json:"update_delay_days"`
	MaintenanceStart     string   `json:"maintenance_start"`
	MaintenanceEnd       string   `json:"maintenance_end"`
	AllowedWeekdays      string   `json:"allowed_weekdays"`
	Priority             int      `json:"priority"`
	Critical             bool     `json:"critical"`
	AllowCriticalAuto    bool     `json:"allow_critical_auto"`
	RouterbootAuto       bool     `json:"routerboot_auto"`
	BackupEnabled        bool     `json:"backup_enabled"`
	BackupSchedule       string   `json:"backup_schedule"`
	BackupFrequency      string   `json:"backup_frequency"`
	BackupWeekday        int      `json:"backup_weekday"`
	BackupMonthday       int      `json:"backup_monthday"`
	BackupRetentionDays  int      `json:"backup_retention_days"`
	NotificationsEnabled bool     `json:"notifications_enabled"`
	MonitorInterfaces    []string `json:"monitor_interfaces"`
	CheckTargets         []string `json:"check_targets"`
	HostKey              string   `json:"-"`
	HostKeyFingerprint   string   `json:"host_key_fingerprint,omitempty"`
	HostKeyApprovedAt    int64    `json:"host_key_approved_at"`
	HostKeyChangedAt     int64    `json:"host_key_changed_at"`
	Status               string   `json:"status"`
	StatusSince          int64    `json:"status_since"`
	StatusDetail         string   `json:"status_detail"`
	LastSeenAt           int64    `json:"last_seen_at"`
	LastPollAt           int64    `json:"last_poll_at"`
	LastPollOKAt         int64    `json:"last_poll_ok_at"`
	LastUpdateCheckAt    int64    `json:"last_update_check_at"`
	LastError            string   `json:"last_error"`
	ConsecutiveFailures  int      `json:"consecutive_failures"`
	NextPollAt           int64    `json:"next_poll_at"`
	CreatedAt            int64    `json:"created_at"`
	UpdatedAt            int64    `json:"updated_at"`

	TagIDs      []int64 `json:"tag_ids"`
	Tags        []Tag   `json:"tags"`
	HasPassword bool    `json:"has_password"`
}

// Tag labels a device.
type Tag struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Color string `json:"color"`
}

// Group is a branch/group of devices.
type Group struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Color       string `json:"color"`
	DeviceCount int    `json:"device_count"`
	CreatedAt   int64  `json:"created_at"`
	UpdatedAt   int64  `json:"updated_at"`
}

// Info is the static information collected from a device.
type Info struct {
	Identity          string             `json:"identity"`
	BoardName         string             `json:"board_name"`
	Model             string             `json:"model"`
	Serial            string             `json:"serial"`
	Architecture      string             `json:"architecture"`
	CPUModel          string             `json:"cpu_model"`
	CPUCount          int                `json:"cpu_count"`
	CPUFrequency      int64              `json:"cpu_frequency"`
	RAMTotal          int64              `json:"ram_total"`
	DiskTotal         int64              `json:"disk_total"`
	ROSVersion        string             `json:"ros_version"`
	ROSChannel        string             `json:"ros_channel"`
	RouterbootCurrent string             `json:"routerboot_current"`
	RouterbootUpgrade string             `json:"routerboot_upgrade"`
	Routerboard       bool               `json:"routerboard"`
	Packages          []routeros.Package `json:"packages"`
	Health            map[string]string  `json:"health"`
	Features          routeros.Features  `json:"features"`
	UptimeSeconds     int64              `json:"uptime_seconds"`
	Temperature       *float64           `json:"temperature,omitempty"`
	Voltage           *float64           `json:"voltage,omitempty"`
	CollectedAt       int64              `json:"collected_at"`
}

// Interface is a stored interface row.
type Interface struct {
	Name      string `json:"name"`
	Type      string `json:"type"`
	Comment   string `json:"comment"`
	MAC       string `json:"mac"`
	MTU       int    `json:"mtu"`
	Running   bool   `json:"running"`
	Disabled  bool   `json:"disabled"`
	LinkSpeed int64  `json:"link_speed_mbps"`
	RxBytes   *int64 `json:"rx_bytes,omitempty"`
	TxBytes   *int64 `json:"tx_bytes,omitempty"`
	RxPackets *int64 `json:"rx_packets,omitempty"`
	TxPackets *int64 `json:"tx_packets,omitempty"`
	RxErrors  *int64 `json:"rx_errors,omitempty"`
	TxErrors  *int64 `json:"tx_errors,omitempty"`
	RxDrops   *int64 `json:"rx_drops,omitempty"`
	TxDrops   *int64 `json:"tx_drops,omitempty"`
	FirstSeen int64  `json:"first_seen"`
	LastSeen  int64  `json:"last_seen"`
}

// Input is the full editable configuration of a device.
type Input struct {
	Name                 string   `json:"name"`
	Host                 string   `json:"host"`
	Port                 int      `json:"port"`
	Username             string   `json:"username"`
	Password             *string  `json:"password,omitempty"`
	GroupID              *int64   `json:"group_id"`
	ClearGroup           bool     `json:"clear_group,omitempty"`
	Description          string   `json:"description"`
	TagIDs               []int64  `json:"tag_ids"`
	MonitoringEnabled    *bool    `json:"monitoring_enabled"`
	PollInterval         *int     `json:"poll_interval"`
	CheckInterval        *int     `json:"check_interval"`
	InfoInterval         *int     `json:"info_interval"`
	InterfaceInterval    *int     `json:"interface_interval"`
	LogInterval          *int     `json:"log_interval"`
	UpdateCheckInterval  *int     `json:"update_check_interval"`
	UpdateCheckTime      string   `json:"update_check_time"`
	Channel              string   `json:"channel"`
	AutoUpdate           *bool    `json:"auto_update"`
	UpdateDelayDays      *int     `json:"update_delay_days"`
	MaintenanceStart     string   `json:"maintenance_start"`
	MaintenanceEnd       string   `json:"maintenance_end"`
	AllowedWeekdays      string   `json:"allowed_weekdays"`
	Priority             *int     `json:"priority"`
	Critical             *bool    `json:"critical"`
	AllowCriticalAuto    *bool    `json:"allow_critical_auto"`
	RouterbootAuto       *bool    `json:"routerboot_auto"`
	BackupEnabled        *bool    `json:"backup_enabled"`
	BackupSchedule       string   `json:"backup_schedule"`
	BackupFrequency      *string  `json:"backup_frequency"`
	BackupWeekday        *int     `json:"backup_weekday"`
	BackupMonthday       *int     `json:"backup_monthday"`
	BackupRetentionDays  *int     `json:"backup_retention_days"`
	NotificationsEnabled *bool    `json:"notifications_enabled"`
	MonitorInterfaces    []string `json:"monitor_interfaces"`
	CheckTargets         []string `json:"check_targets"`
	HostKey              string   `json:"host_key,omitempty"`
	HostKeyFingerprint   string   `json:"host_key_fingerprint,omitempty"`
}

// Preview is the result of a connection test / fingerprint scan.
type Preview struct {
	Fingerprint string               `json:"fingerprint"`
	HostKey     string               `json:"host_key"`
	Identity    string               `json:"identity"`
	Model       string               `json:"model"`
	BoardName   string               `json:"board_name"`
	Serial      string               `json:"serial"`
	Version     string               `json:"version"`
	RouterOS7   bool                 `json:"routeros7"`
	Compatible  bool                 `json:"compatible"`
	Message     string               `json:"message"`
	System      *routeros.SystemInfo `json:"system,omitempty"`
}

var (
	hostnameRe = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]{0,251}[A-Za-z0-9])?$`)
	usernameRe = regexp.MustCompile(`^[A-Za-z0-9._@-]{1,64}$`)
	tagNameRe  = regexp.MustCompile(`^[^\x00-\x1f]{1,64}$`)
)

// ValidateHost checks an IPv4/IPv6 address or DNS hostname.
func ValidateHost(host string) error {
	host = strings.TrimSpace(host)
	if host == "" {
		return fmt.Errorf("host is required")
	}
	if len(host) > 253 {
		return fmt.Errorf("host is too long")
	}
	if ip := net.ParseIP(host); ip != nil {
		return nil
	}
	if net.ParseIP(strings.Trim(host, "[]")) != nil {
		return nil
	}
	if !hostnameRe.MatchString(host) || strings.Contains(host, "..") {
		return fmt.Errorf("host must be an IP address or a valid hostname")
	}
	return nil
}

// ValidateUsername checks the RouterOS login.
func ValidateUsername(username string) error {
	if !usernameRe.MatchString(username) {
		return fmt.Errorf("username may contain letters, digits, dot, underscore, dash and @ (1-64 characters)")
	}
	return nil
}

// ValidateInterfaceName accepts RouterOS interface names without control chars.
func ValidateInterfaceName(name string) error {
	if name == "" || len(name) > 64 || strings.ContainsAny(name, "\x00\r\n") {
		return fmt.Errorf("invalid interface name")
	}
	return nil
}

// ValidateInput normalises and validates device input.
func ValidateInput(in *Input) error {
	in.Name = strings.TrimSpace(in.Name)
	in.Host = strings.TrimSpace(in.Host)
	in.Username = strings.TrimSpace(in.Username)
	in.Description = strings.TrimSpace(in.Description)
	if in.Port == 0 {
		in.Port = 22
	}
	if in.Name == "" || len(in.Name) > 100 {
		return fmt.Errorf("device name is required (max 100 characters)")
	}
	if err := ValidateHost(in.Host); err != nil {
		return err
	}
	if in.Port < 1 || in.Port > 65535 {
		return fmt.Errorf("port must be between 1 and 65535")
	}
	if err := ValidateUsername(in.Username); err != nil {
		return err
	}
	if len(in.Description) > 2000 {
		return fmt.Errorf("description is too long")
	}
	if in.Channel == "" {
		in.Channel = "long-term"
	}
	channel, err := routeros.NormalizeChannel(in.Channel)
	if err != nil {
		return err
	}
	in.Channel = channel
	if in.UpdateCheckTime == "" {
		in.UpdateCheckTime = "10:00"
	}
	if _, _, err := scheduler.ParseClock(in.UpdateCheckTime); err != nil {
		return fmt.Errorf("update check time: %w", err)
	}
	if in.MaintenanceStart == "" {
		in.MaintenanceStart = "03:00"
	}
	if in.MaintenanceEnd == "" {
		in.MaintenanceEnd = "05:00"
	}
	if _, _, err := scheduler.ParseClock(in.MaintenanceStart); err != nil {
		return fmt.Errorf("maintenance start: %w", err)
	}
	if _, _, err := scheduler.ParseClock(in.MaintenanceEnd); err != nil {
		return fmt.Errorf("maintenance end: %w", err)
	}
	if in.AllowedWeekdays == "" {
		in.AllowedWeekdays = "1,2,3,4,5,6,7"
	}
	if _, err := scheduler.ParseWeekdays(in.AllowedWeekdays); err != nil {
		return err
	}
	if in.BackupSchedule == "" {
		in.BackupSchedule = "03:00"
	}
	if _, _, err := scheduler.ParseClock(in.BackupSchedule); err != nil {
		return fmt.Errorf("backup schedule: %w", err)
	}
	if in.BackupFrequency != nil {
		if v := strings.TrimSpace(*in.BackupFrequency); v != "" {
			freq, err := scheduler.NormalizeFrequency(v)
			if err != nil {
				return fmt.Errorf("backup frequency: %w", err)
			}
			*in.BackupFrequency = freq
		}
	}
	if in.BackupWeekday != nil && (*in.BackupWeekday < 0 || *in.BackupWeekday > 7) {
		return fmt.Errorf("backup weekday must be between 1 and 7 (0 inherits the default)")
	}
	if in.BackupMonthday != nil && (*in.BackupMonthday < 0 || *in.BackupMonthday > 31) {
		return fmt.Errorf("backup month day must be between 1 and 31 (0 inherits the default)")
	}
	if in.Priority != nil && (*in.Priority < 1 || *in.Priority > 10000) {
		return fmt.Errorf("priority must be between 1 and 10000")
	}
	if in.UpdateDelayDays != nil && (*in.UpdateDelayDays < 0 || *in.UpdateDelayDays > 90) {
		return fmt.Errorf("update delay must be between 0 and 90 days")
	}
	if in.BackupRetentionDays != nil && (*in.BackupRetentionDays < 1 || *in.BackupRetentionDays > 3650) {
		return fmt.Errorf("backup retention must be between 1 and 3650 days")
	}
	for _, n := range in.MonitorInterfaces {
		if err := ValidateInterfaceName(n); err != nil {
			return err
		}
	}
	for _, t := range in.CheckTargets {
		if err := ValidateHost(t); err != nil {
			return fmt.Errorf("check target %q: %w", t, err)
		}
	}
	if in.Password != nil && *in.Password != "" && len(*in.Password) > 512 {
		return fmt.Errorf("password is too long")
	}
	return nil
}

func boolPtr(v bool) *bool       { return &v }
func intPtr(v int) *int          { return &v }
func stringPtr(v string) *string { return &v }
func vOr[T any](p *T, def T) T {
	if p == nil {
		return def
	}
	return *p
}

func marshalStrings(v []string) string {
	if v == nil {
		v = []string{}
	}
	b, _ := json.Marshal(v)
	return string(b)
}

func unmarshalStrings(s string) []string {
	var out []string
	if err := json.Unmarshal([]byte(s), &out); err != nil || out == nil {
		return []string{}
	}
	return out
}
