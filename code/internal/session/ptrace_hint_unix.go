//go:build !windows

package session

import (
	"os"
	"os/exec"
	"strconv"
	"syscall"
)

// detachProcessForGdb 在 Unix 上给 gdb 进程设 Pdeathsig：
// 服务端被 SIGKILL（OOM / kill -9，defer 不执行）时，内核顺手杀掉 gdb，
// 不留孤儿 gdb 挂在 ptrace 上占着 inferior。
func detachProcessForGdb(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Pdeathsig = syscall.SIGKILL
}

// pidExists 用信号 0 探测进程存在性。
func pidExists(pid int) bool {
	proc, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	return proc.Signal(syscall.Signal(0)) == nil
}

// ptraceHint 组装 attach 被拒时的人可操作提示（含实测值，不是泛泛建议）。
func ptraceHint(pid int) string {
	scope := "?"
	if raw, err := os.ReadFile("/proc/sys/kernel/yama/ptrace_scope"); err == nil {
		scope = strconv.Quote(string(trimNL(raw)))
	}
	owner := "?"
	if raw, err := exec.Command("ps", "-o", "user=", "-p", strconv.Itoa(pid)).Output(); err == nil {
		owner = string(trimNL([]byte(spc(raw))))
	}
	self := os.Getenv("USER")
	return "ptrace_scope=" + scope + "，目标进程属主=" + owner + "，服务属主=" + self +
		"。scope=1 时只能 attach 自己派生的进程：临时放开 sysctl kernel.yama.ptrace_scope=0，" +
		"或 gdb_start 传 elevated=true（需 sudoers NOPASSWD）"
}

func trimNL(b []byte) []byte {
	for len(b) > 0 && (b[len(b)-1] == '\n' || b[len(b)-1] == '\r') {
		b = b[:len(b)-1]
	}
	return b
}

func spc(b []byte) string {
	out := string(b)
	for len(out) > 0 && out[0] == ' ' {
		out = out[1:]
	}
	return out
}
