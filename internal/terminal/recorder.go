package terminal

import (
	"context"
	"strings"

	"kubeshellgate/internal/audit"
	"kubeshellgate/internal/store"
)

// Recorder turns parser pieces into audit rows and the bytes that should be
// sent to the browser.
type Recorder struct {
	Store     *store.Store
	SessionID string
	UserID    int64
	Username  string
	Cluster   string
	Namespace string

	open    bool
	openID  int64
	pending string
	stashed string
}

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

// IsBookkeeping reports shell-integration commands that must not become audit rows.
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
