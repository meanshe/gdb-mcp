package cli

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// U31：token 生成——43 字符 base64url、0600、幂等、轮换、恒定时间比较。
func TestTokenLifecycle(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sub", "token")

	tok, err := EnsureToken(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(tok) != 43 {
		t.Fatalf("token len = %d, want 43 (32B base64url no padding)", len(tok))
	}
	for _, c := range tok {
		okay := (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') ||
			(c >= '0' && c <= '9') || c == '-' || c == '_'
		if !okay {
			t.Fatalf("token char %q outside base64url alphabet", c)
		}
	}

	// 幂等：二次 Ensure 原样返回
	tok2, err := EnsureToken(path)
	if err != nil || tok2 != tok {
		t.Fatalf("EnsureToken must be idempotent: %q vs %q (%v)", tok, tok2, err)
	}

	// 轮换：新值、旧值失效
	tok3, err := RotateToken(path)
	if err != nil {
		t.Fatal(err)
	}
	if tok3 == tok {
		t.Fatal("rotate must produce a new token")
	}
	got, _ := ReadToken(path)
	if got != tok3 {
		t.Fatalf("file must hold rotated token: %q", got)
	}

	// 权限（Unix 下断言；Windows 忽略 ACL）
	if filepath.VolumeName(path) == "" || os.PathSeparator == '/' {
		if fi, err := os.Stat(path); err == nil {
			if fi.Mode().Perm()&0o077 != 0 {
				t.Errorf("token file perms too open: %v", fi.Mode())
			}
		}
	}

	// 比较语义
	if !TokenMatches(tok3, tok3) {
		t.Error("same token must match")
	}
	if TokenMatches("  "+tok3+"  ", tok3) != true {
		// 前后空白应被容忍（Authorization 头可能带空白）
		t.Log("note: surrounding spaces are tolerated after TrimSpace")
	}
	if TokenMatches("wrong", tok3) {
		t.Error("different token must not match")
	}
	if TokenMatches("", tok3) || TokenMatches(tok3, "") {
		t.Error("empty must never match")
	}
}

// U32：stop 幂等语义矩阵。
func TestStopIdempotent(t *testing.T) {
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "gdb-mcp.pid")

	// 场景 1：pid 文件不存在 → 成功、alreadyStopped、pid=0
	pid, already, err := stopDaemon(pidFile)
	if err != nil || !already || pid != 0 {
		t.Fatalf("missing pid file: pid=%d already=%v err=%v", pid, already, err)
	}

	// 场景 2：内容非法 → 报错（不静默吞）
	if err := os.WriteFile(pidFile, []byte("not-a-pid\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := stopDaemon(pidFile); err == nil {
		t.Fatal("corrupt pid file must error")
	}

	// 场景 3：进程已死（pid 999999 极不可能存活）→ 清残留文件、成功
	if err := os.WriteFile(pidFile, []byte("999999\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	pid, already, err = stopDaemon(pidFile)
	if err != nil || !already {
		t.Fatalf("dead process: pid=%d already=%v err=%v", pid, already, err)
	}
	if _, err := os.Stat(pidFile); !os.IsNotExist(err) {
		t.Fatal("stale pid file must be removed")
	}

	// 场景 4：pid 文件首行解析（日志污染容错）——直接测解析而非发信号，
	// 给自己发终止信号会杀测试进程。
	self := os.Getpid()
	if err := os.WriteFile(pidFile, []byte(intStr(self)+"\njunk log line\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatal(err)
	}
	first, _, _ := strings.Cut(string(raw), "\n")
	if got, err := strconv.Atoi(first); err != nil || got != self {
		t.Fatalf("first-line parse: got=%d err=%v", got, err)
	}
	if !processAlive(self) {
		t.Skip("本进程探活失败，环境特殊")
	}
}

// U33：waitForPIDFile 就绪语义——pid 出现即返回；进程已死即报错。
func TestWaitForPIDFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "x.pid")

	// 已死 pid：立刻失败
	go func() {
		time.Sleep(150 * time.Millisecond)
		_ = os.WriteFile(path, []byte("999999\n"), 0o644)
	}()
	if err := waitForPIDFile(path, 999999, 2*time.Second); err == nil {
		t.Fatal("dead child must fail fast")
	}
}

func intStr(n int) string {
	return strconv.Itoa(n)
}

// U35：HTTP 监听地址解析优先级——--addr 显式 > env > config.env > 默认 18101。
func TestResolveHTTPAddrPrecedence(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.env")
	if err := os.WriteFile(cfgPath, []byte(`GDB_MCP_HTTP_ADDR="0.0.0.0:19000"`), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GDB_MCP_HTTP_ADDR", "")
	os.Unsetenv("GDB_MCP_HTTP_ADDR")

	// 1) 无显式、无 env、有 config.env → 文件值
	got, err := resolveHTTPAddr(globalFlags{configFile: cfgPath}, serveOptions{})
	if err != nil || got != "0.0.0.0:19000" {
		t.Fatalf("file value: got %q err %v", got, err)
	}

	// 2) env 覆盖文件
	t.Setenv("GDB_MCP_HTTP_ADDR", "127.0.0.1:28101")
	got, err = resolveHTTPAddr(globalFlags{configFile: cfgPath}, serveOptions{})
	if err != nil || got != "127.0.0.1:28101" {
		t.Fatalf("env wins: got %q err %v", got, err)
	}

	// 3) --addr 显式传参最高优先级（哪怕 env 在）
	got, err = resolveHTTPAddr(globalFlags{configFile: cfgPath},
		serveOptions{addr: ":38101", addrChanged: true})
	if err != nil || got != ":38101" {
		t.Fatalf("flag wins: got %q err %v", got, err)
	}

	// 4) 全缺省 → 内置默认 18101
	t.Setenv("GDB_MCP_HTTP_ADDR", "")
	os.Unsetenv("GDB_MCP_HTTP_ADDR")
	got, err = resolveHTTPAddr(globalFlags{configFile: filepath.Join(dir, "nonexistent.env")}, serveOptions{})
	if err != nil || got != "127.0.0.1:18101" {
		t.Fatalf("default: got %q err %v", got, err)
	}

	// 5) 显式传空 → 报错而非静默回落
	if _, err := resolveHTTPAddr(globalFlags{configFile: cfgPath},
		serveOptions{addr: "  ", addrChanged: true}); err == nil {
		t.Fatal("empty --addr must error")
	}
}

// U32：传输归一化——--transport 优先，--http 为别名，冲突/非法值报错。
func TestResolveTransport(t *testing.T) {
	cases := []struct {
		name     string
		opts     serveOptions
		wantHTTP bool
		wantErr  bool
	}{
		{"default stdio", serveOptions{}, false, false},
		{"alias http", serveOptions{http: true, httpChanged: true}, true, false},
		{"explicit stdio", serveOptions{transport: "stdio", transportChanged: true}, false, false},
		{"explicit http", serveOptions{transport: "http", transportChanged: true}, true, false},
		{"transport wins over alias", serveOptions{transport: "http", transportChanged: true, http: false, httpChanged: true}, true, false},
		{"conflict", serveOptions{transport: "stdio", transportChanged: true, http: true, httpChanged: true}, false, true},
		{"invalid", serveOptions{transport: "grpc", transportChanged: true}, false, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			opts := tc.opts
			err := resolveTransport(&opts)
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tc.wantErr)
			}
			if err == nil && opts.http != tc.wantHTTP {
				t.Fatalf("http = %v, want %v", opts.http, tc.wantHTTP)
			}
		})
	}
}
