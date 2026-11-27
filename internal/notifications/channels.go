package notifications

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/ashtik/ashtik-manager/internal/database"
)

// Channel kinds.
const (
	KindSMTP     = "smtp"
	KindTelegram = "telegram"
	KindWebhook  = "webhook"
)

// MaskedValue replaces secrets in API responses.
const MaskedValue = "********"

// Channel is one external notification channel (secret fields masked in API).
type Channel struct {
	ID        string         `json:"id"`
	Kind      string         `json:"kind"`
	Name      string         `json:"name"`
	Enabled   bool           `json:"enabled"`
	MinLevel  string         `json:"min_level"`
	Events    []string       `json:"events"`
	Config    map[string]any `json:"config"`
	CreatedAt int64          `json:"created_at"`
	UpdatedAt int64          `json:"updated_at"`
}

// ChannelInput is the editable channel configuration.
type ChannelInput struct {
	Kind     string         `json:"kind"`
	Name     string         `json:"name"`
	Enabled  *bool          `json:"enabled"`
	MinLevel string         `json:"min_level"`
	Events   []string       `json:"events"`
	Config   map[string]any `json:"config"`
}

var emailRe = regexp.MustCompile(`^[^@\s]+@[^@\s]+\.[^@\s]+$`)
var telegramTokenRe = regexp.MustCompile(`^\d+:[A-Za-z0-9_-]+$`)

// ListChannels returns channels with secrets masked.
func (s *Service) ListChannels(ctx context.Context) ([]Channel, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, kind, name, enabled, config_enc, min_level, events, created_at, updated_at
		FROM notification_channels ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Channel{}
	for rows.Next() {
		var ch Channel
		var enabled int
		var enc []byte
		var events string
		if err := rows.Scan(&ch.ID, &ch.Kind, &ch.Name, &enabled, &enc, &ch.MinLevel, &events, &ch.CreatedAt, &ch.UpdatedAt); err != nil {
			return nil, err
		}
		ch.Enabled = enabled != 0
		_ = json.Unmarshal([]byte(events), &ch.Events)
		if ch.Events == nil {
			ch.Events = []string{}
		}
		cfg, err := s.keyringConfig(enc)
		if err != nil {
			ch.Config = map[string]any{"error": "cannot decrypt configuration"}
		} else {
			ch.Config = maskConfig(cfg)
		}
		out = append(out, ch)
	}
	return out, rows.Err()
}

// CreateChannel validates and stores a channel with an encrypted config.
func (s *Service) CreateChannel(ctx context.Context, in ChannelInput) (Channel, error) {
	cfg, err := validateChannel(in.Kind, in.Config)
	if err != nil {
		return Channel{}, err
	}
	if strings.TrimSpace(in.Name) == "" {
		return Channel{}, fmt.Errorf("channel name is required")
	}
	if in.MinLevel == "" {
		in.MinLevel = LevelInfo
	}
	if !validLevel(in.MinLevel) {
		return Channel{}, fmt.Errorf("invalid minimum level")
	}
	id, err := database.NewID()
	if err != nil {
		return Channel{}, err
	}
	raw, _ := json.Marshal(cfg)
	enc, err := s.keyring.Encrypt(raw)
	if err != nil {
		return Channel{}, err
	}
	events, _ := json.Marshal(in.Events)
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	now := time.Now().Unix()
	_, err = s.db.ExecContext(ctx, `INSERT INTO notification_channels
		(id, kind, name, enabled, config_enc, min_level, events, created_at, updated_at)
		VALUES (?,?,?,?,?,?,?,?,?)`,
		id, in.Kind, strings.TrimSpace(in.Name), boolToInt(enabled), enc, in.MinLevel, string(events), now, now)
	if err != nil {
		return Channel{}, err
	}
	return Channel{
		ID: id, Kind: in.Kind, Name: strings.TrimSpace(in.Name), Enabled: enabled,
		MinLevel: in.MinLevel, Events: in.Events, Config: maskConfig(cfg), CreatedAt: now, UpdatedAt: now,
	}, nil
}

