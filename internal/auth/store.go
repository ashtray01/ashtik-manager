package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/ashtik/ashtik-manager/internal/database"
)

// ErrNotFound is returned when a user or session does not exist.
var ErrNotFound = errors.New("not found")

// ErrSessionExpired is returned for expired or revoked sessions.
var ErrSessionExpired = errors.New("session expired")

// User is the administrator account.
type User struct {
	ID                int64     `json:"id"`
	Username          string    `json:"username"`
	PasswordHash      string    `json:"-"`
	PasswordChangedAt time.Time `json:"password_changed_at"`
	CreatedAt         time.Time `json:"created_at"`
	UpdatedAt         time.Time `json:"updated_at"`
}

// Session is a server-side session. The cookie holds a random token whose
// SHA-256 is stored in the database, so a database leak cannot be replayed.
type Session struct {
	ID         string
	UserID     int64
	CSRFToken  string
	CreatedAt  time.Time
	ExpiresAt  time.Time
	LastSeenAt time.Time
	IP         string
	UserAgent  string
}

// Store persists users and sessions.
type Store struct {
	db *database.DB
}

// NewStore creates a Store.
func NewStore(db *database.DB) *Store { return &Store{db: db} }

// CountUsers returns the number of accounts (0 on first start).
func (s *Store) CountUsers(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM users`).Scan(&n)
	return n, err
}

// CreateAdmin creates the single administrator account. It refuses to create a
// second account, which also makes the setup endpoint idempotent-safe.
func (s *Store) CreateAdmin(ctx context.Context, username, passwordHash string) (User, error) {
	username = strings.TrimSpace(username)
	if username == "" || len(username) > 64 {
		return User{}, errors.New("invalid username")
	}
	now := time.Now().Unix()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return User{}, err
	}
	defer tx.Rollback()

	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM users`).Scan(&n); err != nil {
		return User{}, err
	}
	if n > 0 {
		return User{}, errors.New("administrator already exists")
	}
	res, err := tx.ExecContext(ctx,
		`INSERT INTO users (username, password_hash, password_changed_at, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?)`, username, passwordHash, now, now, now)
	if err != nil {
		return User{}, err
	}
	id, _ := res.LastInsertId()
	if err := tx.Commit(); err != nil {
		return User{}, err
	}
	return s.GetByID(ctx, id)
}

// GetByID loads a user by id.
func (s *Store) GetByID(ctx context.Context, id int64) (User, error) {
	return s.scanUser(s.db.QueryRowContext(ctx,
		`SELECT id, username, password_hash, password_changed_at, created_at, updated_at
		 FROM users WHERE id = ?`, id))
}

// GetByUsername loads a user by username.
func (s *Store) GetByUsername(ctx context.Context, username string) (User, error) {
	return s.scanUser(s.db.QueryRowContext(ctx,
		`SELECT id, username, password_hash, password_changed_at, created_at, updated_at
		 FROM users WHERE username = ?`, strings.TrimSpace(username)))
}

func (s *Store) scanUser(row *sql.Row) (User, error) {
	var u User
	var changed, created, updated int64
	err := row.Scan(&u.ID, &u.Username, &u.PasswordHash, &changed, &created, &updated)
	if database.IsNoRows(err) {
		return User{}, ErrNotFound
	}
	if err != nil {
		return User{}, err
	}
	u.PasswordChangedAt = time.Unix(changed, 0)
	u.CreatedAt = time.Unix(created, 0)
	u.UpdatedAt = time.Unix(updated, 0)
	return u, nil
}

// UpdatePassword changes the administrator password and revokes all other
// sessions except keepSessionID (the current one may be kept).
func (s *Store) UpdatePassword(ctx context.Context, userID int64, hash, keepSessionID string) error {
	now := time.Now().Unix()
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx,
			`UPDATE users SET password_hash = ?, password_changed_at = ?, updated_at = ? WHERE id = ?`,
			hash, now, now, userID); err != nil {
			return err
		}
		if keepSessionID == "" {
			_, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ?`, userID)
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ? AND id <> ?`, userID, keepSessionID)
		return err
	})
}

