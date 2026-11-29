package cli

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/spf13/cobra"

	"github.com/meanshe/gdb-mcp/internal/config"
	"github.com/meanshe/gdb-mcp/internal/logx"
	mcpframework "github.com/meanshe/gdb-mcp/internal/mcp"
)

// serveOptions 是 serve 子命令的参数集合。
type serveOptions struct {
	transport        string // stdio（默认）或 http；对齐 k8sgpt/mcp-capi 的 --transport 惯例
	transportChanged bool   // --transport 是否被显式传入
	http             bool   // --http 是 --transport http 的兼容别名
	httpChanged      bool   // --http 是否被显式传入
	addr             string
	addrChanged      bool // --addr 是否被显式传入（区分「未传」与「传了空串」）
	tokenPath        string
	pidFile          string
	logFile          string
	daemon           bool
	noAuth           bool
	sessionTimeout   time.Duration
	configPath       string
}

// resolveTransport 归一化传输选择：显式 --transport 优先，--http 为兼容别名。
// 两者指向不同传输时报错，避免静默覆盖造成误判。
func resolveTransport(opts *serveOptions) error {
	if opts.transportChanged {
		switch opts.transport {
		case "stdio":
			if opts.httpChanged && opts.http {
				return errors.New("--transport 与 --http 冲突：--transport stdio 表示 stdio 传输，但 --http 要求 HTTP")
			}
			opts.http = false
		case "http":
			opts.http = true
		default:
			return fmt.Errorf("--transport 只接受 stdio 或 http，收到 %q", opts.transport)
		}
		return nil
	}
	if opts.httpChanged && opts.http {
		opts.http = true // 兼容别名：--http 等价于 --transport http
	}
	return nil
}

// newServeCommand 构造 serve 子命令。
func newServeCommand(gf *globalFlags) *cobra.Command {
	opts := serveOptions{}

	cmd := &cobra.Command{
		Use:   "serve",
		Short: "启动 MCP 服务（常驻进程）",
		Long: `启动 gdb-mcp MCP 服务。

默认以 stdio 传输运行 —— MCP 客户端把它作为子进程拉起，
客户端关闭 stdin 时进程退出。

用 --transport http 切换为 Streamable HTTP 传输，进程常驻监听，
供远程 MCP 客户端（如 Windows 上的 WorkBuddy）通过 URL 接入。
--http 是 --transport http 的兼容别名，行为一致。

HTTP 监听地址解析优先级：--addr 显式传参 > GDB_MCP_HTTP_ADDR 环境变量
> config.env 里的 GDB_MCP_HTTP_ADDR > 内置默认 127.0.0.1:18101。

  gdb-mcp serve                                  # stdio，由客户端拉起
  gdb-mcp serve --transport stdio                # stdio（显式）
  gdb-mcp serve --transport http                 # HTTP 常驻（默认 127.0.0.1:18101）
  gdb-mcp serve --transport http --daemon        # HTTP 常驻并转入后台
  gdb-mcp serve --transport http --addr 0.0.0.0:18101  # 对局域网开放（token 鉴权仍在）
  gdb-mcp serve --http                           # 兼容别名，等价于 --transport http`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.configPath = gf.configFile
			opts.addrChanged = cmd.Flags().Changed("addr")
			opts.transportChanged = cmd.Flags().Changed("transport")
			opts.httpChanged = cmd.Flags().Changed("http")
			return runServe(cmd, *gf, opts)
		},
	}

	cmd.Flags().StringVar(&opts.transport, "transport", "stdio", "传输方式：stdio（默认）或 http（Streamable HTTP）")
	cmd.Flags().BoolVar(&opts.http, "http", false, "兼容别名，等价于 --transport http（建议改用 --transport）")
	cmd.Flags().StringVar(&opts.addr, "addr", "",
		"HTTP 监听地址（默认取 GDB_MCP_HTTP_ADDR，再默认 127.0.0.1:18101）")
	cmd.Flags().StringVar(&opts.tokenPath, "token-file", "", "token 文件路径（默认 ~/.config/gdb-mcp/token）")
	cmd.Flags().StringVar(&opts.pidFile, "pid-file", "", "把进程 PID 写入该文件（默认 ~/.config/gdb-mcp/gdb-mcp.pid）")
	cmd.Flags().StringVar(&opts.logFile, "log-file", "", "后台模式日志（默认 ~/.config/gdb-mcp/gdb-mcp.log）")
	cmd.Flags().BoolVar(&opts.daemon, "daemon", false, "转入后台运行（仅 HTTP 模式支持）")
	cmd.Flags().BoolVar(&opts.noAuth, "no-auth", false, "关闭 token 鉴权（仅限隔离网络）")
	cmd.Flags().DurationVar(&opts.sessionTimeout, "session-timeout", 0,
		"HTTP 侧 MCP 会话空闲回收时间（如 30m）；0 表示不回收")

	return cmd
}

