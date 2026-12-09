// Package store 读写审计库。
// 其他包不直接执行 SQL。数据库文件是数据目录下的 kubeshellgate.db。
package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"
	_ "modernc.org/sqlite"
)

// ErrNotFound 表示用户或登录记录不存在，或登录已过期。
var ErrNotFound = errors.New("not found")

// Store 是审计库连接。输出序号按会话保存在内存中，进程重启后从已有分片恢复。
type Store struct {
	db  *sql.DB
	mu  sync.Mutex
	seq map[string]int64
}

// User 是一名管理员。Disabled 为 true 时不能登录。
type User struct {
	ID       int64
	Username string
	Disabled bool
}

// Command 是一条审计命令。时间是 UTC 的 RFC3339Nano。
// EndedAt 为空表示命令仍在运行。ExitCode 为空表示命令被中断，没有退出码。
type Command struct {
	ID        int64   `json:"id"`
	SessionID string  `json:"session_id"`
	Username  string  `json:"username"`
	Cluster   string  `json:"cluster"`
	Namespace string  `json:"namespace"`
	Command   string  `json:"command"`
	StartedAt string  `json:"started_at"`
	EndedAt   *string `json:"ended_at"`
	ExitCode  *int    `json:"exit_code"`
}

// Session 是一次网页终端连接。
// Namespace 是该连接当前的命名空间。
type Session struct {
	ID        string  `json:"id"`
	Username  string  `json:"username"`
	Cluster   string  `json:"cluster"`
	Namespace string  `json:"namespace"`
	StartedAt string  `json:"started_at"`
	EndedAt   *string `json:"ended_at"`
	EndReason *string `json:"end_reason"`
}

// CommandFilter 是命令查询条件。空字符串表示不按该字段过滤。
type CommandFilter struct {
	Username  string
	Namespace string
	Query     string
	Limit     int
	Offset    int
}

// Open 打开或创建审计库，并建立表和索引。
func Open(dataDir string) (*Store, error) {
	if err := os.MkdirAll(dataDir, 0o750); err != nil {
		return nil, err
	}
	path := filepath.Join(dataDir, "kubeshellgate.db")
	db, err := sql.Open("sqlite", dsn(path))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(8)
	db.SetMaxIdleConns(8)
	s := &Store{db: db, seq: map[string]int64{}}
	if err := s.migrate(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

// Close 关闭数据库连接。
func (s *Store) Close() error { return s.db.Close() }

// Ping 检查数据库连接。供健康检查使用。
func (s *Store) Ping(ctx context.Context) error { return s.db.PingContext(ctx) }

// dsn 生成 SQLite 文件 URI，并为每个连接打开 WAL 和外键。
func dsn(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = path
	}
	u := url.URL{Scheme: "file", Path: filepath.ToSlash(abs)}
	if !strings.HasPrefix(u.Path, "/") {
		u.Path = "/" + u.Path
	}
	u.RawQuery = "_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(ON)&_pragma=synchronous(NORMAL)"
	return u.String()
}

// migrate 在表不存在时建表。已有表不会被修改。
func (s *Store) migrate() error {
	_, err := s.db.Exec(`
CREATE TABLE IF NOT EXISTS users (
  id INTEGER PRIMARY KEY,
  username TEXT NOT NULL UNIQUE,
  password_hash TEXT NOT NULL,
  disabled INTEGER NOT NULL DEFAULT 0,
  created_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS login_sessions (
  token_hash TEXT PRIMARY KEY,
  user_id INTEGER NOT NULL REFERENCES users(id),
  expires_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS sessions (
  id TEXT PRIMARY KEY,
  user_id INTEGER NOT NULL REFERENCES users(id),
  username TEXT NOT NULL,
  cluster TEXT NOT NULL,
  namespace TEXT NOT NULL,
  started_at TEXT NOT NULL,
  ended_at TEXT,
  end_reason TEXT
);
CREATE TABLE IF NOT EXISTS commands (
  id INTEGER PRIMARY KEY,
  session_id TEXT NOT NULL REFERENCES sessions(id),
  user_id INTEGER NOT NULL REFERENCES users(id),
  username TEXT NOT NULL,
  cluster TEXT NOT NULL,
  namespace TEXT NOT NULL,
  command TEXT NOT NULL,
  started_at TEXT NOT NULL,
  ended_at TEXT,
  exit_code INTEGER
);
CREATE TABLE IF NOT EXISTS output_chunks (
  id INTEGER PRIMARY KEY,
  session_id TEXT NOT NULL REFERENCES sessions(id),
  command_id INTEGER REFERENCES commands(id),
  seq INTEGER NOT NULL,
  data BLOB NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_commands_started ON commands(started_at DESC);
CREATE INDEX IF NOT EXISTS idx_commands_user ON commands(username, started_at DESC);
CREATE INDEX IF NOT EXISTS idx_output_cmd ON output_chunks(command_id, seq);
CREATE INDEX IF NOT EXISTS idx_output_session ON output_chunks(session_id, seq);
CREATE INDEX IF NOT EXISTS idx_login_user ON login_sessions(user_id);
`)
	return err
}

// now 返回当前 UTC 时间，格式是 RFC3339Nano。
func now() string { return time.Now().UTC().Format(time.RFC3339Nano) }

// BootstrapAdmin 在 users 表为空时创建第一名管理员。
// 返回 true 表示本次创建了用户。表中已有用户时返回 false，且不修改口令。
func (s *Store) BootstrapAdmin(ctx context.Context, username, password string) (bool, error) {
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM users`).Scan(&n); err != nil {
		return false, err
	}
	if n > 0 {
		return false, nil
	}
	if strings.TrimSpace(username) == "" || password == "" {
		return false, errors.New("no users in the database; set ADMIN_USERNAME and ADMIN_PASSWORD")
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return false, err
	}
	_, err = s.db.ExecContext(ctx,
		`INSERT INTO users (username, password_hash, created_at) VALUES (?, ?, ?)`,
		username, string(hash), now())
	if err != nil {
		return false, err
	}
	return true, nil
}

// UserForLogin 按用户名读取管理员和口令哈希。用户不存在时返回 ErrNotFound。
func (s *Store) UserForLogin(ctx context.Context, username string) (User, string, error) {
	var u User
	var disabled int
	var hash string
	err := s.db.QueryRowContext(ctx,
		`SELECT id, username, password_hash, disabled FROM users WHERE username = ?`, username).
		Scan(&u.ID, &u.Username, &hash, &disabled)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, "", ErrNotFound
	}
	if err != nil {
		return User{}, "", err
	}
	u.Disabled = disabled != 0
	return u, hash, nil
}

// DeleteExpiredLogins 删除已经到期的登录记录。
func (s *Store) DeleteExpiredLogins(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM login_sessions WHERE expires_at < ?`, now())
	return err
}

