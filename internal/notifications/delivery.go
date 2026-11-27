package notifications

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/smtp"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/ashtik/ashtik-manager/internal/settings"
)

const maxDeliveryAttempts = 5

type delivery struct {
	ID             int64
	NotificationID int64
	ChannelID      string
	ChannelName    string
	ChannelKind    string
	ConfigEnc      []byte
	Attempts       int
	Notification   Notification
}

func (s *Service) deliveryLoop() {
	defer s.wg.Done()
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	s.runDeliveries()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-ticker.C:
			s.runDeliveries()
		case <-s.wake:
			s.runDeliveries()
		}
	}
}

func (s *Service) runDeliveries() {
	if s.ctx == nil {
		return
	}
	for i := 0; i < 3; i++ {
		batch, err := s.dueDeliveries(s.ctx, 10)
		if err != nil {
			s.logger.Error("load deliveries", "error", err)
			return
		}
		if len(batch) == 0 {
			return
		}
		for _, d := range batch {
			s.deliver(d)
		}
	}
}

func (s *Service) dueDeliveries(ctx context.Context, limit int) ([]delivery, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT
		dd.id, dd.notification_id, dd.channel_id, c.name, c.kind, c.config_enc, dd.attempts,
		n.created_at, n.level, n.type, n.title, n.body, n.params, COALESCE(n.device_id,''), COALESCE(n.job_id,'')
		FROM notification_deliveries dd
		JOIN notification_channels c ON c.id = dd.channel_id
		JOIN notifications n ON n.id = dd.notification_id
		WHERE dd.status IN ('pending','retry') AND dd.next_attempt_at <= ? AND c.enabled = 1
		ORDER BY dd.id LIMIT ?`, time.Now().Unix(), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []delivery{}
	for rows.Next() {
		var d delivery
		var params string
		if err := rows.Scan(&d.ID, &d.NotificationID, &d.ChannelID, &d.ChannelName, &d.ChannelKind,
			&d.ConfigEnc, &d.Attempts, &d.Notification.CreatedAt, &d.Notification.Level,
			&d.Notification.Type, &d.Notification.Title, &d.Notification.Body, &params,
			&d.Notification.DeviceID, &d.Notification.JobID); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(params), &d.Notification.Params)
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *Service) deliver(d delivery) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	cfg, err := s.keyringConfig(d.ConfigEnc)
	if err == nil {
		err = s.send(ctx, d.ChannelKind, cfg, d.Notification)
	}
	now := time.Now().Unix()
	if err == nil {
		_, _ = s.db.ExecContext(ctx, `UPDATE notification_deliveries SET status = 'sent', attempts = attempts + 1,
			last_error = '', updated_at = ? WHERE id = ?`, now, d.ID)
		return
	}
	attempts := d.Attempts + 1
	errText := truncateText(err.Error(), 500)
	if attempts >= maxDeliveryAttempts {
		_, _ = s.db.ExecContext(ctx, `UPDATE notification_deliveries SET status = 'failed', attempts = ?,
			last_error = ?, updated_at = ? WHERE id = ?`, attempts, errText, now, d.ID)
		s.publishDeliveryFailure(ctx, d, errText)
		return
	}
	backoff := 30 * time.Second
	for i := 0; i < attempts && i < 7; i++ {
		backoff *= 2
	}
	if backoff > time.Hour {
		backoff = time.Hour
	}
	_, _ = s.db.ExecContext(ctx, `UPDATE notification_deliveries SET status = 'retry', attempts = ?,
		last_error = ?, next_attempt_at = ?, updated_at = ? WHERE id = ?`,
		attempts, errText, time.Now().Add(backoff).Unix(), now, d.ID)
	s.logger.Warn("notification delivery failed", "channel", d.ChannelID, "kind", d.ChannelKind,
		"attempt", attempts, "error", errText)
}

func (s *Service) publishDeliveryFailure(ctx context.Context, d delivery, errText string) {
	title, body := s.text(TypeDeliveryFailed, map[string]string{
		"channel": d.ChannelName, "event": d.Notification.Title, "error": errText,
	})
	_, _, err := s.Publish(ctx, NewNotification{
		Level: LevelWarning, Type: TypeDeliveryFailed, Title: title, Body: body,
		Params: map[string]any{
			"channel": d.ChannelName, "event": d.Notification.Title, "error": errText,
		},
		DedupeKey: fmt.Sprintf("delivery-failed:%d", d.ID),
	})
	if err != nil {
		s.logger.Error("publish delivery failure", "error", err)
	}
}

func (s *Service) send(ctx context.Context, kind string, cfg map[string]any, n Notification) error {
	switch kind {
	case KindSMTP:
		return s.sendSMTP(ctx, cfg, n)
	case KindTelegram:
		return s.sendTelegram(ctx, cfg, n)
	case KindWebhook:
		return s.sendWebhook(ctx, cfg, n)
	}
	return fmt.Errorf("unknown channel kind %q", kind)
}

func messageText(n Notification) string {
	return fmt.Sprintf("%s\n\n%s\n\n%s", n.Title, n.Body, time.Unix(n.CreatedAt, 0).UTC().Format(time.RFC3339))
}

func (s *Service) sendSMTP(ctx context.Context, cfg map[string]any, n Notification) error {
	host := cfgString(cfg, "host")
	port := cfgInt(cfg, "port")
	if port == 0 {
		port = 587
	}
	tlsMode := cfgString(cfg, "tls_mode")
	username := cfgString(cfg, "username")
	password := cfgString(cfg, "password")
	from := cfgString(cfg, "from")
	recipients := cfgStrings(cfg, "recipients")
	if len(recipients) == 0 {
		return fmt.Errorf("no recipients configured")
	}
	subject := mime.QEncoding.Encode("UTF-8", n.Title)
	var body bytes.Buffer
	fmt.Fprintf(&body, "From: %s\r\n", from)
	fmt.Fprintf(&body, "To: %s\r\n", strings.Join(recipients, ", "))
	fmt.Fprintf(&body, "Subject: %s\r\n", subject)
	fmt.Fprintf(&body, "Date: %s\r\n", time.Now().Format(time.RFC1123Z))
	fmt.Fprintf(&body, "MIME-Version: 1.0\r\n")
	fmt.Fprintf(&body, "Content-Type: text/plain; charset=UTF-8\r\n")
	fmt.Fprintf(&body, "Content-Transfer-Encoding: 8bit\r\n\r\n")
	body.WriteString(messageText(n))
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	tlsConfig := &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}

	done := make(chan error, 1)
	go func() {
		var client *smtp.Client
		var err error
		if tlsMode == "implicit" {
			dialer := &tls.Dialer{Config: tlsConfig, NetDialer: &net.Dialer{Timeout: 15 * time.Second}}
			conn, derr := dialer.DialContext(ctx, "tcp", addr)
			if derr != nil {
				done <- derr
				return
			}
			client, err = smtp.NewClient(conn, host)
		} else {
			client, err = smtp.Dial(addr)
		}
		if err != nil {
			done <- err
			return
		}
		defer func() { _ = client.Close() }()
		if tlsMode == "starttls" {
			if ok, _ := client.Extension("STARTTLS"); !ok {
				done <- fmt.Errorf("SMTP server does not support STARTTLS")
				return
			}
			if err := client.StartTLS(tlsConfig); err != nil {
				done <- err
				return
			}
		}
		if username != "" {
			if ok, _ := client.Extension("AUTH"); ok {
				if err := client.Auth(smtp.PlainAuth("", username, password, host)); err != nil {
					done <- err
					return
				}
			}
		}
		if err := client.Mail(from); err != nil {
			done <- err
			return
		}
		for _, rcpt := range recipients {
			if err := client.Rcpt(rcpt); err != nil {
				done <- err
				return
			}
		}
		w, err := client.Data()
		if err != nil {
			done <- err
			return
		}
		if _, err := w.Write(body.Bytes()); err != nil {
			done <- err
			return
		}
		if err := w.Close(); err != nil {
			done <- err
			return
		}
		done <- client.Quit()
	}()

	select {
	case <-ctx.Done():
		return errors.New("SMTP delivery timed out")
	case err := <-done:
		return err
	}
}

func (s *Service) sendTelegram(ctx context.Context, cfg map[string]any, n Notification) error {
	token := cfgString(cfg, "bot_token")
	chatID := cfgString(cfg, "chat_id")
	proxyURL := cfgString(cfg, "proxy_url")
	payload := map[string]any{
		"chat_id":                  chatID,
		"text":                     messageText(n),
		"disable_web_page_preview": true,
	}
	body, _ := json.Marshal(payload)
	endpoint := "https://api.telegram.org/bot" + token + "/sendMessage"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	transport := &http.Transport{
		TLSClientConfig:     &tls.Config{MinVersion: tls.VersionTLS12},
		Proxy:               http.ProxyFromEnvironment,
		TLSHandshakeTimeout: 10 * time.Second,
	}
	if proxyURL != "" {
		u, err := url.Parse(proxyURL)
		if err != nil {
			return err
		}
		transport.Proxy = http.ProxyURL(u)
	}
	client := &http.Client{Transport: transport, Timeout: 15 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("telegram connection failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("telegram API returned %d: %s", resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	return nil
}

func (s *Service) sendWebhook(ctx context.Context, cfg map[string]any, n Notification) error {
	rawURL := cfgString(cfg, "url")
	allowPrivate := s.settings.GetBool(settings.AllowPrivateWebhookTargets)
	u, err := url.Parse(rawURL)
	if err != nil {
		return err
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("webhook URL must be http(s)")
	}
	if err := validateTargetHost(ctx, u.Hostname(), allowPrivate); err != nil {
		return err
	}
	payload := map[string]any{
		"event":      n.Type,
		"level":      n.Level,
		"title":      n.Title,
		"body":       n.Body,
		"params":     n.Params,
		"created_at": n.CreatedAt,
		"device_id":  n.DeviceID,
		"job_id":     n.JobID,
	}
	body, _ := json.Marshal(payload)
	method := strings.ToUpper(cfgString(cfg, "method"))
	if method == "" {
		method = http.MethodPost
	}
	req, err := http.NewRequestWithContext(ctx, method, rawURL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "AshTik-Manager")
	if headers, ok := cfg["headers"].(map[string]any); ok {
		for k, v := range headers {
			if str, ok := v.(string); ok {
				req.Header.Set(k, str)
			}
		}
	}
	if secret := cfgString(cfg, "hmac_secret"); secret != "" {
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write(body)
		req.Header.Set("X-Ashtik-Signature", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	}
	timeout := cfgInt(cfg, "timeout_seconds")
	if timeout <= 0 {
		timeout = 10
	}
	client := s.safeWebhookClient(allowPrivate, timeout)
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("webhook returned HTTP %d", resp.StatusCode)
	}
	return nil
}

// safeWebhookClient blocks SSRF: loopback, private, link-local and metadata
// endpoints are refused unless the administrator explicitly allows private
// targets; the metadata addresses stay blocked in every case. DNS is checked
// at dial time, which also prevents DNS rebinding.
func (s *Service) safeWebhookClient(allowPrivate bool, timeoutSeconds int) *http.Client {
	dialer := &net.Dialer{Timeout: 10 * time.Second}
	transport := &http.Transport{
		TLSClientConfig:     &tls.Config{MinVersion: tls.VersionTLS12},
		TLSHandshakeTimeout: 10 * time.Second,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			ip, err := pickSafeIP(ctx, host, allowPrivate)
			if err != nil {
				return nil, err
			}
			return dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
		},
	}
	return &http.Client{
		Transport: transport,
		Timeout:   time.Duration(timeoutSeconds) * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 {
				return errors.New("too many redirects")
			}
			if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
				return errors.New("redirect to unsupported scheme")
			}
			return validateTargetHost(req.Context(), req.URL.Hostname(), allowPrivate)
		},
	}
}

var metadataIPs = func() []net.IP {
	out := []net.IP{net.ParseIP("169.254.169.254"), net.ParseIP("fd00:ec2::254")}
	return out
}()

func isMetadataIP(ip net.IP) bool {
	for _, m := range metadataIPs {
		if m != nil && m.Equal(ip) {
			return true
		}
	}
	return false
}

func isForbiddenIP(ip net.IP) bool {
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() || ip.IsUnspecified() || ip.IsMulticast() ||
		ip.IsInterfaceLocalMulticast()
}

func validateTargetHost(ctx context.Context, host string, allowPrivate bool) error {
	_, err := pickSafeIP(ctx, host, allowPrivate)
	return err
}

func pickSafeIP(ctx context.Context, host string, allowPrivate bool) (net.IP, error) {
	if ip := net.ParseIP(strings.Trim(host, "[]")); ip != nil {
		if isMetadataIP(ip) {
			return nil, fmt.Errorf("metadata endpoints are blocked")
		}
		if !allowPrivate && isForbiddenIP(ip) {
			return nil, fmt.Errorf("private network targets are disabled; enable them in notification settings")
		}
		return ip, nil
	}
	lookupCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	ips, err := net.DefaultResolver.LookupIPAddr(lookupCtx, host)
	if err != nil {
		return nil, err
	}
	for _, addr := range ips {
		if isMetadataIP(addr.IP) {
			return nil, fmt.Errorf("metadata endpoints are blocked")
		}
		if !allowPrivate && isForbiddenIP(addr.IP) {
			continue
		}
		return addr.IP, nil
	}
	if allowPrivate && len(ips) > 0 {
		return ips[0].IP, nil
	}
	return nil, fmt.Errorf("no safe address for %s", host)
}

func truncateText(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
