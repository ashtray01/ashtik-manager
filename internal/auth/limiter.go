package auth

import (
	"sync"
	"time"
)

// LoginLimiter throttles authentication attempts per client key (IP and
// username). It is intentionally in-memory: a restart clearing the lockout is
// acceptable for a single-instance application, and it avoids extra storage.
type LoginLimiter struct {
	mu       sync.Mutex
	attempts map[string]*limiterEntry
	max      int
	window   time.Duration
	lockout  time.Duration
	now      func() time.Time
}

type limiterEntry struct {
	count       int
	firstAt     time.Time
	lockedUntil time.Time
}

// NewLoginLimiter creates a limiter with sane defaults:
// 5 failures per 15 minutes, then a lockout that doubles from 1 to 15 minutes.
func NewLoginLimiter() *LoginLimiter {
	return &LoginLimiter{
		attempts: make(map[string]*limiterEntry),
		max:      5,
		window:   15 * time.Minute,
		lockout:  time.Minute,
		now:      time.Now,
	}
}

// Allow reports whether an attempt may proceed and how long to wait if not.
func (l *LoginLimiter) Allow(key string) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	e := l.attempts[key]
	if e == nil {
		return true, 0
	}
	if now.Before(e.lockedUntil) {
		return false, e.lockedUntil.Sub(now)
	}
	if now.Sub(e.firstAt) > l.window {
		delete(l.attempts, key)
	}
	return true, 0
}

// Fail records a failed attempt.
func (l *LoginLimiter) Fail(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	e := l.attempts[key]
	if e == nil || now.Sub(e.firstAt) > l.window {
		l.attempts[key] = &limiterEntry{count: 1, firstAt: now}
		return
	}
	e.count++
	if e.count >= l.max {
		mult := e.count - l.max
		if mult > 16 {
			mult = 16
		}
		d := l.lockout * time.Duration(1<<uint(mult))
		if d > 15*time.Minute {
			d = 15 * time.Minute
		}
		e.lockedUntil = now.Add(d)
	}
}

// Reset clears the failure counter after a successful login.
func (l *LoginLimiter) Reset(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.attempts, key)
}

// Cleanup removes stale entries.
func (l *LoginLimiter) Cleanup() {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	for k, e := range l.attempts {
		if now.Sub(e.firstAt) > l.window && now.After(e.lockedUntil) {
			delete(l.attempts, k)
		}
	}
}
