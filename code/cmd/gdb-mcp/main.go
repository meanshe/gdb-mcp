// Package main 是 gdb-mcp 的进程入口：只做装配转发，不含协议逻辑。
//
// 命令行由 internal/cli 的 cobra 命令树定义：
//
//	gdb-mcp version          查看版本号
//	gdb-mcp token            生成 MCP 访问 token
//	gdb-mcp serve            启动 MCP 服务（stdio 默认 / --http 常驻）
//	gdb-mcp stop             停止后台常驻进程
package main

import (
	"os"

	"github.com/meanshe/gdb-mcp/internal/cli"
	"github.com/meanshe/gdb-mcp/internal/version"
)

// 编译期注入的版本信息（Makefile 的 -ldflags -X 写入）。
var (
	buildVersion   = ""
	buildCommit    = ""
	buildTimestamp = ""
)

func main() {
	// panic 兜底：堆栈只写 stderr（stdout 是协议帧专用通道），退出码非 0。
	defer cli.RecoverPanic()

	if buildVersion != "" {
		version.Version = buildVersion
	}
	if buildCommit != "" {
		version.Commit = buildCommit
	}
	if buildTimestamp != "" {
		version.BuildTime = buildTimestamp
	}

	os.Exit(cli.Execute())
}
