package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// withCleanEnv 清掉测试窗口内所有 GDB_MCP_* 环境变量（用 t.Setenv 登记，
// 测试结束自动恢复），保证默认值断言不受开发机环境影响。
func withCleanEnv(t *testing.T) {
	t.Helper()
	for _, kv := range os.Environ() {
		if k, _, ok := strings.Cut(kv, "="); ok && strings.HasPrefix(k, "GDB_MCP_") {
			t.Setenv(k, "")
			os.Unsetenv(k)
		}
	}
}

// U18：默认值。
func TestDefaults(t *testing.T) {
	withCleanEnv(t)
	c, err := Load("/nonexistent/config.env")
	if err != nil {
		t.Fatal(err)
	}
	if c.MaxSessions != 4 {
		t.Errorf("MaxSessions = %d", c.MaxSessions)
	}
	if c.SessionTTL != 1800*time.Second {
		t.Errorf("SessionTTL = %v", c.SessionTTL)
	}
	if len(c.GdbCandidates) != 3 || c.GdbCandidates[0] != "gdb-multiarch" {
		t.Errorf("GdbCandidates = %v", c.GdbCandidates)
	}
	if c.MinGdbMajor != 7 || c.MinGdbMinor != 11 {
		t.Errorf("min gdb = %d.%d", c.MinGdbMajor, c.MinGdbMinor)
	}
	if c.PathMap != "" {
		t.Errorf("PathMap default must be empty (environment-agnostic), got %q", c.PathMap)
	}
	if c.HTTPAddr != "127.0.0.1:18101" {
		t.Errorf("HTTPAddr default = %q, want 127.0.0.1:18101", c.HTTPAddr)
	}
}

// U19：env > config.env > 默认。
func TestPrecedence(t *testing.T) {
	withCleanEnv(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "config.env")
	content := `
GDB_MCP_MAX_SESSIONS=9
GDB_MCP_LOG_LEVEL="warn"
GDB_MCP_HTTP_ADDR="0.0.0.0:19000"
# comment
export GDB_MCP_ACTION_TIMEOUT_S=42
`
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if c.MaxSessions != 9 || c.LogLevel != "warn" || c.ActionTimeout != 42*time.Second {
		t.Fatalf("file values: %+v", c.Redact())
	}
	if c.HTTPAddr != "0.0.0.0:19000" {
		t.Fatalf("HTTPAddr from file = %q", c.HTTPAddr)
	}

	t.Setenv("GDB_MCP_MAX_SESSIONS", "2")
	t.Setenv("GDB_MCP_HTTP_ADDR", "127.0.0.1:28101")
	c, err = Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if c.MaxSessions != 2 {
		t.Fatalf("env must win: %d", c.MaxSessions)
	}
	if c.HTTPAddr != "127.0.0.1:28101" {
		t.Fatalf("env HTTPAddr must win: %q", c.HTTPAddr)
	}
}

// U20：非法整数值报错而非静默。
func TestBadInteger(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.env")
	_ = os.WriteFile(path, []byte(`GDB_MCP_MAX_SESSIONS=lots`), 0o644)
	if _, err := Load(path); err == nil {
		t.Fatal("expected parse error")
	}
}

// U21：Redact 不含敏感值（本配置无凭据，断言键集合稳定）。
func TestRedactShape(t *testing.T) {
	c, _ := Load("/nonexistent")
	m := c.Redact()
	if _, ok := m["log_level"]; !ok {
		t.Fatal("redact missing log_level")
	}
	if len(m) == 0 {
		t.Fatal("redact empty")
	}
}
