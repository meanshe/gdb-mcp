//go:build !windows

package tests

import (
	"context"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// U34：真实子进程 stdio 握手回归——守护「stdin 只能有一个读者」硬约束。
//
// InMemoryTransports 发现不了 stdin 被抢的 bug；只有真实二进制 +
// 真实管道才能。Linux/dev 主机执行；Windows CI 上跳过（无 linux 产物）。
func TestStdioHandshakeRealBinary(t *testing.T) {
	bin := envOr("GDB_MCP_TEST_BIN", "dist/gdb-mcp-linux-amd64")
	if !fileExists(bin) {
		t.Skipf("未找到测试二进制 %s（先 make dist 或 export GDB_MCP_TEST_BIN）", bin)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	client := sdk.NewClient(&sdk.Implementation{Name: "stdio-test", Version: "0"}, nil)
	tr := &sdk.CommandTransport{Command: commandFor(bin)}
	ss, err := client.Connect(ctx, tr, nil)
	if err != nil {
		t.Fatalf("真实 stdio 握手失败: %v", err)
	}
	defer ss.Close()

	list, err := ss.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("tools/list 失败: %v", err)
	}
	if len(list.Tools) != 4 {
		t.Fatalf("工具数 = %d", len(list.Tools))
	}
}

func envOr(k, def string) string {
	if v := getenv(k); v != "" {
		return v
	}
	return def
}
