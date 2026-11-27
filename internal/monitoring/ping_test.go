package monitoring_test

import (
	"context"
	"net"
	"testing"
	"time"

	. "github.com/ashtik/ashtik-manager/internal/monitoring"
)

func TestICMPPingerLoopback(t *testing.T) {
	p := NewICMPPinger(true)
	if !p.Available() {
		t.Skip("ICMP is unavailable in this environment")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	rtt, loss, err := p.Ping(ctx, "127.0.0.1", 2)
	if err != nil {
		t.Skipf("ICMP is not usable here: %v", err)
	}
	if rtt == nil || *rtt <= 0 {
		t.Fatalf("rtt = %v, loss = %v", rtt, loss)
	}
	if loss != 0 {
		t.Fatalf("loss = %v, want 0", loss)
	}
}

func TestTCPPing(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			_ = conn.Close()
		}
	}()

	rtt, loss := TCPPing(context.Background(), ln.Addr().String(), 2)
	if rtt == nil || *rtt <= 0 {
		t.Fatalf("rtt = %v, loss = %v", rtt, loss)
	}
	if loss != 0 {
		t.Fatalf("loss = %v, want 0", loss)
	}
}
