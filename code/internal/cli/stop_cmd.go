package cli

import (
	"fmt"
	"time"

	"github.com/spf13/cobra"
)

// newStopCommand 构造 stop 子命令：停掉 serve --transport http --daemon 的后台进程。
func newStopCommand(gf *globalFlags) *cobra.Command {
	var (
		pidFile string
		wait    time.Duration
	)

	cmd := &cobra.Command{
		Use:   "stop",
		Short: "停止后台常驻的 gdb-mcp 进程",
		Long: `停止由 "gdb-mcp serve --transport http --daemon" 启动的后台进程。

进程收到终止信号后优雅关闭：停收新请求、杀掉全部 gdb 子进程、回收 reaper。

  gdb-mcp stop                    # 用默认 pid 文件 ~/.config/gdb-mcp/gdb-mcp.pid
  gdb-mcp stop --wait 10s         # 等到进程真正退出`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if pidFile == "" {
				pidFile = defaultPIDPath()
			}
			pid, alreadyStopped, err := stopDaemon(pidFile)
			if err != nil {
				return err
			}
			if alreadyStopped {
				if pid == 0 {
					cmd.Printf("pid 文件 %s 不存在，没有正在运行的进程\n", pidFile)
					return nil
				}
				cmd.Printf("进程 %d 已不在运行，已清理 pid 文件 %s\n", pid, pidFile)
				return nil
			}
			if wait <= 0 {
				cmd.Printf("已发送停止信号（pid %d，pid 文件 %s）\n", pid, pidFile)
				return nil
			}
			if err := waitProcessExit(pid, wait); err != nil {
				return err
			}
			removePIDFile(pidFile)
			cmd.Printf("进程 %d 已退出（pid 文件 %s）\n", pid, pidFile)
			return nil
		},
	}

	cmd.Flags().StringVar(&pidFile, "pid-file", "", "pid 文件路径（默认 ~/.config/gdb-mcp/gdb-mcp.pid）")
	cmd.Flags().DurationVar(&wait, "wait", 0, "等待进程真正退出的最长时间（如 10s）；0 表示只发信号不等")
	return cmd
}

// waitProcessExit 轮询等待进程退出。
func waitProcessExit(pid int, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if !processAlive(pid) {
			return nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	return fmt.Errorf("进程 %d 在 %s 内未退出", pid, timeout)
}
