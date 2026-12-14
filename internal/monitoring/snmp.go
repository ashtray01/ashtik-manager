package monitoring

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"github.com/ashtik/ashtik-manager/internal/routeros"
	"math"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ashtik/ashtik-manager/internal/devices"
	"github.com/ashtik/ashtik-manager/internal/events"
)

// Credentials and security levels are read by Net-SNMP from a per-device
// snmp.conf. They never appear in the child process arguments or the API.
func (p *Poller) SNMPStatus(id string) (string, int64) {
	p.schedMu.Lock()
	defer p.schedMu.Unlock()
	s := p.sched[id]
	if s == nil {
		return "", 0
	}
	var last int64
	if !s.snmpLastSuccess.IsZero() {
		last = s.snmpLastSuccess.Unix()
	}
	return s.snmpState, last
}

func (p *Poller) RetrySNMP(id string) {
	s := p.scheduleFor(id)
	p.schedMu.Lock()
	defer p.schedMu.Unlock()
	s.nextSNMP = time.Time{}
	s.snmpState = "pending"
	s.snmpLastSuccess = time.Time{}
}

func (p *Poller) scheduleSNMP(ctx context.Context, d devices.Device, now time.Time) {
	if p.deps.Keyring == nil {
		return
	}
	s := p.scheduleFor(d.ID)
	p.schedMu.Lock()
	due := s.snmpState != "disabled" && !now.Before(s.nextSNMP)
	p.schedMu.Unlock()
	if !due || !p.tryAcquire() {
		return
	}
	if !p.tryLock("poll:" + d.ID) {
		p.release()
		return
	}
	p.schedMu.Lock()
	s.nextSNMP = nextSample(s.nextSNMP, now, 30*time.Second)
	s.snmpState = "polling"
	p.schedMu.Unlock()
	p.wg.Add(1)
	go func() {
		defer p.wg.Done()
		defer p.release()
		defer p.unlock("poll:" + d.ID)
		state := "error"
		defer func() {
			p.schedMu.Lock()
			defer p.schedMu.Unlock()
			if s.snmpState == "polling" {
				s.snmpState = state
			}
		}()
		var enc []byte
		var version string
		err := p.deps.Store.db.QueryRowContext(ctx, "SELECT version,config_enc FROM device_snmp WHERE device_id=?", d.ID).Scan(&version, &enc)
		if errors.Is(err, sql.ErrNoRows) {
			state = "disabled"
			return
		}
		if err != nil {
			return
		}
		config, err := p.deps.Keyring.Decrypt(enc)
		if err != nil {
			p.deps.Logger.Warn("cannot decrypt SNMP credentials", "device", d.ID)
			return
		}
		dir, err := os.MkdirTemp("", "ashtik-snmp-")
		if err != nil {
			return
		}
		defer func() { _ = os.RemoveAll(dir) }()
		if err = os.WriteFile(filepath.Join(dir, "snmp.conf"), config, 0600); err != nil {
			return
		}
		ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		if err := p.pollSNMP(ctx, d, dir, version); err != nil {
			p.deps.Logger.Warn("SNMP metrics unavailable", "device", d.ID, "error", err)
			p.schedMu.Lock()
			if !s.lastSNMP.IsZero() {
				s.nextFull = time.Now()
			}
			s.lastSNMP = time.Time{}
			p.schedMu.Unlock()
		} else {
			s.session.Close()
			if err := p.deps.Devices.MarkPollSuccess(ctx, d.ID, time.Now().Unix()); err != nil {
				p.deps.Logger.Warn("mark SNMP success", "device", d.ID, "error", err)
			}
			p.transition(ctx, d, devices.StatusOnline, "snmp_ok")
			p.schedMu.Lock()
			s.lastSNMP = time.Now()
			if s.snmpState == "polling" {
				s.snmpLastSuccess = s.lastSNMP
			}
			state = "ok"
			p.schedMu.Unlock()
		}
	}()
}

