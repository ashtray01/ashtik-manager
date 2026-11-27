package mock

import "github.com/ashtik/ashtik-manager/internal/routeros"

// Realistic RouterOS 7 fixtures used by unit and integration tests. They are
// hand-written to match the documented "print" formats and are not captured
// from production equipment.
const (
	Identity = `name: gw-office`

	ResourceRB5009 = `
                   uptime: 3w4d5h6m7s
                  version: 7.16.2 (stable)
               build-time: 2025-06-15 10:22:31
              free-memory: 742.3MiB
             total-memory: 1024.0MiB
                      cpu: ARM64
                cpu-count: 4
          cpu-frequency: 1400MHz
               cpu-load: 7%
         free-hdd-space: 102.0MiB
        total-hdd-space: 128.0MiB
  write-sect-since-reboot: 12345
         write-sect-total: 987654
               bad-blocks: 0%
        architecture-name: arm64
               board-name: RB5009UG+S+
                 platform: MikroTik
`

	ResourceCHR = `
                   uptime: 1h2m3s
                  version: 7.16.2 (stable)
               build-time: 2025-06-15 10:22:31
              free-memory: 512.0MiB
             total-memory: 1024.0MiB
                      cpu: x86_64
                cpu-count: 2
               cpu-load: 2%
         free-hdd-space: 2048.0MiB
        total-hdd-space: 4096.0MiB
        architecture-name: x86_64
               board-name: CHR
                 platform: MikroTik
`

	RouterBoard = `
       routerboard: yes
             model: RB5009UG+S+
     serial-number: HEA123456AB
     firmware-type: arm64
  factory-firmware: 7.9
  current-firmware: 7.16.2
  upgrade-firmware: 7.16.2
`

	RouterBoardUpgradeAvailable = `
       routerboard: yes
             model: RB5009UG+S+
     serial-number: HEA123456AB
     firmware-type: arm64
  factory-firmware: 7.9
  current-firmware: 7.16.2
  upgrade-firmware: 7.16.4
`

	RouterBoardCHR = `routerboard: no`

	Health = `
        voltage: 24.0V
    temperature: 41C
`

	// HealthTable is the /system health print form of RouterOS 7.16 and later.
	HealthTable = `Columns: NAME, VALUE, TYPE
#  NAME             VALUE  TYPE
0  cpu-temperature     67  C
1  psu1-voltage      24.1  V
2  fan1-speed        4800  RPM
`

	HealthNoSensors = ``

	Packages = `Flags: X - disabled
 0   name="routeros" version="7.16.2" build-time="2025-06-15 10:22:31" scheduled=""
 1   name="wifi-qcom" version="7.16.2" build-time="2025-06-15 10:22:31" scheduled=""
 2 X name="container" version="7.16.2" build-time="2025-06-15 10:22:31" disabled=yes
`

	// InterfacesMeta is the /interface print detail view: type, MTU, MAC and
	// flags, but no counters (RouterOS 7.16 moved them to stats-detail).
	InterfacesMeta = `Flags: X - disabled, R - running, D - dynamic, S - slave
 0  R name="ether1" default-name="ether1" type="ether" mtu=1500 actual-mtu=1500
      mac-address=48:A9:8A:00:11:01 last-link-up-time=2026-11-10 08:00:00 link-downs=0
 1  R name="ether2" default-name="ether2" type="ether" mtu=1500 actual-mtu=1500
      mac-address=48:A9:8A:00:11:02 last-link-up-time=2026-11-10 08:00:00 link-downs=1
 2  R name="bridge1" type="bridge" mtu=1500 actual-mtu=1500
      mac-address=48:A9:8A:00:11:00
 3 X  name="wg0" type="wireguard" mtu=1420 actual-mtu=1420
`

	// Interfaces is the /interface print stats-detail view: counters only, with
	// RouterOS grouping every three digits with a space.
	Interfaces = `Flags: D - DYNAMIC; X - DISABLED; R - RUNNING; S - SLAVE
 0    R  name="ether1" last-link-up-time=2026-11-10 08:00:00 link-downs=0
         rx-byte=84 577 213 312 tx-byte=129 384 918 272 rx-packet=98 234 112
         tx-packet=81 234 112 rx-drop=0 tx-drop=0 rx-error=0 tx-error=0
 1    R  name="ether2" last-link-up-time=2026-11-10 08:00:00 link-downs=1
         rx-byte=18 765 432 100 tx-byte=23 765 432 100 rx-packet=23 123 456
         tx-packet=21 234 567 rx-drop=2 tx-drop=0 rx-error=0 tx-error=0
 2    R  name="bridge1"
         rx-byte=84 577 213 312 tx-byte=129 384 918 272 rx-packet=98 234 112
         tx-packet=81 234 112 rx-drop=0 tx-drop=0 rx-error=0 tx-error=0
 3  X    name="wg0"
         rx-byte=1 234 567 tx-byte=7 654 321 rx-packet=12 345 tx-packet=7 654
         rx-drop=0 tx-drop=0 rx-error=0 tx-error=0
`

	Ethernet = `
 0   name="ether1" speed=1Gbps full-duplex=yes
 1   name="ether2" speed=100Mbps full-duplex=yes
`

	IPv4Addresses = `
 0   address=192.168.10.1/24 network=192.168.10.0 interface=bridge1 actual-interface=bridge1
      dynamic=no disabled=no
 1 D address=10.8.0.2/24 network=10.8.0.0 interface=wg0 actual-interface=wg0 dynamic=yes
`

	IPv4Routes = `
 0 A S  dst-address=0.0.0.0/0 gateway=192.168.1.1 immediate-gw=192.168.1.1 distance=1
        scope=30 target-scope=10 routing-table=main active=yes
 1 A C  dst-address=192.168.10.0/24 gateway=bridge1 distance=0
        routing-table=main active=yes
`

	DHCPServers = `
 0   name="dhcp-lan" interface="bridge1" address-pool="pool-lan" lease-time="1d" disabled=no
`

	DHCPLeases = `
 0 D address="192.168.10.42" mac-address="AA:BB:CC:DD:EE:01" host-name="laptop-01" status="bound"
     server="dhcp-lan" expires-after="23h59m10s" dynamic=yes
 1 D address="192.168.10.43" mac-address="AA:BB:CC:DD:EE:02" host-name="printer" status="waiting"
     server="dhcp-lan" expires-after="11h59m10s" dynamic=yes
`

	WireGuardPeers = `
 0   interface="wg0" public-key="kQ2r4Vd8sB1n0yZ7xW6uT5pL4mN3oP2qR1sT0uV9wX8="
     endpoint-address="203.0.113.5" endpoint-port=51820 allowed-address="192.168.50.2/32"
     last-handshake="1m20s" rx=1234567 tx=2345678
`

	IPsecPeers = `
 0   remote-address=198.51.100.10 local-address=192.168.10.1 state=established
     uptime=2d3h4m5s side=responder
`

	PPPActive = `
 0   name="vpn-user1" service="l2tp" caller-id="198.51.100.20" address="10.20.0.2" uptime="1h2m3s"
`

	Logs = ` 0   time="2026-11-26 10:00:00" topics=system,info message="user admin logged in from 192.168.10.50 via ssh"
 1   time="2026-11-26 09:59:30" topics=system,error,critical message="login failure for user root from 192.168.10.99 via ssh"
`

	UpdateCurrent = `
       channel: long-term
  installed-version: 7.16.2
     latest-version: 7.16.2
             status: System is already up to date
`

	UpdateAvailable = `
       channel: long-term
  installed-version: 7.16.2
     latest-version: 7.16.4
             status: New version is available
`

	UpdateChecking = `
       channel: long-term
  installed-version: 7.16.2
     latest-version:
             status: checking for updates...
`

	Files = `
 0   name="config.backup" type="backup" size=204800
      last-modified=2026-11-26 03:00:05
 1   name="config.rsc" type="script" size=81920
      last-modified=2026-11-26 03:00:06
`
)

