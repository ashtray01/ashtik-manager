package routeros_test

import (
	"context"
	"strings"
	"testing"
	"time"

	. "github.com/ashtik/ashtik-manager/internal/routeros"
	"github.com/ashtik/ashtik-manager/internal/routeros/mock"
)

func TestSanitize(t *testing.T) {
	in := "\x1b[32mname\x1b[0m: gw\r\nline2\rline3\x00"
	got := Sanitize(in)
	if strings.Contains(got, "\x1b") || strings.Contains(got, "\r") || strings.Contains(got, "\x00") {
		t.Fatalf("not sanitised: %q", got)
	}
	if got != "name: gw\nline2\nline3" {
		t.Fatalf("unexpected: %q", got)
	}
}

func TestParseRecords(t *testing.T) {
	records := ParseRecords(mock.InterfacesMeta)
	if len(records) != 4 {
		t.Fatalf("expected 4 records, got %d: %+v", len(records), records)
	}
	first := records[0]
	if first.Fields["name"] != "ether1" {
		t.Fatalf("name: %q", first.Fields["name"])
	}
	if !strings.Contains(first.Flags, "R") {
		t.Fatalf("flags: %q", first.Flags)
	}
	if first.Fields["mac-address"] != "48:A9:8A:00:11:01" {
		t.Fatalf("mac: %q", first.Fields["mac-address"])
	}
	if records[3].Fields["name"] != "wg0" || !strings.Contains(records[3].Flags, "X") {
		t.Fatalf("wg0 not parsed: %+v", records[3])
	}
}

func TestParseRecordsComments(t *testing.T) {
	out := ` 0 R ;;; uplink to ISP
      name="ether1" rx-byte=10
 1 X ;;; unused
      name="ether2" rx-byte=0`
	records := ParseRecords(out)
	if len(records) != 2 {
		t.Fatalf("expected 2 records, got %d", len(records))
	}
	if records[0].Comment != "uplink to ISP" || !strings.Contains(records[0].Flags, "R") {
		t.Fatalf("comment/flags: %+v", records[0])
	}
	if records[0].Fields["name"] != "ether1" {
		t.Fatalf("field: %+v", records[0].Fields)
	}
}

func TestParseRecordsFileContents(t *testing.T) {
	// RouterOS 7.24 adds contents= with the text of a .rsc file. The exported
	// "set name=..." must not replace the file name.
	out := ` 0  name=ash-1.rsc type=script size=1432 last-modified=2026-11-27 10:43:26 contents=
      # 2026-11-27 10:43:24 by RouterOS 7.24.7
      /system identity
      set name=wAP-ax-4
 1  name=ash-1.backup type=backup size=23.7KiB
 2  name=first type=script size=1 name=second`
	records := ParseRecords(out)
	if len(records) != 3 {
		t.Fatalf("records: %+v", records)
	}
	if records[0].Fields["name"] != "ash-1.rsc" || records[0].Fields["size"] != "1432" {
		t.Fatalf("file record: %+v", records[0].Fields)
	}
	if records[1].Fields["name"] != "ash-1.backup" || records[1].Fields["size"] != "23.7KiB" {
		t.Fatalf("backup record: %+v", records[1].Fields)
	}
	if records[2].Fields["name"] != "first" {
		t.Fatalf("duplicate keys must keep the first value: %+v", records[2].Fields)
	}
}

func TestParseRecordsGroupedNumbers(t *testing.T) {
	out := ` 0    R  name="ether1" rx-byte=262 074 258 592 tx-byte=96 210 540 783
         rx-packet=361 486 103 tx-packet=173 340 682 rx-error=0 tx-error=0
 1    R  name="ether2" rx-byte=1 024 tx-byte=0`
	records := ParseRecords(out)
	if len(records) != 2 {
		t.Fatalf("records: %+v", records)
	}
	first := records[0].Fields
	if first["rx-byte"] != "262074258592" || first["tx-byte"] != "96210540783" {
		t.Fatalf("grouped bytes: %+v", first)
	}
	if first["rx-packet"] != "361486103" || first["tx-error"] != "0" {
		t.Fatalf("grouped packets: %+v", first)
	}
	second := records[1].Fields
	if second["rx-byte"] != "1024" || second["tx-byte"] != "0" {
		t.Fatalf("short values: %+v", second)
	}
}

