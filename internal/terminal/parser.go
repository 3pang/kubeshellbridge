package terminal

import (
	"bytes"
	"encoding/base64"
	"strconv"
)

type PieceKind int

const (
	PieceData PieceKind = iota
	PieceCommandStart
	PieceCommandText
	PieceCommandEnd
)

// Piece is one ordered event from the PTY stream. Command markers are removed
// from Data so the browser never sees them.
type Piece struct {
	Kind     PieceKind
	Data     []byte
	Command  string
	ExitCode int
	HasExit  bool
}

// Parser splits private OSC 7633 shell-integration markers out of a PTY byte stream.
type Parser struct {
	state int // 0 normal, 1 ESC, 2 OSC, 3 OSC-ESC
	osc   []byte
}

func NewParser() *Parser { return &Parser{} }

const maxOSC = 2 << 20

// Push consumes the next PTY chunk. Sequences may span calls.
func (p *Parser) Push(in []byte) []Piece {
	var pieces []Piece
	var data []byte
	flush := func() {
		if len(data) == 0 {
			return
		}
		pieces = append(pieces, Piece{Kind: PieceData, Data: data})
		data = nil
	}
	emit := func(b ...byte) {
		data = append(data, b...)
	}
	finishOSC := func(ours bool, piece Piece) {
		if ours {
			flush()
			pieces = append(pieces, piece)
		} else {
			emit(0x1b, ']')
			emit(p.osc...)
			emit(0x07)
		}
		p.osc = p.osc[:0]
		p.state = 0
	}
	for i := 0; i < len(in); i++ {
		b := in[i]
		switch p.state {
		case 0:
			if b == 0x1b {
				p.state = 1
			} else {
				emit(b)
			}
		case 1:
			if b == ']' {
				p.state = 2
				p.osc = p.osc[:0]
			} else {
				emit(0x1b, b)
				p.state = 0
			}
		case 2:
			if b == 0x07 {
				piece, ours := classifyOSC(p.osc)
				finishOSC(ours, piece)
			} else if b == 0x1b {
				p.state = 3
			} else {
				p.osc = append(p.osc, b)
				if len(p.osc) > maxOSC {
					emit(0x1b, ']')
					emit(p.osc...)
					p.osc = p.osc[:0]
					p.state = 0
				}
			}
		case 3:
			if b == '\\' {
				piece, ours := classifyOSC(p.osc)
				if ours {
					flush()
					pieces = append(pieces, piece)
				} else {
					emit(0x1b, ']')
					emit(p.osc...)
					emit(0x1b, '\\')
				}
				p.osc = p.osc[:0]
				p.state = 0
			} else {
				p.osc = append(p.osc, 0x1b, b)
				p.state = 2
			}
		}
	}
	flush()
	return pieces
}

func classifyOSC(payload []byte) (Piece, bool) {
	const prefix = "7633;"
	if !bytes.HasPrefix(payload, []byte(prefix)) {
		return Piece{}, false
	}
	rest := payload[len(prefix):]
	if bytes.Equal(rest, []byte("C")) || bytes.HasPrefix(rest, []byte("C;")) {
		piece := Piece{Kind: PieceCommandStart}
		if bytes.HasPrefix(rest, []byte("C;")) {
			piece.Command = decodeB64(rest[2:])
		}
		return piece, true
	}
	if bytes.HasPrefix(rest, []byte("T;")) {
		return Piece{Kind: PieceCommandText, Command: decodeB64(rest[2:])}, true
	}
	if bytes.HasPrefix(rest, []byte("D;")) {
		body := rest[2:]
		piece := Piece{Kind: PieceCommandEnd}
		semi := bytes.IndexByte(body, ';')
		codePart := body
		var b64 []byte
		if semi >= 0 {
			codePart = body[:semi]
			b64 = body[semi+1:]
		}
		if len(codePart) > 0 {
			n, err := strconv.Atoi(string(codePart))
			if err == nil {
				piece.ExitCode = n
				piece.HasExit = true
			}
		}
		piece.Command = decodeB64(b64)
		return piece, true
	}
	return Piece{}, false
}

func decodeB64(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	decoded, err := base64.StdEncoding.DecodeString(string(b))
	if err != nil {
		return ""
	}
	return string(decoded)
}
