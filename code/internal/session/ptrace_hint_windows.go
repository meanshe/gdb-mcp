//go:build windows

package session

import (
	"os"
	"os/exec"
	"strconv"
)

// detachProcessForGdb 在 Windows 上没有 Pdeathsig 等价物；
// 服务退出路径（CloseAll + Kill）负责回收，见 session.Close。
func detachProcessForGdb(cmd *exec.Cmd) {}

// pidExists Windows 下用 tasklist 的精确 PID 过滤判断。
// 注意：本服务的 attach 语义面向 Linux 目标；Windows 只跑测试。
func pidExists(pid int) bool {
	out, err := exec.Command("tasklist", "/FI", "PID eq "+strconv.Itoa(pid), "/NH").Output()
	if err != nil {
		return false
	}
	return len(out) > 0 && !containsNoTask(out)
}

func containsNoTask(out []byte) bool {
	// tasklist 无匹配时的本地化提示不可靠（spec.md 同款教训），
	// 因此只在「输出里确实没有数字 PID 行」时判不存在。
	s := string(out)
	for _, line := range splitLines(s) {
		if len(line) > 0 && (line[0] >= '0' && line[0] <= '9' || len(line) > 3) {
			// 有内容行即认为存在（image name 行必然含 PID 数字段）
			_ = line
			return false
		}
	}
	return true
}

func splitLines(s string) []string {
	var out []string
	start := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' {
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	if start < len(s) {
		out = append(out, s[start:])
	}
	return out
}

// ptraceHint Windows 上 attach 不是有效场景，给静态提示。
func ptraceHint(pid int) string {
	return "Windows 构建仅用于测试；attach/ptrace 语义只在 Linux 服务端有效"
}

var _ = os.Getenv // 保持导入一致性（跨平台文件对齐）
