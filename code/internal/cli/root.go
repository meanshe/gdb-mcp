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
// 无子命令时按 stdin 形态自动选择传输（isInteractive）：
//   - MCP 客户端以管道拉起 → stdio（兼容不带 args 的客户端配置）
//   - 双击 exe / 终端直接运行 → HTTP 常驻（默认 127.0.0.1:18101）
//
// 显式 `serve` 始终按 serve 子命令的 --transport 参数走，不受此启发式影响。
func NewRootCommand() *cobra.Command {
	var gf globalFlags

	root := &cobra.Command{
		Use:   "gdb-mcp",
		Short: "GDB 调试会话管理 MCP Server",
		Long: `gdb-mcp 是面向 Ubuntu（16.04+）的 GDB 调试 MCP Server，
提供 gdb_start / gdb_act / gdb_end / gdb_list 四个工具。

典型用法：

  双击 exe / 直接运行             # HTTP 后台常驻（127.0.0.1:18101，token 鉴权）
  gdb-mcp serve                  # stdio，供 MCP 客户端以管道拉起
  gdb-mcp serve --transport http # Streamable HTTP 常驻，可加 --addr/--daemon
  gdb-mcp version            # 查看版本号
  gdb-mcp token              # 生成 MCP 访问 token

无子命令时按 stdin 自动判定：管道→stdio，终端/双击→HTTP。
显式 serve 不受影响。`,
		SilenceUsage:  true,
		SilenceErrors: false,
		RunE: func(cmd *cobra.Command, args []string) error {
			if isInteractive() {
				// 双击/终端交互：HTTP 常驻且 daemon 化。
				// 前台进程绑定在父环境（资源管理器/IDE/CI）的作业对象上，
				// 父环境收尾时会被连带清理；daemon 用 CREATE_BREAKAWAY_FROM_JOB
				// 脱离作业，保证服务独立存活，并落 pid/log 供 stop 管理。
				return runServe(cmd, gf, serveOptions{transport: "http", transportChanged: true, daemon: true})
			}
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