// UpdateChannel merges new configuration with stored secrets and saves it.
func (s *Service) UpdateChannel(ctx context.Context, id string, in ChannelInput) (Channel, error) {
	existing, err := s.channel(ctx, id)
	if err != nil {
		return Channel{}, err
	}
	if in.Kind != "" && in.Kind != existing.Kind {
		return Channel{}, fmt.Errorf("channel kind cannot be changed")
	}
	merged := mergeConfig(existing.rawConfig, in.Config)
	cfg, err := validateChannel(existing.Kind, merged)
	if err != nil {
		return Channel{}, err
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		name = existing.Name
	}
	if in.MinLevel == "" {
		in.MinLevel = existing.MinLevel
	}
	if !validLevel(in.MinLevel) {
		return Channel{}, fmt.Errorf("invalid minimum level")
	}
	if in.Events == nil {
		in.Events = existing.Events
	}
	enabled := existing.Enabled
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	raw, _ := json.Marshal(cfg)
	enc, err := s.keyring.Encrypt(raw)
	if err != nil {
		return Channel{}, err
	}
	events, _ := json.Marshal(in.Events)
	now := time.Now().Unix()
	_, err = s.db.ExecContext(ctx, `UPDATE notification_channels SET
		name = ?, enabled = ?, config_enc = ?, min_level = ?, events = ?, updated_at = ?
		WHERE id = ?`, name, boolToInt(enabled), enc, in.MinLevel, string(events), now, id)
	if err != nil {
		return Channel{}, err
	}
	return Channel{
		ID: id, Kind: existing.Kind, Name: name, Enabled: enabled, MinLevel: in.MinLevel,
		Events: in.Events, Config: maskConfig(cfg), CreatedAt: existing.CreatedAt, UpdatedAt: now,
	}, nil
}

