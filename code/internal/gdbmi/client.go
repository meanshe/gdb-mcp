package gdbmi

import (
	"bufio"
	"errors"
	"io"
	"sync"
	"time"
)

// ErrGdbGone 表示 gdb 进程已退出（管道 EOF）。
var ErrGdbGone = errors.New("gdb process is no longer running")

// Client 驱动一个 gdb 进程的 MI 流。
//
// 输入输出抽象为 io 流而非 exec.Cmd：会话层负责起进程，本层只管协议。
// 这也是测试策略的基础——单测用内存管道喂真实 gdb 输出的 transcript。
//
// 并发契约：mi2 无 token，命令必须串行。Send 内部用 cmdMu 保证
// 一次只有一条命令在等终结记录；上层（session）另有 per-session 互斥。
type Client struct {
	in  io.WriteCloser // → gdb stdin
	out *bufio.Reader  // ← gdb stdout

	cmdMu    sync.Mutex // 串行化 command()
	condMu   sync.Mutex
	cond     *sync.Cond // 行到达通知（对齐参考工程 threading.Condition）
	pending  []string
	eof      bool
	closed   bool
	exitCh   chan struct{} // reader 退出即 close

	consoleLog []string // 最近 console 输出环形缓冲
	stderrTail []string // gdb 自身 stderr 尾部（诊断用）

	consoleMu     sync.Mutex
	stderrTailMu  sync.Mutex
}

// NewClient 绑定 gdb 进程的三条流并启动读循环。
//
// stderr 由本层排空（防止 gdb 阻塞在管道写上），只留尾部 40 行做取证。
// done 通道由会话层在进程 Wait 完成后 close，用于死亡探测。
func NewClient(stdin io.WriteCloser, stdout io.Reader, stderr io.Reader, done <-chan struct{}) *Client {
	c := &Client{
		in:     stdin,
		out:    bufio.NewReader(stdout),
		exitCh: make(chan struct{}),
	}
	c.cond = sync.NewCond(&c.condMu)
	go c.readLoop()
	if stderr != nil {
		go c.readStderr(stderr)
	}
	return c
}

// readLoop 把 stdout 逐行搬运进 pending 队列。
func (c *Client) readLoop() {
	defer close(c.exitCh)
	for {
		line, err := c.out.ReadString('\n')
		if len(line) > 0 {
			trimmed := line
			for len(trimmed) > 0 && (trimmed[len(trimmed)-1] == '\n' || trimmed[len(trimmed)-1] == '\r') {
				trimmed = trimmed[:len(trimmed)-1]
			}
			if trimmed != "" {
				c.condMu.Lock()
				c.pending = append(c.pending, trimmed)
				c.cond.Broadcast()
				c.condMu.Unlock()
			}
		}
		if err != nil {
			c.condMu.Lock()
			c.eof = true
			c.cond.Broadcast()
			c.condMu.Unlock()
			return
		}
	}
}

// readStderr 排空 gdb 自身 stderr，只保留尾部 40 行。
func (c *Client) readStderr(r io.Reader) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		line := sc.Text()
		if line == "" {
			continue
		}
		c.stderrTailMu.Lock()
		c.stderrTail = append(c.stderrTail, line)
		if len(c.stderrTail) > 40 {
			c.stderrTail = c.stderrTail[len(c.stderrTail)-40:]
		}
		c.stderrTailMu.Unlock()
	}
}

// pop 取一行待处理输出；deadline 到期返回 ("", false)。
func (c *Client) pop(deadline time.Time) (string, bool) {
	c.condMu.Lock()
	defer c.condMu.Unlock()
	for {
		if len(c.pending) > 0 {
			line := c.pending[0]
			c.pending = c.pending[1:]
			return line, true
		}
		if c.eof || c.closed {
			return "", false
		}
		remain := time.Until(deadline)
		if remain <= 0 {
			return "", false
		}
		wait := remain
		if wait > 500*time.Millisecond {
			wait = 500 * time.Millisecond
		}
		// 带超时的 cond 等待：用临时 timer 唤醒
		done := make(chan struct{})
		go func(d time.Duration) {
			t := time.NewTimer(d)
			defer t.Stop()
			select {
			case <-t.C:
				c.condMu.Lock()
				c.cond.Broadcast()
				c.condMu.Unlock()
			case <-done:
			}
		}(wait)
		c.cond.Wait()
		close(done)
	}
}

// Alive 报告 gdb 流是否还能收数据。
func (c *Client) Alive() bool {
	c.condMu.Lock()
	defer c.condMu.Unlock()
	return !c.eof && !c.closed
}

// GDBExited 报告 gdb 进程是否已被会话层确认退出。
func (c *Client) GDBExited() bool {
	select {
	case <-c.exitCh:
		return true
	default:
		return false
	}
}

// Send 写一条原始命令行给 gdb。
func (c *Client) Send(command string) error {
	if c.in == nil {
		return ErrGdbGone
	}
	_, err := c.in.Write([]byte(command + "\n"))
	if err != nil {
		return err
	}
	return nil
}

// Command 发送一条 MI 命令并收齐应答。
//
// timeout 控制「等到终结记录」的时长；waitStop 为 true 时继续等
// `*stopped`（exec-run/-continue/-step 的真实完成信号）。
// stopTimeout 单独控制等 stopped 的时长（0 = 复用 timeout）。
func (c *Client) Command(command string, timeout, stopTimeout time.Duration, waitStop bool) *Result {
	c.cmdMu.Lock()
	defer c.cmdMu.Unlock()
	return c.commandLocked(command, timeout, stopTimeout, waitStop)
}

