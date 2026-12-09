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

func Supported() bool { return true }

type Options struct {
	RCFile  string
	Home    string
	Cluster string
	Env     []string
	Cols    uint16
	Rows    uint16
}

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

func (s *Session) Read(p []byte) (int, error) { return s.f.Read(p) }

func (s *Session) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return 0, errors.New("session closed")
	}
	return s.f.Write(p)
}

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

func (s *Session) Touch() {
	s.mu.Lock()
	s.last = time.Now()
	s.mu.Unlock()
}

func (s *Session) IdleFor() time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	return time.Since(s.last)
}

func (s *Session) Age() time.Duration {
	return time.Since(s.started)
}

func (s *Session) Reason() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reason
}

func (s *Session) Exited() <-chan struct{} { return s.exited }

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
