package terminal

import (
	"bytes"
	"encoding/base64"
	"testing"
)

func osc(payload string) []byte {
	return append(append([]byte{0x1b, ']'}, payload...), 0x07)
}

func TestParserPlainAndCSI(t *testing.T) {
	p := NewParser()
	in := []byte("hello \033[32mok\033[0m\r\n")
	pieces := p.Push(in)
	if len(pieces) != 1 || pieces[0].Kind != PieceData || !bytes.Equal(pieces[0].Data, in) {
		t.Fatalf("csi should pass through: %#v", pieces)
	}
}

func TestParserMarkers(t *testing.T) {
	cmd := "kubectl get pods -n kube-system"
	b64 := base64.StdEncoding.EncodeToString([]byte(cmd))
	stream := bytes.Join([][]byte{
		[]byte("prompt$ "),
		osc("7633;C"),
		osc("7633;T;" + b64),
		[]byte("pod-a\r\n"),
		osc("7633;D;0;" + b64),
		[]byte("prompt$ "),
		osc("0;title"),
	}, nil)

	p := NewParser()
	// Split every byte to prove markers can span reads.
	var pieces []Piece
	for _, b := range stream {
		pieces = append(pieces, p.Push([]byte{b})...)
	}
	var events []PieceKind
	var client []byte
	var text, endCmd string
	var exit int
	var hasExit bool
	var sawStart bool
	for _, piece := range pieces {
		if piece.Kind == PieceData {
			client = append(client, piece.Data...)
			continue
		}
		events = append(events, piece.Kind)
		switch piece.Kind {
		case PieceCommandStart:
			sawStart = true
		case PieceCommandText:
			text = piece.Command
		case PieceCommandEnd:
			endCmd = piece.Command
			exit = piece.ExitCode
			hasExit = piece.HasExit
		}
	}
	want := []PieceKind{PieceCommandStart, PieceCommandText, PieceCommandEnd}
	if len(events) != len(want) {
		t.Fatalf("events %v", events)
	}
	for i := range want {
		if events[i] != want[i] {
			t.Fatalf("event %d = %v, want %v (%v)", i, events[i], want[i], events)
		}
	}
	if !sawStart || text != cmd || endCmd != cmd || !hasExit || exit != 0 {
		t.Fatalf("text=%q end=%q exit=%d has=%v", text, endCmd, exit, hasExit)
	}
	if !bytes.Equal(client, []byte("prompt$ pod-a\r\nprompt$ \033]0;title\a")) {
		t.Fatalf("client bytes %q", client)
	}
}

func TestParserForeignST(t *testing.T) {
	p := NewParser()
	in := []byte("\033]0;title\033\\next")
	pieces := p.Push(in)
	if len(pieces) != 1 || !bytes.Equal(pieces[0].Data, in) {
		t.Fatalf("got %#v", pieces)
	}
}
