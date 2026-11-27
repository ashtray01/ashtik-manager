// Package routeros contains the SSH transport for MikroTik RouterOS 7 and
// parsers for the textual output of its console commands.
//
// Design notes:
//   - Only fixed command templates are ever sent. No user-controlled string is
//     concatenated into a command; generated identifiers are validated.
//   - RouterOS is not a Linux shell; only RouterOS menu commands are used.
//   - All output is sanitised (CRLF, ANSI escapes) and size limited.
//   - The command channel is an SSH "exec" session per command: it is
//     deterministic, avoids prompt parsing and works on RouterOS 7.
package routeros

// SystemInfo is the static description of a device.
type SystemInfo struct {
	HealthUnsupported bool              `json:"-"`
	Identity          string            `json:"identity"`
	Resource          ResourceInfo      `json:"resource"`
	RouterBOOT        *RouterBoardInfo  `json:"routerboard,omitempty"`
	Health            map[string]string `json:"health"`
	Packages          []Package         `json:"packages"`
}

// ResourceInfo mirrors /system resource print.
type ResourceInfo struct {
	Uptime        string   `json:"uptime"`
	Version       string   `json:"version"`
	BuildTime     string   `json:"build_time"`
	FreeMemory    int64    `json:"free_memory"`
	TotalMemory   int64    `json:"total_memory"`
	CPU           string   `json:"cpu"`
	CPUCount      int      `json:"cpu_count"`
	CPUFrequency  int64    `json:"cpu_frequency"`
	CPULoad       *float64 `json:"cpu_load,omitempty"`
	FreeDisk      int64    `json:"free_disk"`
	TotalDisk     int64    `json:"total_disk"`
	Architecture  string   `json:"architecture"`
	BoardName     string   `json:"board_name"`
	Platform      string   `json:"platform"`
	UptimeSeconds int64    `json:"uptime_seconds"`
}

// RouterBoardInfo mirrors /system routerboard print.
type RouterBoardInfo struct {
	Routerboard     bool   `json:"routerboard"`
	Model           string `json:"model"`
	Serial          string `json:"serial"`
	Revision        string `json:"revision"`
	FirmwareType    string `json:"firmware_type"`
	FactoryFirmware string `json:"factory_firmware"`
	CurrentFirmware string `json:"current_firmware"`
	UpgradeFirmware string `json:"upgrade_firmware"`
	CurrentRevision string `json:"current_revision"`
	UpgradeRevision string `json:"upgrade_revision"`
}

// Package is one row of /system package print.
type Package struct {
	Name      string `json:"name"`
	Version   string `json:"version"`
	BuildTime string `json:"build_time"`
	Disabled  bool   `json:"disabled"`
	Scheduled string `json:"scheduled"`
}

// Interface is one row of /interface print (with statistics when available).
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
	Dynamic   bool   `json:"dynamic"`
}

// UpdateStatus mirrors /system package update print.
type UpdateStatus struct {
	Channel          string `json:"channel"`
	InstalledVersion string `json:"installed_version"`
	LatestVersion    string `json:"latest_version"`
	Status           string `json:"status"`
}

// IPAddress is an IPv4 or IPv6 address row (read-only view).
type IPAddress struct {
	Address   string `json:"address"`
	Network   string `json:"network"`
	Interface string `json:"interface"`
	Disabled  bool   `json:"disabled"`
	Dynamic   bool   `json:"dynamic"`
	Comment   string `json:"comment"`
}

// Route is a routing table row (read-only view).
type Route struct {
	DstAddress string `json:"dst_address"`
	Gateway    string `json:"gateway"`
	Distance   int    `json:"distance"`
	Active     bool   `json:"active"`
	Dynamic    bool   `json:"dynamic"`
	Disabled   bool   `json:"disabled"`
	Table      string `json:"table"`
	Comment    string `json:"comment"`
}

// DHCPLease is one DHCP lease row.
type DHCPLease struct {
	Address   string `json:"address"`
	MAC       string `json:"mac"`
	Hostname  string `json:"hostname"`
	Status    string `json:"status"`
	Server    string `json:"server"`
	ExpiresIn string `json:"expires_in"`
	Comment   string `json:"comment"`
	Dynamic   bool   `json:"dynamic"`
}

// DHCPServer is one DHCP server definition.
type DHCPServer struct {
	Name      string `json:"name"`
	Interface string `json:"interface"`
	Pool      string `json:"pool"`
	LeaseTime string `json:"lease_time"`
	Disabled  bool   `json:"disabled"`
	Comment   string `json:"comment"`
}

// DHCPOverview contains servers and leases.
type DHCPOverview struct {
	Servers []DHCPServer `json:"servers"`
	Leases  []DHCPLease  `json:"leases"`
}

// VPNPeer is a redacted representation of a VPN peer or session. Secret
// material (keys, passwords, pre-shared keys) is never returned.
type VPNPeer struct {
	Kind      string `json:"kind"`
	Name      string `json:"name"`
	Interface string `json:"interface"`
	Remote    string `json:"remote_address"`
	Local     string `json:"local_address"`
	State     string `json:"state"`
	Uptime    string `json:"uptime"`
	Comment   string `json:"comment"`
}

// LogEntry is one system log record.
type LogEntry struct {
	Time     string `json:"time"`
	Topics   string `json:"topics"`
	Message  string `json:"message"`
	Received int64  `json:"received"`
}

// Features describes capabilities probed on the device.
type Features struct {
	HealthUnsupportedVersion string `json:"health_unsupported_version,omitempty"`
	RouterBoard              bool   `json:"routerboard"`
	Health                   bool   `json:"health"`
	WireGuard                bool   `json:"wireguard"`
	IPsec                    bool   `json:"ipsec"`
	DHCP                     bool   `json:"dhcp"`
	PPP                      bool   `json:"ppp"`
	CHR                      bool   `json:"chr"`
	RouterOS7                bool   `json:"routeros7"`
}
