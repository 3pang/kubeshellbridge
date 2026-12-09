//go:build !linux

package terminal

import (
	"errors"
	"io"
	"time"
)

// Supported 报告当前系统能否分配交互终端。本文件在非 Linux 系统上编译。
func Supported() bool { return false }

// Options 与 session_linux.go 中的 Options 相同。
type Options struct {
	RCFile  string
	Home    string
	Cluster string
	Env     []string
	Cols    uint16
	Rows    uint16
}

// Session 在非 Linux 系统上没有 PTY。调用其方法会返回错误。
type Session struct{}

// Start 在非 Linux 系统上始终返回错误。
func Start(Options) (*Session, error) {
	return nil, errors.New("interactive terminal requires linux")
}

func (s *Session) Read([]byte) (int, error) { return 0, io.EOF }

func (s *Session) Write([]byte) (int, error) {
	return 0, errors.New("interactive terminal requires linux")
}

func (s *Session) Resize(int, int) error {
	return errors.New("interactive terminal requires linux")
}

func (s *Session) Touch() {}

func (s *Session) IdleFor() time.Duration { return 0 }

func (s *Session) Age() time.Duration { return 0 }

func (s *Session) Reason() string { return "" }

func (s *Session) Exited() <-chan struct{} {
	ch := make(chan struct{})
	close(ch)
	return ch
}

func (s *Session) Close(string) {}