// runServe 是 serve 的实际执行体。
func runServe(cmd *cobra.Command, gf globalFlags, opts serveOptions) error {
	if err := resolveTransport(&opts); err != nil {
		return err
	}
	if opts.daemon && !opts.http {
		return errors.New("--daemon 只在 HTTP 传输下可用：stdio 传输必须由客户端拉起并管理生命周期")
	}

	// HTTP 监听地址解析（daemon 分支之前完成：daemon 透传解析后的值，
	// 子进程拿到的是显式 --addr，行为与父进程判定完全一致）。
	if opts.http {
		addr, err := resolveHTTPAddr(gf, opts)
		if err != nil {
			return err
		}
		opts.addr = addr
	}

	if opts.daemon {
		return runDaemon(cmd, opts)
	}

	// daemon 缺省路径回填：后台进程必须自己写 pid/日志到固定位置，
	// 否则 gdb-mcp stop 无从定位。
	if opts.http && opts.pidFile == "" {
		opts.pidFile = defaultPIDPath()
	}

	rt, srv, cleanup, err := assemble(gf)
	if err != nil {
		return err
	}
	defer cleanup()

	ctx, cancel := signalContext()
	defer cancel()

	rt.Store.StartReaper(ctx)

	if opts.pidFile != "" {
		if err := writePIDFile(opts.pidFile); err != nil {
			return err
		}
		defer os.Remove(opts.pidFile)
	}

	if !opts.http {
		// 注意：不要另起 goroutine 读 os.Stdin —— SDK 的 StdioTransport
		// 独占 stdin，第二个读者会抢走 JSON-RPC 帧导致握手超时（spec.md §7.4.1）。
		if err := srv.Run(ctx, &mcpframework.StdioTransport{}); err != nil && !errors.Is(err, context.Canceled) {
			return fmt.Errorf("服务运行失败: %w", err)
		}
		return nil
	}

	return runHTTP(ctx, srv, opts)
}

// resolveHTTPAddr 按优先级解析监听地址：
//
//	--addr 显式传参 > GDB_MCP_HTTP_ADDR（env，config.Load 内部已优先）>
//	config.env > 内置默认 127.0.0.1:18101。
//
// 显式传参不校验 host:port 形态细节，交给 net.Listen 报权威错误。
func resolveHTTPAddr(gf globalFlags, opts serveOptions) (string, error) {
	if opts.addrChanged {
		if strings.TrimSpace(opts.addr) == "" {
			return "", errors.New("--addr 不能为空")
		}
		return opts.addr, nil
	}
	cfg, err := config.Load(gf.configFile)
	if err != nil {
		return "", fmt.Errorf("加载配置失败: %w", err)
	}
	if cfg.HTTPAddr == "" {
		return "", errors.New("GDB_MCP_HTTP_ADDR 不能为空（删除该键以回落到默认 127.0.0.1:18101）")
	}
	return cfg.HTTPAddr, nil
}

