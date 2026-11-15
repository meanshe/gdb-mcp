//go:build windows

package cli

import (
	"fmt"
	"os/exec"
	"strconv"
	"time"

	"golang.org/x/sys/windows"
)

// stillActive 是 Win32 的 STILL_ACTIVE(259)。
const stillActive = 259

// terminateProcess 先温和终止（taskkill 不带 /F），失败升级为 /F。
func terminateProcess(pid int) error {
	pidStr := strconv.Itoa(pid)
	if err := exec.Command("taskkill", "/PID", pidStr, "/T").Run(); err == nil {
		return nil
	}
	if err := exec.Command("taskkill", "/PID", pidStr, "/T", "/F").Run(); err != nil {
		return fmt.Errorf("终止进程 %d 失败: %w", pid, err)
	}
	time.Sleep(200 * time.Millisecond)
	return nil
}

// processAlive 用 Win32 API 探活——不做 tasklist 文本匹配（本地化脆弱）。
func processAlive(pid int) bool {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)

	var code uint32
	if err := windows.GetExitCodeProcess(h, &code); err != nil {
		return false
	}
	return code == stillActive
}