// commandLocked 是 Command 的无锁体；drainStopLocked 等内部复用。
func (c *Client) commandLocked(command string, timeout, stopTimeout time.Duration, waitStop bool) *Result {
	res := &Result{}
	if err := c.Send(command); err != nil {
		res.EOF = true
		res.TerminalType = "error"
		res.Payload = map[string]any{"msg": "gdb 不再接受命令: " + err.Error()}
		return res
	}
	deadline := time.Now().Add(timeout)
	for {
		line, ok := c.pop(deadline)
		if !ok {
			res.TimedOut = true
			res.EOF = !c.Alive()
			return res
		}
		rec := ParseRecord(line)
		switch rec.Kind {
		case "terminal":
			res.TerminalType = rec.Type
			res.Payload = rec.Payload
			res.Raw = rec.Raw
			goto afterTerminal
		case "console":
			if t, ok := rec.Payload["text"].(string); ok {
				res.Console = append(res.Console, t)
				c.appendConsole(t)
			}
		case "event":
			res.Events = append(res.Events, rec)
			if rec.Type == "*stopped" {
				res.Stopped = rec.Payload
			}
		default:
			res.Console = append(res.Console, rec.Raw+"\n")
		}
	}
afterTerminal:
	// ^running 只是「已受理」；真实停在后面的 *stopped。
	// 注意：某些动作（-break-insert）先出 ^done、*stopped 不再出现；
	// 只有 waitStop 的命令才继续等，且先捡一下队列里已到的 stopped。
	if waitStop && res.Stopped == nil && (res.TerminalType == "running" || res.TerminalType == "done") {
		collect := stopTimeout
		if collect <= 0 {
			collect = timeout
		}
		stopDeadline := time.Now().Add(collect)
		for {
			line, ok := c.pop(stopDeadline)
			if !ok {
				res.TimedOut = true
				return res
			}
			rec := ParseRecord(line)
			switch rec.Kind {
			case "console":
				if t, ok := rec.Payload["text"].(string); ok {
					res.Console = append(res.Console, t)
					c.appendConsole(t)
				}
			case "event":
				res.Events = append(res.Events, rec)
				if rec.Type == "*stopped" {
					res.Stopped = rec.Payload
					return res
				}
			case "terminal":
				// 运行期间又冒出一条终结记录（异常场景）：记下继续等
				res.Events = append(res.Events, rec)
			}
		}
	}
	return res
}

// DrainStop 在无命令在途时收一条 `*stopped`。
//
// 用于 wait=false 的异步流：run/continue 受理后立即返回，
// 之后由 poll 动作调用本方法收取停止事实。timeout<=0 时只查队列。
func (c *Client) DrainStop(timeout time.Duration) map[string]any {
	c.cmdMu.Lock()
	defer c.cmdMu.Unlock()
	return c.drainStopLocked(timeout)
}

// drainStopLocked 是 DrainStop 的无锁体；供 Command 复合流程内部调用，
// 避免非重入的 cmdMu 自死锁。
func (c *Client) drainStopLocked(timeout time.Duration) map[string]any {
	// 队列里直接扫
	c.condMu.Lock()
	for i, line := range c.pending {
		if len(line) > 0 && line[0] == '*' {
			rec := ParseRecord(line)
			if rec.Type == "*stopped" {
				c.pending = append(c.pending[:i:i], c.pending[i+1:]...)
				c.condMu.Unlock()
				return rec.Payload
			}
		}
	}
	c.condMu.Unlock()
	if timeout <= 0 {
		return nil
	}
	deadline := time.Now().Add(timeout)
	for {
		line, ok := c.pop(deadline)
		if !ok {
			return nil
		}
		rec := ParseRecord(line)
		if rec.Kind == "event" {
			if rec.Type == "*stopped" {
				return rec.Payload
			}
			// 其它异步事件留在 consoleLog 语义之外：直接丢弃计数，
			// 下一次 command 的应答窗口会重新收流。
		}
	}
}

// PollStopped 非阻塞收取待决 `*stopped`。
func (c *Client) PollStopped() map[string]any { return c.DrainStop(0) }

// ConsoleLog 返回 console 环形缓冲内容（inferior 程序输出取证）。
func (c *Client) ConsoleLog(maxLines int) []string {
	c.consoleMu.Lock()
	defer c.consoleMu.Unlock()
	if len(c.consoleLog) <= maxLines {
		out := make([]string, len(c.consoleLog))
		copy(out, c.consoleLog)
		return out
	}
	out := make([]string, maxLines)
	copy(out, c.consoleLog[len(c.consoleLog)-maxLines:])
	return out
}

func (c *Client) appendConsole(text string) {
	c.consoleMu.Lock()
	c.consoleLog = append(c.consoleLog, text)
	if len(c.consoleLog) > 500 {
		c.consoleLog = c.consoleLog[len(c.consoleLog)-500:]
	}
	c.consoleMu.Unlock()
}

// StderrText 返回 gdb 自身 stderr 的尾部。
func (c *Client) StderrText() string {
	c.stderrTailMu.Lock()
	defer c.stderrTailMu.Unlock()
	out := ""
	for i, l := range c.stderrTail {
		if i > 0 {
			out += "\n"
		}
		out += l
	}
	return out
}

// Close 结束读循环（进程由会话层负责终止）。
func (c *Client) Close() {
	c.condMu.Lock()
	c.closed = true
	c.cond.Broadcast()
	c.condMu.Unlock()
	_ = c.in.Close()
}
