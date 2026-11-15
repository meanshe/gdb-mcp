// Package gdbmi 实现 GDB/MI（Machine Interface, mi2）客户端。
//
// 设计事实（继承参考工程 arm_debug_mcp 在 gdb 9.2 板端的实测结论，
// 并在 Ubuntu 22.04 的 gdb-multiarch 12.x 上复验）：
//
//   - `-exec-run` / `-exec-continue` 立即回 `^running`，程序真正停下
//     是稍后独立的 `*stopped` 记录。「一次动作完成」以 `*stopped` 为准，
//     不是以 `^done` / `^running` 为准；
//   - mi2 解释器的应答不带 token，请求必须按会话串行，
//     靠「扫描下一条终结记录」配对；
//   - 异步记录（`*stopped`、`=thread-group-started`…）与 console 流
//     缓冲后随结果一并返回，调用方看到完整现场。
//
// 本包只谈协议，不管理 gdb 进程的生命周期——那是 session 包的事。
package gdbmi

import (
	"errors"
	"strings"
	"unicode"
)

// Record 是一条已解析的 MI 记录。
type Record struct {
	Kind    string // "terminal" | "console" | "event" | "unknown"
	Type    string // terminal: done/error/running/exit/connected; event: "*stopped" 等
	Payload map[string]any
	Raw     string
}

// ---------------------------------------------------------------------------
// MI value 语法解析（递归下降）
//
//	c-string := '"' ( escape | any-but-quote )* '"'
//	tuple    := '{' ( name '=' value )* '}'
//	list     := '[' value ( ',' value )* ']'
// ---------------------------------------------------------------------------

type valueParser struct {
	s string
	i int
}

var cEscapes = map[byte]byte{
	'n': '\n', 't': '\t', 'r': '\r', '"': '"', '\\': '\\',
	'a': '\a', 'b': '\b', 'f': '\f', 'v': '\v', '0': 0x00,
}

func (p *valueParser) skipSpace() {
	for p.i < len(p.s) && (p.s[p.i] == ' ' || p.s[p.i] == '\t' || p.s[p.i] == '\r' || p.s[p.i] == '\n') {
		p.i++
	}
}

// parseResults 解析顶层 result-list，返回 name→value 映射。
func (p *valueParser) parseResults() map[string]any {
	out := map[string]any{}
	for {
		p.skipSpace()
		if p.i >= len(p.s) {
			break
		}
		if name, ok := p.tryResultName(); ok {
			out[name] = p.parseValue()
			p.skipSpace()
			if p.i < len(p.s) && p.s[p.i] == ',' {
				p.i++
				continue
			}
			break
		}
		// 裸值（无名 result，如 `-var-evaluate-expression` 的 value）
		v := p.parseValue()
		if vs, isStr := v.(string); isStr && vs != "" {
			if _, exists := out["value"]; !exists {
				out["value"] = v
			}
		}
		break
	}
	return out
}

// tryResultName 尝试匹配 identifier '=' 形式的 result 名。
//
// 注意负向前瞻语义：`a=b` 中若 '=' 右侧不是值的开始则不成立；
// 这里与 gdb 一致——只要名字合法且下一个字符是 '=' 就消费。
func (p *valueParser) tryResultName() (string, bool) {
	j := p.i
	if j >= len(p.s) || !(unicode.IsLetter(rune(p.s[j])) || p.s[j] == '_') {
		return "", false
	}
	for j < len(p.s) {
		c := p.s[j]
		if c == '=' {
			name := p.s[p.i:j]
			if isMIResultName(name) {
				p.i = j + 1
				return name, true
			}
			return "", false
		}
		if !(unicode.IsLetter(rune(c)) || unicode.IsDigit(rune(c)) || c == '_' || c == '-') {
			return "", false
		}
		j++
	}
	return "", false
}

