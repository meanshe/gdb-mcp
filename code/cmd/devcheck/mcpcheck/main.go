// Package main 是协议层真机验收工具（非生产产物）：
// 用真实 MCP 客户端 SDK 连接**已编译的 gdb-mcp 二进制**（CommandTransport
// 拉起子进程），走 initialize → tools/list → gdb_start → gdb_act → gdb_end。
//
// 不用 go run：Windows 上 go run 的包装进程会干扰管道转发与生命周期（ssh-mcp 实测教训）。
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

func main() {
	bin := flag.String("bin", "", "gdb-mcp 二进制路径（必填）")
	program := flag.String("program", "/bin/sleep", "测试用可执行程序")
	flag.Parse()

	if *bin == "" {
		fmt.Fprintln(os.Stderr, "必须 -bin <gdb-mcp 二进制>")
		os.Exit(2)
	}
	if _, err := os.Stat(*bin); err != nil {
		fmt.Fprintf(os.Stderr, "二进制不存在: %s\n", *bin)
		os.Exit(2)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	client := sdk.NewClient(&sdk.Implementation{Name: "mcpcheck", Version: "0.1.0"}, nil)
	transport := &sdk.CommandTransport{Command: exec.Command(*bin, "serve")}

	fmt.Println("== gdb-mcp mcpcheck（协议层，真实 stdio 帧）==")
	ss, err := client.Connect(ctx, transport, nil)
	if err != nil {
		fmt.Println("[FAIL] initialize 握手:", err)
		os.Exit(1)
	}
	defer ss.Close()
	fmt.Println("[PASS] initialize 握手（真实子进程 + 真实 stdio 帧）")

	list, err := ss.ListTools(ctx, nil)
	if err != nil {
		fmt.Println("[FAIL] tools/list:", err)
		os.Exit(1)
	}
	names := make([]string, 0, len(list.Tools))
	for _, t := range list.Tools {
		names = append(names, t.Name)
	}
	fmt.Printf("[info] tools/list: %v\n", names)
	if len(list.Tools) != 4 {
		fmt.Printf("[FAIL] 工具数 = %d, want 4\n", len(list.Tools))
		os.Exit(1)
	}
	fmt.Println("[PASS] 4 个工具注册")

	call := func(name string, args map[string]any) (*sdk.CallToolResult, error) {
		return ss.CallTool(ctx, &sdk.CallToolParams{Name: name, Arguments: args})
	}

	// gdb_list
	res, err := call("gdb_list", map[string]any{})
	check("gdb_list", err == nil && !res.IsError, err)

	// gdb_start(run)
	res, err = call("gdb_start", map[string]any{
		"mode": "run", "program": *program, "args": []string{"30"},
		"name": "mcp-sess", "stop_at_entry": true,
	})
	sid := extractSession(res)
	check("gdb_start via MCP", err == nil && !res.IsError && sid != "", err)

	if sid != "" {
		res, err = call("gdb_act", map[string]any{"session": sid, "action": "bt"})
		check("gdb_act(bt) via MCP", err == nil && !res.IsError, err)

		res, err = call("gdb_act", map[string]any{"session": sid, "action": "registers"})
		check("gdb_act(registers) via MCP", err == nil && !res.IsError, err)

		res, err = call("gdb_end", map[string]any{"session": sid})
		check("gdb_end via MCP", err == nil && !res.IsError, err)
	}

	// 错误路径
	res, err = call("gdb_act", map[string]any{"session": "dbg-deadbeef0000", "action": "poll"})
	check("错误语义 IsError=true", err == nil && res != nil && res.IsError, err)
	if res != nil && res.IsError {
		text := ""
		for _, c := range res.Content {
			if tc, ok := c.(*sdk.TextContent); ok {
				text += tc.Text
			}
		}
		if !strings.Contains(text, "提示：") {
			fmt.Println("[WARN] 错误文本缺少 hint 三要素:", text)
		} else {
			fmt.Println("[PASS] 错误文本含三要素")
		}
	}

	fmt.Println("== mcpcheck 完成 ==")
}

var failures int

func check(name string, ok bool, errs ...error) {
	if ok {
		fmt.Printf("[PASS] %s\n", name)
		return
	}
	failures++
	fmt.Printf("[FAIL] %s", name)
	for _, e := range errs {
		if e != nil {
			fmt.Printf(" | %v", e)
		}
	}
	fmt.Println()
	if failures > 0 {
		os.Exit(1)
	}
}

func extractSession(res *sdk.CallToolResult) string {
	if res == nil || res.StructuredContent == nil {
		return ""
	}
	if m, ok := res.StructuredContent.(map[string]any); ok {
		if s, ok := m["session"].(string); ok {
			return s
		}
	}
	return ""
}
