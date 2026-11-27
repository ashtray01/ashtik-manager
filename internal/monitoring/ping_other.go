//go:build !linux

package monitoring

import (
	"context"
	"crypto/rand"
	"net"
	"time"

	"golang.org/x/net/icmp"
	"golang.org/x/net/ipv4"
	"golang.org/x/net/ipv6"
)

func icmpAvailable() bool {
	return canOpenICMP("udp4", "0.0.0.0") || canOpenICMP("udp6", "::")
}

func canOpenICMP(network, addr string) bool {
	conn, err := icmp.ListenPacket(network, addr)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

// pingHost sends count echo requests and returns the average RTT and loss.
// A nil RTT with 100% loss means the host is reachable at IP level but does
// not answer ICMP (a router firewall may block ping).
func pingHost(ctx context.Context, host string, count int) (*float64, float64, error) {
	addr, err := net.ResolveIPAddr("ip", host)
	if err != nil {
		return nil, 100, err
	}

	network := "udp4"
	listenAddr := "0.0.0.0"
	proto := 1
	var echoType icmp.Type = ipv4.ICMPTypeEcho
	var replyType icmp.Type = ipv4.ICMPTypeEchoReply
	if addr.IP.To4() == nil {
		network = "udp6"
		listenAddr = "::"
		proto = 58
		echoType = ipv6.ICMPTypeEchoRequest
		replyType = ipv6.ICMPTypeEchoReply
	}

	conn, err := icmp.ListenPacket(network, listenAddr)
	if err != nil {
		return nil, 100, ErrICMPUnavailable
	}
	defer func() { _ = conn.Close() }()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()

	// The payload is the only reliable identifier for unprivileged ("udp4")
	// sockets: the kernel rewrites the ICMP ID, but never the data.
	payload := make([]byte, 16)
	_, _ = rand.Read(payload)

	received := 0
	var totalRTT time.Duration
	buf := make([]byte, 1500)

	for seq := 0; seq < count; seq++ {
		msg := &icmp.Message{Type: echoType, Code: 0, Body: &icmp.Echo{
			ID: 0, Seq: seq, Data: payload,
		}}
		b, err := msg.Marshal(nil)
		if err != nil {
			return nil, 100, err
		}
		start := time.Now()
		if _, err := conn.WriteTo(b, addr); err != nil {
			return nil, 100, ErrICMPUnavailable
		}
		deadline := start.Add(time.Second)
		if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
			deadline = d
		}
		_ = conn.SetReadDeadline(deadline)

		answered := false
		for !answered {
			n, _, err := conn.ReadFrom(buf)
			if err != nil {
				if ctx.Err() != nil {
					return nil, 100, ctx.Err()
				}
				break // per-packet timeout, count as loss
			}
			rm, err := icmp.ParseMessage(proto, buf[:n])
			if err != nil || rm.Type != replyType {
				continue
			}
			echo, ok := rm.Body.(*icmp.Echo)
			if !ok || len(echo.Data) != len(payload) {
				continue
			}
			if string(echo.Data) != string(payload) {
				continue
			}
			totalRTT += time.Since(start)
			received++
			answered = true
		}
		if !answered {
			continue
		}
		select {
		case <-ctx.Done():
			return nil, 100, ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}

	loss := float64(count-received) / float64(count) * 100
	if received == 0 {
		return nil, loss, nil
	}
	avg := float64(totalRTT) / float64(received) / float64(time.Millisecond)
	return &avg, loss, nil
}
