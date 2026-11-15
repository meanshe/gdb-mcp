package cli

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"runtime/debug"
	"syscall"

	"github.com/spf13/cobra"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/meanshe/gdb-mcp/internal/config"
	"github.com/meanshe/gdb-mcp/internal/logx"
	mcpframework "github.com/meanshe/gdb-mcp/internal/mcp"
	"github.com/meanshe/gdb-mcp/internal/paths"
	"github.com/meanshe/gdb-mcp/internal/session"
	"github.com/meanshe/gdb-mcp/internal/tools"
)

// globalFlags 是所有子命令共享的全局参数。
type globalFlags struct {
	configFile string
	logLevel   string
}

// Execute 是 CLI 入口，返回进程退出码。
func Execute() int {
	root := NewRootCommand()
	if err := root.Execute(); err != nil {
		return 1
	}
	return 0
}

// NewRootCommand 构造根命令。
//
// 兼容性约束（与 ssh-mcp 相同）：MCP 客户端配置里往往不带 args，
// 直接 `gdb-mcp` 拉起就必须能跑 stdio 服务，因此无子命令默认执行 serve。
func NewRootCommand() *cobra.Command {
	var gf globalFlags

	root := &cobra.Command{
		Use:   "gdb-mcp",
		Short: "GDB 调试会话管理 MCP Server",
		Long: `gdb-mcp 是面向 Ubuntu（16.04+）的 GDB 调试 MCP Server，
提供 gdb_start / gdb_act / gdb_end / gdb_list 四个工具。

典型用法：

  gdb-mcp serve            # 以 stdio 传输运行，供 MCP 客户端拉起（默认）
  gdb-mcp serve --http     # 以 Streamable HTTP 传输常驻运行，用 token 鉴权
  gdb-mcp version          # 查看版本号
  gdb-mcp token            # 生成 MCP 访问 token`,
		SilenceUsage:  true,
		SilenceErrors: false,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runServe(cmd, gf, serveOptions{})
		},
	}

	// cobra 的 Print 默认写 stderr；version/token 要被脚本捕获，改 stdout。
	root.SetOut(os.Stdout)

	root.PersistentFlags().StringVar(&gf.configFile, "config", "",
		"配置文件路径（默认依次尝试 ./config/config.env、./config.env、~/.config/gdb-mcp/config.env）")
	root.PersistentFlags().StringVar(&gf.logLevel, "log-level", "",
		"日志级别：debug / info / warn / error（覆盖配置文件）")

	root.AddCommand(newVersionCommand())
	root.AddCommand(newTokenCommand(&gf))
	root.AddCommand(newServeCommand(&gf))
	root.AddCommand(newStopCommand(&gf))

	return root
}

// newVersionCommand 构造 version 子命令。
func newVersionCommand() *cobra.Command {
	var short bool

	cmd := &cobra.Command{
		Use:   "version",
		Short: "查看版本号",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			info := Current()
			if short {
				cmd.Println(info.Version)
				return nil
			}
			cmd.Printf("gdb-mcp %s\n", info.Version)
			cmd.Printf("  commit:     %s\n", info.Commit)
			cmd.Printf("  build_time: %s\n", info.BuildTime)
			cmd.Printf("  go:         %s\n", info.GoVersion)
			cmd.Printf("  platform:   %s\n", info.Platform)
			return nil
		},
	}

	cmd.Flags().BoolVar(&short, "short", false, "只输出版本号，便于脚本捕获")
	return cmd
}

// assemble 把配置、路径翻译器、会话仓库与 MCP Server 组装起来。
func assemble(gf globalFlags) (*tools.Runtime, *sdk.Server, func(), error) {
	cfg, err := config.Load(gf.configFile)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("加载配置失败: %w", err)
	}
	if gf.logLevel != "" {
		cfg.LogLevel = gf.logLevel
	}

	logx.Init(cfg.LogLevel) // stderr only

	rt := &tools.Runtime{
		Config: cfg,
		Store:  session.NewStore(cfg),
		Paths:  paths.NewTranslator(cfg.PathMap),
	}
	srv, err := mcpframework.New(rt) // 注册 4 个工具
	if err != nil {
		return nil, nil, nil, fmt.Errorf("创建 MCP Server 失败: %w", err)
	}

	cleanup := func() {
		rt.Store.Shutdown(context.Background())
	}
	return rt, srv, cleanup, nil
}

// signalContext 返回一个在 SIGINT / SIGTERM 时取消的 context。
func signalContext() (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		sig := make(chan os.Signal, 1)
		signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
		<-sig
		cancel()
	}()
	return ctx, cancel
}

// RecoverPanic 是全局 panic 兜底：堆栈只写 stderr，退出码非 0。
func RecoverPanic() {
	if r := recover(); r != nil {
		logx.Error("panic", fmt.Errorf("%v", r), "stack", string(debug.Stack()))
		os.Exit(1)
	}
}
