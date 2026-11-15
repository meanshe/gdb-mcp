// Package tools 是 4 个工具的纯业务层：不 import MCP SDK。
//
// 每个工具导出一个 Handler[In,Out]；framework.go 把它们包成 SDK handler。
// 这一层可被普通 testing 直接调用，与协议层解耦。
package tools

import (
	"context"

	"github.com/meanshe/gdb-mcp/internal/config"
	"github.com/meanshe/gdb-mcp/internal/contracts"
	"github.com/meanshe/gdb-mcp/internal/paths"
	"github.com/meanshe/gdb-mcp/internal/session"
)

// Runtime 是工具层可以访问的全部依赖。
type Runtime struct {
	Config *config.Config
	Store  *session.Store
	Paths  *paths.Translator
}

// Handler 是每个工具的统一形状：输入 → 输出（错误通过 error 返回）。
type Handler[In any, Out any] func(
	ctx context.Context,
	rt *Runtime,
	in In,
) (Out, error)

// 契约别名：tools 层与 framework 层用同一组类型，单一来源在 contracts。
type (
	StartIn  = contracts.StartInput
	StartOut = contracts.StartOutput
	ActIn    = contracts.ActInput
	ActOut   = contracts.ActOutput
	EndIn    = contracts.EndInput
	EndOut   = contracts.EndOutput
	ListIn   = contracts.ListInput
	ListOut  = contracts.ListOutput
)

var (
	StartHandler Handler[StartIn, StartOut]
	ActHandler   Handler[ActIn, ActOut]
	EndHandler   Handler[EndIn, EndOut]
	ListHandler  Handler[ListIn, ListOut]
)