func isMIResultName(s string) bool {
	if s == "" {
		return false
	}
	if !(unicode.IsLetter(rune(s[0])) || s[0] == '_') {
		return false
	}
	for i := 1; i < len(s); i++ {
		c := s[i]
		if !(unicode.IsLetter(rune(c)) || unicode.IsDigit(rune(c)) || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

func (p *valueParser) parseValue() any {
	p.skipSpace()
	if p.i >= len(p.s) {
		return ""
	}
	switch p.s[p.i] {
	case '"':
		return p.parseCString()
	case '{':
		return p.parseTuple()
	case '[':
		return p.parseList()
	}
	j := p.i
	for j < len(p.s) && p.s[j] != ',' && p.s[j] != '}' && p.s[j] != ']' {
		j++
	}
	tok := strings.TrimSpace(p.s[p.i:j])
	p.i = j
	return tok
}

func (p *valueParser) parseCString() string {
	p.i++ // 吃掉开引号
	var b strings.Builder
	for p.i < len(p.s) {
		c := p.s[p.i]
		if c == '\\' && p.i+1 < len(p.s) {
			nxt := p.s[p.i+1]
			if e, ok := cEscapes[nxt]; ok {
				b.WriteByte(e)
				p.i += 2
				continue
			}
			if nxt >= '0' && nxt <= '7' {
				digits := ""
				j := p.i + 1
				for j < len(p.s) && len(digits) < 3 && p.s[j] >= '0' && p.s[j] <= '7' {
					digits += string(p.s[j])
					j++
				}
				if val, err := parseOctal(digits); err == nil {
					b.WriteByte(byte(val))
					p.i = j
					continue
				}
			}
			// 未知转义按字面保留
			b.WriteByte(nxt)
			p.i += 2
			continue
		}
		if c == '"' {
			p.i++
			break
		}
		b.WriteByte(c)
		p.i++
	}
	return b.String()
}

func parseOctal(s string) (int, error) {
	v := 0
	for i := 0; i < len(s); i++ {
		v = v*8 + int(s[i]-'0')
	}
	if v > 255 {
		return 0, errors.New("octal escape out of range")
	}
	return v, nil
}

func (p *valueParser) parseTuple() map[string]any {
	p.i++ // 吃掉 '{'
	out := map[string]any{}
	for {
		p.skipSpace()
		if p.i >= len(p.s) {
			break
		}
		if p.s[p.i] == '}' {
			p.i++
			break
		}
		if name, ok := p.tryResultName(); ok {
			out[name] = p.parseValue()
		} else {
			// tuple 里的裸值不合法但宽松跳过，防一个畸形字段毁掉整条记录
			p.parseValue()
		}
		p.skipSpace()
		if p.i < len(p.s) && p.s[p.i] == ',' {
			p.i++
			continue
		}
		if p.i < len(p.s) && p.s[p.i] == '}' {
			p.i++
			break
		}
		break
	}
	return out
}

func (p *valueParser) parseList() []any {
	p.i++ // 吃掉 '['
	out := []any{}
	for {
		p.skipSpace()
		if p.i >= len(p.s) {
			break
		}
		if p.s[p.i] == ']' {
			p.i++
			break
		}
		// list 元素可能是裸值，也可能是 "name=value"（栈帧即 [frame={..},frame={..}]）
		mark := p.i
		if name, ok := p.tryResultName(); ok {
			out = append(out, map[string]any{name: p.parseValue()})
		} else {
			p.i = mark
			out = append(out, p.parseValue())
		}
		p.skipSpace()
		if p.i < len(p.s) && p.s[p.i] == ',' {
			p.i++
			continue
		}
		if p.i < len(p.s) && p.s[p.i] == ']' {
			p.i++
			break
		}
		break
	}
	return out
}

// ---------------------------------------------------------------------------
// record 解析
// ---------------------------------------------------------------------------

// ParseRecord 把一行 MI 输出解析为结构化记录。
func ParseRecord(line string) Record {
	line = strings.TrimRight(line, "\r\n")
	if len(line) > 0 {
		switch line[0] {
		case '^':
			rest := line[1:]
			name := rest
			payloadText := ""
			if idx := strings.IndexByte(rest, ','); idx >= 0 {
				name, payloadText = rest[:idx], rest[idx+1:]
			}
			payload := map[string]any{}
			if payloadText != "" {
				payload = (&valueParser{s: "," + payloadText}).parseResultsPayload()
			}
			if name == "error" {
				if _, ok := payload["msg"]; !ok {
					payload["msg"] = ""
				}
			}
			return Record{Kind: "terminal", Type: name, Payload: payload, Raw: line}
		case '~', '&':
			text := ""
			if strings.HasPrefix(line, `~"`) || strings.HasPrefix(line, `&"`) {
				body := line[2:]
				body = strings.TrimSuffix(body, `"`)
				text = (&valueParser{s: `"` + body + `"`}).parseCString()
			} else {
				text = line[2:]
			}
			return Record{Kind: "console", Type: "console", Payload: map[string]any{"text": text}, Raw: line}
		case '*', '=', '+':
			rest := line[1:]
			name := rest
			payloadText := ""
			if idx := strings.IndexByte(rest, ','); idx >= 0 {
				name, payloadText = rest[:idx], rest[idx+1:]
			}
			payload := map[string]any{}
			if payloadText != "" {
				payload = (&valueParser{s: "," + payloadText}).parseResultsPayload()
			}
			return Record{Kind: "event", Type: line[0:1] + name, Payload: payload, Raw: line}
		}
	}
	return Record{Kind: "unknown", Payload: map[string]any{}, Raw: line}
}

// parseResultsPayload 供顶层调用：跳过前导逗号后解析 result-list。
func (p *valueParser) parseResultsPayload() map[string]any {
	p.skipSpace()
	if p.i < len(p.s) && p.s[p.i] == ',' {
		p.i++
	}
	return p.parseResults()
}

// EscapeConsole 转义 `-interpreter-exec console "..."` 的命令串。
func EscapeConsole(command string) string {
	return strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(command)
}

// ---------------------------------------------------------------------------
// 结果对象
// ---------------------------------------------------------------------------

// Result 是一次 MI 命令的完整结局。
type Result struct {
	TerminalType string
	Payload      map[string]any
	Console      []string
	Events       []Record
	Stopped      map[string]any // 最近一条 *stopped 的 payload
	TimedOut     bool
	EOF          bool
	Raw          string
}

// OK 报告命令层面是否成功。`^connected` 是 -target-select 的成功终结。
func (r *Result) OK() bool {
	switch r.TerminalType {
	case "done", "running", "connected":
		return !r.TimedOut
	}
	return false
}

// Error 返回 gdb 的 `^error` 原文（无则空串）。
func (r *Result) Error() string {
	if r.TerminalType == "error" {
		if msg, ok := r.Payload["msg"].(string); ok && msg != "" {
			return msg
		}
		return "gdb error"
	}
	return ""
}

// Value 返回裸 value result（-var-evaluate-expression 一类）。
func (r *Result) Value() string {
	if v, ok := r.Payload["value"].(string); ok {
		return v
	}
	return ""
}

// ConsoleText 拼接本次命令期间的所有 console 输出。
func (r *Result) ConsoleText() string { return strings.Join(r.Console, "") }

// StoppedReason 返回 *stopped 的 reason 字段。
func (r *Result) StoppedReason() string {
	if r.Stopped != nil {
		if s, ok := r.Stopped["reason"].(string); ok {
			return s
		}
	}
	return ""
}

// StoppedSignal 返回 *stopped 的 signal-name 字段。
func (r *Result) StoppedSignal() string {
	if r.Stopped != nil {
		if s, ok := r.Stopped["signal-name"].(string); ok {
			return s
		}
	}
	return ""
}

// Summary 生成人读摘要（对齐参考工程 MiResult.summary 的事实排布）。
func (r *Result) Summary() string {
	var parts []string
	if c := strings.TrimRight(r.ConsoleText(), "\n"); c != "" {
		parts = append(parts, c)
	}
	if r.Stopped != nil {
		reason, sig := r.StoppedReason(), r.StoppedSignal()
		switch {
		case sig != "":
			parts = append(parts, "[stopped] "+reason+" "+sig)
		case reason != "":
			parts = append(parts, "[stopped] "+reason)
		}
	}
	if r.TerminalType == "error" {
		parts = append(parts, "[error] "+r.Error())
	}
	if r.TimedOut {
		parts = append(parts, "[timeout] 超时内未等到 *stopped 记录")
	}
	return strings.Join(parts, "\n")
}