func TestParseSize(t *testing.T) {
	cases := map[string]int64{
		"1MiB":    1 << 20,
		"1024KiB": 1 << 20,
		"1GiB":    1 << 30,
		"100MB":   100_000_000,
		"512":     512,
		"1.5MiB":  1572864,
	}
	for in, want := range cases {
		got, ok := ParseSize(in)
		if !ok || got != want {
			t.Fatalf("%q: got %d ok=%v want %d", in, got, ok, want)
		}
	}
}

func TestParseDuration(t *testing.T) {
	cases := map[string]int64{
		"1w2d3h4m5s": 788645,
		"2d3h4m5s":   183845,
		"5m30s":      330,
		"01:02:03":   3723,
	}
	for in, want := range cases {
		got, ok := ParseDuration(in)
		if !ok || got != want {
			t.Fatalf("%q: got %d ok=%v want %d", in, got, ok, want)
		}
	}
}

func TestParseKeyValue(t *testing.T) {
	kv := ParseKeyValue(mock.ResourceRB5009)
	if kv["version"] != "7.16.2 (stable)" {
		t.Fatalf("version: %q", kv["version"])
	}
	if kv["board-name"] != "RB5009UG+S+" {
		t.Fatalf("board-name: %q", kv["board-name"])
	}
	if kv["uptime"] != "3w4d5h6m7s" {
		t.Fatalf("uptime: %q", kv["uptime"])
	}
}

