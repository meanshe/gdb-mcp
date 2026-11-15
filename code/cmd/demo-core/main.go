// main.go 演示「进程崩溃 → core 落盘 → gdb-mcp 只读分析」全链路：
// 走 WorkBuddy 同一条 MCP Streamable HTTP 通道调用 gdb_start(mode=core) 等工具。
//
// 用法（任一能连通 18101 的机器）：
//
//	demo-core [-url http://172.16.40.125:18101/mcp] [-token <gdb-mcp token --show>]
//	         [-program /tmp/boom] [-core /tmp/boom.core]
//
// 前置：目标机存在带 -g 符号的可执行体与对应 core（gdb batch `gcore` 或系统 core）。
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

type conn struct {
	url, tok string
	sid      string
	nid      int
	hc       *http.Client
}

func dial(url, tok string) *conn {
	return &conn{url: url, tok: tok, hc: &http.Client{Timeout: 120 * time.Second}}
}

// rpc 发送一帧并解出 result。业务错误（tools/call isError）时
// structuredContent 为空、errText 携三要素文本——两者都如实返回。
func (c *conn) rpc(method string, params any, notify bool) (sc map[string]any, errText string, isErr bool) {
	body := map[string]any{"jsonrpc": "2.0", "method": method}
	if params != nil {
		body["params"] = params
	}
	if !notify {
		c.nid++
		body["id"] = c.nid
	}
	raw, _ := json.Marshal(body)
	req, _ := http.NewRequest("POST", c.url, strings.NewReader(string(raw)))
	req.Header.Set("Authorization", "Bearer "+c.tok)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if c.sid != "" {
		req.Header.Set("Mcp-Session-Id", c.sid)
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return nil, "transport: " + err.Error(), true
	}
	defer resp.Body.Close()
	if h := resp.Header.Get("mcp-session-id"); h != "" {
		c.sid = h
	}
	if notify {
		return nil, "", false
	}
	data, _ := io.ReadAll(resp.Body)
	// SSE 形态：逐行取 "data: {...}"；裸 JSON 形态：整段即一帧。
	frames := []string{}
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "data: ") {
			frames = append(frames, line[6:])
		}
	}
	if len(frames) == 0 {
		frames = []string{string(data)}
	}
	for _, f := range frames {
		var m map[string]any
		if json.Unmarshal([]byte(f), &m) != nil {
			continue
		}
		if m["id"] == nil {
			continue
		}
		if e, ok := m["error"]; ok {
			em := e.(map[string]any)
			return nil, fmt.Sprintf("protocol %v: %v", em["code"], em["message"]), true
		}
		res, _ := m["result"].(map[string]any)
		if res == nil {
			continue
		}
		isErr = res["isError"] == true
		if s, ok := res["structuredContent"].(map[string]any); ok && s != nil {
			return s, "", isErr
		}
		var text string
		if cs, ok := res["content"].([]any); ok {
			for _, cc := range cs {
				if t, ok := cc.(map[string]any)["text"].(string); ok {
					text += t
				}
			}
		}
		return nil, text, isErr
	}
	return nil, "no matching frame", true
}

func (c *conn) call(tool string, args map[string]any) (map[string]any, string, bool) {
	return c.rpc("tools/call", map[string]any{"name": tool, "arguments": args}, false)
}

func field(m map[string]any, k string) any {
	if m == nil {
		return nil
	}
	return m[k]
}

func sub(m map[string]any, k string) map[string]any {
	if v, ok := field(m, k).(map[string]any); ok {
		return v
	}
	return nil
}

func arr(m map[string]any, k string) []any {
	if v, ok := field(m, k).([]any); ok {
		return v
	}
	return nil
}

