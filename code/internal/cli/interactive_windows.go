//go:build windows

package cli

import (
	"os"

	"golang.org/x/sys/windows"
)

// isInteractive 判定是否由人直接运行（双击 exe 或终端交互），
// 而非 MCP 客户端以管道拉起。
//
// Windows 双击时 stdin 为 NUL（FILE_TYPE_CHAR）或无句柄；
// MCP 客户端 StdioTransport 用匿名管道，stdin 为 FILE_TYPE_PIPE。
// 前者走 HTTP 常驻，后者走 stdio。
func isInteractive() bool {
	fd := windows.Handle(os.Stdin.Fd())
	t, err := windows.GetFileType(fd)
	if err != nil {
		return true // 无 stdin 句柄：视为双击
	}
	return t != windows.FILE_TYPE_PIPE
}
