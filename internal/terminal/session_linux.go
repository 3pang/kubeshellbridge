//go:build linux

package terminal

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"

	"github.com/creack/pty"
)

// Supported 报告当前系统能否分配交互终端。
func Supported() bool { return true }

// Options 是启动 bash 会话的参数。
type Options struct {
	RCFile  string   // bash 的 --rcfile
	Home    string   // 会话主目录，也是 bash 的工作目录
	Cluster string   // 写入 CLUSTER_NAME，供提示符和审计使用
	Env     []string // 进程环境变量。口令会在 ShellEnv 中删除
	Cols    uint16   // 初始列数。0 表示 80
	Rows    uint16   // 初始行数。0 表示 24
}

// Session 是一个正在运行的 bash 及其 PTY。
type Session struct {
	f       *os.File
	cmd     *exec.Cmd
	mu      sync.Mutex
	closed  bool
	reason  string
	last    time.Time
	started time.Time
	exited  chan struct{}
}

// Start 启动交互 bash。RCFile 不存在时返回错误。
func Start(opts Options) (*Session, error) {
	if opts.Cols == 0 {
		opts.Cols = 80
	}
	if opts.Rows == 0 {
		opts.Rows = 24
	}
	if _, err := os.Stat(opts.RCFile); err != nil {
		return nil, fmt.Errorf("shell rc %s: %w", opts.RCFile, err)
	}
	if err := os.MkdirAll(opts.Home, 0o750); err != nil {
		return nil, err
	}
	cmd := exec.Command("/bin/bash", "--noprofile", "--rcfile", opts.RCFile, "-i")
	cmd.Dir = opts.Home
	cmd.Env = ShellEnv(opts.Env, opts.Home, opts.Cluster)
	f, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: opts.Cols, Rows: opts.Rows})
	if err != nil {
		return nil, err
	}
	s := &Session{
		f:       f,
		cmd:     cmd,
		last:    time.Now(),
		started: time.Now(),
		exited:  make(chan struct{}),
	}
	go func() {
		_ = cmd.Wait()
		close(s.exited)
	}()
	return s, nil
}

// Read 读取 PTY 输出。
func (s *Session) Read(p []byte) (int, error) { return s.f.Read(p) }

// Write 把键盘输入写入 PTY。会话已关闭时返回错误。
func (s *Session) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return 0, errors.New("session closed")
	}
	return s.f.Write(p)
}

// Resize 改变终端尺寸。列数和行数必须在 1 到 500 之间。
func (s *Session) Resize(cols, rows int) error {
	if cols < 1 || rows < 1 || cols > 500 || rows > 500 {
		return errors.New("invalid size")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return errors.New("session closed")
	}
	return pty.Setsize(s.f, &pty.Winsize{Cols: uint16(cols), Rows: uint16(rows)})
}

// Touch 把最近一次键盘输入时间设为现在。空闲判断只看这个时间。
func (s *Session) Touch() {
	s.mu.Lock()
	s.last = time.Now()
	s.mu.Unlock()
}

// IdleFor 返回距离最近一次键盘输入的时长。
func (s *Session) IdleFor() time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	return time.Since(s.last)
}

// Age 返回会话已经运行的时长。
func (s *Session) Age() time.Duration {
	return time.Since(s.started)
}

func (s *Session) Reason() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reason
}

func (s *Session) Exited() <-chan struct{} { return s.exited }

// Close 结束 bash 及其子进程。重复调用无效，原因保留第一次的值。
func (s *Session) Close(reason string) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	if s.reason == "" {
		s.reason = reason
	}
	pid := 0
	if s.cmd.Process != nil {
		pid = s.cmd.Process.Pid
	}
	s.mu.Unlock()
	if pid > 0 {
		// 负的 pid 表示把信号发给该进程组，从而一并停止 kubectl 等子进程。
		_ = syscall.Kill(-pid, syscall.SIGHUP)
		timer := time.NewTimer(200 * time.Millisecond)
		select {
		case <-s.exited:
		case <-timer.C:
			_ = syscall.Kill(-pid, syscall.SIGKILL)
		}
		timer.Stop()
	}
	_ = s.f.Close()
}
