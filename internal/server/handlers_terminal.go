package server

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"kubeshellgate/internal/terminal"
)

type wsWriter struct {
	conn *websocket.Conn
	mu   sync.Mutex
}

func (w *wsWriter) binary(p []byte) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	_ = w.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	return w.conn.WriteMessage(websocket.BinaryMessage, p)
}

func (w *wsWriter) text(p []byte) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	_ = w.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	return w.conn.WriteMessage(websocket.TextMessage, p)
}

func (w *wsWriter) ping() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	_ = w.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	return w.conn.WriteMessage(websocket.PingMessage, nil)
}

// handleTerminal 把已登录的 HTTP 连接升级为网页终端。
// 二进制帧是键盘输入。文本帧只接受 {"type":"resize","cols":列数,"rows":行数}。
func (s *Server) handleTerminal(w http.ResponseWriter, r *http.Request) {
	user, ok := s.currentUser(w, r)
	if !ok {
		return
	}
	if !terminal.Supported() {
		writeError(w, http.StatusNotImplemented, "交互终端需要 Linux")
		return
	}
	conn, err := s.upgrader.Upgrade(w, r, nil)
	if err != nil {
		log.Printf("websocket upgrade: %v", err)
		return
	}
	writer := &wsWriter{conn: conn}
	home := userHome(s.cfg.DataDir, user.Username)
	sessionID, err := s.store.CreateSession(r.Context(), user.ID, user.Username, s.cfg.ClusterName, "default")
	if err != nil {
		log.Printf("create session: %v", err)
		_ = writer.text([]byte(`{"type":"exit","reason":"无法创建会话"}`))
		_ = conn.Close()
		return
	}
	ptySess, err := terminal.Start(terminal.Options{
		RCFile:  s.cfg.ShellRC,
		Home:    home,
		Cluster: s.cfg.ClusterName,
		Env:     os.Environ(),
	})
	if err != nil {
		log.Printf("start shell: %v", err)
		_ = s.store.EndSession(context.Background(), sessionID, "start_failed")
		msg, _ := json.Marshal(map[string]string{"type": "exit", "reason": "无法启动终端"})
		_ = writer.text(msg)
		_ = conn.Close()
		return
	}

	rec := &terminal.Recorder{
		Store:     s.store,
		SessionID: sessionID,
		UserID:    user.ID,
		Username:  user.Username,
		Cluster:   s.cfg.ClusterName,
		Namespace: "default",
	}
	parser := terminal.NewParser()
	ctx, cancel := context.WithCancel(context.Background())
	var auditMu sync.Mutex

	var once sync.Once
	// finish 关闭 PTY、补写未结束的命令，并向浏览器发送结束原因。多次调用只生效一次。
	finish := func(reason string) {
		once.Do(func() {
			if reason == "" {
				reason = ptySess.Reason()
			}
			if reason == "" {
				reason = "process_exit"
			}
			ptySess.Close(reason)
			auditMu.Lock()
			endCtx, endCancel := context.WithTimeout(context.Background(), 5*time.Second)
			_ = s.store.EndOpenCommands(endCtx, sessionID)
			_ = s.store.EndSession(endCtx, sessionID, reason)
			endCancel()
			auditMu.Unlock()
			msg, _ := json.Marshal(map[string]string{"type": "exit", "reason": reasonText(reason)})
			_ = writer.text(msg)
			_ = conn.Close()
			s.untrack(sessionID)
			cancel()
		})
	}
	s.track(sessionID, finish)
	defer finish("client_disconnect")

	go func() {
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if ptySess.Age() > s.cfg.MaxLifetime {
					finish("max_lifetime")
					return
				}
				if ptySess.IdleFor() > s.cfg.IdleTimeout {
					finish("idle")
					return
				}
			}
		}
	}()

	go func() {
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := writer.ping(); err != nil {
					finish("client_disconnect")
					return
				}
			}
		}
	}()

	go func() {
		buf := make([]byte, 32*1024)
		for {
			n, err := ptySess.Read(buf)
			if n > 0 {
				chunk := append([]byte(nil), buf[:n]...)
				auditMu.Lock()
				out, aerr := rec.Apply(context.Background(), parser.Push(chunk))
				auditMu.Unlock()
				if len(out) > 0 {
					if werr := writer.binary(out); werr != nil {
						finish("client_disconnect")
						return
					}
				}
				if aerr != nil {
					log.Printf("audit write: %v", aerr)
					finish("audit_error")
					return
				}
			}
			if err != nil {
				finish("process_exit")
				return
			}
		}
	}()

	conn.SetReadLimit(1 << 20)
	for {
		mt, data, err := conn.ReadMessage()
		if err != nil {
			return
		}
		ptySess.Touch()
		switch mt {
		case websocket.BinaryMessage:
			if _, err := ptySess.Write(data); err != nil {
				return
			}
		case websocket.TextMessage:
			var msg struct {
				Type string `json:"type"`
				Cols int    `json:"cols"`
				Rows int    `json:"rows"`
			}
			if json.Unmarshal(data, &msg) != nil {
				continue
			}
			if msg.Type == "resize" {
				_ = ptySess.Resize(msg.Cols, msg.Rows)
			}
		}
	}
}