// DeleteChannel removes a channel and its delivery queue.
func (s *Service) DeleteChannel(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM notification_channels WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

type storedChannel struct {
	ID        string
	Kind      string
	Name      string
	Enabled   bool
	MinLevel  string
	Events    []string
	rawConfig map[string]any
	CreatedAt int64
}

func (s *Service) channel(ctx context.Context, id string) (storedChannel, error) {
	var ch storedChannel
	var enabled int
	var enc []byte
	var events string
	var created int64
	err := s.db.QueryRowContext(ctx, `SELECT id, kind, name, enabled, config_enc, min_level, events, created_at
		FROM notification_channels WHERE id = ?`, id).
		Scan(&ch.ID, &ch.Kind, &ch.Name, &enabled, &enc, &ch.MinLevel, &events, &created)
	if database.IsNoRows(err) {
		return ch, sql.ErrNoRows
	}
	if err != nil {
		return ch, err
	}
	ch.Enabled = enabled != 0
	ch.CreatedAt = created
	_ = json.Unmarshal([]byte(events), &ch.Events)
	cfg, err := s.keyringConfig(enc)
	if err != nil {
		return ch, err
	}
	ch.rawConfig = cfg
	return ch, nil
}

// TestChannel sends a test message through the given (possibly unsaved) config.
// Sensitive fields left as MaskedValue reuse the stored ones.
func (s *Service) TestChannel(ctx context.Context, id string, kind string, config map[string]any) error {
	if id != "" {
		existing, err := s.channel(ctx, id)
		if err != nil {
			return err
		}
		if kind == "" {
			kind = existing.Kind
		}
		config = mergeConfig(existing.rawConfig, config)
	}
	cfg, err := validateChannel(kind, config)
	if err != nil {
		return err
	}
	n := Notification{
		Title: "AshTik Manager test notification",
		Body:  "If you received this message, the channel is configured correctly.",
		Level: LevelInfo, Type: TypeTest, CreatedAt: time.Now().Unix(),
	}
	return s.send(ctx, kind, cfg, n)
}

// Sender implementations live in delivery.go.
func maskConfig(cfg map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range cfg {
		if k == "proxy_url" {
			if u, err := url.Parse(cfgString(cfg, k)); err == nil && u.User != nil {
				out["proxy_url_set"] = true
				continue
			}
		}
		if sensitiveKey(k) {
			str, _ := v.(string)
			out[k+"_set"] = str != "" || v != nil
			continue
		}
		if k == "headers" {
			if headers, ok := v.(map[string]any); ok {
				masked := map[string]any{}
				for hk, hv := range headers {
					_ = hv
					masked[hk] = MaskedValue
				}
				out[k] = masked
				continue
			}
			if headers, ok := v.(map[string]string); ok {
				masked := map[string]any{}
				for hk := range headers {
					masked[hk] = MaskedValue
				}
				out[k] = masked
				continue
			}
		}
		out[k] = v
	}
	return out
}

func sensitiveKey(k string) bool {
	k = strings.ToLower(k)
	return strings.Contains(k, "password") || strings.Contains(k, "token") || strings.Contains(k, "secret")
}

func mergeConfig(existing, incoming map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range existing {
		out[k] = v
	}
	for k, v := range incoming {
		if strings.HasSuffix(k, "_set") {
			continue
		}
		if sensitiveKey(k) {
			str, _ := v.(string)
			if str == "" || str == MaskedValue {
				continue // keep the stored secret
			}
			out[k] = v
			continue
		}
		if k == "headers" {
			oldHeaders := map[string]any{}
			if old, ok := existing["headers"].(map[string]any); ok {
				for hk, hv := range old {
					oldHeaders[hk] = hv
				}
			}
			newHeaders := map[string]any{}
			if nh, ok := v.(map[string]any); ok {
				for hk, hv := range nh {
					if str, ok := hv.(string); ok && str == MaskedValue {
						if oldV, exists := oldHeaders[hk]; exists {
							newHeaders[hk] = oldV
						}
						continue
					}
					newHeaders[hk] = hv
				}
			}
			out[k] = newHeaders
			continue
		}
		out[k] = v
	}
	return out
}

func validateChannel(kind string, cfg map[string]any) (map[string]any, error) {
	if cfg == nil {
		return nil, fmt.Errorf("configuration is required")
	}
	out := map[string]any{}
	for k, v := range cfg {
		out[k] = v
	}
	switch kind {
	case KindSMTP:
		host := cfgString(out, "host")
		if host == "" {
			return nil, fmt.Errorf("SMTP host is required")
		}
		port := cfgInt(out, "port")
		if port == 0 {
			port = 587
			out["port"] = port
		}
		if port < 1 || port > 65535 {
			return nil, fmt.Errorf("SMTP port is invalid")
		}
		tlsMode := cfgString(out, "tls_mode")
		if tlsMode == "" {
			tlsMode = "starttls"
			out["tls_mode"] = tlsMode
		}
		if tlsMode != "starttls" && tlsMode != "implicit" && tlsMode != "none" {
			return nil, fmt.Errorf("TLS mode must be starttls, implicit or none")
		}
		from := cfgString(out, "from")
		if !emailRe.MatchString(from) {
			return nil, fmt.Errorf("sender address is invalid")
		}
		recipients := cfgStrings(out, "recipients")
		if len(recipients) == 0 {
			return nil, fmt.Errorf("at least one recipient is required")
		}
		for _, r := range recipients {
			if !emailRe.MatchString(r) {
				return nil, fmt.Errorf("invalid recipient %q", r)
			}
		}
		out["recipients"] = recipients
	case KindTelegram:
		token := cfgString(out, "bot_token")
		if !telegramTokenRe.MatchString(token) {
			return nil, fmt.Errorf("telegram bot token is invalid")
		}
		chat := cfgString(out, "chat_id")
		if chat == "" {
			return nil, fmt.Errorf("telegram chat ID is required")
		}
		if proxy := cfgString(out, "proxy_url"); proxy != "" {
			u, err := url.Parse(proxy)
			if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https" && u.Scheme != "socks5" && u.Scheme != "socks5h") {
				return nil, fmt.Errorf("proxy URL must use http, https, socks5 or socks5h")
			}
		}
	case KindWebhook:
		// Older configurations used "secret"; the signer reads "hmac_secret".
		// Normalise so both keep signing.
		if cfgString(out, "hmac_secret") == "" {
			if legacy := cfgString(out, "secret"); legacy != "" {
				out["hmac_secret"] = legacy
				delete(out, "secret")
			}
		}
		raw := cfgString(out, "url")
		u, err := url.Parse(raw)
		if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
			return nil, fmt.Errorf("webhook URL must be a valid http(s) URL")
		}
		method := strings.ToUpper(cfgString(out, "method"))
		if method == "" {
			method = "POST"
			out["method"] = method
		}
		if method != "POST" && method != "PUT" && method != "PATCH" {
			return nil, fmt.Errorf("webhook method must be POST, PUT or PATCH")
		}
		timeout := cfgInt(out, "timeout_seconds")
		if timeout == 0 {
			timeout = 10
			out["timeout_seconds"] = timeout
		}
		if timeout < 1 || timeout > 60 {
			return nil, fmt.Errorf("webhook timeout must be 1..60 seconds")
		}
		if h, ok := out["headers"]; ok {
			switch h.(type) {
			case map[string]any, map[string]string:
			default:
				return nil, fmt.Errorf("headers must be an object")
			}
		}
	default:
		return nil, fmt.Errorf("unsupported channel kind %q", kind)
	}
	return out, nil
}

