package session

import (
	"strings"
	"testing"
)

// U14：会话名与 id 校验边界。
func TestValidateNameAndID(t *testing.T) {
	for _, good := range []string{"a", "app-1", "svc.trace_2", strings.Repeat("x", 64)} {
		if _, err := ValidateName(good); err != nil {
			t.Errorf("ValidateName(%q) should pass: %v", good, err)
		}
	}
	for _, bad := range []string{"_lead", ".lead", "-lead", strings.Repeat("x", 65), "a b", "a/b", ""} {
		if bad == "" {
			// 空串合法（自动生成）
			if _, err := ValidateName(bad); err != nil {
				t.Errorf("empty name should pass")
			}
			continue
		}
		if _, err := ValidateName(bad); err == nil {
			t.Errorf("ValidateName(%q) should fail", bad)
		}
	}

	s := NewStore(nil)
	id1, id2 := s.NewID(), s.NewID()
	if !strings.HasPrefix(id1, "dbg-") || len(id1) != 16 {
		t.Fatalf("id format: %q", id1)
	}
	if id1 == id2 {
		t.Fatal("ids must be unique")
	}
}

// U15：状态门控——各状态 × 动作类别的错误码矩阵。
func TestStateGates(t *testing.T) {
	mk := func(mode string, st State) *Session {
		s := NewSession("dbg-test", "test", Spec{Mode: mode})
		s.state = st
		return s
	}

	// closed → SESSION_CLOSED
	if err := mk("run", StateClosed).ErrIfNotStopped("bt"); err == nil ||
		!strings.Contains(err.Error(), "SESSION_CLOSED") {
		t.Fatalf("closed gate: %v", err)
	}
	// running → GDB_NOT_STOPPED
	if err := mk("run", StateRunning).ErrIfNotStopped("continue"); err == nil ||
		!strings.Contains(err.Error(), "GDB_NOT_STOPPED") {
		t.Fatalf("running gate: %v", err)
	}
	// core + 执行动作 → READ_ONLY_SESSION
	if err := mk("core", StateStopped).ErrIfNotStopped("continue"); err == nil ||
		!strings.Contains(err.Error(), "READ_ONLY_SESSION") {
		t.Fatalf("core gate: %v", err)
	}
	// exited → INFERIOR_EXITED
	one := 1
	s := mk("run", StateExited)
	s.exitCode = &one
	if err := s.ErrIfNotStopped("bt"); err == nil ||
		!strings.Contains(err.Error(), "INFERIOR_EXITED") {
		t.Fatalf("exited gate: %v", err)
	}
	// stopped + run 模式 → 放行
	if err := mk("run", StateStopped).ErrIfNotStopped("bt"); err != nil {
		t.Fatalf("stopped should pass: %v", err)
	}
}

// U16：RecordStop 把 *stopped payload 投影到会话事实。
func TestRecordStop(t *testing.T) {
	s := NewSession("dbg-t", "", Spec{Mode: "run"})
	s.state = StateRunning

	one := 3
	s.RecordStop(map[string]any{"reason": "exited", "exit-code": "0"})
	if s.exitCode == nil || *s.exitCode != 0 {
		t.Fatalf("exit code: %v", s.exitCode)
	}
	if s.state != StateExited {
		t.Fatalf("state: %v", s.state)
	}
	_ = one

	s2 := NewSession("dbg-t2", "", Spec{Mode: "attach"})
	s2.state = StateRunning
	s2.MarkStopped() // running → stopped
	s2.RecordStop(map[string]any{"reason": "signal-received", "signal-name": "SIGSEGV"})
	if s2.signalName != "SIGSEGV" {
		t.Fatalf("signal: %q", s2.signalName)
	}
	if s2.state != StateStopped {
		t.Fatalf("state after signal: %v", s2.state)
	}
}

// U17：gdb 版本解析。
func TestParseGdbVersion(t *testing.T) {
	cases := []struct {
		line           string
		major, minor   int
	}{
		{"GNU gdb (Ubuntu 15.1-1ubuntu1~24.04.1) 15.1", 15, 1},
		{"GNU gdb (Ubuntu 7.11.1-0ubuntu1~16.5) 7.11.1", 7, 11},
		{"GNU gdb (GDB) Red Hat Enterprise Linux 7.6.1-80.el7", 0, 0}, // 无尾部括号版本号 → 解析失败不误杀
		{"GNU gdb (GDB) 12.1", 12, 1},
	}
	for _, tc := range cases {
		v := parseGdbVersion(tc.line)
		if v.major != tc.major || v.minor != tc.minor {
			t.Errorf("parseGdbVersion(%q) = %d.%d, want %d.%d", tc.line, v.major, v.minor, tc.major, tc.minor)
		}
	}
}
