//go:build !windows

package cli

import (
	"fmt"
	"os"
	"os/exec"
	"syscall"
)

// startDetached 启动后台进程并使其脱离当前会话（setsid）。
func startDetached(exe string, args []string, logFile *os.File) (*exec.Cmd, error) {
	proc := exec.Command(exe, args...)
	proc.Stdout = logFile
	proc.Stderr = logFile
	detachProcess(proc)
	if err := proc.Start(); err != nil {
		return nil, fmt.Errorf("启动后台进程失败: %w", err)
	}
	return proc, nil
}

// detachProcess 让子进程脱离当前控制会话。
func detachProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}