// CreateLogin 生成 cookie 原文，并把原文的 SHA-256 写入 login_sessions。
// 返回值是交给浏览器的原文。
func (s *Store) CreateLogin(ctx context.Context, userID int64, ttl time.Duration) (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	token := hex.EncodeToString(buf)
	exp := time.Now().UTC().Add(ttl).Format(time.RFC3339Nano)
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO login_sessions (token_hash, user_id, expires_at) VALUES (?, ?, ?)`,
		tokenHash(token), userID, exp)
	if err != nil {
		return "", err
	}
	return token, nil
}

// UserByToken 用 cookie 原文查找管理员。记录不存在、已过期或用户已停用时返回 ErrNotFound。
func (s *Store) UserByToken(ctx context.Context, token string) (User, error) {
	var u User
	var disabled int
	var exp string
	err := s.db.QueryRowContext(ctx, `
SELECT u.id, u.username, u.disabled, l.expires_at
FROM login_sessions l
JOIN users u ON u.id = l.user_id
WHERE l.token_hash = ?`, tokenHash(token)).Scan(&u.ID, &u.Username, &disabled, &exp)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrNotFound
	}
	if err != nil {
		return User{}, err
	}
	until, err := time.Parse(time.RFC3339Nano, exp)
	if err != nil || time.Now().After(until) {
		return User{}, ErrNotFound
	}
	u.Disabled = disabled != 0
	if u.Disabled {
		return User{}, ErrNotFound
	}
	return u, nil
}

// DeleteLogin 删除一条登录记录。
func (s *Store) DeleteLogin(ctx context.Context, token string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM login_sessions WHERE token_hash = ?`, tokenHash(token))
	return err
}

// tokenHash 计算 cookie 原文的 SHA-256。库中只保存这个结果。
func tokenHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// CreateSession 新建一次网页终端连接，初始命名空间是调用方传入的 namespace。
func (s *Store) CreateSession(ctx context.Context, userID int64, username, cluster, namespace string) (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	id := hex.EncodeToString(buf)
	_, err := s.db.ExecContext(ctx, `
INSERT INTO sessions (id, user_id, username, cluster, namespace, started_at)
VALUES (?, ?, ?, ?, ?, ?)`, id, userID, username, cluster, namespace, now())
	if err != nil {
		return "", err
	}
	return id, nil
}

