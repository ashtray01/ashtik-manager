package monitoring

import (
	"context"
	"errors"
	"net"
	"sync"
	"time"
)

// ErrICMPUnavailable means the environment does not allow ICMP sockets.
var ErrICMPUnavailable = errors.New("ICMP is not available in this environment")

// Pinger measures latency to a host.
type Pinger interface {
	Ping(ctx context.Context, host string, count int) (rttMs *float64, lossPct float64, err error)
	Available() bool
}

// ICMPPinger uses unprivileged ICMP sockets (udp4/udp6). It requires the
// container's group to be in net.ipv4.ping_group_range; it never requires a
// privileged container.
type ICMPPinger struct {
	mu        sync.Mutex
	enabled   bool
	probed    bool
	available bool
}

// NewICMPPinger creates a pinger.
func NewICMPPinger(enabled bool) *ICMPPinger {
	return &ICMPPinger{enabled: enabled}
}

// Available probes the environment once and reports whether ICMP sockets work.
func (p *ICMPPinger) Available() bool {
	p.mu.Lock()
	if !p.enabled {
		p.mu.Unlock()
		return false
	}
	if p.probed {
		ok := p.available
		p.mu.Unlock()
		return ok
	}
	p.mu.Unlock()

	ok := icmpAvailable()

	p.mu.Lock()
	p.probed = true
	p.available = ok
	p.mu.Unlock()
	return ok
}

// Ping sends count echo requests and returns the average RTT and loss.
// A nil RTT with 100% loss means the host is reachable at IP level but does
// not answer ICMP (a router firewall may block ping).
func (p *ICMPPinger) Ping(ctx context.Context, host string, count int) (*float64, float64, error) {
	p.mu.Lock()
	enabled := p.enabled
	p.mu.Unlock()
	if !enabled {
		return nil, 100, ErrICMPUnavailable
	}
	if count <= 0 {
		count = 3
	}
	return pingHost(ctx, host, count)
}

// TCPPing measures the TCP handshake to addr (host:port). It is the latency
// source when ICMP is unavailable or the device drops echo requests, and it
// needs no privileges. The loss is the share of attempts that did not complete
// the handshake.
func TCPPing(ctx context.Context, addr string, attempts int) (*float64, float64) {
	if attempts <= 0 {
		attempts = 1
	}
	dialer := net.Dialer{Timeout: time.Second}
	var total time.Duration
	ok := 0
	for i := 0; i < attempts; i++ {
		if ctx.Err() != nil {
			break
		}
		start := time.Now()
		conn, err := dialer.DialContext(ctx, "tcp", addr)
		if err != nil {
			continue
		}
		_ = conn.Close()
		total += time.Since(start)
		ok++
	}
	if ok == 0 {
		return nil, 100
	}
	avg := float64(total) / float64(ok) / float64(time.Millisecond)
	return &avg, float64(attempts-ok) / float64(attempts) * 100
}

// NopPinger reports ICMP as unavailable.
type NopPinger struct{}

// Ping implements Pinger.
func (NopPinger) Ping(context.Context, string, int) (*float64, float64, error) {
	return nil, 100, ErrICMPUnavailable
}

// Available implements Pinger.
func (NopPinger) Available() bool { return false }
