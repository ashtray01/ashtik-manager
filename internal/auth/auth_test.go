package auth

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/ashtik/ashtik-manager/internal/database"
)

func TestPasswordRoundtrip(t *testing.T) {
	hash, err := HashPassword("correct-horse-battery")
	if err != nil {
		t.Fatal(err)
	}
	ok, err := VerifyPassword(hash, "correct-horse-battery")
	if err != nil || !ok {
		t.Fatalf("verify: ok=%v err=%v", ok, err)
	}
	ok, err = VerifyPassword(hash, "wrong-password-123")
	if err != nil || ok {
		t.Fatalf("wrong password accepted: ok=%v err=%v", ok, err)
	}
}

func TestPasswordSaltUnique(t *testing.T) {
	a, _ := HashPassword("correct-horse-battery")
	b, _ := HashPassword("correct-horse-battery")
	if a == b {
		t.Fatal("hashes must use unique salts")
	}
}

func TestShortPasswordRejected(t *testing.T) {
	if _, err := HashPassword("short"); err == nil {
		t.Fatal("expected error for short password")
	}
}

func TestMalformedHash(t *testing.T) {
	for _, h := range []string{"", "plain", "$argon2i$v=19$m=1,t=1,p=1$aa$bb", "$argon2id$v=19$bogus$aa$bb"} {
		if _, err := VerifyPassword(h, "whatever"); err == nil {
			t.Fatalf("expected error for %q", h)
		}
	}
}

func newTestStore(t *testing.T) *Store {
	t.Helper()
	db, err := database.Open(context.Background(), filepath.Join(t.TempDir(), "auth.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return NewStore(db)
}

func TestSingleAdmin(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)

	n, err := s.CountUsers(ctx)
	if err != nil || n != 0 {
		t.Fatalf("expected 0 users, got %d err=%v", n, err)
	}
	hash, _ := HashPassword("administrator-pass")
	u, err := s.CreateAdmin(ctx, "admin", hash)
	if err != nil {
		t.Fatal(err)
	}
	if u.Username != "admin" {
		t.Fatalf("unexpected user %+v", u)
	}
	if _, err := s.CreateAdmin(ctx, "second", hash); err == nil {
		t.Fatal("second administrator must be rejected")
	}
}

func TestSessionLifecycle(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	hash, _ := HashPassword("administrator-pass")
	u, _ := s.CreateAdmin(ctx, "admin", hash)

	token, session, err := s.NewSession(ctx, u.ID, time.Hour, "127.0.0.1", "test-agent")
	if err != nil {
		t.Fatal(err)
	}
	if session.CSRFToken == "" {
		t.Fatal("csrf token must be generated")
	}

	got, err := s.GetSession(ctx, token)
	if err != nil {
		t.Fatal(err)
	}
	if got.UserID != u.ID || got.CSRFToken != session.CSRFToken {
		t.Fatalf("session mismatch: %+v", got)
	}

	if err := s.DeleteSessionByToken(ctx, token); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetSession(ctx, token); err != ErrSessionExpired {
		t.Fatalf("expected expired session, got %v", err)
	}
	if _, err := s.GetSession(ctx, "garbage"); err != ErrSessionExpired {
		t.Fatalf("expected expired session for garbage, got %v", err)
	}
}

func TestExpiredSessionRejected(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	hash, _ := HashPassword("administrator-pass")
	u, _ := s.CreateAdmin(ctx, "admin", hash)
	token, _, err := s.NewSession(ctx, u.ID, time.Millisecond, "", "")
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(5 * time.Millisecond)
	if _, err := s.GetSession(ctx, token); err != ErrSessionExpired {
		t.Fatalf("expected expiration, got %v", err)
	}
}

func TestPasswordChangeRevokesSessions(t *testing.T) {
	ctx := context.Background()
	s := newTestStore(t)
	hash, _ := HashPassword("administrator-pass")
	u, _ := s.CreateAdmin(ctx, "admin", hash)

	t1, _, _ := s.NewSession(ctx, u.ID, time.Hour, "", "")
	t2, _, _ := s.NewSession(ctx, u.ID, time.Hour, "", "")

	newHash, _ := HashPassword("new-administrator-pass")
	sessionID := ""
	if sess, err := s.GetSession(ctx, t1); err == nil {
		sessionID = sess.ID
	}
	if err := s.UpdatePassword(ctx, u.ID, newHash, sessionID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetSession(ctx, t1); err != nil {
		t.Fatalf("current session must survive: %v", err)
	}
	if _, err := s.GetSession(ctx, t2); err != ErrSessionExpired {
		t.Fatalf("other sessions must be revoked, got %v", err)
	}
}

func TestLoginLimiter(t *testing.T) {
	l := NewLoginLimiter()
	now := time.Unix(1000, 0)
	l.now = func() time.Time { return now }

	for i := 0; i < 5; i++ {
		if ok, _ := l.Allow("ip"); !ok {
			t.Fatalf("attempt %d blocked too early", i)
		}
		l.Fail("ip")
	}
	ok, wait := l.Allow("ip")
	if ok || wait <= 0 {
		t.Fatalf("expected lockout, ok=%v wait=%v", ok, wait)
	}

	now = now.Add(10 * time.Minute)
	l.Reset("ip")
	if ok, _ := l.Allow("ip"); !ok {
		t.Fatal("reset must clear lockout")
	}
}
