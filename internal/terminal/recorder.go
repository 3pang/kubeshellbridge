package terminal

import (
	"context"
	"strings"

	"kubeshellgate/internal/audit"
	"kubeshellgate/internal/store"
)

// Recorder 把解析结果写成审计记录，并收集应发给浏览器的字节。
type Recorder struct {
	Store     *store.Store
	SessionID string
	UserID    int64
	Username  string
	Cluster   string
	Namespace string // 当前命名空间。成功的 set-context --current 会更新它

	open    bool
	openID  int64
	pending string // 本条命令已经收到的文本
	stashed string // 命令开始标记尚未到达时暂存的命令文本
}

// Apply 按顺序处理分段。返回值是要发给浏览器的字节，其中不含命令标记。
func (r *Recorder) Apply(ctx context.Context, pieces []Piece) ([]byte, error) {
	var client []byte
	for _, piece := range pieces {
		switch piece.Kind {
		case PieceData:
			if len(piece.Data) == 0 {
				continue
			}
			var cmdID *int64
			if r.open {
				id := r.openID
				cmdID = &id
			}
			if err := r.Store.AppendOutput(ctx, r.SessionID, cmdID, piece.Data); err != nil {
				return client, err
			}
			client = append(client, piece.Data...)
		case PieceCommandStart:
			if err := r.start(ctx, piece.Command); err != nil {
				return client, err
			}
		case PieceCommandText:
			if err := r.noteText(ctx, piece.Command); err != nil {
				return client, err
			}
		case PieceCommandEnd:
			if err := r.finish(ctx, piece); err != nil {
				return client, err
			}
		}
	}
	return client, nil
}

// start 打开一条审计命令。上一条尚未结束时先关闭它，且不填写退出码。
func (r *Recorder) start(ctx context.Context, command string) error {
	if r.open {
		if err := r.Store.CloseCommand(ctx, r.openID, r.pending, r.Namespace, nil); err != nil {
			return err
		}
		r.open = false
		r.pending = ""
	}
	id, err := r.Store.OpenCommand(ctx, r.SessionID, r.UserID, r.Username, r.Cluster, r.Namespace)
	if err != nil {
		return err
	}
	r.open = true
	r.openID = id
	r.pending = ""
	if command != "" {
		return r.noteText(ctx, command)
	}
	if r.stashed != "" {
		stashed := r.stashed
		r.stashed = ""
		return r.noteText(ctx, stashed)
	}
	return nil
}

// noteText 记录命令文本。命令尚未开始时先暂存。已有更长文本时不改短。
func (r *Recorder) noteText(ctx context.Context, command string) error {
	command = strings.TrimRight(command, "\r\n")
	if command == "" || IsBookkeeping(command) {
		return nil
	}
	if !r.open {
		if r.stashed == "" || len(command) >= len(r.stashed) {
			r.stashed = command
		}
		return nil
	}
	if r.pending != "" && len(command) < len(r.pending) {
		return nil
	}
	recorded, _ := audit.CommandNamespace(r.Namespace, command)
	if err := r.Store.UpdateCommandText(ctx, r.openID, command, recorded); err != nil {
		return err
	}
	r.pending = command
	return nil
}

// finish 结束当前命令。退出码为 0 时，才把 next 命名空间记为当前命名空间。
func (r *Recorder) finish(ctx context.Context, piece Piece) error {
	if !r.open {
		r.stashed = ""
		return nil
	}
	cmd := strings.TrimRight(piece.Command, "\r\n")
	if cmd == "" || IsBookkeeping(cmd) {
		cmd = r.pending
	}
	recorded, next := audit.CommandNamespace(r.Namespace, cmd)
	var code *int
	if piece.HasExit {
		c := piece.ExitCode
		code = &c
		if c == 0 {
			r.Namespace = next
			if err := r.Store.UpdateSessionNamespace(ctx, r.SessionID, next); err != nil {
				return err
			}
		}
	}
	if err := r.Store.CloseCommand(ctx, r.openID, cmd, recorded, code); err != nil {
		return err
	}
	r.open = false
	r.pending = ""
	r.stashed = ""
	return nil
}

// IsBookkeeping 报告该文本是 bash 集成脚本自己的命令。这类文本不能成为审计记录。
func IsBookkeeping(cmd string) bool {
	s := strings.TrimSpace(cmd)
	if strings.HasPrefix(s, "ksg_") || strings.HasPrefix(s, "KSG_") {
		return true
	}
	if strings.HasPrefix(s, "local ") || s == "ec=$?" {
		return true
	}
	return false
}
