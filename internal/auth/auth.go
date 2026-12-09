// Package auth 校验管理员口令，并签发登录 cookie。
// cookie 原文只返回给浏览器。审计库保存该原文的 SHA-256。
package auth

import (
	"context"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"

	"kubeshellgate/internal/store"
)

const cookieName = "ksg_session"

// Manager 执行登录、注销和 cookie 校验。
type Manager struct {
	store *store.Store
	ttl   time.Duration
	dummy []byte
	lim   *limiter
}

// New 创建 Manager。ttl 是登录 cookie 的有效时间。
// dummy 是一个固定哈希。用户不存在时仍用它做一次比较，避免响应时间暴露用户是否存在。
func New(st *store.Store, ttl time.Duration) *Manager {
	dummy, err := bcrypt.GenerateFromPassword([]byte("not-a-real-password"), bcrypt.DefaultCost)
	if err != nil {
		panic(err)
	}
	return &Manager{store: st, ttl: ttl, dummy: dummy, lim: newLimiter(30, 10*time.Minute)}
}

// CookieName 返回浏览器中的 cookie 名。
func CookieName() string { return cookieName }

// Login 校验口令并返回新的 cookie 原文。
// 用户不存在、口令错误和账号停用都返回 ErrDenied。
// 失败次数过多时返回 ErrLimited。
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

// User 用 cookie 原文查找管理员。cookie 无效或过期时返回 store.ErrNotFound。
func (m *Manager) User(ctx context.Context, token string) (store.User, error) {
	if token == "" {
		return store.User{}, store.ErrNotFound
	}
	return m.store.UserByToken(ctx, token)
}

// Logout 删除该 cookie 对应的登录记录。
func (m *Manager) Logout(ctx context.Context, token string) error {
	if token == "" {
		return nil
	}
	return m.store.DeleteLogin(ctx, token)
}

// limiter 按用户名限制口令错误次数。窗口和计数只保存在本进程内存中。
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