// runHTTP 启动 Streamable HTTP 服务并常驻阻塞。
func runHTTP(ctx context.Context, srv *sdk.Server, opts serveOptions) error {
	tokenPath := resolveTokenPath(opts.tokenPath, opts.configPath)
	token := ""
	if !opts.noAuth {
		tok, err := EnsureToken(tokenPath)
		if err != nil {
			return fmt.Errorf("准备访问 token 失败: %w", err)
		}
		token = tok
	}

	handler := sdk.NewStreamableHTTPHandler(
		func(r *http.Request) *sdk.Server { return srv },
		&sdk.StreamableHTTPOptions{SessionTimeout: opts.sessionTimeout},
	)

	var guarded http.Handler = handler
	if token != "" {
		guarded = tokenAuth(token, handler)
	}

	ln, err := net.Listen("tcp", opts.addr)
	if err != nil {
		return fmt.Errorf("监听 %s 失败: %w", opts.addr, err)
	}

	httpSrv := &http.Server{
		Handler:           guarded,
		ReadHeaderTimeout: 10 * time.Second,
	}

	logx.Info("http_listening", "addr", ln.Addr().String())
	if token != "" {
		logx.Info("token_path", "path", tokenPath)
	}

	errCh := make(chan error, 1)
	go func() {
		if err := httpSrv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
			return
		}
		errCh <- nil
	}()

	select {
	case err := <-errCh:
		if err != nil {
			return fmt.Errorf("HTTP 服务异常退出: %w", err)
		}
		return nil
	case <-ctx.Done():
		shutCtx, shutCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer shutCancel()
		if err := httpSrv.Shutdown(shutCtx); err != nil {
			logx.Error("http_shutdown", err)
		}
		return nil
	}
}