func cfgString(m map[string]any, key string) string {
	v, ok := m[key]
	if !ok {
		return ""
	}
	s, _ := v.(string)
	return strings.TrimSpace(s)
}

func cfgInt(m map[string]any, key string) int {
	v, ok := m[key]
	if !ok {
		return 0
	}
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	case json.Number:
		i, _ := n.Int64()
		return int(i)
	case string:
		i, _ := strconv.Atoi(n)
		return i
	}
	return 0
}

func cfgStrings(m map[string]any, key string) []string {
	v, ok := m[key]
	if !ok {
		return nil
	}
	switch val := v.(type) {
	case []string:
		return val
	case []any:
		out := []string{}
		for _, item := range val {
			if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
				out = append(out, strings.TrimSpace(s))
			}
		}
		return out
	case string:
		parts := strings.Split(val, ",")
		out := []string{}
		for _, p := range parts {
			if p = strings.TrimSpace(p); p != "" {
				out = append(out, p)
			}
		}
		return out
	}
	return nil
}

func validLevel(level string) bool {
	switch level {
	case LevelInfo, LevelSuccess, LevelWarning, LevelCritical:
		return true
	}
	return false
}

func levelRank(level string) int {
	switch level {
	case LevelSuccess:
		return 1
	case LevelWarning:
		return 2
	case LevelCritical:
		return 3
	}
	return 0
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// keyringConfig decrypts a channel configuration.
func (s *Service) keyringConfig(enc []byte) (map[string]any, error) {
	raw, err := s.keyring.Decrypt(enc)
	if err != nil {
		return nil, err
	}
	var cfg map[string]any
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return nil, err
	}
	return cfg, nil
}

// queueDeliveries creates pending deliveries for every matching channel.
func (s *Service) queueDeliveries(ctx context.Context, n Notification) error {
	rows, err := s.db.QueryContext(ctx, `SELECT id, kind, min_level, events FROM notification_channels WHERE enabled = 1`)
	if err != nil {
		return err
	}
	now := time.Now().Unix()
	type ch struct {
		id       string
		kind     string
		minLevel string
		events   []string
	}
	var channels []ch
	for rows.Next() {
		var c ch
		var events string
		if err := rows.Scan(&c.id, &c.kind, &c.minLevel, &events); err != nil {
			rows.Close()
			return err
		}
		_ = json.Unmarshal([]byte(events), &c.events)
		channels = append(channels, c)
	}
	rows.Close()

	for _, c := range channels {
		if levelRank(n.Level) < levelRank(c.minLevel) {
			continue
		}
		if !eventMatches(c.events, n.Type) {
			continue
		}
		if _, err := s.db.ExecContext(ctx, `INSERT OR IGNORE INTO notification_deliveries
			(notification_id, channel_id, status, attempts, next_attempt_at, created_at, updated_at)
			VALUES (?,?,?,?,?,?,?)`, n.ID, c.id, "pending", 0, now, now, now); err != nil {
			return err
		}
	}
	select {
	case s.wake <- struct{}{}:
	default:
	}
	return nil
}

func eventMatches(events []string, notificationType string) bool {
	if len(events) == 0 {
		return true
	}
	for _, e := range events {
		if e == notificationType {
			return true
		}
		if strings.HasSuffix(e, "*") && strings.HasPrefix(notificationType, strings.TrimSuffix(e, "*")) {
			return true
		}
	}
	return false
}