// EndSession 写入结束时间和结束原因。已经结束的会话保持原值。
func (s *Store) EndSession(ctx context.Context, id, reason string) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE sessions SET ended_at = COALESCE(ended_at, ?), end_reason = COALESCE(end_reason, ?) WHERE id = ?`,
		now(), reason, id)
	return err
}

// UpdateSessionNamespace 更新该连接的当前命名空间。
func (s *Store) UpdateSessionNamespace(ctx context.Context, id, namespace string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE sessions SET namespace = ? WHERE id = ?`, namespace, id)
	return err
}

// OpenCommand 在命令开始时插入一行。此时命令文本还可能是空的。
func (s *Store) OpenCommand(ctx context.Context, sessionID string, userID int64, username, cluster, namespace string) (int64, error) {
	res, err := s.db.ExecContext(ctx, `
INSERT INTO commands (session_id, user_id, username, cluster, namespace, command, started_at)
VALUES (?, ?, ?, ?, ?, '', ?)`, sessionID, userID, username, cluster, namespace, now())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// UpdateCommandText 写入命令文本和命名空间。已经结束的命令不会被修改。
func (s *Store) UpdateCommandText(ctx context.Context, id int64, command, namespace string) error {
	_, err := s.db.ExecContext(ctx, `
UPDATE commands SET command = ?, namespace = ? WHERE id = ? AND ended_at IS NULL`,
		command, namespace, id)
	return err
}

// CloseCommand 结束一条命令。command 为空时保留已有命令文本。exitCode 为空时退出码保持为空。
func (s *Store) CloseCommand(ctx context.Context, id int64, command, namespace string, exitCode *int) error {
	var code sql.NullInt64
	if exitCode != nil {
		code = sql.NullInt64{Int64: int64(*exitCode), Valid: true}
	}
	_, err := s.db.ExecContext(ctx, `
UPDATE commands
SET namespace = ?,
    command = CASE WHEN ? <> '' THEN ? ELSE command END,
    exit_code = ?,
    ended_at = ?
WHERE id = ?`, namespace, command, command, code, now(), id)
	return err
}

// EndOpenCommands 结束该会话中尚未结束的命令，且不填写退出码。
func (s *Store) EndOpenCommands(ctx context.Context, sessionID string) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE commands SET ended_at = ? WHERE session_id = ? AND ended_at IS NULL`,
		now(), sessionID)
	return err
}

// AppendOutput 追加一块输出。commandID 为空时，这块输出不属于某一条命令。
func (s *Store) AppendOutput(ctx context.Context, sessionID string, commandID *int64, data []byte) error {
	if len(data) == 0 {
		return nil
	}
	seq, err := s.nextSeq(ctx, sessionID)
	if err != nil {
		return err
	}
	var cid sql.NullInt64
	if commandID != nil {
		cid = sql.NullInt64{Int64: *commandID, Valid: true}
	}
	_, err = s.db.ExecContext(ctx,
		`INSERT INTO output_chunks (session_id, command_id, seq, data) VALUES (?, ?, ?, ?)`,
		sessionID, cid, seq, data)
	return err
}

// nextSeq 返回该会话下一块输出的序号。序号从 1 开始，进程重启后接着已有最大值。
func (s *Store) nextSeq(ctx context.Context, sessionID string) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.seq[sessionID]; !ok {
		var max sql.NullInt64
		err := s.db.QueryRowContext(ctx, `SELECT MAX(seq) FROM output_chunks WHERE session_id = ?`, sessionID).Scan(&max)
		if err != nil {
			return 0, err
		}
		s.seq[sessionID] = max.Int64
	}
	s.seq[sessionID]++
	return s.seq[sessionID], nil
}

// ListCommands 按过滤条件返回命令，新的记录在前。
// 第二个返回值表示本次结果之外还有更多记录。单次最多返回 500 条。
func (s *Store) ListCommands(ctx context.Context, f CommandFilter) ([]Command, bool, error) {
	limit := f.Limit
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	offset := f.Offset
	if offset < 0 {
		offset = 0
	}
	like := likeContains(f.Query)
	rows, err := s.db.QueryContext(ctx, `
SELECT id, session_id, username, cluster, namespace, command, started_at, ended_at, exit_code
FROM commands
WHERE (? = '' OR username = ?)
  AND (? = '' OR namespace = ?)
  AND (? = '' OR command LIKE ? ESCAPE '\')
ORDER BY id DESC
LIMIT ? OFFSET ?`,
		f.Username, f.Username,
		f.Namespace, f.Namespace,
		f.Query, like,
		limit+1, offset)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	var out []Command
	for rows.Next() {
		c, err := scanCommand(rows)
		if err != nil {
			return nil, false, err
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	more := false
	if len(out) > limit {
		more = true
		out = out[:limit]
	}
	return out, more, nil
}

// ListSessions 返回会话，新的记录在前。第二个返回值表示还有更多记录。
func (s *Store) ListSessions(ctx context.Context, limit, offset int) ([]Session, bool, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	if offset < 0 {
		offset = 0
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT id, username, cluster, namespace, started_at, ended_at, end_reason
FROM sessions
ORDER BY started_at DESC
LIMIT ? OFFSET ?`, limit+1, offset)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	var out []Session
	for rows.Next() {
		var sess Session
		var ended, reason sql.NullString
		if err := rows.Scan(&sess.ID, &sess.Username, &sess.Cluster, &sess.Namespace, &sess.StartedAt, &ended, &reason); err != nil {
			return nil, false, err
		}
		sess.EndedAt = stringPtr(ended)
		sess.EndReason = stringPtr(reason)
		out = append(out, sess)
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	more := false
	if len(out) > limit {
		more = true
		out = out[:limit]
	}
	return out, more, nil
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanCommand(sc rowScanner) (Command, error) {
	var c Command
	var ended sql.NullString
	var code sql.NullInt64
	err := sc.Scan(&c.ID, &c.SessionID, &c.Username, &c.Cluster, &c.Namespace, &c.Command, &c.StartedAt, &ended, &code)
	if err != nil {
		return Command{}, err
	}
	c.EndedAt = stringPtr(ended)
	c.ExitCode = intPtr(code)
	return c, nil
}

// OutputSize 返回输出的字节数。commandID 不为空时只统计该命令，否则统计整个会话。
func (s *Store) OutputSize(ctx context.Context, commandID *int64, sessionID string) (int64, error) {
	var n sql.NullInt64
	var err error
	if commandID != nil {
		err = s.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(LENGTH(data)), 0) FROM output_chunks WHERE command_id = ?`, *commandID).Scan(&n)
	} else {
		err = s.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(LENGTH(data)), 0) FROM output_chunks WHERE session_id = ?`, sessionID).Scan(&n)
	}
	if err != nil {
		return 0, err
	}
	return n.Int64, nil
}