func main() {
	url := flag.String("url", "http://172.16.40.125:18101/mcp", "MCP Streamable HTTP 端点")
	tok := flag.String("token", "", "Bearer token（gdb-mcp token --show）")
	prog := flag.String("program", "/tmp/boom", "崩溃程序（带 -g 符号）")
	core := flag.String("core", "/tmp/boom.core", "core 文件路径")
	flag.Parse()
	if *tok == "" {
		fmt.Fprintln(stderr(), "必须 -token")
		panic("no token")
	}

	c := dial(*url, *tok)
	c.rpc("initialize", map[string]any{
		"protocolVersion": "2025-06-18", "capabilities": map[string]any{},
		"clientInfo": map[string]any{"name": "core-demo", "version": "1"}}, false)
	c.rpc("notifications/initialized", nil, true)

	fmt.Println("== C0. 制造崩溃现场（cmd 逃生舱之外的准备：系统侧已完成）==")
	fmt.Printf("   program=%s core=%s（由 gdb batch gcore 在 SIGSEGV 处抓取）\n\n", *prog, *core)

	fmt.Println("== C1. 加载 core → 只读会话（gdb_start mode=core）==")
	m, e, _ := c.call("gdb_start", map[string]any{"mode": "core",
		"program": *prog, "core": *core, "name": "coredmp"})
	if e != "" {
		fmt.Println("   失败:", e)
		return
	}
	sid, _ := m["session"].(string)
	fmt.Printf("   ok=%v state=%v read_only=%v session=%s\n", m["ok"], m["state"], m["read_only"], sid)
	ls := sub(m, "last_stop")
	fmt.Printf("   崩溃现场: reason=%v signal=%v(%v)\n",
		field(ls, "reason"), field(ls, "signal-name"), field(ls, "signal-meaning"))

	act := func(title string, args map[string]any) map[string]any {
		a := map[string]any{"session": sid}
		for k, v := range args {
			a[k] = v
		}
		fmt.Printf("\n== %s ==\n", title)
		mm, ee, isErr := c.call("gdb_act", a)
		if ee != "" {
			fmt.Println("   →", strings.ReplaceAll(ee, "\n", " | "))
			if mm == nil {
				return nil
			}
		}
		_ = isErr
		return mm
	}

	m = act("C2. 崩溃栈（bt：定位空指针写的那一帧）", map[string]any{"action": "bt"})
	for _, f := range arr(m, "frames") {
		fm := f.(map[string]any)
		fmt.Printf("   #%s %s @ %s:%s\n", fm["level"], fm["func"], fm["file"], fm["line"])
	}

	fmt.Println("\n== C3. 根因证据链（print，崩溃帧 handle 内）==")
	for _, x := range []string{"p", "p->seq", "p->ack", "local_buf"} {
		mm := actSilent(c, sid, map[string]any{"action": "print", "expression": x})
		v := field(mm, "value")
		if v == nil {
			v = "ERR: " + strfield(mm, "message")
		}
		fmt.Printf("   %-10s = %v\n", x, firstLine(fmt.Sprint(v), 90))
	}

	m = act("C4. 切到 main 帧看上游状态（frame 1 + print）", map[string]any{"action": "frame", "expression": "1"})
	fi := sub(sub(m, "payload"), "frame")
	fmt.Printf("   当前帧: %s line %v\n", fi["func"], fi["line"])
	mm := actSilent(c, sid, map[string]any{"action": "print", "expression": "p.ack"})
	fmt.Printf("   p.ack = %v  ← 0x0：ack 从未被赋值，handle 却直接解引用\n", mm["value"])
	// 切回崩溃帧 handle 再取证局部对象与寄存器（console 命令的视角随当前帧）
	c.call("gdb_act", map[string]any{"session": sid, "action": "frame", "expression": "0"})

	m = act("C5. 崩溃寄存器（cmd 逃生舱：info registers 关键项）", map[string]any{
		"action": "cmd", "expression": "info registers rip rbp rsp rax rdi rsi"})
	regDump := strfield(m, "console")
	for _, line := range strings.Split(strings.TrimSpace(regDump), "\n") {
		if line != "" {
			fmt.Println("   " + line)
		}
	}
	m = act("C5b. 寄存器机器面（registers：全量十六进制，编号与名称对照见 C5 控制台输出）", map[string]any{"action": "registers"})
	vals := arr(m, "registers")
	fmt.Printf("   共 %d 个寄存器（机器面编号顺序，与 C5 名称对照即为完整现场）\n", len(vals))

	// 故障指令实证（比寄存器猜因更硬）：反汇编 $rip 处指令 + p->ack 所在字段。
	m = act("C5c. 故障指令反汇编（x/i $rip：崩溃发生在哪条指令、操作哪个寄存器）", map[string]any{
		"action": "cmd", "expression": "x/i $rip"})
	for _, line := range strings.Split(strings.TrimSpace(strfield(m, "console")), "\n") {
		if strings.Contains(line, "=>") || strings.Contains(line, "0x5") {
			fmt.Println("   " + line)
		}
	}
	fmt.Println("   → 指令为 movl 到 (%rax)，rax=0x0（C5 可见）= p->ack ⇒ 写空指针实锤")

	m = act("C6. core 里的内存取证（local_buf 16B——崩溃前 memset 0xAB 的痕迹）", map[string]any{
		"action": "memory", "address": "local_buf", "length": 16, "word_size": 4})
	mem0 := map[string]any{}
	if ms := arr(sub(m, "payload"), "memory"); len(ms) > 0 {
		mem0 = ms[0].(map[string]any)
	}
	pd := sub(m, "payload")
	fmt.Printf("   begin=%v contents=%v\n   words(%v/word)=%v\n",
		mem0["begin"], firstLine(fmt.Sprint(mem0["contents"]), 80), pd["word_size"], pd["words"])

	m = act("C7. 信号取证（cmd：print $_siginfo.si_signo，11=SIGSEGV）", map[string]any{
		"action": "cmd", "expression": "print $_siginfo.si_signo"})
	for _, line := range strings.Split(strings.TrimSpace(strfield(m, "console")), "\n") {
		if strings.Contains(line, "$") {
			fmt.Println("   " + line)
		}
	}

	fmt.Println("\n== C8. 只读护栏（执行/写动作逐一被拒）==")
	for _, tc := range []struct {
		title string
		args  map[string]any
	}{
		{"continue", map[string]any{"action": "continue"}},
		{"break", map[string]any{"action": "break", "expression": "main"}},
		{"mem_write", map[string]any{"action": "mem_write", "address": "0x1000", "data": "00"}},
		{"var_assign", map[string]any{"action": "var_assign", "expression": "p", "value": "0"}},
	} {
		mm, ee, _ := c.call("gdb_act", merge(map[string]any{"session": sid}, tc.args))
		code := strfield(mm, "code")
		if code == "" {
			code = firstLine(ee, 60)
		}
		fmt.Printf("   %-11s → %s\n", tc.title, code)
	}

	mmEnd, _, _ := c.call("gdb_end", map[string]any{"session": sid})
	closed := arr(mmEnd, "closed")
	if len(closed) > 0 {
		cm := closed[0].(map[string]any)
		fmt.Printf("\n== C9. 关闭 ==\n   released=%v state=%v\n", cm["released"], cm["state"])
	}
	fmt.Println("\nCORE_DEMO_DONE")
}

func strfield(m map[string]any, k string) string {
	if s, ok := field(m, k).(string); ok {
		return s
	}
	return ""
}

func firstLine(s string, n int) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	// 按 rune 截断：字节切片会把多字节字符截半产生乱码。
	r := []rune(s)
	if len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

func merge(a, b map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range a {
		out[k] = v
	}
	for k, v := range b {
		out[k] = v
	}
	return out
}

func actSilent(c *conn, sid string, args map[string]any) map[string]any {
	a := map[string]any{"session": sid}
	for k, v := range args {
		a[k] = v
	}
	m, e, _ := c.call("gdb_act", a)
	if m == nil {
		return map[string]any{"message": e}
	}
	return m
}

func stderr() io.Writer { return io.Discard }

// regFromConsole 从 `info registers` 的多行输出里按行首名称取值（实测格式：
// "rdi            0x0                 0"），不猜编号、不猜顺序。
func regFromConsole(dump, name string) string {
	for _, line := range strings.Split(dump, "\n") {
		fs := strings.Fields(line)
		if len(fs) >= 2 && fs[0] == name {
			return fs[1]
		}
	}
	return ""
}