// HealthyDeviceOut returns the default fixture output for a command.
func HealthyDeviceOut(command string) (string, error) {
	switch command {
	case routeros.CmdIdentity:
		return Identity, nil
	case routeros.CmdResource:
		return ResourceRB5009, nil
	case routeros.CmdRouterBoard:
		return RouterBoard, nil
	case routeros.CmdHealth:
		return Health, nil
	case routeros.CmdPackages:
		return Packages, nil
	case routeros.CmdInterfacesPlain:
		return InterfacesMeta, nil
	case routeros.CmdInterfaces:
		return Interfaces, nil
	case routeros.CmdEthernet:
		return Ethernet, nil
	case routeros.CmdIPv4Addresses:
		return IPv4Addresses, nil
	case routeros.CmdIPv6Addresses, routeros.CmdIPv6Routes, routeros.CmdUpdateCheck:
		return "", nil
	case routeros.CmdIPv4Routes:
		return IPv4Routes, nil
	case routeros.CmdDHCPServers:
		return DHCPServers, nil
	case routeros.CmdDHCPLeases:
		return DHCPLeases, nil
	case routeros.CmdWireGuardPeers:
		return WireGuardPeers, nil
	case routeros.CmdIPsecPeers:
		return IPsecPeers, nil
	case routeros.CmdPPPActive:
		return PPPActive, nil
	case routeros.CmdLogs:
		return Logs, nil
	case routeros.CmdUpdatePrint:
		return UpdateCurrent, nil
	case routeros.CmdProbeWireGuard, routeros.CmdProbeIPsec, routeros.CmdProbeDHCP, routeros.CmdProbePPP:
		return "", nil
	}
	return "", &routeros.Error{Kind: routeros.KindUnsupported, Op: "mock", Message: "no fixture", Command: command}
}

