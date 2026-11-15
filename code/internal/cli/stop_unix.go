//go:build !windows

package cli

import (
	"fmt"
	"os"
	"syscall"
)

// terminateProcess 向进程发送 SIGTERM，触发服务端优雅退出。
func terminateProcess(pid int) error {
	proc, err := os.FindProcess(pid)
	if err != nil {
		return fmt.Errorf("查找进程 %d 失败: %w", pid, err)
	}
	if err := proc.Signal(syscall.SIGTERM); err != nil {
		return fmt.Errorf("向进程 %d 发送 SIGTERM 失败: %w", pid, err)
	}
	return nil
}

// processAlive 用信号 0 做存在性探测。
func processAlive(pid int) bool {
	proc, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	return proc.Signal(syscall.Signal(0)) == nil
}
