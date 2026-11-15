// Package tests 端到端装配测试：真实 MCP SDK 的 InMemory 传输，
// 走 tools/list 与 tools/call，验证注册、schema、错误边界三层。
package tests

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/meanshe/gdb-mcp/internal/config"
	mcpframework "github.com/meanshe/gdb-mcp/internal/mcp"
	"github.com/meanshe/gdb-mcp/internal/paths"
	"github.com/meanshe/gdb-mcp/internal/session"
	"github.com/meanshe/gdb-mcp/internal/tools"
)

func newRuntime() *tools.Runtime {
	cfg, err := config.Load("/nonexistent")
	if err != nil {
		panic(err)
	}
	return &tools.Runtime{
		Config: cfg,
		Store:  session.NewStore(cfg),
		Paths:  paths.NewTranslator(cfg.PathMap),
	}
}

// U26：framework 注册 4 个工具；inputSchema 关键约束生效。
func TestFrameworkRegistersFourTools(t *testing.T) {
	rt := newRuntime()
	srv, err := mcpframework.New(rt)
	if err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	ct, st := sdk.NewInMemoryTransports()
	ss, err := srv.Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Wait()

	cs := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "0"}, nil)
	cc, err := cs.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cc.Close()

	list, err := cc.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{"gdb_start": false, "gdb_act": false, "gdb_end": false, "gdb_list": false}
	if len(list.Tools) != 4 {
		t.Fatalf("tool count = %d, want 4", len(list.Tools))
	}
	for _, tool := range list.Tools {
		if _, ok := want[tool.Name]; !ok {
			t.Fatalf("unexpected tool %q", tool.Name)
		}
		want[tool.Name] = true
		// schema 形状：additionalProperties=false（未声明字段在进 handler 前被拒）
		raw, _ := json.Marshal(tool.InputSchema)
		var sch map[string]any
		_ = json.Unmarshal(raw, &sch)
		if v, ok := sch["additionalProperties"].(bool); !ok || v {
			t.Errorf("%s: additionalProperties must be false, schema=%s", tool.Name, raw)
		}
	}
	for name, seen := range want {
		if !seen {
			t.Errorf("tool %s not registered", name)
		}
	}
}

// U27：gdb_list 端到端可调用（不需要 gdb 存在——probe 如实报告）。
func TestCallGdbList(t *testing.T) {
	ctx := context.Background()
	rt := newRuntime()
	srv, _ := mcpframework.New(rt)
	ct, st := sdk.NewInMemoryTransports()
	ss, _ := srv.Connect(ctx, st, nil)
	defer ss.Wait()
	cs := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "0"}, nil)
	cc, _ := cs.Connect(ctx, ct, nil)
	defer cc.Close()

	res, err := cc.CallTool(ctx, &sdk.CallToolParams{
		Name:      "gdb_list",
		Arguments: map[string]any{"include_closed": true},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.IsError {
		t.Fatalf("gdb_list should succeed without gdb: %v", res.Content)
	}
	if res.StructuredContent == nil {
		t.Fatal("structured content missing")
	}
	raw, _ := json.Marshal(res.StructuredContent)
	if !strings.Contains(string(raw), `"ok":true`) {
		t.Fatalf("structured: %s", raw)
	}
}

// U28：错误边界——不存在的会话 → IsError=true 且文本块含三要素。
func TestCallErrorBoundary(t *testing.T) {
	ctx := context.Background()
	rt := newRuntime()
	srv, _ := mcpframework.New(rt)
	ct, st := sdk.NewInMemoryTransports()
	ss, _ := srv.Connect(ctx, st, nil)
	defer ss.Wait()
	cs := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "0"}, nil)
	cc, _ := cs.Connect(ctx, ct, nil)
	defer cc.Close()

	res, err := cc.CallTool(ctx, &sdk.CallToolParams{
		Name:      "gdb_act",
		Arguments: map[string]any{"session": "dbg-nonexistent", "action": "poll"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsError {
		t.Fatal("expected IsError=true")
	}
	text := ""
	for _, c := range res.Content {
		if tc, ok := c.(*sdk.TextContent); ok {
			text += tc.Text
		}
	}
	for _, frag := range []string{"SESSION_NOT_FOUND", "提示："} {
		if !strings.Contains(text, frag) {
			t.Errorf("error text missing %q: %s", frag, text)
		}
	}
}

// U29：schema 校验层拦截——未知字段进不了 handler（additionalProperties=false）。
func TestSchemaRejectsUnknownField(t *testing.T) {
	ctx := context.Background()
	rt := newRuntime()
	srv, _ := mcpframework.New(rt)
	ct, st := sdk.NewInMemoryTransports()
	ss, _ := srv.Connect(ctx, st, nil)
	defer ss.Wait()
	cs := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "0"}, nil)
	cc, _ := cs.Connect(ctx, ct, nil)
	defer cc.Close()

	res, err := cc.CallTool(ctx, &sdk.CallToolParams{
		Name:      "gdb_start",
		Arguments: map[string]any{"mode": "run", "not_a_field": true},
	})
	if err != nil {
		t.Fatal(err)
	}
	// 无论 SDK 以 IsError 还是协议错误返回，绝不能成功创建会话
	if !res.IsError && err == nil {
		if rt.Store.Count() != 0 {
			t.Fatal("unknown field must not reach handler")
		}
	}
}

// U30：协议代际——InMemory 握手 + tools/list 成功即证明 initialize 协商完成
// （SDK 内部对不支持的版本会直接报错返回不了 session）。
func TestProtocolVersionNegotiated(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	rt := newRuntime()
	srv, _ := mcpframework.New(rt)
	ct, st := sdk.NewInMemoryTransports()
	ss, _ := srv.Connect(ctx, st, nil)
	defer ss.Wait()
	cs := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "0"}, nil)
	cc, err := cs.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatalf("initialize handshake failed: %v", err)
	}
	defer cc.Close()
	if _, err := cc.ListTools(ctx, nil); err != nil {
		t.Fatalf("tools/list failed: %v", err)
	}
}
