// Package mcp 是本工程唯一的 MCP SDK 接触面：注册 4 个工具 + 错误边界。
//
// internal/tools/ 与 internal/session/ 不 import SDK ——
// SDK 代际变化只影响本文件（对齐 ssh-mcp spec.md §7.6）。
package mcp

import (
	"context"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/meanshe/gdb-mcp/internal/contracts"
	"github.com/meanshe/gdb-mcp/internal/mcperrors"
	"github.com/meanshe/gdb-mcp/internal/tools"
	"github.com/meanshe/gdb-mcp/internal/version"
)

// ServerName 是本 MCP Server 的身份标识。
const ServerName = "gdb-mcp"

// ServerVersion 与命令行 `gdb-mcp version` 同一来源（internal/version）。
var ServerVersion = version.Version

// StdioTransport 是 SDK 的 stdio 传输，供装配时引用。
type StdioTransport = sdk.StdioTransport

// New 装配 MCP Server：注册 4 个工具并设置统一错误边界。
func New(rt *tools.Runtime) (*sdk.Server, error) {
	srv := sdk.NewServer(&sdk.Implementation{
		Name:    ServerName,
		Version: ServerVersion,
	}, nil)

	register(srv, rt, "gdb_start",
		"创建 GDB 调试会话。mode=run 本机启动程序；mode=attach 附着到 pid（跨用户进程传 elevated=true）；"+
			"mode=remote 连接 gdbserver（target=host:port，程序已停在入口，用 continue 起跑）；"+
			"mode=core 分析 core 文件（只读会话）。"+
			"交叉调试用 sysroot/substitute_path/extra_search_dirs 辅助符号与源码解析。"+
			"程序路径可填客户端盘符路径（如 <WIN_DRIVE>:/...），命中 GDB_MCP_PATH_MAP 时自动翻译为服务端路径。",
		tools.StartHandler, contracts.StartInput{}, contracts.StartOutput{})

	register(srv, rt, "gdb_act",
		"在 GDB 会话上执行一个调试动作，返回原始事实。"+
			"执行控制：run/continue/step/next/finish/stepi/nexti/interrupt/poll（异步收取停止现场）；"+
			"断点：break(hardware/temporary)/delete/break_list/enable/disable/watch(write/read/access)；"+
			"查询：print/bt/frame/threads/thread/registers/memory/env/cmd（MI/console 逃生舱）/output（inferior 输出）/signal_info；"+
			"写入（高危，不可回滚）：mem_write/var_assign。"+
			"run/continue 等动作 wait=true（默认）阻塞等 *stopped；长目标用 wait=false + poll。"+
			"超时是正常事实（timed_out=true），不是异常。",
		tools.ActHandler, contracts.ActInput{}, contracts.ActOutput{})

	register(srv, rt, "gdb_end",
		"关闭调试会话（session）或全部（all=true）。默认连 inferior 一起终止；"+
			"attach/remote 会话传 detach=true 可让被调试进程脱离调试继续存活。"+
			"已关闭会话保留为可查询的历史记录。",
		tools.EndHandler, contracts.EndInput{}, contracts.EndOutput{})

	register(srv, rt, "gdb_list",
		"列出调试会话与状态（include_closed=true 含历史），并返回环境观察事实："+
			"gdb 二进制探测结果与 GDB_MCP_PATH_MAP 映射表——排查 start 失败先查这里。",
		tools.ListHandler, contracts.ListInput{}, contracts.ListOutput{})

	return srv, nil
}

// register 是唯一调用 sdk.AddTool 的地方，把纯业务 Handler 包成 SDK Handler。
func register[In any, Out any](
	srv *sdk.Server,
	rt *tools.Runtime,
	name, desc string,
	h tools.Handler[In, Out],
	in In,
	out Out,
) {
	sdk.AddTool(srv, &sdk.Tool{Name: name, Description: desc},
		func(ctx context.Context, req *sdk.CallToolRequest, input In) (*sdk.CallToolResult, Out, error) {
			o, err := h(ctx, rt, input)
			if err != nil {
				// SDK 把普通 error 转成 IsError=true 的工具结果；
				// 错误三要素（code/message/hint/detail）都在 err 文本里。
				return nil, o, err
			}
			// SDK 依据强类型 Out 自动填充 StructuredContent。
			return nil, o, nil
		})
}

// DescribeError 把任意错误渲染为带三要素的业务错误。
func DescribeError(err error) *mcperrors.Error {
	return mcperrors.From(err)
}
