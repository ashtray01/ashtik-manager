//go:build linux

package monitoring

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net"
	"syscall"
	"time"
)

// icmpAvailable reports whether an unprivileged ICMP datagram socket can be
// opened. Linux allows it when the process group is in
// net.ipv4.ping_group_range; no CAP_NET_RAW is needed.
func icmpAvailable() bool {
	fd, err := syscall.Socket(syscall.AF_INET, syscall.SOCK_DGRAM, syscall.IPPROTO_ICMP)
	if err != nil {
		return false
	}
	_ = syscall.Close(fd)
	return true
}

// pingHost sends count echo requests through an unprivileged ICMP datagram
// socket and returns the average RTT and the loss percentage.
//
// The socket is driven with direct syscalls on purpose: Go's net package wraps
// SOCK_DGRAM/IPPROTO_ICMP sockets as UDP connections, and writing through that
// wrapper fails with EINVAL inside a container even though the kernel accepts
// the same packet from the raw descriptor.
func pingHost(ctx context.Context, host string, count int) (*float64, float64, error) {
	ipAddr, err := net.ResolveIPAddr("ip", host)
	if err != nil {
		return nil, 100, err
	}
	ip4 := ipAddr.IP.To4()
	family, proto := syscall.AF_INET, syscall.IPPROTO_ICMP
	var dst, bind syscall.Sockaddr
	if ip4 != nil {
		dst = &syscall.SockaddrInet4{Addr: [4]byte{ip4[0], ip4[1], ip4[2], ip4[3]}}
		bind = &syscall.SockaddrInet4{}
	} else {
		ip6 := ipAddr.IP.To16()
		if ip6 == nil {
			return nil, 100, fmt.Errorf("invalid address %q", host)
		}
		var a [16]byte
		copy(a[:], ip6)
		dst = &syscall.SockaddrInet6{Addr: a, ZoneId: zoneIndex(ipAddr.Zone)}
		bind = &syscall.SockaddrInet6{}
		family, proto = syscall.AF_INET6, syscall.IPPROTO_ICMPV6
	}

	fd, err := syscall.Socket(family, syscall.SOCK_DGRAM, proto)
	if err != nil {
		return nil, 100, ErrICMPUnavailable
	}
	defer func() { _ = syscall.Close(fd) }()
	if err := syscall.Bind(fd, bind); err != nil {
		return nil, 100, ErrICMPUnavailable
	}
	// A read returns after a second, so a cancelled context is noticed without
	// waiting for a reply that will not come.
	_ = syscall.SetsockoptTimeval(fd, syscall.SOL_SOCKET, syscall.SO_RCVTIMEO, &syscall.Timeval{Sec: 1})

	received := 0
	var total time.Duration
	buf := make([]byte, 1500)
	for seq := 0; seq < count; seq++ {
		if err := ctx.Err(); err != nil {
			return nil, 100, err
		}
		// The payload is the only reliable identifier for unprivileged sockets:
		// the kernel rewrites the ICMP ID but never the data, and the sequence
		// number keeps late replies to earlier packets from being counted.
		payload := make([]byte, 16)
		_, _ = rand.Read(payload[:12])
		payload[12] = byte(seq >> 24)
		payload[13] = byte(seq >> 16)
		payload[14] = byte(seq >> 8)
		payload[15] = byte(seq)

		packet := echoRequest(seq, payload, ip4 != nil)
		start := time.Now()
		if err := syscall.Sendto(fd, packet, 0, dst); err != nil {
			if errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.EACCES) {
				return nil, 100, ErrICMPUnavailable
			}
			return nil, 100, err
		}
		for {
			n, _, err := syscall.Recvfrom(fd, buf, 0)
			if err != nil {
				if errors.Is(err, syscall.EINTR) {
					continue
				}
				break // timeout: this echo is lost
			}
			if !isEchoReply(buf[:n], payload, ip4 != nil) {
				continue
			}
			total += time.Since(start)
			received++
			break
		}
	}

	loss := float64(count-received) / float64(count) * 100
	if received == 0 {
		return nil, loss, nil
	}
	avg := float64(total) / float64(received) / float64(time.Millisecond)
	return &avg, loss, nil
}

func echoRequest(seq int, payload []byte, v4 bool) []byte {
	b := make([]byte, 8+len(payload))
	if v4 {
		b[0] = 8 // ICMPv4 echo request
	} else {
		b[0] = 128 // ICMPv6 echo request
	}
	b[6], b[7] = byte(seq>>8), byte(seq)
	copy(b[8:], payload)
	if v4 {
		sum := icmpChecksum(b)
		b[2], b[3] = byte(sum>>8), byte(sum)
	}
	return b
}

func isEchoReply(pkt, payload []byte, v4 bool) bool {
	if len(pkt) < 8 {
		return false
	}
	want := byte(0) // ICMPv4 echo reply
	if !v4 {
		want = 129 // ICMPv6 echo reply
	}
	if pkt[0] != want {
		return false
	}
	return len(pkt) >= 8+len(payload) && bytes.Equal(pkt[8:8+len(payload)], payload)
}

func icmpChecksum(b []byte) uint16 {
	var sum uint32
	for i := 0; i+1 < len(b); i += 2 {
		sum += uint32(b[i])<<8 | uint32(b[i+1])
	}
	if len(b)%2 == 1 {
		sum += uint32(b[len(b)-1]) << 8
	}
	for sum>>16 != 0 {
		sum = (sum & 0xffff) + (sum >> 16)
	}
	return ^uint16(sum)
}

func zoneIndex(zone string) uint32 {
	if zone == "" {
		return 0
	}
	if iface, err := net.InterfaceByName(zone); err == nil {
		return uint32(iface.Index)
	}
	return 0
}