// tokenAuth 校验 Authorization: Bearer <token>；兼容 ?token= 查询参数。
func tokenAuth(token string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got := ""
		auth := r.Header.Get("Authorization")
		if strings.HasPrefix(strings.ToLower(auth), "bearer ") {
			got = strings.TrimSpace(auth[len("bearer "):])
		} else if q := r.URL.Query().Get("token"); q != "" {
			got = q
		}

		if !TokenMatches(got, token) {
			w.Header().Set("WWW-Authenticate", `Bearer realm="gdb-mcp"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// writePIDFile 把当前进程 PID 写入文件。
func writePIDFile(path string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("创建 pid 文件目录 %s 失败: %w", dir, err)
	}
	content := strconv.Itoa(os.Getpid()) + "\n"
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return fmt.Errorf("写 pid 文件 %s 失败: %w", path, err)
	}
	return nil
}

// configBaseDir 返回 ~/.config/gdb-mcp（pid/log 的缺省存放处）。
func configBaseDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return "."
	}
	return filepath.Join(home, ".config", "gdb-mcp")
}

func defaultPIDPath() string { return filepath.Join(configBaseDir(), "gdb-mcp.pid") }
func defaultLogPath() string { return filepath.Join(configBaseDir(), "gdb-mcp.log") }

// httpReadyTimeout 等后台子进程就绪（pid 文件出现或退出）的默认上限：
// 覆盖 gdb 探测 + 端口监听启动的冷启动时间。
const httpReadyTimeout = 5 * time.Second

// runDaemon 重新执行自身为后台进程（父进程等子进程就绪后退出）。
func runDaemon(cmd *cobra.Command, opts serveOptions) error {
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("获取可执行文件路径失败: %w", err)
	}
	if opts.pidFile == "" {
		opts.pidFile = defaultPIDPath()
	}

	args := []string{"serve", "--transport", "http", "--addr", opts.addr, "--pid-file", opts.pidFile}
	if opts.tokenPath != "" {
		args = append(args, "--token-file", opts.tokenPath)
	}
	if opts.logFile != "" {
		args = append(args, "--log-file", opts.logFile)
	}
	if opts.noAuth {
		args = append(args, "--no-auth")
	}
	if opts.sessionTimeout > 0 {
		args = append(args, "--session-timeout", opts.sessionTimeout.String())
	}
	if f := cmd.Flags().Lookup("config"); f != nil && f.Value.String() != "" {
		args = append(args, "--config", f.Value.String())
	}
	if f := cmd.Flags().Lookup("log-level"); f != nil && f.Value.String() != "" {
		args = append(args, "--log-level", f.Value.String())
	}

	// 日志文件与 pid 文件必须分开（共用会让 stop 解析 pid 失败）。
	logPath := opts.logFile
	if logPath == "" {
		logPath = defaultLogPath()
	}
	if err := os.MkdirAll(filepath.Dir(logPath), 0o755); err != nil {
		return fmt.Errorf("创建日志目录失败: %w", err)
	}
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return fmt.Errorf("打开日志文件 %s 失败: %w", logPath, err)
	}
	defer logFile.Close()

	proc, err := startDetached(exe, args, logFile)
	if err != nil {
		return err
	}
	// 等子进程把 pid 文件写好再退出：pid 文件在 HTTP/stdio 装配完成、
	// 即将监听时写入，它的出现即是「服务已就绪、端口已监听」的信号。
	// 这样 `daemon && stop` 的脚本顺序不会出现 stop 早于 pid 落盘的竞态
	// （误报"没有正在运行的进程"并让服务成为无法管理的孤儿）。
	if err := waitForPIDFile(opts.pidFile, proc.Process.Pid, httpReadyTimeout); err != nil {
		return err
	}
	fmt.Fprintf(cmd.OutOrStdout(), "后台进程已启动，pid=%d，日志=%s\n", proc.Process.Pid, logPath)
	return nil
}

// waitForPIDFile 轮询等待 pid 文件出现（子进程就绪信号）。
// 子进程提前退出时报告失败，避免调用方误判成功。
func waitForPIDFile(path string, pid int, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if raw, err := os.ReadFile(path); err == nil {
			if got, err := strconv.Atoi(strings.TrimSpace(strings.SplitN(string(raw), "\n", 2)[0])); err == nil && got == pid {
				return nil
			}
		}
		if !processAlive(pid) {
			return fmt.Errorf("后台进程 %d 启动即退出，查看日志排查", pid)
		}
		time.Sleep(100 * time.Millisecond)
	}
	return fmt.Errorf("等待后台进程 pid 文件超时（%s），检查进程与日志状态", timeout)
}

// removePIDFile 删除 pid 文件，忽略不存在。
func removePIDFile(path string) {
	if path == "" {
		return
	}
	_ = os.Remove(path)
}

// stopDaemon 按 pid 文件停后台进程；幂等（进程已死时清残留并成功返回）。
func stopDaemon(pidFile string) (pid int, alreadyStopped bool, err error) {
	raw, err := os.ReadFile(pidFile)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, true, nil
		}
		return 0, false, fmt.Errorf("读取 pid 文件 %s 失败: %w", pidFile, err)
	}
	first, _, _ := strings.Cut(string(raw), "\n")
	pid, err = strconv.Atoi(strings.TrimSpace(first))
	if err != nil {
		return 0, false, fmt.Errorf("pid 文件 %s 内容不合法: %w", pidFile, err)
	}
	if !processAlive(pid) {
		if rmErr := os.Remove(pidFile); rmErr != nil && !os.IsNotExist(rmErr) {
			return pid, true, fmt.Errorf("进程 %d 已不在运行，但清理 pid 文件 %s 失败: %w", pid, pidFile, rmErr)
		}
		return pid, true, nil
	}
	if err := terminateProcess(pid); err != nil {
		return pid, false, err
	}
	return pid, false, nil
}