// HealthyDevice registers a complete, working RB5009 fixture.
func HealthyDevice() *Mock {
	m := New()
	m.SetOutput(routeros.CmdIdentity, Identity)
	m.SetOutput(routeros.CmdResource, ResourceRB5009)
	m.SetOutput(routeros.CmdRouterBoard, RouterBoard)
	m.SetOutput(routeros.CmdHealth, Health)
	m.SetOutput(routeros.CmdPackages, Packages)
	m.SetOutput(routeros.CmdInterfacesPlain, InterfacesMeta)
	m.SetOutput(routeros.CmdInterfaces, Interfaces)
	m.SetOutput(routeros.CmdEthernet, Ethernet)
	m.SetOutput(routeros.CmdIPv4Addresses, IPv4Addresses)
	m.SetOutput(routeros.CmdIPv6Addresses, "")
	m.SetOutput(routeros.CmdIPv4Routes, IPv4Routes)
	m.SetOutput(routeros.CmdIPv6Routes, "")
	m.SetOutput(routeros.CmdDHCPServers, DHCPServers)
	m.SetOutput(routeros.CmdDHCPLeases, DHCPLeases)
	m.SetOutput(routeros.CmdWireGuardPeers, WireGuardPeers)
	m.SetOutput(routeros.CmdIPsecPeers, IPsecPeers)
	m.SetOutput(routeros.CmdPPPActive, PPPActive)
	m.SetOutput(routeros.CmdLogs, Logs)
	m.SetOutput(routeros.CmdUpdatePrint, UpdateCurrent)
	m.SetOutput(routeros.CmdUpdateCheck, "")
	m.SetOutput(routeros.CmdProbeWireGuard, "")
	m.SetOutput(routeros.CmdProbeIPsec, "")
	m.SetOutput(routeros.CmdProbeDHCP, "")
	m.SetOutput(routeros.CmdProbePPP, "")
	return m
}