func TestClientSystem(t *testing.T) {
	m := mock.HealthyDevice()
	c := NewClient(m)

	info, err := c.System(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if info.Identity != "gw-office" {
		t.Fatalf("identity: %q", info.Identity)
	}
	if info.Resource.Version != "7.16.2 (stable)" {
		t.Fatalf("version: %q", info.Resource.Version)
	}
	if info.Resource.TotalMemory != 1<<30 {
		t.Fatalf("total memory: %d", info.Resource.TotalMemory)
	}
	if info.Resource.CPUCount != 4 || info.Resource.CPUFrequency != 1400 {
		t.Fatalf("cpu: %+v", info.Resource)
	}
	if info.Resource.CPULoad == nil || *info.Resource.CPULoad != 7 {
		t.Fatalf("cpu load: %+v", info.Resource.CPULoad)
	}
	if info.Resource.UptimeSeconds != 3*604800+4*86400+5*3600+6*60+7 {
		t.Fatalf("uptime seconds: %d", info.Resource.UptimeSeconds)
	}
	if info.RouterBOOT == nil || info.RouterBOOT.Serial != "HEA123456AB" {
		t.Fatalf("routerboard: %+v", info.RouterBOOT)
	}
	if len(info.Packages) != 3 {
		t.Fatalf("packages: %+v", info.Packages)
	}
	if !info.Packages[2].Disabled {
		t.Fatalf("expected disabled container package: %+v", info.Packages[2])
	}
	if HealthNumber(info.Health, "temperature") == nil || *HealthNumber(info.Health, "temperature") != 41 {
		t.Fatalf("temperature: %v", HealthNumber(info.Health, "temperature"))
	}
	if err := CheckCompatible(info.Resource.Version); err != nil {
		t.Fatalf("compatibility: %v", err)
	}
}

func TestClientInterfaces(t *testing.T) {
	m := mock.HealthyDevice()
	c := NewClient(m)
	list, err := c.Interfaces(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 4 {
		t.Fatalf("interfaces: %d", len(list))
	}
	if list[0].Name != "ether1" || list[0].LinkSpeed != 1000 {
		t.Fatalf("ether1: %+v", list[0])
	}
	if list[1].LinkSpeed != 100 {
		t.Fatalf("ether2 speed: %+v", list[1])
	}
	if list[0].RxBytes == nil || *list[0].RxBytes != 84577213312 {
		t.Fatalf("rx bytes: %+v", list[0].RxBytes)
	}
	if list[3].Disabled != true {
		t.Fatalf("wg0 disabled: %+v", list[3])
	}
}

func TestClientInterfacesWithoutCounters(t *testing.T) {
	m := mock.New().
		SetOutput(CmdInterfacesPlain, ` 0 R name="ether1" type="ether" mtu=1500 running=yes disabled=no`).
		SetError(CmdInterfaces, NewError(KindUnsupported, "exec", "no such command", nil)).
		SetError(CmdEthernet, NewError(KindUnsupported, "exec", "no such command", nil))
	c := NewClient(m)
	list, err := c.Interfaces(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].RxBytes != nil {
		t.Fatalf("counters must be nil when unavailable: %+v", list)
	}
}

func TestClientUpdateAvailable(t *testing.T) {
	m := mock.HealthyDevice()
	m.SetOutput(CmdUpdatePrint, mock.UpdateAvailable)
	c := NewClient(m)

	st, err := c.CheckForUpdates(context.Background(), 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if st.LatestVersion != "7.16.4" {
		t.Fatalf("latest: %q", st.LatestVersion)
	}
	if down, _ := IsDowngrade(st.InstalledVersion, st.LatestVersion); down {
		t.Fatal("must not be a downgrade")
	}
}

func TestCheckForUpdatesWaitsForCompletion(t *testing.T) {
	m := mock.HealthyDevice()
	m.SetHandler(func(command string, call int) (string, error) {
		switch command {
		case CmdUpdateCheck:
			return "", nil
		case CmdUpdatePrint:
			// First two polls report "checking", then the result appears.
			if call <= 2 {
				return mock.UpdateChecking, nil
			}
			return mock.UpdateAvailable, nil
		}
		return mock.HealthyDeviceOut(command)
	})
	c := NewClient(m)
	st, err := c.CheckForUpdates(context.Background(), 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if st.LatestVersion != "7.16.4" {
		t.Fatalf("latest: %q", st.LatestVersion)
	}
	// check + 3 prints
	if len(m.Executed()) < 4 {
		t.Fatalf("expected polling, executed: %v", m.Executed())
	}
}

func TestCheckForUpdatesTimeout(t *testing.T) {
	m := mock.HealthyDevice()
	m.SetHandler(func(command string, call int) (string, error) {
		switch command {
		case CmdUpdateCheck:
			return "", nil
		case CmdUpdatePrint:
			return mock.UpdateChecking, nil
		}
		return "", NewError(KindUnsupported, "exec", "not mocked", nil)
	})
	c := NewClient(m)
	start := time.Now()
	_, err := c.CheckForUpdates(context.Background(), 1500*time.Millisecond)
	if err == nil {
		t.Fatal("expected timeout")
	}
	if !IsKind(err, KindTimeout) {
		t.Fatalf("expected timeout kind, got %v", err)
	}
	if time.Since(start) > 6*time.Second {
		t.Fatal("timeout not respected")
	}
}

func TestCheckForUpdatesReportsDeviceError(t *testing.T) {
	m := mock.HealthyDevice()
	m.SetHandler(func(command string, call int) (string, error) {
		switch command {
		case CmdUpdateCheck:
			return "", nil
		case CmdUpdatePrint:
			return "channel: long-term\ninstalled-version: 7.16.2\nlatest-version:\nstatus: could not get update status", nil
		}
		return "", NewError(KindUnsupported, "exec", "not mocked", nil)
	})
	c := NewClient(m)
	_, err := c.CheckForUpdates(context.Background(), 5*time.Second)
	if err == nil || IsKind(err, KindTimeout) {
		t.Fatalf("expected device error, got %v", err)
	}
}

func TestClientVPNRedactsSecrets(t *testing.T) {
	m := mock.HealthyDevice()
	m.SetOutput(CmdWireGuardPeers, ` 0 interface="wg0" public-key="PUB" private-key="SECRET-KEY" 
     preshared-key="PSK" endpoint-address="203.0.113.5" endpoint-port=51820`)
	c := NewClient(m)
	peers, err := c.VPN(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(peers) == 0 {
		t.Fatal("expected peers")
	}
	for _, p := range peers {
		blob := p.Kind + p.Name + p.Interface + p.Remote + p.Local + p.State + p.Uptime + p.Comment
		if strings.Contains(blob, "SECRET") || strings.Contains(blob, "PSK") {
			t.Fatalf("secret leaked: %+v", p)
		}
	}
}

func TestClientLogs(t *testing.T) {
	m := mock.HealthyDevice()
	c := NewClient(m)
	logs, err := c.Logs(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(logs) != 2 {
		t.Fatalf("logs: %+v", logs)
	}
	if !strings.Contains(logs[0].Message, "logged in") {
		t.Fatalf("message: %+v", logs[0])
	}
	if logs[0].Topics != "system,info" {
		t.Fatalf("topics: %+v", logs[0])
	}
}

func TestClientFileStat(t *testing.T) {
	m := mock.HealthyDevice()
	m.SetOutput("/file print detail without-paging", mock.Files)
	c := NewClient(m)
	fs, err := c.FileStat(context.Background(), "config.backup")
	if err != nil {
		t.Fatal(err)
	}
	if fs.Size != 204800 {
		t.Fatalf("size: %d", fs.Size)
	}
	if _, err := c.FileStat(context.Background(), "missing.backup"); err == nil {
		t.Fatal("expected not found")
	}
}

func TestParseHealthTable(t *testing.T) {
	health := ParseHealth(mock.HealthTable)
	cases := map[string]string{
		"cpu-temperature": "67C",
		"psu1-voltage":    "24.1V",
		"fan1-speed":      "4800RPM",
	}
	for key, want := range cases {
		if got := health[key]; got != want {
			t.Fatalf("%s = %q, want %q (health: %+v)", key, got, want, health)
		}
	}
	if _, ok := health["columns"]; ok {
		t.Fatalf("header must not become a sensor: %+v", health)
	}
	if v := HealthNumber(health, "temperature", "cpu-temperature"); v == nil || *v != 67 {
		t.Fatalf("temperature: %v", v)
	}
}

func TestParseHealthKeyValue(t *testing.T) {
	health := ParseHealth(mock.Health)
	if health["temperature"] != "41C" || health["voltage"] != "24.0V" {
		t.Fatalf("health: %+v", health)
	}
}

func TestBackupCommandValidation(t *testing.T) {
	c := NewClient(mock.New())
	if err := c.BackupSave(context.Background(), "../evil", "aaaaaaaaaaaaaaaaaaaaaaaa"); err == nil {
		t.Fatal("path traversal must be rejected")
	}
	if err := c.BackupSave(context.Background(), "safe-1", "short"); err == nil {
		t.Fatal("weak password must be rejected")
	}
	if err := c.ExportSave(context.Background(), "a/b"); err == nil {
		t.Fatal("slash must be rejected")
	}
}

func TestWaitFileWaitsForSizeToSettle(t *testing.T) {
	m := mock.New()
	// The file appears before its last bytes are written: the first size is
	// short, the next one is the finished file.
	snapshots := []string{
		"",
		" 0   name=\"b.backup\" type=\"backup\" size=100\n",
		" 0   name=\"b.backup\" type=\"backup\" size=130\n",
	}
	m.SetHandler(func(command string, call int) (string, error) {
		if command != "/file print detail without-paging" {
			return "", nil
		}
		if call <= len(snapshots) {
			return snapshots[call-1], nil
		}
		return snapshots[len(snapshots)-1], nil
	})
	c := NewClient(m)
	fs, err := c.WaitFile(context.Background(), "b.backup", 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if fs.Size != 130 {
		t.Fatalf("size: %d", fs.Size)
	}
	if got := len(m.Executed()); got < 4 {
		t.Fatalf("file accepted after %d reads, want at least 4", got)
	}
}

type timeoutRecordingTransport struct {
	*mock.Mock
	calls   int
	timeout time.Duration
}

func (t *timeoutRecordingTransport) ExecWithTimeout(ctx context.Context, command string, timeout time.Duration) (string, error) {
	t.calls++
	t.timeout = timeout
	return t.Mock.Exec(ctx, command)
}

func TestBackupCommandsUseLongTimeout(t *testing.T) {
	const password = "aaaaaaaaaaaaaaaaaaaaaaaa"
	m := mock.New().
		SetOutput("/export file=ash-1", "").
		SetOutput("/system backup save name=ash-1 dont-encrypt=no password="+password, "")
	tt := &timeoutRecordingTransport{Mock: m}
	c := NewClient(tt)

	if err := c.ExportSave(context.Background(), "ash-1"); err != nil {
		t.Fatal(err)
	}
	if err := c.BackupSave(context.Background(), "ash-1", password); err != nil {
		t.Fatal(err)
	}
	if tt.calls != 2 {
		t.Fatalf("timeout overrides: %d, want 2", tt.calls)
	}
	// The default command timeout is 15 s; a slow router needs more.
	if tt.timeout < time.Minute {
		t.Fatalf("backup timeout = %v, want at least a minute", tt.timeout)
	}
}

func TestExportSaveReliesOnDefaultSensitiveHiding(t *testing.T) {
	const command = "/export file=ash-20261127-132545-Ab3dEf"
	m := mock.New().SetOutput(command, "")
	c := NewClient(m)
	if err := c.ExportSave(context.Background(), "ash-20261127-132545-Ab3dEf"); err != nil {
		t.Fatal(err)
	}
	executed := m.Executed()
	if len(executed) != 1 || executed[0] != command {
		t.Fatalf("unexpected command: %q", executed)
	}
	// show-sensitive is a flag in RouterOS 7; giving it a value makes the router
	// reject the command, and it reports that only in its own log.
	if strings.Contains(executed[0], "show-sensitive") {
		t.Fatalf("show-sensitive must not be given a value: %q", executed[0])
	}
}

func TestParseLogsTableFallback(t *testing.T) {
	out := ` 0 nov/26 10:00:00 info system,info logged in from 192.168.1.2
 1 nov/26 09:59:00 error system,error,critical login failure`
	entries := ParseLogRecords(out, 1000)
	if len(entries) != 2 {
		t.Fatalf("entries: %+v", entries)
	}
	if entries[0].Time != "nov/26 10:00:00" || entries[0].Topics != "system,info" {
		t.Fatalf("entry: %+v", entries[0])
	}
}

func TestLooksLikeError(t *testing.T) {
	cases := map[string]bool{
		"failure: bad command name": true,
		"syntax error at line 1":    true,
		" 0 R name=\"ether1\"":      false,
		"":                          false,
	}
	for in, want := range cases {
		got, _ := LooksLikeError(in)
		if got != want {
			t.Fatalf("%q: got %v want %v", in, got, want)
		}
	}
}

func TestHealthCommandScopedToVersion(t *testing.T) {
	ctx := context.Background()
	m := mock.HealthyDevice().SetError(CmdHealth, NewError(KindUnsupported, "exec", "bad command name health", nil))
	client := NewClient(m)
	first, err := client.System(ctx)
	if err != nil || !first.HealthUnsupported {
		t.Fatalf("first probe: %+v %v", first, err)
	}
	_, _ = client.SystemForVersion(ctx, first.Resource.Version)
	_, _ = client.SystemForVersion(ctx, "7.1")
	count := 0
	for _, command := range m.Executed() {
		if command == CmdHealth {
			count++
		}
	}
	if count != 2 {
		t.Fatalf("got %d health probes, expected two", count)
	}
}

func TestRollbackRequiresMatchingPreparedPartition(t *testing.T) {
	const command = "/partitions print detail without-paging"
	const activate = "/partitions activate [find where name=\"part1\"]"
	m := mock.New().SetOutput(command, `0 AR name="part0" fallback-to=next version="RouterOS v7.20"
1 name="part1" fallback-to=next version="RouterOS v7.19"`).SetOutput(activate, "")
	c := NewClient(m)
	if err := c.ActivateRollback(context.Background(), "7.18"); err == nil {
		t.Fatal("accepted wrong version")
	}
	if err := c.ActivateRollback(context.Background(), "7.19"); err != nil {
		t.Fatal(err)
	}
	commands := m.Executed()
	if len(commands) != 3 || commands[2] != activate {
		t.Fatalf("commands: %v", commands)
	}
}

func TestUnnumberedLogMessageWithRouterError(t *testing.T) {
	entries := ParseLogRecords(`time="2026-11-27 09:15:00" topics=system,error
 message="(ssh-cmd:admin@192.0.2.1) bad command name health (line 1)"`, 1)
	if len(entries) != 1 || entries[0].Time != "2026-11-27 09:15:00" || entries[0].Topics != "system,error" || !strings.HasPrefix(entries[0].Message, "(ssh-cmd:") {
		t.Fatalf("entries: %+v", entries)
	}
}
