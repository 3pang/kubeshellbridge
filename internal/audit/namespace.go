// Package audit 从命令文本中解析命名空间。
// 本包不执行命令，也不访问审计库。
package audit

import "strings"

// CommandNamespace 返回本条命令要记录的命名空间，以及下一条命令应使用的当前命名空间。
// current 为空时按 default 处理。
// 只识别 kubectl 和 helm。-- 之后的参数不参与解析。
// 命令带 -A 且没有具体命名空间时，recorded 为 *。
// 只有 kubectl config set-context --current --namespace=... 会改变 next。
func CommandNamespace(current, command string) (recorded, next string) {
	if strings.TrimSpace(current) == "" {
		current = "default"
	}
	recorded, next = current, current
	toks := Tokenize(command)
	if len(toks) == 0 {
		return recorded, next
	}
	tool := baseName(toks[0])
	if tool != "kubectl" && tool != "helm" {
		return recorded, next
	}

	all := false
	hasNS := false
	ns := ""
	currentCtx := false
	for i := 0; i < len(toks); i++ {
		t := toks[i]
		if t == "--" {
			break
		}
		if t == "--current" {
			currentCtx = true
			continue
		}
		if t == "-A" || t == "--all-namespaces" {
			all = true
			continue
		}
		if t == "-n" || t == "--namespace" {
			if i+1 < len(toks) && !strings.HasPrefix(toks[i+1], "-") {
				ns = toks[i+1]
				hasNS = true
				i++
			}
			continue
		}
		if strings.HasPrefix(t, "--namespace=") {
			ns = strings.TrimPrefix(t, "--namespace=")
			hasNS = true
			continue
		}
		if strings.HasPrefix(t, "-n") && !strings.HasPrefix(t, "--") && len(t) > 2 {
			ns = t[2:]
			hasNS = true
		}
	}
	if hasNS {
		recorded = ns
	} else if all {
		recorded = "*"
	}
	if tool == "kubectl" && len(toks) >= 3 && toks[1] == "config" && toks[2] == "set-context" && currentCtx && hasNS {
		next = ns
	}
	return recorded, next
}

// Tokenize 按空白拆分命令，并识别单引号、双引号和反斜杠转义。
// 结果只用于读取参数，不用于执行命令。
func Tokenize(s string) []string {
	var toks []string
	var b strings.Builder
	var quote rune
	escape := false
	flush := func() {
		toks = append(toks, b.String())
		b.Reset()
	}
	started := false
	for _, r := range s {
		if escape {
			b.WriteRune(r)
			escape = false
			started = true
			continue
		}
		if r == '\\' && quote != '\'' {
			escape = true
			started = true
			continue
		}
		if quote != 0 {
			if r == quote {
				quote = 0
				continue
			}
			b.WriteRune(r)
			started = true
			continue
		}
		switch r {
		case '\'', '"':
			quote = r
			started = true
		case ' ', '\t', '\n', '\r':
			if started {
				flush()
				started = false
			}
		default:
			b.WriteRune(r)
			started = true
		}
	}
	if started {
		flush()
	}
	return toks
}

func baseName(p string) string {
	p = strings.ReplaceAll(p, `\`, "/")
	if i := strings.LastIndex(p, "/"); i >= 0 {
		return p[i+1:]
	}
	return p
}
