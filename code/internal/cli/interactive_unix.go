//go:build !windows

package cli

import "os"

// isInteractive 判定是否由人直接运行（终端交互），而非 MCP 客户端以管道拉起。
// 终端是字符设备；管道/重定向文件不是。
func isInteractive() bool {
	fi, err := os.Stdin.Stat()
	if err != nil {
		return true
	}
	return fi.Mode()&os.ModeCharDevice != 0
}