// WriteOutput 按序号写出输出。max 小于或等于 0 时写出全部字节。
// 返回值是实际写出的字节数。
func (s *Store) WriteOutput(ctx context.Context, commandID *int64, sessionID string, max int64, w interface{ Write([]byte) (int, error) }) (int64, error) {
	var rows *sql.Rows
	var err error
	if commandID != nil {
		rows, err = s.db.QueryContext(ctx, `SELECT data FROM output_chunks WHERE command_id = ? ORDER BY seq`, *commandID)
	} else {
		rows, err = s.db.QueryContext(ctx, `SELECT data FROM output_chunks WHERE session_id = ? ORDER BY seq`, sessionID)
	}
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	var written int64
	for rows.Next() {
		var data []byte
		if err := rows.Scan(&data); err != nil {
			return written, err
		}
		if max > 0 && written >= max {
			break
		}
		chunk := data
		if max > 0 && written+int64(len(chunk)) > max {
			chunk = chunk[:max-written]
		}
		n, err := w.Write(chunk)
		written += int64(n)
		if err != nil {
			return written, err
		}
	}
	return written, rows.Err()
}

// CommandExists 报告该命令编号是否存在。
func (s *Store) CommandExists(ctx context.Context, id int64) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM commands WHERE id = ?`, id).Scan(&n)
	return n > 0, err
}

// SessionExists 报告该会话编号是否存在。
func (s *Store) SessionExists(ctx context.Context, id string) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sessions WHERE id = ?`, id).Scan(&n)
	return n > 0, err
}

// likeContains 生成 SQL LIKE 模式，并把用户输入中的 % 和 _ 当作普通字符。
func likeContains(q string) string {
	if q == "" {
		return "%"
	}
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return "%" + r.Replace(q) + "%"
}

func stringPtr(v sql.NullString) *string {
	if !v.Valid {
		return nil
	}
	s := v.String
	return &s
}

func intPtr(v sql.NullInt64) *int {
	if !v.Valid {
		return nil
	}
	n := int(v.Int64)
	return &n
}
