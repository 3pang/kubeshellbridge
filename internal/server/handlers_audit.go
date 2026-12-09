package server

import (
	"net/http"
	"strconv"

	"kubeshellgate/internal/store"
)

func (s *Server) handleListCommands(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.currentUser(w, r); !ok {
		return
	}
	q := r.URL.Query()
	list, more, err := s.store.ListCommands(r.Context(), store.CommandFilter{
		Username:  q.Get("username"),
		Namespace: q.Get("namespace"),
		Query:     q.Get("q"),
		Limit:     atoiDefault(q.Get("limit"), 100),
		Offset:    atoiDefault(q.Get("offset"), 0),
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "查询失败")
		return
	}
	if list == nil {
		list = []store.Command{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"commands": list, "has_more": more})
}

func (s *Server) handleListSessions(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.currentUser(w, r); !ok {
		return
	}
	q := r.URL.Query()
	list, more, err := s.store.ListSessions(r.Context(), atoiDefault(q.Get("limit"), 100), atoiDefault(q.Get("offset"), 0))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "查询失败")
		return
	}
	if list == nil {
		list = []store.Session{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"sessions": list, "has_more": more})
}

func (s *Server) handleCommandOutput(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.currentUser(w, r); !ok {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusNotFound, "命令不存在")
		return
	}
	exists, err := s.store.CommandExists(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "查询失败")
		return
	}
	if !exists {
		writeError(w, http.StatusNotFound, "命令不存在")
		return
	}
	s.streamOutput(w, r, &id, "")
}

func (s *Server) handleSessionOutput(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.currentUser(w, r); !ok {
		return
	}
	id := r.PathValue("id")
	exists, err := s.store.SessionExists(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "查询失败")
		return
	}
	if !exists {
		writeError(w, http.StatusNotFound, "会话不存在")
		return
	}
	s.streamOutput(w, r, nil, id)
}

func (s *Server) streamOutput(w http.ResponseWriter, r *http.Request, commandID *int64, sessionID string) {
	total, err := s.store.OutputSize(r.Context(), commandID, sessionID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "读取输出失败")
		return
	}
	maxBytes := int64(0)
	if raw := r.URL.Query().Get("max"); raw != "" {
		maxBytes = int64(atoiDefault(raw, 0))
		if maxBytes < 0 {
			maxBytes = 0
		}
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Output-Bytes", strconv.FormatInt(total, 10))
	if maxBytes > 0 && total > maxBytes {
		w.Header().Set("X-Output-Truncated", "1")
	} else {
		w.Header().Set("X-Output-Truncated", "0")
	}
	if r.URL.Query().Get("download") == "1" {
		w.Header().Set("Content-Disposition", `attachment; filename="output.txt"`)
	}
	if _, err := s.store.WriteOutput(r.Context(), commandID, sessionID, maxBytes, w); err != nil {
		return
	}
}
