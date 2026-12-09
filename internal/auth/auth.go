package auth

import (
	"context"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"

	"kubeshellgate/internal/store"
)

const cookieName = "ksg_session"

type Manager struct {
	store *store.Store
	ttl   time.Duration
	dummy []byte
	lim   *limiter
}

func New(st *store.Store, ttl time.Duration) *Manager {
	dummy, err := bcrypt.GenerateFromPassword([]byte("not-a-real-password"), bcrypt.DefaultCost)
	if err != nil {
		panic(err)
	}
	return &Manager{store: st, ttl: ttl, dummy: dummy, lim: newLimiter(30, 10*time.Minute)}
}

func CookieName() string { return cookieName }

// Login checks the password and returns a new session token.
// Failures share one error so missing users and bad passwords look the same.
func (m *Manager) Login(ctx context.Context, username, password string) (string, store.User, error) {
	if !m.lim.allow(username) {
		return "", store.User{}, ErrLimited
	}
	u, hash, err := m.store.UserForLogin(ctx, username)
	if err != nil {
		hash = string(m.dummy)
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) != nil || err != nil || u.Disabled {
		return "", store.User{}, ErrDenied
	}
	m.lim.reset(username)
	token, err := m.store.CreateLogin(ctx, u.ID, m.ttl)
	if err != nil {
		return "", store.User{}, err
	}
	return token, u, nil
}

func (m *Manager) User(ctx context.Context, token string) (store.User, error) {
	if token == "" {
		return store.User{}, store.ErrNotFound
	}
	return m.store.UserByToken(ctx, token)
}

func (m *Manager) Logout(ctx context.Context, token string) error {
	if token == "" {
		return nil
	}
	return m.store.DeleteLogin(ctx, token)
}

type limiter struct {
	mu     sync.Mutex
	max    int
	window time.Duration
	hits   map[string][]time.Time
}

func newLimiter(max int, window time.Duration) *limiter {
	return &limiter{max: max, window: window, hits: map[string][]time.Time{}}
}

func (l *limiter) allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	kept := l.hits[key][:0]
	for _, ts := range l.hits[key] {
		if now.Sub(ts) < l.window {
			kept = append(kept, ts)
		}
	}
	if len(kept) >= l.max {
		l.hits[key] = kept
		return false
	}
	l.hits[key] = append(kept, now)
	return true
}

func (l *limiter) reset(key string) {
	l.mu.Lock()
	delete(l.hits, key)
	l.mu.Unlock()
}
