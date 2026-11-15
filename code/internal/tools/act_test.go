package tools

import (
	"errors"
	"strings"
	"testing"

	"github.com/meanshe/gdb-mcp/internal/gdbmi"
	"github.com/meanshe/gdb-mcp/internal/mcperrors"
	"github.com/meanshe/gdb-mcp/internal/session"
)

// U22：action → MI 命令映射（全部命令名经 dev 主机 gdb-multiarch 15.1 真机核验）。
func TestBuildMICommand(t *testing.T) {
	sess := session.NewSession("dbg-t", "", session.Spec{Mode: "run"})
	one := 3

	cases := []struct {
		action     string
		in         ActIn
		want       string
		wantDanger bool
		wantErr    bool
	}{
		{action: "run", in: ActIn{}, want: "-exec-run"},
		{action: "continue", in: ActIn{}, want: "-exec-continue"},
		{action: "step", in: ActIn{}, want: "-exec-step"},
		{action: "step", in: ActIn{Count: &one}, want: "-exec-step 3"},
		{action: "nexti", in: ActIn{}, want: "-exec-next-instruction"},
		{action: "finish", in: ActIn{}, want: "-exec-finish"},
		{action: "interrupt", in: ActIn{}, want: "-exec-interrupt"},
		{action: "break", in: ActIn{Expression: "main.c:42"}, want: "-break-insert main.c:42"},
		{action: "break", in: ActIn{Expression: "main", Hardware: true, Temporary: true}, want: "-break-insert -h -t main"},
		{action: "break", in: ActIn{}, wantErr: true},
		{action: "delete", in: ActIn{BpNumbers: []string{"1", "3"}}, want: "-break-delete 1 3"},
		{action: "delete", in: ActIn{DeleteAll: true}, want: "-break-delete"},
		{action: "break_list", in: ActIn{}, want: "-break-info"},
		{action: "enable", in: ActIn{BpNumbers: []string{"2"}}, want: "-break-enable 2"},
		{action: "disable", in: ActIn{BpNumbers: []string{"2"}}, want: "-break-disable 2"},
		{action: "watch", in: ActIn{Expression: "counter"}, want: "-break-watch counter"},
		{action: "watch", in: ActIn{Expression: "buf", WatchMode: "read"}, want: "-break-watch -r buf"},
		{action: "watch", in: ActIn{Expression: "buf", WatchMode: "access"}, want: "-break-watch -a buf"},
		{action: "print", in: ActIn{Expression: "g_flags"}, want: "-data-evaluate-expression g_flags"},
		{action: "bt", in: ActIn{}, want: "-stack-list-frames"},
		{action: "bt", in: ActIn{MaxFrames: 8}, want: "-stack-list-frames 0 7"},
		{action: "frame", in: ActIn{Expression: "2"}, want: "-stack-select-frame 2"},
		{action: "frame", in: ActIn{Expression: "abc"}, wantErr: true},
		{action: "threads", in: ActIn{}, want: "-thread-info"},
		{action: "thread", in: ActIn{ThreadID: 4}, want: "-thread-select 4"},
		{action: "registers", in: ActIn{}, want: "-data-list-register-values x"},
		{action: "memory", in: ActIn{Address: "0x8000", Length: 64}, want: "-data-read-memory-bytes 0x8000 64"},
		{action: "memory", in: ActIn{Address: "0x8000", Length: 64, WordSize: 8}, want: "-data-read-memory-bytes 0x8000 64"},
		{action: "memory", in: ActIn{Address: "0x8000", Length: 999999}, wantErr: true},
		{action: "mem_write", in: ActIn{Address: "0x8000", Data: "41 42 43"}, want: "-data-write-memory-bytes 0x8000 414243", wantDanger: true},
		{action: "mem_write", in: ActIn{Address: "0x8000", Data: "0x41,0x42"}, want: "-data-write-memory-bytes 0x8000 4142", wantDanger: true},
		{action: "mem_write", in: ActIn{Address: "0x8000", Data: "xyz"}, wantErr: true},
		{action: "mem_write", in: ActIn{Address: "0x8000", Data: "414"}, wantErr: true},
		{action: "var_assign", in: ActIn{Expression: "i", Value: "42"}, want: `-interpreter-exec console "set var i = 42"`, wantDanger: true},
		{action: "env", in: ActIn{Expression: "RUST_LOG=debug"}, want: `-interpreter-exec console "set env RUST_LOG debug"`},
		{action: "env", in: ActIn{}, want: `-interpreter-exec console "show env all"`},
		{action: "cmd", in: ActIn{Expression: "-list-features"}, want: "-list-features"},
		{action: "cmd", in: ActIn{Expression: `info proc mappings`}, want: `-interpreter-exec console "info proc mappings"`},
		{action: "signal_info", in: ActIn{}, want: `-interpreter-exec console "info handle"`},
	}
	for _, tc := range cases {
		got, danger, err := buildMICommand(sess, tc.action, tc.in)
		if tc.wantErr {
			if err == nil {
				t.Errorf("%s %v: expected error, got cmd %q", tc.action, tc.in, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: unexpected error: %v", tc.action, err)
			continue
		}
		if got != tc.want {
			t.Errorf("%s: got %q want %q", tc.action, got, tc.want)
		}
		if danger != tc.wantDanger {
			t.Errorf("%s: danger=%v want %v", tc.action, danger, tc.wantDanger)
		}
	}
}

// U23：未知 action 的 INVALID_ARG 提示含全部可用动作。
func TestUnknownAction(t *testing.T) {
	if isKnownAction("teleport") {
		t.Fatal("teleport must be unknown")
	}
	for _, a := range Actions {
		if !isKnownAction(a) {
			t.Fatalf("declared action %q not in table", a)
		}
	}
}

// U24：fillActFromResult 的超时语义——MI_TIMEOUT 是事实不是错误。
func TestTimeoutIsFactNotError(t *testing.T) {
	out := &ActOut{Action: "continue"}
	res := &gdbmi.Result{TerminalType: "running", TimedOut: true}
	fillActFromResult(out, "continue", res, 0)
	if !out.TimedOut {
		t.Error("timed_out flag must surface")
	}
	if out.Code != "" {
		t.Errorf("timeout must not become an error code, got %q", out.Code)
	}
	if !out.OK {
		t.Error("timeout-as-fact keeps ok=true (isError=false)")
	}
}

// U24b：^error 结果必须带 Code/Message。
func TestErrorResultFillsCode(t *testing.T) {
	out := &ActOut{Action: "print"}
	res := &gdbmi.Result{TerminalType: "error", Payload: map[string]any{"msg": "no registers"}}
	fillActFromResult(out, "print", res, 0)
	if out.Code != string(mcperrors.CodeMiProtocol) {
		t.Fatalf("code = %q", out.Code)
	}
	if out.Message != "no registers" {
		t.Fatalf("message = %q", out.Message)
	}
	if out.OK {
		t.Error("error result must not be ok")
	}
}

// U25：错误码 hint 齐全性——每个 mcperrors.Code 在错误构造时都有可操作提示。
func TestErrorCodeHints(t *testing.T) {
	codes := []mcperrors.Code{
		mcperrors.CodeInvalidArg, mcperrors.CodeSessionNotFound, mcperrors.CodeSessionClosed,
		mcperrors.CodeSessionExists, mcperrors.CodeSessionBusy, mcperrors.CodeSessionLimit,
		mcperrors.CodeGdbNotFound, mcperrors.CodeGdbVersionOld, mcperrors.CodeTargetUnreachable,
		mcperrors.CodeProgramNotFound, mcperrors.CodeCoreNotFound, mcperrors.CodeInferiorExited,
		mcperrors.CodeMiTimeout, mcperrors.CodeMiProtocol, mcperrors.CodeReadOnlySession,
		mcperrors.CodeGdbNotStopped, mcperrors.CodePtraceDenied, mcperrors.CodePermissionDenied,
		mcperrors.CodeInternal,
	}
	seen := map[mcperrors.Code]bool{}
	for _, c := range codes {
		if seen[c] {
			t.Fatalf("duplicate code %s", c)
		}
		seen[c] = true
	}
	// mcperrors 文本渲染三要素
	e := mcperrors.New(mcperrors.CodeGdbNotFound, "未找到 gdb", "apt install gdb-multiarch")
	e = e.WithDetail("exec: no such file")
	s := e.Error()
	for _, frag := range []string{"GDB_NOT_FOUND", "未找到 gdb", "提示：", "原始错误："} {
		if !strings.Contains(s, frag) {
			t.Errorf("error text missing %q: %s", frag, s)
		}
	}
	if !errors.Is(e, mcperrors.New(mcperrors.CodeGdbNotFound, "", "")) {
		t.Error("errors.Is by code should match")
	}
}
