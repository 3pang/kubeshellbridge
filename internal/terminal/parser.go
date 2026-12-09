// Package terminal 管理交互终端。
// Linux 上本包分配 PTY 并启动 bash。其他系统上 Supported 返回 false。
// Parser 从 PTY 输出中拆出命令标记。Recorder 把标记写入审计库。
package terminal

import (
	"bytes"
	"encoding/base64"
	"strconv"
)

// PieceKind 是 PTY 字节流中的一段内容的类型。
type PieceKind int

const (
	PieceData         PieceKind = iota // 发给浏览器并写入审计库的终端字节
	PieceCommandStart                  // 命令开始，对应标记 7633;C
	PieceCommandText                   // 命令文本，对应标记 7633;T
	PieceCommandEnd                    // 命令结束，对应标记 7633;D
)

// Piece 是按时间顺序切出的一段 PTY 内容。
// 命令标记不会放进 Data，因此浏览器看不到这些标记。
type Piece struct {
	Kind     PieceKind
	Data     []byte // Kind 为 PieceData 时的终端字节
	Command  string // 解码后的命令文本
	ExitCode int    // 命令退出码。仅 HasExit 为 true 时有效
	HasExit  bool
}

// Parser 从 PTY 字节流中识别私有标记 OSC 7633。
// 标记可以被拆在多次 Push 之间。
type Parser struct {
	state int // 0 普通字节，1 已读到 ESC，2 正在读取 OSC，3 OSC 中又读到 ESC
	osc   []byte
}

// NewParser 返回一个空的解析器。
func NewParser() *Parser { return &Parser{} }

const maxOSC = 2 << 20

// Push 消费下一块 PTY 输出，并按出现顺序返回分段。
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

// classifyOSC 判断一段 OSC 是否为本网关的命令标记。
// 第二个返回值为 false 时，调用方应把原字节发给浏览器。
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

// decodeB64 解码命令文本。内容为空或不是合法 base64 时返回空字符串。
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
