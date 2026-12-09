// Package server 提供 HTTP 接口和网页终端的 WebSocket。
package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"kubeshellgate/internal/auth"
	"kubeshellgate/internal/config"
	"kubeshellgate/internal/store"
	"kubeshellgate/web"
)

// Server 处理登录、审计查询、静态网页和终端连接。
type Server struct {
	cfg      config.Config
	store    *store.Store
	auth     *auth.Manager
	mux      *http.ServeMux
	upgrader websocket.Upgrader

	mu      sync.Mutex
	closers map[string]func(string)
	static  http.Handler
}

// New 创建 HTTP 服务。审计库由调用方打开并传入。
func New(cfg config.Config, st *store.Store) *Server {
	s := &Server{
		cfg:     cfg,
		store:   st,
		auth:    auth.New(st, cfg.LoginTTL),
		mux:     http.NewServeMux(),
		closers: map[string]func(string){},
	}
	s.upgrader = websocket.Upgrader{
		ReadBufferSize:  4096,
		WriteBufferSize: 4096,
		CheckOrigin:     s.checkOrigin,
	}
	sub, err := web.Static()
	if err != nil {
		panic(err)
	}
	s.static = http.FileServer(http.FS(sub))
	s.routes()
	return s
}

// Handler 返回带安全响应头的 HTTP 处理器。
func (s *Server) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; connect-src 'self'; img-src 'self' data:; font-src 'self'")
		s.mux.ServeHTTP(w, r)
	})
}

// CloseSessions 结束全部正在运行的终端会话。reason 写入审计库的结束原因。
func (s *Server) CloseSessions(reason string) {
	s.mu.Lock()
	fns := make([]func(string), 0, len(s.closers))
	for _, fn := range s.closers {
		fns = append(fns, fn)
	}
	s.mu.Unlock()
	for _, fn := range fns {
		fn(reason)
	}
}

func (s *Server) routes() {
	s.mux.HandleFunc("GET /healthz", s.handleHealth)
	s.mux.HandleFunc("POST /api/login", s.handleLogin)
	s.mux.HandleFunc("POST /api/logout", s.handleLogout)
	s.mux.HandleFunc("GET /api/me", s.handleMe)
	s.mux.HandleFunc("GET /api/terminal", s.handleTerminal)
	s.mux.HandleFunc("GET /api/audit/commands", s.handleListCommands)
	s.mux.HandleFunc("GET /api/audit/commands/{id}/output", s.handleCommandOutput)
	s.mux.HandleFunc("GET /api/audit/sessions", s.handleListSessions)
	s.mux.HandleFunc("GET /api/audit/sessions/{id}/output", s.handleSessionOutput)
	s.mux.HandleFunc("/", s.handleStatic)
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := s.store.Ping(ctx); err != nil {
		http.Error(w, "db unavailable", http.StatusServiceUnavailable)
		return
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("ok"))
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := decodeJSON(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "请求格式不正确")
		return
	}
	body.Username = strings.TrimSpace(body.Username)
	if body.Username == "" || body.Password == "" {
		writeError(w, http.StatusBadRequest, "请输入用户名和密码")
		return
	}
	token, user, err := s.auth.Login(r.Context(), body.Username, body.Password)
	if errors.Is(err, auth.ErrLimited) {
		writeError(w, http.StatusTooManyRequests, "尝试次数过多，请稍后再试")
		return
	}
	if err != nil {
		writeError(w, http.StatusUnauthorized, "用户名或密码错误")
		return
	}
	s.setCookie(w, token)
	writeJSON(w, http.StatusOK, map[string]string{"username": user.Username})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(auth.CookieName()); err == nil {
		_ = s.auth.Logout(r.Context(), c.Value)
	}
	http.SetCookie(w, &http.Cookie{
		Name:     auth.CookieName(),
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   s.cfg.CookieSecure,
	})
	writeJSON(w, http.StatusOK, map[string]string{"ok": "true"})
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	u, ok := s.currentUser(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{
		"username": u.Username,
		"cluster":  s.cfg.ClusterName,
	})
}

// currentUser 从 cookie 读取管理员。未登录时写入 401 并返回 false。
func (s *Server) currentUser(w http.ResponseWriter, r *http.Request) (store.User, bool) {
	c, err := r.Cookie(auth.CookieName())
	if err != nil || c.Value == "" {
		writeError(w, http.StatusUnauthorized, "未登录")
		return store.User{}, false
	}
	u, err := s.auth.User(r.Context(), c.Value)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "未登录")
		return store.User{}, false
	}
	return u, true
}

func (s *Server) setCookie(w http.ResponseWriter, token string) {
	http.SetCookie(w, &http.Cookie{
		Name:     auth.CookieName(),
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   s.cfg.CookieSecure,
		MaxAge:   int(s.cfg.LoginTTL.Seconds()),
	})
}

// checkOrigin 限制 WebSocket 的来源，降低跨站劫持连接的可能。
// 浏览器没有带 Origin 时允许连接。
func (s *Server) checkOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	if len(s.cfg.AllowedOrigins) > 0 {
		for _, allowed := range s.cfg.AllowedOrigins {
			if allowed == "*" || strings.EqualFold(allowed, origin) || strings.EqualFold(allowed, u.Host) {
				return true
			}
		}
		return false
	}
	return strings.EqualFold(u.Host, r.Host)
}

func (s *Server) handleStatic(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/" || r.URL.Path == "/index.html" {
		w.Header().Set("Cache-Control", "no-store")
	}
	s.static.ServeHTTP(w, r)
}

func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<16)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	return dec.Decode(dst)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func (s *Server) track(id string, fn func(string)) {
	s.mu.Lock()
	s.closers[id] = fn
	s.mu.Unlock()
}

func (s *Server) untrack(id string) {
	s.mu.Lock()
	delete(s.closers, id)
	s.mu.Unlock()
}

func userHome(dataDir, username string) string {
	return filepath.Join(dataDir, "home", sanitizeUser(username))
}

// sanitizeUser 把用户名变成可作目录名的字符串，避免路径跳出主目录。
func sanitizeUser(username string) string {
	var b strings.Builder
	for _, r := range username {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	if b.Len() == 0 {
		sum := sha256.Sum256([]byte(username))
		return hex.EncodeToString(sum[:8])
	}
	return b.String()
}

// reasonText 把会话结束原因转成显示在终端中的句子。
func reasonText(reason string) string {
	switch reason {
	case "idle":
		return "会话空闲超时，已回收"
	case "max_lifetime":
		return "会话达到最长时限，已回收"
	case "client_disconnect":
		return "连接已断开，已回收"
	case "shutdown":
		return "服务正在关闭"
	case "process_exit":
		return "会话已结束"
	case "audit_error":
		return "审计写入失败，会话已结束"
	case "start_failed":
		return "无法启动终端"
	default:
		if reason == "" {
			return "会话已结束"
		}
		return reason
	}
}

func atoiDefault(v string, fallback int) int {
	if v == "" {
		return fallback
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return fallback
	}
	return n
}
