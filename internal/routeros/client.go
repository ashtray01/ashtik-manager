package routeros

import (
	"context"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Fixed command templates. These are the only RouterOS commands the
// application ever sends. User input is never concatenated into them.
const (
	cmdIdentity        = "/system identity print"
	cmdResource        = "/system resource print"
	cmdRouterBoard     = "/system routerboard print"
	cmdHealth          = "/system health print"
	cmdPackages        = "/system package print detail without-paging"
	cmdUpdatePrint     = "/system package update print"
	cmdUpdateCheck     = "/system package update check-for-updates"
	cmdUpdateInstall   = "/system package update install"
	cmdInterfaces      = "/interface print stats-detail without-paging"
	cmdInterfacesPlain = "/interface print detail without-paging"
	cmdEthernet        = "/interface ethernet print detail without-paging"
	cmdIPv4Addresses   = "/ip address print detail without-paging"
	cmdIPv6Addresses   = "/ipv6 address print detail without-paging"
	cmdIPv4Routes      = "/ip route print detail without-paging"
	cmdIPv6Routes      = "/ipv6 route print detail without-paging"
	cmdBootUpgrade     = "/system routerboard upgrade"
	cmdReboot          = "/system reboot"
	cmdDHCPLeases      = "/ip dhcp-server lease print detail without-paging"
	cmdDHCPServers     = "/ip dhcp-server print detail without-paging"
	cmdWireGuardPeers  = "/interface wireguard peers print detail without-paging"
	cmdIPsecPeers      = "/ip ipsec active-peers print detail without-paging"
	cmdPPPActive       = "/ppp active print detail without-paging"
	cmdLogs            = "/log print detail without-paging"
	cmdProbeWireGuard  = "/interface wireguard print"
	cmdProbeIPsec      = "/ip ipsec profile print"
	cmdProbeDHCP       = "/ip dhcp-server print"
	cmdProbePPP        = "/ppp active print"
)

// Exported command identifiers. They allow mock transports and tests to refer
// to commands without duplicating string literals.
const (
	CmdIdentity          = cmdIdentity
	CmdResource          = cmdResource
	CmdRouterBoard       = cmdRouterBoard
	CmdHealth            = cmdHealth
	CmdPackages          = cmdPackages
	CmdUpdatePrint       = cmdUpdatePrint
	CmdUpdateCheck       = cmdUpdateCheck
	CmdUpdateInstall     = cmdUpdateInstall
	CmdInterfaces        = cmdInterfaces
	CmdInterfacesPlain   = cmdInterfacesPlain
	CmdEthernet          = cmdEthernet
	CmdIPv4Addresses     = cmdIPv4Addresses
	CmdIPv6Addresses     = cmdIPv6Addresses
	CmdIPv4Routes        = cmdIPv4Routes
	CmdIPv6Routes        = cmdIPv6Routes
	CmdRouterBootUpgrade = cmdBootUpgrade
	CmdReboot            = cmdReboot
	CmdDHCPLeases        = cmdDHCPLeases
	CmdDHCPServers       = cmdDHCPServers
	CmdWireGuardPeers    = cmdWireGuardPeers
	CmdIPsecPeers        = cmdIPsecPeers
	CmdPPPActive         = cmdPPPActive
	CmdLogs              = cmdLogs
	CmdProbeWireGuard    = cmdProbeWireGuard
	CmdProbeIPsec        = cmdProbeIPsec
	CmdProbeDHCP         = cmdProbeDHCP
	CmdProbePPP          = cmdProbePPP
)

// FileStat describes a file on the router.
type FileStat struct {
	Name         string
	Size         int64
	LastModified string
}

// Client provides parsed RouterOS operations on top of a Transport.
type Client struct {
	t   Transport
	now func() time.Time
}

// NewClient wraps a transport.
func NewClient(t Transport) *Client {
	return &Client{t: t, now: time.Now}
}

// Transport returns the underlying transport (used by backup download).
func (c *Client) Transport() Transport { return c.t }

// Connect establishes the connection.
func (c *Client) Connect(ctx context.Context) error { return c.t.Connect(ctx) }

// Exec runs a raw fixed command. Only constants defined in this package are
// passed here by callers.
func (c *Client) Exec(ctx context.Context, command string) (string, error) {
	return c.t.Exec(ctx, command)
}

// Identity returns /system identity print name.
func (c *Client) Identity(ctx context.Context) (string, error) {
	out, err := c.t.Exec(ctx, cmdIdentity)
	if err != nil {
		return "", err
	}
	kv := ParseKeyValue(out)
	return kv["name"], nil
}

// Resource returns parsed /system resource print.
func (c *Client) Resource(ctx context.Context) (ResourceInfo, error) {
	out, err := c.t.Exec(ctx, cmdResource)
	if err != nil {
		return ResourceInfo{}, err
	}
	return parseResource(out), nil
}

// RouterBoard returns parsed /system routerboard print, or nil when the
// command is not available (e.g. CHR).
func (c *Client) RouterBoard(ctx context.Context) (*RouterBoardInfo, error) {
	out, err := c.t.Exec(ctx, cmdRouterBoard)
	if err != nil {
		if IsKind(err, KindUnsupported) {
			return nil, nil
		}
		return nil, err
	}
	kv := ParseKeyValue(out)
	if len(kv) == 0 {
		return nil, nil
	}
	rb := &RouterBoardInfo{
		Routerboard:     kvBool(kv, "routerboard"),
		Model:           kv["model"],
		Serial:          kv["serial-number"],
		Revision:        kv["revision"],
		FirmwareType:    kv["firmware-type"],
		FactoryFirmware: kv["factory-firmware"],
		CurrentFirmware: kv["current-firmware"],
		UpgradeFirmware: kv["upgrade-firmware"],
		CurrentRevision: kv["current-revision"],
		UpgradeRevision: kv["upgrade-revision"],
	}
	if !rb.Routerboard && rb.Model == "" {
		return nil, nil
	}
	return rb, nil
}

// Health returns raw health readings. Unsupported health menus are ignored.
func (c *Client) Health(ctx context.Context) map[string]string {
	health, _ := c.ReadHealth(ctx)
	return health
}

func (c *Client) ReadHealth(ctx context.Context) (map[string]string, bool) {
	out, err := c.t.Exec(ctx, cmdHealth)
	message := strings.ToLower(out)
	if err != nil && IsKind(err, KindUnsupported) {
		message += " " + strings.ToLower(err.Error())
	}
	for _, reason := range []string{"bad command", "no such command", "unknown command", "invalid command"} {
		if strings.Contains(message, reason) {
			return nil, true
		}
	}
	if err != nil {
		return nil, false
	}
	return ParseHealth(out), false
}

// Packages returns installed packages.
func (c *Client) Packages(ctx context.Context) []Package {
	out, err := c.t.Exec(ctx, cmdPackages)
	if err != nil {
		return nil
	}
	records := ParseRecords(out)
	pkgs := make([]Package, 0, len(records))
	for _, r := range records {
		name := Field(r.Fields, "name")
		if name == "" {
			continue
		}
		pkgs = append(pkgs, Package{
			Name:      name,
			Version:   Field(r.Fields, "version"),
			BuildTime: Field(r.Fields, "build-time"),
			Disabled:  strings.Contains(r.Flags, "X") || fieldBool(r.Fields, "disabled"),
			Scheduled: Field(r.Fields, "scheduled"),
		})
	}
	return pkgs
}

// System collects identity, resources, routerboard, health and packages.
// Identity and resource are mandatory; the rest is best effort so a partial
// menu (CHR, missing health sensors) does not fail the poll.
func (c *Client) System(ctx context.Context) (SystemInfo, error) {
	return c.SystemForVersion(ctx, "")
}

func (c *Client) SystemForVersion(ctx context.Context, unsupportedVersion string) (SystemInfo, error) {
	var info SystemInfo

	identity, err := c.Identity(ctx)
	if err != nil {
		return info, err
	}
	info.Identity = identity

	res, err := c.Resource(ctx)
	if err != nil {
		return info, err
	}
	info.Resource = res

	if rb, err := c.RouterBoard(ctx); err == nil {
		info.RouterBOOT = rb
	}
	info.HealthUnsupported = unsupportedVersion != "" && unsupportedVersion == res.Version
	if !info.HealthUnsupported {
		info.Health, info.HealthUnsupported = c.ReadHealth(ctx)
	}
	info.Packages = c.Packages(ctx)
	return info, nil
}

func parseResource(out string) ResourceInfo {
	kv := ParseKeyValue(out)
	res := ResourceInfo{
		Uptime:       kv["uptime"],
		Version:      kv["version"],
		BuildTime:    kv["build-time"],
		CPU:          kv["cpu"],
		CPUCount:     int(kvInt(kv, "cpu-count")),
		Architecture: kv["architecture-name"],
		BoardName:    kv["board-name"],
		Platform:     kv["platform"],
	}
	res.FreeMemory, _ = ParseSize(kv["free-memory"])
	res.TotalMemory, _ = ParseSize(kv["total-memory"])
	res.FreeDisk, _ = ParseSize(kv["free-hdd-space"])
	res.TotalDisk, _ = ParseSize(kv["total-hdd-space"])
	if n, ok := ParseInt(kv["cpu-frequency"]); ok {
		res.CPUFrequency = n
	}
	if f, ok := ParsePercent(kv["cpu-load"]); ok {
		res.CPULoad = &f
	}
	if n, ok := ParseDuration(kv["uptime"]); ok {
		res.UptimeSeconds = n
	}
	return res
}

// ParseSystemInfo parses a combined fixture (kept for tests and imports).
func ParseSystemInfo(identityOut, resourceOut, routerboardOut, healthOut, packagesOut string) SystemInfo {
	info := SystemInfo{
		Identity: ParseKeyValue(identityOut)["name"],
		Resource: parseResource(resourceOut),
		Health:   ParseHealth(healthOut),
	}
	if kv := ParseKeyValue(routerboardOut); len(kv) > 0 {
		info.RouterBOOT = &RouterBoardInfo{
			Routerboard:     kvBool(kv, "routerboard"),
			Model:           kv["model"],
			Serial:          kv["serial-number"],
			CurrentFirmware: kv["current-firmware"],
			UpgradeFirmware: kv["upgrade-firmware"],
			FactoryFirmware: kv["factory-firmware"],
			FirmwareType:    kv["firmware-type"],
			Revision:        kv["revision"],
		}
	}
	for _, r := range ParseRecords(packagesOut) {
		if n := Field(r.Fields, "name"); n != "" {
			info.Packages = append(info.Packages, Package{
				Name:      n,
				Version:   Field(r.Fields, "version"),
				BuildTime: Field(r.Fields, "build-time"),
				Disabled:  strings.Contains(r.Flags, "X"),
			})
		}
	}
	return info
}

// Interfaces returns interfaces with counters (nil when unavailable).
//
// RouterOS 7.16 prints interface metadata and counters in separate views:
// /interface print detail has type, MTU, MAC and flags but no counters, and
// /interface print stats-detail has only counters. Both are fetched and merged
// by name.
func (c *Client) Interfaces(ctx context.Context) ([]Interface, error) {
	metaOut, err := c.t.Exec(ctx, cmdInterfacesPlain)
	if err != nil {
		return nil, err
	}
	list := parseInterfaces(metaOut)

	needCounters := false
	for i := range list {
		if list[i].RxBytes == nil || list[i].TxBytes == nil {
			needCounters = true
			break
		}
	}
	if needCounters {
		if statsOut, err := c.t.Exec(ctx, cmdInterfaces); err == nil {
			byName := make(map[string]int, len(list))
			for i := range list {
				byName[list[i].Name] = i
			}
			for _, r := range ParseRecords(statsOut) {
				if i, ok := byName[Field(r.Fields, "name")]; ok {
					applyCounters(&list[i], r.Fields)
				}
			}
		}
	}

	// Link speed lives in the ethernet menu; merge it when available.
	if out, err := c.t.Exec(ctx, cmdEthernet); err == nil {
		speeds := map[string]int64{}
		for _, r := range ParseRecords(out) {
			name := Field(r.Fields, "name")
			if name == "" {
				continue
			}
			if mbps, ok := ParseSpeedMbps(Field(r.Fields, "speed")); ok {
				speeds[name] = mbps
			}
		}
		for i := range list {
			if list[i].LinkSpeed == 0 {
				list[i].LinkSpeed = speeds[list[i].Name]
			}
		}
	}
	return list, nil
}

func parseInterfaces(out string) []Interface {
	records := ParseRecords(out)
	list := make([]Interface, 0, len(records))
	for _, r := range records {
		name := Field(r.Fields, "name")
		if name == "" {
			continue
		}
		iface := Interface{
			Name:     name,
			Type:     Field(r.Fields, "type"),
			Comment:  Field(r.Fields, "comment"),
			MAC:      Field(r.Fields, "mac-address"),
			MTU:      int(fieldInt(r.Fields, "actual-mtu", "mtu")),
			Running:  fieldBool(r.Fields, "running") || strings.Contains(r.Flags, "R"),
			Disabled: fieldBool(r.Fields, "disabled") || strings.Contains(r.Flags, "X"),
			Dynamic:  fieldBool(r.Fields, "dynamic") || strings.Contains(r.Flags, "D"),
		}
		applyCounters(&iface, r.Fields)
		if mbps, ok := ParseSpeedMbps(Field(r.Fields, "speed")); ok {
			iface.LinkSpeed = mbps
		}
		list = append(list, iface)
	}
	return list
}

// applyCounters copies the counters of one stats-detail record onto iface.
func applyCounters(iface *Interface, f map[string]string) {
	if v := fieldIntPtr(f, "rx-byte", "fp-rx-byte"); v != nil {
		iface.RxBytes = v
	}
	if v := fieldIntPtr(f, "tx-byte", "fp-tx-byte"); v != nil {
		iface.TxBytes = v
	}
	if v := fieldIntPtr(f, "rx-packet", "fp-rx-packet"); v != nil {
		iface.RxPackets = v
	}
	if v := fieldIntPtr(f, "tx-packet", "fp-tx-packet"); v != nil {
		iface.TxPackets = v
	}
	if v := fieldIntPtr(f, "rx-error"); v != nil {
		iface.RxErrors = v
	}
	if v := fieldIntPtr(f, "tx-error"); v != nil {
		iface.TxErrors = v
	}
	if v := fieldIntPtr(f, "rx-drop"); v != nil {
		iface.RxDrops = v
	}
	if v := fieldIntPtr(f, "tx-drop"); v != nil {
		iface.TxDrops = v
	}
}

// UpdateStatus returns /system package update print.
func (c *Client) UpdateStatus(ctx context.Context) (UpdateStatus, error) {
	out, err := c.t.Exec(ctx, cmdUpdatePrint)
	if err != nil {
		return UpdateStatus{}, err
	}
	kv := ParseKeyValue(out)
	st := UpdateStatus{
		Channel:          kv["channel"],
		InstalledVersion: kv["installed-version"],
		LatestVersion:    kv["latest-version"],
		Status:           kv["status"],
	}
	if st.InstalledVersion == "" {
		return st, NewError(KindParse, "update-print", "installed-version is missing in update output", nil)
	}
	return st, nil
}

// CheckForUpdates triggers a check and polls until RouterOS finishes. It never
// relies on a single fixed sleep; it waits for the status to change.
func (c *Client) CheckForUpdates(ctx context.Context, timeout time.Duration) (UpdateStatus, error) {
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	if _, err := c.t.Exec(ctx, cmdUpdateCheck); err != nil {
		return UpdateStatus{}, err
	}

	deadline := time.Now().Add(timeout)
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()

	var last UpdateStatus
	for {
		st, err := c.UpdateStatus(ctx)
		if err == nil {
			last = st
			status := strings.ToLower(st.Status)
			checking := strings.Contains(status, "checking") || strings.Contains(status, "finding")
			failed := strings.Contains(status, "could not") || strings.Contains(status, "error") || strings.Contains(status, "failed")
			if failed {
				return st, NewError(KindCommand, "update-check", "RouterOS could not check for updates: "+st.Status, nil)
			}
			if !checking && st.LatestVersion != "" {
				return st, nil
			}
		}
		if time.Now().After(deadline) {
			return last, NewError(KindTimeout, "update-check", "timed out waiting for the update check to finish", ctx.Err())
		}
		select {
		case <-ctx.Done():
			return last, &Error{Kind: KindTimeout, Op: "update-check", Message: "update check cancelled", Err: ctx.Err()}
		case <-ticker.C:
		}
	}
}

// sendDangerous sends a command that may reboot the device and close the
// connection. Network-level interruption after the command was sent is not an
// error: verification decides the real outcome.
func (c *Client) sendDangerous(ctx context.Context, command string) error {
	if err := c.t.Connect(ctx); err != nil {
		return err
	}
	_, err := c.t.Exec(ctx, command)
	if err == nil {
		return nil
	}
	if IsKind(err, KindNetwork) || IsKind(err, KindTimeout) {
		return nil
	}
	if strings.Contains(strings.ToLower(err.Error()), "eof") || strings.Contains(strings.ToLower(err.Error()), "connection") {
		return nil
	}
	return err
}

// InstallUpdate sends the standard RouterOS install command.
func (c *Client) InstallUpdate(ctx context.Context) error {
	return c.sendDangerous(ctx, cmdUpdateInstall)
}

// RouterBootUpgrade sends the RouterBOOT upgrade command (no reboot).
func (c *Client) RouterBootUpgrade(ctx context.Context) error {
	return c.sendDangerous(ctx, cmdBootUpgrade)
}

// Reboot sends a reboot command.
func (c *Client) Reboot(ctx context.Context) error {
	return c.sendDangerous(ctx, cmdReboot)
}

// Addresses returns IPv4 (v6=false) or IPv6 address rows.
func (c *Client) Addresses(ctx context.Context, v6 bool) ([]IPAddress, error) {
	cmd := cmdIPv4Addresses
	if v6 {
		cmd = cmdIPv6Addresses
	}
	out, err := c.t.Exec(ctx, cmd)
	if err != nil {
		if IsKind(err, KindUnsupported) {
			return []IPAddress{}, nil
		}
		return nil, err
	}
	var list []IPAddress
	for _, r := range ParseRecords(out) {
		iface := Field(r.Fields, "interface")
		addr := Field(r.Fields, "address")
		if iface == "" && addr == "" {
			continue
		}
		list = append(list, IPAddress{
			Address:   addr,
			Network:   Field(r.Fields, "network"),
			Interface: iface,
			Disabled:  fieldBool(r.Fields, "disabled") || strings.Contains(r.Flags, "X"),
			Dynamic:   fieldBool(r.Fields, "dynamic") || strings.Contains(r.Flags, "D"),
			Comment:   r.Comment,
		})
	}
	return list, nil
}

// Routes returns IPv4 (v6=false) or IPv6 routes.
func (c *Client) Routes(ctx context.Context, v6 bool) ([]Route, error) {
	cmd := cmdIPv4Routes
	if v6 {
		cmd = cmdIPv6Routes
	}
	out, err := c.t.Exec(ctx, cmd)
	if err != nil {
		if IsKind(err, KindUnsupported) {
			return []Route{}, nil
		}
		return nil, err
	}
	var list []Route
	for _, r := range ParseRecords(out) {
		dst := Field(r.Fields, "dst-address")
		gw := Field(r.Fields, "gateway")
		if dst == "" && gw == "" {
			continue
		}
		list = append(list, Route{
			DstAddress: dst,
			Gateway:    gw,
			Distance:   int(fieldInt(r.Fields, "distance")),
			Active:     fieldBool(r.Fields, "active") || strings.Contains(r.Flags, "A"),
			Dynamic:    fieldBool(r.Fields, "dynamic") || strings.Contains(r.Flags, "D"),
			Disabled:   fieldBool(r.Fields, "disabled") || strings.Contains(r.Flags, "X"),
			Table:      Field(r.Fields, "routing-table"),
			Comment:    r.Comment,
		})
	}
	return list, nil
}

// DHCPServers returns DHCP servers.
func (c *Client) DHCPServers(ctx context.Context) ([]DHCPServer, error) {
	out, err := c.t.Exec(ctx, cmdDHCPServers)
	if err != nil {
		if IsKind(err, KindUnsupported) {
			return []DHCPServer{}, nil
		}
		return nil, err
	}
	var list []DHCPServer
	for _, r := range ParseRecords(out) {
		name := Field(r.Fields, "name")
		if name == "" {
			continue
		}
		list = append(list, DHCPServer{
			Name:      name,
			Interface: Field(r.Fields, "interface"),
			Pool:      Field(r.Fields, "address-pool"),
			LeaseTime: Field(r.Fields, "lease-time"),
			Disabled:  fieldBool(r.Fields, "disabled") || strings.Contains(r.Flags, "X"),
			Comment:   r.Comment,
		})
	}
	return list, nil
}

// DHCPLeases returns DHCP leases.
func (c *Client) DHCPLeases(ctx context.Context) ([]DHCPLease, error) {
	out, err := c.t.Exec(ctx, cmdDHCPLeases)
	if err != nil {
		if IsKind(err, KindUnsupported) {
			return []DHCPLease{}, nil
		}
		return nil, err
	}
	var list []DHCPLease
	for _, r := range ParseRecords(out) {
		addr := Field(r.Fields, "address")
		mac := Field(r.Fields, "mac-address")
		if addr == "" && mac == "" {
			continue
		}
		list = append(list, DHCPLease{
			Address:   addr,
			MAC:       mac,
			Hostname:  Field(r.Fields, "host-name", "hostname"),
			Status:    Field(r.Fields, "status"),
			Server:    Field(r.Fields, "server"),
			ExpiresIn: Field(r.Fields, "expires-after"),
			Comment:   r.Comment,
			Dynamic:   fieldBool(r.Fields, "dynamic") || strings.Contains(r.Flags, "D"),
		})
	}
	return list, nil
}

// VPN returns WireGuard peers, active IPsec peers and active PPP sessions.
// Secret fields are deliberately not copied into the result.
func (c *Client) VPN(ctx context.Context) ([]VPNPeer, error) {
	var peers []VPNPeer

	if out, err := c.t.Exec(ctx, cmdWireGuardPeers); err == nil {
		for _, r := range ParseRecords(out) {
			publicKey := Field(r.Fields, "public-key")
			name := r.Comment
			if name == "" && len(publicKey) > 12 {
				name = publicKey[:12] + "…"
			}
			endpoint := Field(r.Fields, "endpoint-address")
			if port := Field(r.Fields, "endpoint-port"); port != "" && endpoint != "" {
				endpoint += ":" + port
			}
			state := "no handshake"
			if hs := Field(r.Fields, "last-handshake"); hs != "" {
				state = "handshake " + hs
			}
			peers = append(peers, VPNPeer{
				Kind:      "wireguard",
				Name:      name,
				Interface: Field(r.Fields, "interface"),
				Remote:    endpoint,
				State:     state,
				Comment:   r.Comment,
			})
		}
	}

	if out, err := c.t.Exec(ctx, cmdIPsecPeers); err == nil {
		for _, r := range ParseRecords(out) {
			peers = append(peers, VPNPeer{
				Kind:    "ipsec",
				Name:    Field(r.Fields, "identity", "remote-address"),
				Remote:  Field(r.Fields, "remote-address"),
				Local:   Field(r.Fields, "local-address"),
				State:   Field(r.Fields, "state"),
				Uptime:  Field(r.Fields, "uptime"),
				Comment: r.Comment,
			})
		}
	}

	if out, err := c.t.Exec(ctx, cmdPPPActive); err == nil {
		for _, r := range ParseRecords(out) {
			service := Field(r.Fields, "service")
			kind := "ppp"
			switch strings.ToLower(service) {
			case "l2tp":
				kind = "l2tp"
			case "sstp":
				kind = "sstp"
			case "pptp":
				kind = "pptp"
			case "ovpn":
				kind = "openvpn"
			}
			peers = append(peers, VPNPeer{
				Kind:    kind,
				Name:    Field(r.Fields, "name"),
				Remote:  Field(r.Fields, "address"),
				State:   "active",
				Uptime:  Field(r.Fields, "uptime"),
				Comment: r.Comment,
			})
		}
	}
	return peers, nil
}

// Logs returns recent system log records.
func (c *Client) Logs(ctx context.Context) ([]LogEntry, error) {
	out, err := c.t.Exec(ctx, cmdLogs)
	if err != nil {
		if IsKind(err, KindUnsupported) {
			return []LogEntry{}, nil
		}
		return nil, err
	}
	return ParseLogRecords(out, c.now().Unix()), nil
}

// ProbeFeatures detects optional menus supported by the device.
func (c *Client) ProbeFeatures(ctx context.Context, info SystemInfo) Features {
	f := Features{
		RouterBoard: info.RouterBOOT != nil && info.RouterBOOT.Routerboard,
		Health:      len(info.Health) > 0,
		CHR:         strings.Contains(strings.ToLower(info.Resource.BoardName), "chr"),
	}
	if info.HealthUnsupported {
		f.HealthUnsupportedVersion = info.Resource.Version
	}
	if v, err := ParseVersion(info.Resource.Version); err == nil {
		f.RouterOS7 = v.Major == 7
	}
	c.probe(ctx, cmdProbeWireGuard, &f.WireGuard)
	c.probe(ctx, cmdProbeIPsec, &f.IPsec)
	c.probe(ctx, cmdProbeDHCP, &f.DHCP)
	c.probe(ctx, cmdProbePPP, &f.PPP)
	return f
}

func (c *Client) probe(ctx context.Context, command string, target *bool) {
	if _, err := c.t.Exec(ctx, command); err == nil {
		*target = true
	}
}

// backupCommandTimeout bounds /export and /system backup save. On low-end
// hardware these operations exceed the command timeout used for polling: an
// /export on a hAP ac lite (mipsbe) measured 18 s against the default 15 s.
const backupCommandTimeout = 3 * time.Minute

// timeoutExecutor is implemented by transports that can run a single command
// with its own timeout. Other transports fall back to Exec.
type timeoutExecutor interface {
	ExecWithTimeout(ctx context.Context, command string, timeout time.Duration) (string, error)
}

func (c *Client) execWithTimeout(ctx context.Context, command string, timeout time.Duration) (string, error) {
	if t, ok := c.t.(timeoutExecutor); ok {
		return t.ExecWithTimeout(ctx, command, timeout)
	}
	return c.t.Exec(ctx, command)
}

// BackupSave creates an encrypted binary backup and returns the remote file
// name (RouterOS appends .backup).
func (c *Client) BackupSave(ctx context.Context, baseName, password string) error {
	if err := SafeFileName(baseName); err != nil {
		return err
	}
	if err := SafeCommandPassword(password); err != nil {
		return err
	}
	cmd := fmt.Sprintf("/system backup save name=%s dont-encrypt=no password=%s", baseName, password)
	_, err := c.execWithTimeout(ctx, cmd, backupCommandTimeout)
	return err
}

// ExportSave creates a text export without sensitive values. RouterOS appends
// .rsc to baseName.
//
// RouterOS 7 hides sensitive values by default and "show-sensitive" is a flag
// that takes no value, so "show-sensitive=no" is a syntax error. The router
// writes such errors only to its own log and still exits 0, which surfaced as a
// wait-file timeout instead of a command failure, so the flag must not be given
// a value here.
func (c *Client) ExportSave(ctx context.Context, baseName string) error {
	if err := SafeFileName(baseName); err != nil {
		return err
	}
	_, err := c.execWithTimeout(ctx, fmt.Sprintf("/export file=%s", baseName), backupCommandTimeout)
	return err
}

// FileStat finds a file by exact name in /file print detail.
func (c *Client) FileStat(ctx context.Context, name string) (FileStat, error) {
	out, err := c.t.Exec(ctx, "/file print detail without-paging")
	if err != nil {
		return FileStat{}, err
	}
	for _, r := range ParseRecords(out) {
		if Field(r.Fields, "name") == name {
			fs := FileStat{Name: name, LastModified: Field(r.Fields, "last-modified")}
			fs.Size, _ = ParseSize(Field(r.Fields, "size"))
			return fs, nil
		}
	}
	return FileStat{}, ErrFileNotFound
}

// filePollInterval is the gap between file-list reads in WaitFile.
//
// WaitFile polls until the file exists and its printed size has stopped
// changing. RouterOS prints sizes in rounded, human-readable units (71.3KiB for
// a 73014-byte file), so the size is only good enough to tell that the file
// exists and has stopped growing; Download verifies the exact length over SFTP.
// Two consecutive reads must agree before the file is accepted.
const filePollInterval = time.Second

// WaitFile polls until the file exists and its size has stopped changing.
func (c *Client) WaitFile(ctx context.Context, name string, timeout time.Duration) (FileStat, error) {
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	deadline := time.Now().Add(timeout)
	var last FileStat
	seen := false
	for {
		if fs, err := c.FileStat(ctx, name); err == nil && fs.Size > 0 {
			if seen && fs.Size == last.Size {
				return fs, nil
			}
			last, seen = fs, true
		} else {
			seen = false
		}
		if time.Now().After(deadline) {
			return FileStat{}, NewError(KindTimeout, "wait-file", "file did not appear or did not finish writing on the device", nil)
		}
		select {
		case <-ctx.Done():
			return FileStat{}, &Error{Kind: KindTimeout, Op: "wait-file", Message: "cancelled", Err: ctx.Err()}
		case <-time.After(filePollInterval):
		}
	}
}

// RemoveFiles deletes generated files from the device.
func (c *Client) RemoveFiles(ctx context.Context, names ...string) error {
	return c.t.Remove(ctx, names...)
}

// DownloadFile streams a backup/export file from the device.
func (c *Client) DownloadFile(ctx context.Context, name string, w io.Writer) (int64, error) {
	return c.t.Download(ctx, name, w)
}

// UploadFile sends a file to the device (restore).
func (c *Client) UploadFile(ctx context.Context, name string, r io.Reader, size int64) error {
	return c.t.Upload(ctx, name, r, size)
}

// RestoreBackup loads a binary backup. RouterOS reboots during the operation.
func (c *Client) RestoreBackup(ctx context.Context, baseName, password string) error {
	if err := SafeFileName(baseName); err != nil {
		return err
	}
	if err := SafeCommandPassword(password); err != nil {
		return err
	}
	return c.sendDangerous(ctx, fmt.Sprintf("/system backup load name=%s password=%s", baseName, password))
}

// CheckCompatible verifies the device runs RouterOS 7.
func CheckCompatible(version string) error {
	v, err := ParseVersion(version)
	if err != nil {
		return fmt.Errorf("cannot parse RouterOS version %q: %w", version, err)
	}
	if v.Major != 7 {
		return fmt.Errorf("RouterOS %d is not supported; RouterOS 7 is required", v.Major)
	}
	return nil
}

// ErrFileNotFound is returned when a requested file is absent.
var ErrFileNotFound = fmt.Errorf("file not found on device")

func kvInt(kv map[string]string, key string) int64 {
	n, _ := ParseInt(kv[key])
	return n
}

func kvBool(kv map[string]string, key string) bool {
	b, _ := ParseBool(kv[key])
	return b
}

// parseFloatUnit extracts the numeric prefix from values like "41C" or "24.1V".
func parseFloatUnit(v string) (float64, bool) {
	v = strings.TrimSpace(v)
	end := 0
	for end < len(v) && (v[end] == '-' || v[end] == '+' || v[end] == '.' || (v[end] >= '0' && v[end] <= '9')) {
		end++
	}
	if end == 0 {
		return 0, false
	}
	f, err := strconv.ParseFloat(v[:end], 64)
	if err != nil {
		return 0, false
	}
	return f, true
}

// HealthNumber extracts a numeric health value by preferring the given keys.
func HealthNumber(health map[string]string, keys ...string) *float64 {
	for _, key := range keys {
		for k, v := range health {
			if strings.EqualFold(k, key) {
				if f, ok := parseFloatUnit(v); ok {
					return &f
				}
			}
		}
	}
	return nil
}

// ActivateRollback selects the prepared fallback of the running partition.
// Only select an unambiguous, installed copy of the requested RouterOS.
func (c *Client) ActivateRollback(ctx context.Context, version string) error {
	out, err := c.t.Exec(ctx, "/partitions print detail without-paging")
	if err != nil {
		return err
	}
	parts := ParseRecords(out)
	var fallback string
	for _, p := range parts {
		if strings.Contains(p.Flags, "R") && strings.Contains(p.Flags, "A") {
			fallback = Field(p.Fields, "fallback-to")
		}
	}
	expected, err := ParseVersion(version)
	if err != nil {
		return err
	}
	for _, p := range parts {
		if fallback == "" || fallback == "etherboot" || strings.ContainsAny(p.Flags, "AR") {
			continue
		}
		name := Field(p.Fields, "name")
		if name != fallback && !(fallback == "next" && len(parts) == 2) {
			continue
		}
		fields := strings.Fields(strings.TrimPrefix(Field(p.Fields, "version"), "RouterOS "))
		if len(fields) == 0 {
			continue
		}
		found, e := ParseVersion(strings.TrimPrefix(fields[0], "v"))
		if e != nil || found.Compare(expected) != 0 {
			continue
		}
		if !regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`).MatchString(name) {
			return fmt.Errorf("unsupported partition name")
		}
		_, err = c.t.Exec(ctx, "/partitions activate [find where name=\""+name+"\"]")
		return err
	}
	return fmt.Errorf("no prepared fallback partition with RouterOS %s", version)
}