// NewSession creates a session and returns the raw cookie token.
func (s *Store) NewSession(ctx context.Context, userID int64, ttl time.Duration, ip, ua string) (string, Session, error) {
	if ttl <= 0 {
		ttl = 24 * time.Hour
	}
	token, err := randomToken(32)
	if err != nil {
		return "", Session{}, err
	}
	csrf, err := randomToken(32)
	if err != nil {
		return "", Session{}, err
	}
	now := time.Now()
	sess := Session{
		ID:         hashToken(token),
		UserID:     userID,
		CSRFToken:  csrf,
		CreatedAt:  now,
		ExpiresAt:  now.Add(ttl),
		LastSeenAt: now,
		IP:         ip,
		UserAgent:  truncate(ua, 255),
	}
	_, err = s.db.ExecContext(ctx,
		`INSERT INTO sessions (id, user_id, csrf_token, created_at, expires_at, last_seen_at, ip, user_agent)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		sess.ID, userID, csrf, now.Unix(), sess.ExpiresAt.Unix(), now.Unix(), truncate(ip, 64), sess.UserAgent)
	if err != nil {
		return "", Session{}, err
	}
	return token, sess, nil
}

// GetSession validates a raw cookie token and returns the session.
func (s *Store) GetSession(ctx context.Context, token string) (Session, error) {
	if token == "" || len(token) > 512 {
		return Session{}, ErrSessionExpired
	}
	var sess Session
	var created, expires, seen int64
	err := s.db.QueryRowContext(ctx,
		`SELECT id, user_id, csrf_token, created_at, expires_at, last_seen_at, ip, user_agent
		 FROM sessions WHERE id = ?`, hashToken(token)).
		Scan(&sess.ID, &sess.UserID, &sess.CSRFToken, &created, &expires, &seen, &sess.IP, &sess.UserAgent)
	if database.IsNoRows(err) {
		return Session{}, ErrSessionExpired
	}
	if err != nil {
		return Session{}, err
	}
	sess.CreatedAt = time.Unix(created, 0)
	sess.ExpiresAt = time.Unix(expires, 0)
	sess.LastSeenAt = time.Unix(seen, 0)
	if time.Now().After(sess.ExpiresAt) {
		_ = s.DeleteSession(ctx, sess.ID)
		return Session{}, ErrSessionExpired
	}
	// Throttle last_seen updates to once a minute.
	if time.Since(sess.LastSeenAt) > time.Minute {
		_, _ = s.db.ExecContext(ctx, `UPDATE sessions SET last_seen_at = ? WHERE id = ?`, time.Now().Unix(), sess.ID)
	}
	return sess, nil
}

// DeleteSession revokes a session by its stored id.
func (s *Store) DeleteSession(ctx context.Context, sessionID string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE id = ?`, sessionID)
	return err
}

// DeleteSessionByToken revokes the session identified by the raw token.
func (s *Store) DeleteSessionByToken(ctx context.Context, token string) error {
	if token == "" {
		return nil
	}
	return s.DeleteSession(ctx, hashToken(token))
}

// DeleteExpiredSessions removes expired sessions and returns the count.
func (s *Store) DeleteExpiredSessions(ctx context.Context) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at < ?`, time.Now().Unix())
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// SetSessionTTLForUser updates expiry of the current session (used when the TTL
// setting changes and the user is still active).
func (s *Store) ExtendSession(ctx context.Context, sessionID string, ttl time.Duration) error {
	_, err := s.db.ExecContext(ctx, `UPDATE sessions SET expires_at = ? WHERE id = ?`,
		time.Now().Add(ttl).Unix(), sessionID)
	return err
}

func randomToken(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("random token: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
