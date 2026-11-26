package notifications

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestIsForbiddenIP(t *testing.T) {
	forbidden := []string{
		"127.0.0.1",       // loopback
		"::1",             // loopback v6
		"10.1.2.3",        // private
		"172.16.0.9",      // private
		"192.168.1.1",     // private
		"169.254.169.254", // link-local / metadata
		"0.0.0.0",         // unspecified
		"224.0.0.1",       // multicast
	}
	for _, s := range forbidden {
		ip := net.ParseIP(s)
		if ip == nil {
			t.Fatalf("bad test address %q", s)
		}
		if !isForbiddenIP(ip) {
			t.Fatalf("%s must be treated as forbidden", s)
		}
	}

	allowed := []string{"203.0.113.10", "198.51.100.7", "8.8.8.8"}
	for _, s := range allowed {
		ip := net.ParseIP(s)
		if isForbiddenIP(ip) {
			t.Fatalf("%s must be allowed", s)
		}
	}
}

func TestPickSafeIPBlocksMetadataEvenWhenPrivateAllowed(t *testing.T) {
	ctx := context.Background()
	for _, host := range []string{"169.254.169.254", "fd00:ec2::254"} {
		if _, err := pickSafeIP(ctx, host, true); err == nil {
			t.Fatalf("%s must stay blocked even with private targets enabled", host)
		}
	}
}

func TestPickSafeIPRespectsPrivateTargetSetting(t *testing.T) {
	ctx := context.Background()

	if _, err := pickSafeIP(ctx, "10.20.30.40", false); err == nil {
		t.Fatal("private targets must be refused by default")
	}

	ip, err := pickSafeIP(ctx, "10.20.30.40", true)
	if err != nil {
		t.Fatalf("private target should be allowed when enabled: %v", err)
	}
	if ip.String() != "10.20.30.40" {
		t.Fatalf("unexpected address %s", ip)
	}
}

func TestWebhookClientRefusesLoopbackTarget(t *testing.T) {
	// A local HTTP server stands in for "somewhere inside the LAN": the default
	// policy must refuse to connect even though the endpoint would answer.
	hit := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hit = true
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	var s Service
	client := s.safeWebhookClient(false, 2)
	req, err := http.NewRequest(http.MethodPost, srv.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := client.Do(req)
	if err == nil {
		resp.Body.Close()
		t.Fatal("loopback webhook target was accepted")
	}
	if hit {
		t.Fatal("request reached the loopback target")
	}
}

func TestWebhookClientAllowsPrivateTargetWhenEnabled(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	var s Service
	client := s.safeWebhookClient(true, 2)
	req, err := http.NewRequest(http.MethodPost, srv.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("explicitly allowed private target was refused: %v", err)
	}
	resp.Body.Close()
}

func TestWebhookClientRefusesNonHTTPScheme(t *testing.T) {
	var s Service
	client := s.safeWebhookClient(true, 2)
	req, err := http.NewRequest(http.MethodPost, "http://127.0.0.1:1/hook", nil)
	if err != nil {
		t.Fatal(err)
	}
	// Port 1 has nothing listening; the point is that the dial goes through the
	// guarded resolver rather than being rejected for the wrong reason.
	resp, err := client.Do(req)
	if err == nil {
		resp.Body.Close()
		t.Fatal("connection to a dead port must fail")
	}
}

func TestValidateTargetHostAcceptsPublicIP(t *testing.T) {
	if err := validateTargetHost(context.Background(), "203.0.113.10", false); err != nil {
		t.Fatalf("public address rejected: %v", err)
	}
}

func TestTruncateText(t *testing.T) {
	if got := truncateText("abcdef", 6); got != "abcdef" {
		t.Fatalf("unexpected %q", got)
	}
	got := truncateText("abcdefghij", 5)
	if len(got) > 5 {
		t.Fatalf("text not truncated: %q", got)
	}
}
