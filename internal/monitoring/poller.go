package monitoring

import (
	"context"
	"errors"
	"fmt"
	"github.com/ashtik/ashtik-manager/internal/crypto"
	"log/slog"
	"math/rand/v2"
	"net"
	"strconv"
	"sync"
	"time"

	"github.com/ashtik/ashtik-manager/internal/devices"
	"github.com/ashtik/ashtik-manager/internal/events"
	"github.com/ashtik/ashtik-manager/internal/routeros"
	"github.com/ashtik/ashtik-manager/internal/settings"
)

// Notifier receives device status transitions for the notification centre.
type Notifier interface {
	DeviceStatusChanged(ctx context.Context, d devices.Device, oldStatus, newStatus, detail string)
	LowDisk(ctx context.Context, d devices.Device, free, total int64)
}

// Deps are poller dependencies.
type Deps struct {
	Keyring  *crypto.Keyring
	Devices  *devices.Service
	Settings *settings.Service
	Store    *Store
	Cache    *Cache
	Logs     *LogCache
	Pinger   Pinger
	Events   events.Publisher
	Notifier Notifier
	Logger   *slog.Logger
}

type deviceSchedule struct {
	initialized     bool
	nextFull        time.Time
	nextCheck       time.Time
	snmpState       string
	snmpLastSuccess time.Time
	lastSNMP        time.Time
	nextSNMP        time.Time
	activeUntil     time.Time
	lastIface       time.Time
	lastInfo        time.Time
	lastLog         time.Time
}