func (p *Poller) pollSNMP(ctx context.Context, d devices.Device, dir, version string) error {
	host := "udp:" + net.JoinHostPort(d.Host, "161")
	if strings.Contains(d.Host, ":") {
		host = "udp6:" + net.JoinHostPort(d.Host, "161")
	}
	args := func(tool string, flags []string, oids ...string) (string, error) {
		options := append([]string{}, flags...)
		options = append(options, "-t", "2", "-r", "0", host)
		cmd := exec.CommandContext(ctx, tool, append(options, oids...)...)
		cmd.Env = append(os.Environ(), "SNMPCONFPATH="+dir, "MIBS=")
		raw, err := cmd.Output()
		return strings.TrimSpace(string(raw)), err
	}
	walk := func(oid string) map[string]string {
		tool := "snmpwalk"
		if version != "1" {
			tool = "snmpbulkwalk"
		}
		out, _ := args(tool, []string{"-On", "-OQ", "-Ot", "-Oe"}, oid)
		rows := make(map[string]string)
		for _, line := range strings.Split(out, "\n") {
			key, value, ok := strings.Cut(line, " = ")
			if ok && strings.HasPrefix(key, oid+".") {
				rows[strings.TrimPrefix(key, oid+".")] = strings.Trim(value, "\"")
			}
		}
		return rows
	}
	sample := DeviceSample{TS: time.Now().Unix()}
	// Avoid opening a TCP connection to the SSH port on SNMP devices.
	if p.deps.Pinger != nil && p.deps.Pinger.Available() {
		if rtt, loss, err := p.deps.Pinger.Ping(ctx, d.Host, 3); err == nil {
			sample.PingRTT, sample.PingLoss = rtt, &loss
		}
	}
	var sum, count float64
	for _, v := range walk(".1.3.6.1.2.1.25.3.3.1.2") {
		n, err := strconv.ParseInt(v, 10, 64)
		if err == nil && n >= 0 && n <= 100 {
			sum += float64(n)
			count++
		}
	}
	if count > 0 {
		avg := sum / count
		sample.CPULoad = &avg
	}
	const storage = ".1.3.6.1.2.1.25.2.3.1."
	for index, typ := range walk(storage + "2") {
		if typ != ".1.3.6.1.2.1.25.2.1.2" && typ != ".1.3.6.1.2.1.25.2.1.4" {
			continue
		}
		output, err := args("snmpget", []string{"-Oqv"}, storage+"4."+index, storage+"5."+index, storage+"6."+index)
		if err != nil {
			continue
		}
		used, total := storageBytes(output)
		switch typ {
		case ".1.3.6.1.2.1.25.2.1.2":
			sample.RAMUsed, sample.RAMTotal = used, total
		case ".1.3.6.1.2.1.25.2.1.4":
			if total != nil && (sample.DiskTotal == nil || *total > *sample.DiskTotal) {
				sample.DiskUsed, sample.DiskTotal = used, total
			}
		}
	}
	ticks, e := args("snmpget", []string{"-Oqvt"}, ".1.3.6.1.2.1.1.3.0")
	if n, err := strconv.ParseInt(ticks, 10, 64); e == nil && err == nil {
		u := n / 100
		sample.Uptime = &u
	}
	if sample.CPULoad == nil && sample.RAMUsed == nil && sample.Uptime == nil {
		return fmt.Errorf("no supported readings")
	}
	{
		names := walk(".1.3.6.1.2.1.2.2.1.2")
		running := walk(".1.3.6.1.2.1.2.2.1.8")
		rxOID, txOID := ".1.3.6.1.2.1.31.1.1.1.6", ".1.3.6.1.2.1.31.1.1.1.10"
		if version == "1" {
			rxOID, txOID = ".1.3.6.1.2.1.2.2.1.10", ".1.3.6.1.2.1.2.2.1.16"
		}
		rx, tx := walk(rxOID), walk(txOID)
		var ifaces []routeros.Interface
		for idx, name := range names {
			if name == "" {
				continue
			}
			in, e1 := strconv.ParseInt(rx[idx], 10, 64)
			out, e2 := strconv.ParseInt(tx[idx], 10, 64)
			if e1 == nil && e2 == nil {
				ifaces = append(ifaces, routeros.Interface{Name: name, RxBytes: &in, TxBytes: &out})
				// Merge counters without erasing metadata learned during inventory.
				if status := running[idx]; status != "" {
					_, err := p.deps.Store.db.ExecContext(ctx, `INSERT INTO device_interfaces
 (device_id,name,running,rx_bytes,tx_bytes,first_seen,last_seen)
 VALUES(?,?,?,?,?,?,?) ON CONFLICT(device_id,name) DO UPDATE SET
 running=excluded.running,rx_bytes=excluded.rx_bytes,tx_bytes=excluded.tx_bytes,last_seen=excluded.last_seen`, d.ID, name, status == "1", in, out, sample.TS, sample.TS)
					if err != nil {
						return err
					}
				}
			}
		}
		var uptime int64
		if sample.Uptime != nil {
			uptime = *sample.Uptime
		}
		rates := p.traffic.Compute("snmp:"+d.ID, uptime, ifaces, time.Unix(sample.TS, 0), 3*time.Minute)
		var in, out float64
		for i := range rates {
			rates[i].TxPps = nil
			rates[i].RxPps = nil
			if !slices.Contains(d.MonitorInterfaces, rates[i].Name) {
				continue
			}
			sample.RxBps, sample.TxBps = &in, &out
			in += *rates[i].RxBps
			out += *rates[i].TxBps
		}
		if len(rates) > 0 {
			if err := p.deps.Store.InsertInterfaces(ctx, d.ID, rates); err != nil {
				return err
			}
		}
	}
	if err := p.deps.Store.InsertDevice(ctx, d.ID, sample); err != nil {
		return err
	}
	// Keep the optional vendor OID separate: SNMPv1 rejects an entire
	// request if even one OID is unsupported. Never fail metrics on this read.
	if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > 3*time.Second {
		if raw, err := args("snmpget", []string{"-Oqv"}, routerOSVersionOID); err == nil {
			p.recordSNMPVersion(ctx, d.ID, raw)
		}
	}
	snap := Snapshot{DeviceID: d.ID, TS: sample.TS, Source: "SNMP v" + version, CPULoad: sample.CPULoad, RAMTotal: sample.RAMTotal, RAMUsed: sample.RAMUsed, DiskTotal: sample.DiskTotal, DiskUsed: sample.DiskUsed, Uptime: sample.Uptime, RxBps: sample.RxBps, TxBps: sample.TxBps,
		PingRTT: sample.PingRTT, PingLoss: sample.PingLoss}
	p.deps.Cache.Set(snap)
	p.deps.Events.Publish(events.TopicMetrics, snap)
	return nil
}

func storageBytes(output string) (*int64, *int64) {
	vals := strings.Split(output, "\n")
	if len(vals) != 3 {
		return nil, nil
	}
	unitFields := strings.Fields(vals[0])
	if len(unitFields) == 0 {
		return nil, nil
	}
	unit, e1 := strconv.ParseInt(unitFields[0], 10, 64)
	total, e2 := strconv.ParseInt(vals[1], 10, 64)
	used, e3 := strconv.ParseInt(vals[2], 10, 64)
	if e1 != nil || e2 != nil || e3 != nil || unit <= 0 || used < 0 || total < used || total > math.MaxInt64/unit {
		return nil, nil
	}
	total *= unit
	used *= unit
	return &used, &total
}
