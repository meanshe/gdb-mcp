package gdbmi

import (
	"io"
	"strings"
	"testing"
	"time"
)

// fakeGdb 是一个脚本化的假 gdb 进程替身：
// 对每条进来的命令，按脚本给出预置的响应行。
//
// 这让我们能在 Windows 本机（无 gdb）对 MI 客户端的状态机做完整单测——
// 真 gdb 端到端在 dev 主机验收（spec §9.2 分层）。
type fakeGdb struct {
	script map[string][]string // 命令 → 要吐出的行
	lines  chan string         // → client stdout
	in     chan string         // ← client stdin
	gone   chan struct{}       // close 模拟 gdb 进程退出
}

func newFake(script map[string][]string) *fakeGdb {
	return &fakeGdb{
		script: script,
		lines:  make(chan string, 64),
		in:     make(chan string, 16),
		gone:   make(chan struct{}),
	}
}

func (f *fakeGdb) Read(p []byte) (int, error) {
	select {
	case line, ok := <-f.lines:
		if !ok {
			return 0, io.EOF
		}
		return copy(p, line+"\n"), nil
	case <-f.gone:
		return 0, io.EOF
	}
}

func (f *fakeGdb) Write(p []byte) (int, error) {
	cmd := strings.TrimRight(string(p), "\n")
	select {
	case f.in <- cmd:
	default:
	}
	// 向 gone 后的 lines 投递会 panic；用 done 双路 select 兜住。
	send := func(l string) {
		select {
		case f.lines <- l:
		case <-f.gone:
		}
	}
	if resp, ok := f.script[cmd]; ok {
		for _, l := range resp {
			send(l)
		}
	} else {
		send(`^done`)
	}
	return len(p), nil
}

func (f *fakeGdb) Close() error {
	select {
	case <-f.gone:
	default:
		close(f.gone)
	}
	return nil
}

// exit 模拟 gdb 进程死亡（管道 EOF）。
func (f *fakeGdb) exit() {
	select {
	case <-f.gone:
	default:
		close(f.gone)
	}
}

func newClientWithFake(f *fakeGdb) *Client {
	done := make(chan struct{})
	return NewClient(f, f, nil, done)
}

// U5：^running + 后续 *stopped 的两段式完成（gdb 实测核心行为）。
func TestCommandWaitStop(t *testing.T) {
	f := newFake(map[string][]string{
		"-exec-run": {
			`=thread-group-started,id="i1",pid="4242"`,
			`^running`,
			`*stopped,reason="breakpoint-hit",bkptno="1",frame={addr="0x401146",func="main"}`,
		},
	})
	c := newClientWithFake(f)
	defer c.Close()

	res := c.Command("-exec-run", 2*time.Second, 2*time.Second, true)
	if res.TerminalType != "running" {
		t.Fatalf("terminal = %q, want running", res.TerminalType)
	}
	if res.Stopped == nil || res.Stopped["reason"] != "breakpoint-hit" {
		t.Fatalf("stopped = %v, want breakpoint-hit", res.Stopped)
	}
	if res.TimedOut {
		t.Fatal("should not time out")
	}
}

// U6：超时如实返回（不是错误），EOF 不误报。
func TestCommandTimeout(t *testing.T) {
	f := newFake(map[string][]string{"-exec-continue": {`^running`}})
	c := newClientWithFake(f)
	defer c.Close()

	res := c.Command("-exec-continue", 200*time.Millisecond, 300*time.Millisecond, true)
	if !res.TimedOut {
		t.Fatal("expected timed out")
	}
	if res.EOF {
		t.Fatal("gdb still alive; should not report EOF")
	}
}

// U7：^error 终结与 ok 判定。
func TestCommandError(t *testing.T) {
	f := newFake(map[string][]string{
		"-data-read-memory-bytes 0x0 4": {`^error,msg="Cannot access memory at address 0x0"`},
	})
	c := newClientWithFake(f)
	defer c.Close()

	res := c.Command("-data-read-memory-bytes 0x0 4", time.Second, 0, false)
	if res.OK() {
		t.Fatal("error result should not be OK")
	}
	if !strings.Contains(res.Error(), "Cannot access memory") {
		t.Fatalf("error = %q", res.Error())
	}
}

// U8：PollStopped / DrainStop 从队列取异步停止记录。
func TestPollStopped(t *testing.T) {
	f := newFake(map[string][]string{"-exec-continue": {`^running`}})
	c := newClientWithFake(f)
	defer c.Close()

	// continue 不等待停止
	c.Command("-exec-continue", time.Second, 0, false)
	if got := c.PollStopped(); got != nil {
		t.Fatal("no stop yet, poll should return nil")
	}
	// 异步 stopped 到来
	f.lines <- `*stopped,reason="exited-normally"`
	deadline := time.Now().Add(2 * time.Second)
	for {
		if got := c.PollStopped(); got != nil {
			if got["reason"] != "exited-normally" {
				t.Fatalf("reason = %v", got["reason"])
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("stopped never surfaced")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// U9：EOF（gdb 进程退出）路径：读侧管道断 → 下一次命令报 EOF。
func TestEOF(t *testing.T) {
	f := newFake(nil)
	c := newClientWithFake(f)
	defer c.Close()

	// 正常一条命令
	res := c.Command("-gdb-set pagination off", time.Second, 0, false)
	if !res.OK() {
		t.Fatalf("baseline command failed: %+v", res)
	}

	// 模拟进程死亡
	f.exit()
	deadline := time.Now().Add(2 * time.Second)
	for c.Alive() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if c.Alive() {
		t.Fatal("client should notice EOF")
	}
	res = c.Command("-thread-info", 500*time.Millisecond, 0, false)
	if !res.EOF && res.TerminalType != "error" {
		t.Fatalf("expected EOF/error, got %+v", res)
	}
}

// U10：console 与 event 记录在命令应答期间的收集。
func TestConsoleAndEventsCollected(t *testing.T) {
	f := newFake(map[string][]string{
		`-interpreter-exec console "print 1+1"`: {
			`~"$1 = 2\n"`,
			`&"warning text\n"`,
			`=running,id="i1"`,
			`^done`,
		},
	})
	c := newClientWithFake(f)
	defer c.Close()

	res := c.Command(`-interpreter-exec console "print 1+1"`, time.Second, 0, false)
	if !strings.Contains(res.ConsoleText(), "$1 = 2") {
		t.Fatalf("console not captured: %q", res.ConsoleText())
	}
	if len(res.Events) != 1 || res.Events[0].Type != "=running" {
		t.Fatalf("events = %v", res.Events)
	}
}