// Poller runs availability checks and metric polls on a bounded worker pool.
type Poller struct {
	deps    Deps
	traffic *TrafficTracker
	sem     chan struct{}
	locks   sync.Map

	schedMu sync.Mutex
	sched   map[string]*deviceSchedule

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

// New creates a poller.
func New(d Deps) *Poller {
	if d.Pinger == nil {
		d.Pinger = NopPinger{}
	}
	if d.Events == nil {
		d.Events = events.PublisherNop
	}
	if d.Logger == nil {
		d.Logger = slog.Default()
	}
	if d.Cache == nil {
		d.Cache = NewCache()
	}
	if d.Logs == nil {
		d.Logs = NewLogCache()
	}
	maxParallel := d.Settings.GetInt(settings.MaxParallelPolls)
	if maxParallel < 1 {
		maxParallel = 5
	}
	return &Poller{
		deps:    d,
		traffic: NewTrafficTracker(),
		sem:     make(chan struct{}, maxParallel),
		sched:   map[string]*deviceSchedule{},
	}
}

// Start launches the scheduler.
func (p *Poller) Start(ctx context.Context) {
	p.ctx, p.cancel = context.WithCancel(ctx)
	p.wg.Add(2)
	go p.loop()
	go p.retentionLoop()
	p.deps.Logger.Info("monitoring started", "max_parallel", cap(p.sem))
}

// Stop waits for running polls to finish.
func (p *Poller) Stop() {
	if p.cancel != nil {
		p.cancel()
	}
	p.wg.Wait()
}

// ICMPAvailable reports whether latency measurement is possible.
func (p *Poller) ICMPAvailable() bool { return p.deps.Pinger.Available() }

// Logs returns cached device logs.
func (p *Poller) Logs(deviceID string, limit int) []routeros.LogEntry {
	return p.deps.Logs.List(deviceID, limit)
}

// Forget removes cached state for a deleted device.
func (p *Poller) Forget(deviceID string) {
	p.traffic.Forget(deviceID)
	p.traffic.Forget("snmp:" + deviceID)
	p.schedMu.Lock()
	delete(p.sched, deviceID)
	p.schedMu.Unlock()
	p.deps.Logs.Clear(deviceID)
	p.deps.Cache.Delete(deviceID)
}

func (p *Poller) loop() {
	defer p.wg.Done()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()

	var list []devices.Device
	lastLoad := time.Time{}
	for {
		select {
		case <-p.ctx.Done():
			return
		case <-ticker.C:
		}
		now := time.Now()
		if time.Since(lastLoad) > 3*time.Second {
			devicesList, err := p.deps.Devices.All(p.ctx)
			if err != nil {
				p.deps.Logger.Error("load devices for polling", "error", err)
			} else {
				list = devicesList
				lastLoad = now
			}
		}
		for _, d := range list {
			p.schedule(p.ctx, d, now)
		}
	}
}

func (p *Poller) schedule(ctx context.Context, d devices.Device, now time.Time) {
	if !d.MonitoringEnabled {
		return
	}
	if d.HostKey == "" || d.HostKeyChangedAt != 0 {
		return // operations are blocked until the admin approves the key
	}
	if d.Status == devices.StatusUpdating || d.Status == devices.StatusRebooting {
		return // regular polling is paused during maintenance
	}

	s := p.scheduleFor(d.ID)
	s.init(p, d, now)
	p.scheduleSNMP(ctx, d, now)

	p.schedMu.Lock()
	nextFull := s.nextFull
	nextCheck := s.nextCheck
	p.schedMu.Unlock()

	if !nextCheck.After(now) {
		if p.tryLock("check:" + d.ID) {
			if p.tryAcquire() {
				p.updateNextCheck(d.ID, now, d.CheckInterval)
				dcopy := d
				p.wg.Add(1)
				go func() {
					defer p.wg.Done()
					defer p.release()
					defer p.unlock("check:" + d.ID)
					p.checkAvailability(ctx, dcopy)
				}()
			} else {
				p.unlock("check:" + d.ID)
			}
		}
	}

	if !nextFull.After(now) {
		if p.tryLock("poll:" + d.ID) {
			if p.tryAcquire() {
				interval := time.Duration(d.PollInterval) * time.Second
				next := now.Add(interval + jitter(interval))
				p.setNextFull(d.ID, next)
				_ = p.deps.Devices.SetNextPoll(ctx, d.ID, next.Unix())
				dcopy := d
				p.wg.Add(1)
				go func() {
					defer p.wg.Done()
					defer p.release()
					defer p.unlock("poll:" + d.ID)
					err := p.pollDevice(ctx, dcopy)
					p.rescheduleAfterPoll(dcopy, err)
				}()
			} else {
				p.unlock("poll:" + d.ID)
			}
		}
	}
}

func (s *deviceSchedule) init(p *Poller, d devices.Device, now time.Time) {
	p.schedMu.Lock()
	defer p.schedMu.Unlock()
	if s.initialized {
		return
	}
	interval := time.Duration(d.PollInterval) * time.Second
	check := time.Duration(d.CheckInterval) * time.Second
	if interval <= 0 {
		interval = 30 * time.Second
	}
	if check <= 0 {
		check = 15 * time.Second
	}
	s.nextFull = now.Add(jitter(interval))
	s.nextCheck = now.Add(jitter(check))
	if d.NextPollAt > now.Unix() && d.NextPollAt < now.Add(interval).Unix() {
		s.nextFull = time.Unix(d.NextPollAt, 0)
	}
	s.initialized = true
}

func (p *Poller) scheduleFor(id string) *deviceSchedule {
	p.schedMu.Lock()
	defer p.schedMu.Unlock()
	s, ok := p.sched[id]
	if !ok {
		s = &deviceSchedule{}
		p.sched[id] = s
	}
	return s
}

func (p *Poller) View(id string) {
	s := p.scheduleFor(id)
	p.schedMu.Lock()
	defer p.schedMu.Unlock()
	now := time.Now()
	if now.After(s.activeUntil) {
		s.nextFull = now
	}
	s.activeUntil = now.Add(65 * time.Second)
}

func (p *Poller) setNextFull(id string, t time.Time) {
	p.schedMu.Lock()
	defer p.schedMu.Unlock()
	if s, ok := p.sched[id]; ok {
		s.nextFull = t
	}
}

func (p *Poller) updateNextCheck(id string, now time.Time, checkSeconds int) {
	p.schedMu.Lock()
	defer p.schedMu.Unlock()
	s := p.sched[id]
	if s == nil {
		return
	}
	check := time.Duration(checkSeconds) * time.Second
	if check <= 0 {
		check = 15 * time.Second
	}
	s.nextCheck = now.Add(check + jitter(check))
}

func (p *Poller) touchInfo(id string) {
	p.schedMu.Lock()
	defer p.schedMu.Unlock()
	if s, ok := p.sched[id]; ok {
		s.lastInfo = time.Now()
	}
}

func (p *Poller) touchIface(id string) {
	p.schedMu.Lock()
	defer p.schedMu.Unlock()
	if s, ok := p.sched[id]; ok {
		s.lastIface = time.Now()
	}
}

func (p *Poller) touchLog(id string) {
	p.schedMu.Lock()
	defer p.schedMu.Unlock()
	if s, ok := p.sched[id]; ok {
		s.lastLog = time.Now()
	}
}

func (p *Poller) lastTimes(id string) (iface, info, logAt time.Time) {
	p.schedMu.Lock()
	defer p.schedMu.Unlock()
	s := p.sched[id]
	if s == nil {
		return
	}
	return s.lastIface, s.lastInfo, s.lastLog
}

func (p *Poller) tryAcquire() bool {
	select {
	case p.sem <- struct{}{}:
		return true
	default:
		return false
	}
}

func (p *Poller) release() { <-p.sem }

func (p *Poller) tryLock(key string) bool {
	v, _ := p.locks.LoadOrStore(key, &sync.Mutex{})
	m := v.(*sync.Mutex)
	return m.TryLock()
}

func (p *Poller) unlock(key string) {
	if v, ok := p.locks.Load(key); ok {
		v.(*sync.Mutex).Unlock()
	}
}

func (p *Poller) acquireBlocking(ctx context.Context) error {
	select {
	case p.sem <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// PollNow runs a full poll immediately. It is used by the "refresh" action and
// after a device is added.
func (p *Poller) PollNow(ctx context.Context, deviceID string) error {
	d, err := p.deps.Devices.Get(ctx, deviceID)
	if err != nil {
		return err
	}
	if !d.MonitoringEnabled {
		return fmt.Errorf("monitoring is disabled for this device")
	}
	if d.Status == devices.StatusUpdating || d.Status == devices.StatusRebooting {
		return fmt.Errorf("device is busy with maintenance")
	}
	if err := p.deps.Devices.EnsureOperable(d); err != nil {
		return err
	}
	if !p.tryLock("poll:" + deviceID) {
		return fmt.Errorf("a poll is already running for this device")
	}
	defer p.unlock("poll:" + deviceID)

	if err := p.acquireBlocking(ctx); err != nil {
		return err
	}
	defer p.release()

	return p.pollDevice(ctx, d)
}

// pollDevice performs one full poll and updates all state.
func (p *Poller) pollDevice(ctx context.Context, d devices.Device) error {
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()

	client, cleanup, err := p.deps.Devices.Dial(ctx, d.ID)
	if err != nil {
		return p.handleFailure(ctx, d, err)
	}
	defer cleanup()

	now := time.Now()
	ifaceAt, infoAt, logAt := p.lastTimes(d.ID)
	infoInterval := time.Duration(d.InfoInterval) * time.Second
	ifaceInterval := time.Duration(d.InterfaceInterval) * time.Second
	logInterval := time.Duration(d.LogInterval) * time.Second
	infoDue := infoAt.IsZero() || now.Sub(infoAt) >= infoInterval
	ifaceDue := ifaceAt.IsZero() || now.Sub(ifaceAt) >= ifaceInterval || len(d.MonitorInterfaces) > 0
	logDue := logAt.IsZero() || now.Sub(logAt) >= logInterval

	var stored devices.Info
	stored, _ = p.deps.Devices.GetInfo(ctx, d.ID)

	var sys routeros.SystemInfo
	var resource routeros.ResourceInfo
	if infoDue {
		sys, err = client.SystemForVersion(ctx, stored.Features.HealthUnsupportedVersion)
		if err != nil {
			return p.handleFailure(ctx, d, err)
		}
		resource = sys.Resource
	} else {
		resource, err = client.Resource(ctx)
		if err != nil {
			return p.handleFailure(ctx, d, err)
		}
	}

	// Interfaces and traffic
	var rates []InterfaceSample
	var ifaces []routeros.Interface
	if ifaceDue {
		ifaces, err = client.Interfaces(ctx)
		if err != nil {
			p.deps.Logger.Warn("interface poll failed", "device", d.ID, "error", err)
		} else {
			if err := p.deps.Devices.SaveInterfaces(ctx, d.ID, ifaces); err != nil {
				p.deps.Logger.Warn("store interfaces", "device", d.ID, "error", err)
			}
			maxGap := 3 * time.Duration(d.PollInterval) * time.Second
			if maxGap < 5*time.Minute {
				maxGap = 5 * time.Minute
			}
			allSamples := p.traffic.Compute(d.ID, resource.UptimeSeconds, ifaces, now, maxGap)
			selected := map[string]bool{}
			for _, name := range d.MonitorInterfaces {
				selected[name] = true
			}
			samples := make([]InterfaceSample, 0, len(allSamples))
			for _, s := range allSamples {
				if selected[s.Name] {
					samples = append(samples, s)
				}
			}
			if len(samples) > 0 {
				if err := p.deps.Store.InsertInterfaces(ctx, d.ID, samples); err != nil {
					p.deps.Logger.Warn("store interface metrics", "device", d.ID, "error", err)
				}
			}
			rates = samples
			p.touchIface(d.ID)
		}
	}

	// Health (temperature/voltage) is cheap and may change between static polls.
	var health map[string]string
	if infoDue || (stored.Features.HealthUnsupportedVersion != resource.Version && (stored.Features.Health || len(stored.Health) > 0)) {
		if infoDue {
			health = sys.Health
		} else {
			var unsupported bool
			health, unsupported = client.ReadHealth(ctx)
			if unsupported {
				_, err := p.deps.Store.db.ExecContext(ctx, "UPDATE device_info SET health='{}', temperature=NULL, voltage=NULL, features=json_set(features,'$.health_unsupported_version',?) WHERE device_id=?", resource.Version, d.ID)
				if err != nil {
					p.deps.Logger.Warn("store health capability", "device", d.ID, "error", err)
				}
				stored.Health = nil
			}
		}
	}

	pingRTT, pingLoss := p.measureLatency(ctx, d)

	cpu := resource.CPULoad
	var ramUsed, ramTotal, diskUsed, diskTotal *int64
	if resource.TotalMemory > 0 {
		v := resource.TotalMemory - resource.FreeMemory
		if v < 0 {
			v = 0
		}
		ramUsed = &v
		total := resource.TotalMemory
		ramTotal = &total
	}
	if resource.TotalDisk > 0 {
		v := resource.TotalDisk - resource.FreeDisk
		if v < 0 {
			v = 0
		}
		diskUsed = &v
		total := resource.TotalDisk
		diskTotal = &total
	}
	var uptime *int64
	if resource.UptimeSeconds > 0 {
		u := resource.UptimeSeconds
		uptime = &u
	}
	var temperature *float64
	if v := routeros.HealthNumber(health, "temperature", "cpu-temperature", "board-temperature"); v != nil {
		temperature = v
	}

	var rxBps, txBps, rxPps, txPps *float64
	if len(d.MonitorInterfaces) > 0 {
		var rx, tx, rp, tp float64
		found := false
		for _, s := range rates {
			if s.RxBps == nil || s.TxBps == nil {
				continue
			}
			found = true
			rx += *s.RxBps
			tx += *s.TxBps
			if s.RxPps != nil {
				rp += *s.RxPps
			}
			if s.TxPps != nil {
				tp += *s.TxPps
			}
		}
		if found {
			rxBps, txBps, rxPps, txPps = &rx, &tx, &rp, &tp
		}
	}

	sample := DeviceSample{
		TS: now.Unix(), CPULoad: cpu, RAMUsed: ramUsed, RAMTotal: ramTotal,
		DiskUsed: diskUsed, DiskTotal: diskTotal, Temperature: temperature, Uptime: uptime,
		PingRTT: pingRTT, PingLoss: pingLoss,
		RxBps: rxBps, TxBps: txBps, RxPps: rxPps, TxPps: txPps,
	}
	if err := p.deps.Store.InsertDevice(ctx, d.ID, sample); err != nil {
		p.deps.Logger.Warn("store device metrics", "device", d.ID, "error", err)
	}
	snapshot := Snapshot{
		Source: "SSH", DeviceID: d.ID, TS: sample.TS, CPULoad: cpu,
		RAMUsed: ramUsed, RAMTotal: ramTotal, DiskUsed: diskUsed, DiskTotal: diskTotal,
		Temperature: temperature, Uptime: uptime, PingRTT: pingRTT, PingLoss: pingLoss,
		RxBps: rxBps, TxBps: txBps, RxPps: rxPps, TxPps: txPps,
	}
	p.deps.Cache.Set(snapshot)
	p.deps.Events.Publish(events.TopicMetrics, snapshot)

	if diskUsed != nil && diskTotal != nil && *diskTotal > 0 {
		free := *diskTotal - *diskUsed
		if free*10 < *diskTotal && p.deps.Notifier != nil {
			p.deps.Notifier.LowDisk(ctx, d, free, *diskTotal)
		}
	}

	if infoDue {
		info := buildInfo(sys, health, d, now.Unix())
		info.Features = client.ProbeFeatures(ctx, sys)
		if len(health) > 0 {
			info.Features.Health = true
		}
		if err := p.deps.Devices.SaveInfo(ctx, d.ID, info); err != nil {
			p.deps.Logger.Warn("store device info", "device", d.ID, "error", err)
		}
		p.touchInfo(d.ID)
	}

	if logDue {
		entries, err := client.Logs(ctx)
		if err == nil {
			added := p.deps.Logs.Merge(d.ID, entries)
			if len(added) > 0 {
				p.deps.Events.Publish(events.TopicLogs, map[string]any{
					"device_id": d.ID, "entries": added,
				})
			}
			p.touchLog(d.ID)
		}
	}

	nowTS := now.Unix()
	if err := p.deps.Devices.MarkPollSuccess(ctx, d.ID, nowTS); err != nil {
		p.deps.Logger.Warn("mark poll success", "device", d.ID, "error", err)
	}
	p.transition(ctx, d, devices.StatusOnline, "poll_ok")
	return nil
}

// measureLatency returns the manager-to-device RTT. ICMP is preferred; the
// TCP handshake to the SSH port measures the same path when ICMP is
// unavailable or the router drops echo requests.
func (p *Poller) measureLatency(ctx context.Context, d devices.Device) (*float64, *float64) {
	if p.deps.Pinger != nil && p.deps.Pinger.Available() {
		rtt, loss, err := p.deps.Pinger.Ping(ctx, d.Host, 3)
		if err == nil {
			l := loss
			return rtt, &l
		}
		if !errors.Is(err, ErrICMPUnavailable) && p.deps.Logger != nil {
			p.deps.Logger.Debug("ping failed", "device", d.ID, "error", err)
		}
	}
	addr := net.JoinHostPort(d.Host, strconv.Itoa(d.Port))
	if rtt, loss := TCPPing(ctx, addr, 3); rtt != nil {
		l := loss
		return rtt, &l
	}
	return nil, nil
}

// handleFailure classifies a poll error, updates status and schedules backoff.
func (p *Poller) handleFailure(ctx context.Context, d devices.Device, err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	now := time.Now().Unix()
	failures, _ := p.deps.Devices.MarkPollFailure(ctx, d.ID, now, err.Error())
	kind := routeros.KindOf(err)

	switch kind {
	case routeros.KindHostKey:
		fp := ""
		var re *routeros.Error
		if errors.As(err, &re) {
			fp = re.Fingerprint
		}
		_ = p.deps.Devices.MarkHostKeyChanged(ctx, d.ID, fp)
		p.notify(ctx, d, d.Status, devices.StatusHostKeyChanged, "host_key_changed")
	case routeros.KindAuth:
		p.transition(ctx, d, devices.StatusAuthFailed, "auth_failed")
	case routeros.KindNetwork, routeros.KindTimeout:
		if p.reachable(ctx, d) {
			p.transition(ctx, d, devices.StatusDegraded, "ssh_failed_reachable")
		} else if failures >= 2 {
			p.transition(ctx, d, devices.StatusOffline, "unreachable")
		} else {
			p.transition(ctx, d, devices.StatusDegraded, "poll_failed")
		}
	case routeros.KindUnsupported:
		p.transition(ctx, d, devices.StatusDegraded, "command_unsupported")
	default:
		p.transition(ctx, d, devices.StatusDegraded, "poll_failed")
	}
	return err
}

// nextPollInterval returns the SSH poll interval. SNMP already reads the
// fast-changing metrics every minute, so a device with working SNMP only needs
// a slower SSH poll for the data SNMP cannot provide. Without SNMP the
// administrator's poll interval is used as configured.
func nextPollInterval(configured time.Duration, snmpPrimary bool) time.Duration {
	if configured <= 0 {
		configured = 30 * time.Second
	}
	if snmpPrimary && configured < 30*time.Minute {
		return 30 * time.Minute
	}
	return configured
}

func (p *Poller) rescheduleAfterPoll(d devices.Device, err error) {
	interval := time.Duration(d.PollInterval) * time.Second
	s := p.scheduleFor(d.ID)
	p.schedMu.Lock()
	snmpPrimary := time.Since(s.lastSNMP) < 90*time.Second
	p.schedMu.Unlock()
	interval = nextPollInterval(interval, snmpPrimary)
	next := time.Now().Add(interval + jitter(interval))
	if err != nil && !errors.Is(err, context.Canceled) {
		// Backoff after repeated failures, capped at 5 minutes.
		var failures int
		if dev, gerr := p.deps.Devices.Get(p.ctx, d.ID); gerr == nil {
			failures = dev.ConsecutiveFailures
		}
		if failures >= 3 {
			backoff := interval
			for i := 0; i < failures-2 && i < 5; i++ {
				backoff *= 2
			}
			if backoff > 5*time.Minute {
				backoff = 5 * time.Minute
			}
			next = time.Now().Add(backoff + jitter(backoff/5))
		}
	}
	p.setNextFull(d.ID, next)
	_ = p.deps.Devices.SetNextPoll(p.ctx, d.ID, next.Unix())
}

func (p *Poller) checkAvailability(ctx context.Context, d devices.Device) {
	if d.Status == devices.StatusAuthFailed || d.Status == devices.StatusHostKeyChanged {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()

	if p.reachable(ctx, d) {
		if d.Status == devices.StatusOffline {
			p.transition(ctx, d, devices.StatusDegraded, "reachable")
		}
		return
	}
	lastPoll := time.Unix(d.LastPollOKAt, 0)
	interval := time.Duration(d.PollInterval) * time.Second
	if interval <= 0 {
		interval = 30 * time.Second
	}
	if d.Status == devices.StatusOnline && time.Since(lastPoll) < 2*interval {
		return
	}
	if d.ConsecutiveFailures >= 2 || time.Since(lastPoll) > 2*interval {
		p.transition(ctx, d, devices.StatusOffline, "unreachable")
	}
}

// reachable checks L3 reachability. ICMP is preferred; a TCP dial to the SSH
// port is used when ICMP is unavailable or blocked, so a router that drops
// ping is not considered offline by itself.
func (p *Poller) reachable(ctx context.Context, d devices.Device) bool {
	if p.deps.Pinger.Available() {
		_, loss, err := p.deps.Pinger.Ping(ctx, d.Host, 1)
		if err == nil && loss == 0 {
			return true
		}
	}
	dialCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(dialCtx, "tcp", net.JoinHostPort(d.Host, strconv.Itoa(d.Port)))
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

func (p *Poller) transition(ctx context.Context, d devices.Device, status, detail string) {
	if d.Status == status && d.StatusDetail == detail {
		return
	}
	if d.Status == devices.StatusUpdating || d.Status == devices.StatusRebooting || d.Status == devices.StatusMonitoringDisabled {
		return
	}
	if d.Status == devices.StatusHostKeyChanged {
		return
	}
	if d.Status == devices.StatusAuthFailed && status != devices.StatusOnline {
		return
	}
	if err := p.deps.Devices.SetStatus(ctx, d.ID, status, detail); err != nil {
		p.deps.Logger.Warn("set device status", "device", d.ID, "error", err)
		return
	}
	if status == devices.StatusOffline && d.Status != status {
		_, _ = p.deps.Store.db.ExecContext(ctx, "INSERT INTO device_metrics(device_id,ts,offline) VALUES(?,?,1)", d.ID, time.Now().Unix())
	}
	p.notify(ctx, d, d.Status, status, detail)
}

func (p *Poller) notify(ctx context.Context, d devices.Device, oldStatus, newStatus, detail string) {
	if oldStatus == newStatus || p.deps.Notifier == nil {
		return
	}
	p.deps.Notifier.DeviceStatusChanged(ctx, d, oldStatus, newStatus, detail)
}

func (p *Poller) retentionLoop() {
	defer p.wg.Done()
	run := func() {
		days := p.deps.Settings.GetInt(settings.RetentionDays)
		ctx, cancel := context.WithTimeout(p.ctx, 2*time.Minute)
		defer cancel()
		if err := p.deps.Store.Purge(ctx, days); err != nil {
			p.deps.Logger.Error("metric retention", "error", err)
		}
	}
	run()
	ticker := time.NewTicker(6 * time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-p.ctx.Done():
			return
		case <-ticker.C:
			run()
		}
	}
}

func buildInfo(sys routeros.SystemInfo, health map[string]string, d devices.Device, now int64) devices.Info {
	info := devices.Info{
		Identity:      sys.Identity,
		BoardName:     sys.Resource.BoardName,
		Architecture:  sys.Resource.Architecture,
		CPUModel:      sys.Resource.CPU,
		CPUCount:      sys.Resource.CPUCount,
		CPUFrequency:  sys.Resource.CPUFrequency,
		RAMTotal:      sys.Resource.TotalMemory,
		DiskTotal:     sys.Resource.TotalDisk,
		ROSVersion:    sys.Resource.Version,
		ROSChannel:    "",
		UptimeSeconds: sys.Resource.UptimeSeconds,
		Packages:      sys.Packages,
		Health:        health,
		CollectedAt:   now,
	}
	if sys.RouterBOOT != nil {
		info.Routerboard = sys.RouterBOOT.Routerboard
		info.Model = sys.RouterBOOT.Model
		info.Serial = sys.RouterBOOT.Serial
		info.RouterbootCurrent = sys.RouterBOOT.CurrentFirmware
		info.RouterbootUpgrade = sys.RouterBOOT.UpgradeFirmware
	}
	if info.Model == "" {
		info.Model = sys.Resource.BoardName
	}
	if info.Health == nil {
		info.Health = map[string]string{}
	}
	if v := routeros.HealthNumber(info.Health, "temperature", "cpu-temperature", "board-temperature"); v != nil {
		info.Temperature = v
	}
	if v := routeros.HealthNumber(info.Health, "voltage", "psu1-voltage", "psu2-voltage"); v != nil {
		info.Voltage = v
	}
	return info
}

func jitter(interval time.Duration) time.Duration {
	if interval <= 0 {
		return 0
	}
	// Up to 20% of the interval, to avoid synchronised polling of the fleet.
	return time.Duration(rand.Int64N(int64(interval)/5 + 1))
}
