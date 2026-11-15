//go:build windows

package cli

import (
	"fmt"
	"os"
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

// startDetached 启动后台进程并使其脱离当前控制台与作业对象。
//
// Windows 没有 setsid。只用 CREATE_NEW_PROCESS_GROUP 不够：父进程若身处
// 作业对象（IDE / CI runner / 服务包装器常见），父作业关闭时子进程一并被杀。
// CREATE_BREAKAWAY_FROM_JOB 要求父作业允许 BREAKAWAY_OK，否则 CreateProcess
// 返回 ERROR_ACCESS_DENIED——失败时降级为仅 NEW_PROCESS_GROUP 重试。
func startDetached(exe string, args []string, logFile *os.File) (*exec.Cmd, error) {
	proc := exec.Command(exe, args...)
	proc.Stdout = logFile
	proc.Stderr = logFile
	detachProcess(proc)
	if err := proc.Start(); err == nil {
		return proc, nil
	} else {
		retry := exec.Command(exe, args...)
		retry.Stdout = logFile
		retry.Stderr = logFile
		detachProcessFallback(retry)
		if retryErr := retry.Start(); retryErr != nil {
			return nil, fmt.Errorf("启动后台进程失败: %w（降级重试同样失败: %v）", err, retryErr)
		}
		return retry, nil
	}
}

// detachProcess 设置带 BREAKAWAY 的脱离方式。
func detachProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP | windows.CREATE_BREAKAWAY_FROM_JOB,
	}
}

// detachProcessFallback 不带 BREAKAWAY 的降级脱离方式。
func detachProcessFallback(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP,
	}
}
