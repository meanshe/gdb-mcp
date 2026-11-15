package tools

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/meanshe/gdb-mcp/internal/gdbmi"
	"github.com/meanshe/gdb-mcp/internal/mcperrors"
	"github.com/meanshe/gdb-mcp/internal/session"
)

func init() { ActHandler = Act }

// Actions 是 gdb_act 支持的全部动作（framework 描述与校验共用一份事实源）。
var Actions = []string{
	// 执行控制
	"run", "continue", "step", "next", "finish", "stepi", "nexti", "interrupt", "poll",
	// 断点管理
	"break", "delete", "break_list", "enable", "disable", "watch",
	// 查询
	"print", "bt", "frame", "threads", "thread", "registers", "memory", "env", "cmd", "output", "signal_info",
	// 写入（高危）
	"mem_write", "var_assign",
}

// execActions 是「发送后进入 running、真实完成信号是后续 *stopped」的动作集合。
var execActions = map[string]bool{
	"run": true, "continue": true, "step": true, "next": true,
	"finish": true, "stepi": true, "nexti": true,
}

// needStopped 是要求会话处于 stopped 才可执行的动作。
var needStopped = map[string]bool{
	"run": true, "continue": true, "step": true, "next": true, "finish": true,
	"stepi": true, "nexti": true, "interrupt": true,
	"break": true, "delete": true, "break_list": true, "enable": true, "disable": true,
	"watch": true, "print": true, "bt": true, "frame": true, "registers": true,
	"memory": true, "mem_write": true, "var_assign": true, "env": true, "signal_info": true,
}

// Act 在既有会话上执行一个调试动作，返回原始事实。
func Act(ctx context.Context, rt *Runtime, in ActIn) (ActOut, error) {
	out := ActOut{Session: in.Session, Action: in.Action}

	sess := rt.Store.Resolve(in.Session)
	if sess == nil {
		return failAct(out, mcperrors.New(mcperrors.CodeSessionNotFound,
			"会话不存在: "+in.Session, "用 gdb_list 查看现存会话"))
	}
	out.Session = sess.ID

	action := strings.TrimSpace(in.Action)
	if !isKnownAction(action) {
		return failAct(out, mcperrors.New(mcperrors.CodeInvalidArg,
			"未知的 action: "+action, "可用: "+strings.Join(Actions, " / ")))
	}
	if in.TimeoutS < 0 {
		return failAct(out, mcperrors.New(mcperrors.CodeInvalidArg, "timeout_s 不能为负", ""))
	}

	// 前置状态门：needStopped 的动作要求 stopped；
	// poll/output/threads/cmd/break_list 不拦（异步与取证通道，
	// closed/dead 由 DoMI 的 ErrIfGone 兜底）。
	if needStopped[action] {
		if err := sess.ErrIfNotStopped(action); err != nil {
			return failAct(out, err)
		}
	}

	timeout := rt.Config.ActionTimeout
	if in.TimeoutS > 0 {
		timeout = time.Duration(in.TimeoutS) * time.Second
	}
	wait := in.Wait == nil || *in.Wait

	// ---- 特殊动作：不映射为单条 MI 命令的 ----
	switch action {
	case "poll":
		var stop map[string]any
		if in.TimeoutS > 0 {
			stop = sess.DrainStop(timeout)
		} else {
			stop = sess.DrainStop(0)
		}
		out.OK = true
		out.State = string(sess.State())
		out.Stopped = stop
		if stop == nil {
			out.Hint = "当前没有待决的 *stopped 记录；目标可能仍在运行，稍后重试 poll"
		}
		return out, nil

	case "output":
		lines := sess.ConsoleLog(200)
		out.OK = true
		out.State = string(sess.State())
		out.Output = lines
		return out, nil
	}

	// memory 的 word_size 缺省归一（buildMICommand 值传递，需在主流程设默认，
	// 让 fillActFromResult 拿到一致的分组宽度）。
	if action == "memory" && in.WordSize == 0 {
		in.WordSize = 4
	}

	// ---- remote 会话的 run → continue 翻译（实测事实：target remote 下 run 非法）----
	translated := ""
	miCmd, danger, err := buildMICommand(sess, action, in)
	if err != nil {
		return failAct(out, err)
	}
	if action == "run" && sess.Describe().Mode == "remote" {
		miCmd = "-exec-continue"
		translated = "run→continue（remote 会话的程序已由 gdbserver 启动，停在入口）"
	}
	out.Translated = translated
	out.Dangerous = danger

	res, err := sess.DoMI(ctx, miCmd, timeout, rt.Config.StopTimeout,
		execActions[action] && wait)
	if err != nil {
		return failAct(out, err)
	}

	fillActFromResult(&out, action, res, in.WordSize)
	out.State = string(sess.State())

	// frame 是合成动作：select 成功后紧跟 -stack-info-frame 回报落点
	if action == "frame" && res.OK() {
		if res2, err := sess.DoMI(ctx, "-stack-info-frame", timeout, 0, false); err == nil {
			if fi, ok := res2.Payload["frame"].(map[string]any); ok {
				if out.Payload == nil {
					out.Payload = map[string]any{}
				}
				out.Payload["frame"] = fi
			}
		}
	}

	// break_list：gdb 15 的 -break-info 若不可用（<7.12 的旧版），回落 console
	if action == "break_list" && res.TerminalType == "error" &&
		strings.Contains(res.Error(), "Undefined") {
		res2, _ := sess.DoMI(ctx, `-interpreter-exec console "info breakpoints"`, timeout, 0, false)
		fillActFromResult(&out, action, res2, in.WordSize)
		out.State = string(sess.State())
	}
	return out, nil
}

// buildMICommand 把 (action, 参数) 映射为一条 gdb 命令。
//
// 命令名全部经真机核验（gdb-multiarch 15.1）：
//   - 无 `-starti`/`-thread-apply` 这类 MI 命令（console `starti` 存在）；
//   - `-break-watch` 支持 -r/-a；`-break-insert` 支持 -h/-t/-f。
func buildMICommand(sess *session.Session, action string, in ActIn) (string, bool, error) {
	expr := strings.TrimSpace(in.Expression)
	mi := func(s string) (string, bool, error) { return s, false, nil }

	switch action {
	case "run":
		return mi("-exec-run")
	case "continue":
		return mi("-exec-continue")
	case "step":
		return mi(execRepeat("-exec-step", in.Count))
	case "next":
		return mi(execRepeat("-exec-next", in.Count))
	case "finish":
		return mi("-exec-finish")
	case "stepi":
		return mi(execRepeat("-exec-step-instruction", in.Count))
	case "nexti":
		return mi(execRepeat("-exec-next-instruction", in.Count))
	case "interrupt":
		// 实测事实（参考工程）：对卡在 futex 的目标 interrupt 可能不返回。
		// 这里仍发送；超时由 Result.TimedOut 如实呈现 + hint 指引 attach 排查流。
		return mi("-exec-interrupt")

	case "break":
		if expr == "" {
			return "", false, mcperrors.New(mcperrors.CodeInvalidArg, "break 需要 expression（函数名 / file:line / *地址）", "")
		}
		flags := ""
		if in.Hardware {
			flags += " -h"
		}
		if in.Temporary {
			flags += " -t"
		}
		return mi("-break-insert" + flags + " " + expr)

	case "delete":
		if len(in.BpNumbers) == 0 && !in.DeleteAll {
			return "", false, mcperrors.New(mcperrors.CodeInvalidArg,
				"delete 需要 bp_numbers 或 delete_all=true", "")
		}
		if in.DeleteAll {
			return mi("-break-delete")
		}
		return mi("-break-delete " + strings.Join(in.BpNumbers, " "))

	case "break_list":
		// gdb 15: -break-info（-break-list 已移除）；7.11: -break-list。
		// 先发 -break-info，失败时 Act 主流程回落 console。
		return mi("-break-info")

	case "enable", "disable":
		if len(in.BpNumbers) == 0 {
			return "", false, mcperrors.New(mcperrors.CodeInvalidArg, action+" 需要 bp_numbers", "")
		}
		cmd := "-break-enable "
		if action == "disable" {
			cmd = "-break-disable "
		}
		return mi(cmd + strings.Join(in.BpNumbers, " "))

	case "watch":
		if expr == "" {
			return "", false, mcperrors.New(mcperrors.CodeInvalidArg, "watch 需要 expression（变量表达式）", "")
		}
		flag := ""
		switch in.WatchMode {
		case "", "write":
		case "read":
			flag = " -r"
		case "access":
			flag = " -a"
		default:
			return "", false, mcperrors.New(mcperrors.CodeInvalidArg,
				"watch_mode 非法: "+in.WatchMode, "可用: write / read / access")
		}
		return mi("-break-watch" + flag + " " + expr)

	case "print":
		if expr == "" {
			return "", false, mcperrors.New(mcperrors.CodeInvalidArg, "print 需要 expression", "")
		}
		// 实测事实（参考工程）：getenv("X") 这类调用需显式返回类型——
		// 原样把用户表达式交给 -data-evaluate-expression，失败时 hint 提示。
		return mi("-data-evaluate-expression " + expr)

	case "bt":
		if in.MaxFrames > 0 {
			return mi("-stack-list-frames 0 " + strconv.Itoa(in.MaxFrames-1))
		}
		return mi("-stack-list-frames")

	case "frame":
		if expr == "" {
			return "", false, mcperrors.New(mcperrors.CodeInvalidArg, "frame 需要 expression（帧号）", "")
		}
		if _, err := strconv.Atoi(expr); err != nil {
			return "", false, mcperrors.New(mcperrors.CodeInvalidArg, "frame 的 expression 必须是帧号", "")
		}
		// 选帧 + 回报当前帧，两条合成一次动作
		return mi("-stack-select-frame " + expr)

	case "threads":
		return mi("-thread-info")

	case "thread":
		if in.ThreadID <= 0 {
			return "", false, mcperrors.New(mcperrors.CodeInvalidArg, "thread 需要正整数 thread_id", "")
		}
		return mi("-thread-select " + strconv.Itoa(in.ThreadID))

	case "registers":
		return mi("-data-list-register-values x")

	case "memory":
		if in.Address == "" {
			return "", false, mcperrors.New(mcperrors.CodeInvalidArg, "memory 需要 address", "")
		}
		n := in.Length
		if n <= 0 || n > 4096 {
			return "", false, mcperrors.New(mcperrors.CodeInvalidArg,
				"memory 的 length 须在 1-4096", "")
		}
		ws := in.WordSize
		if ws == 0 {
			ws = 4
		}
		switch ws {
		case 1, 2, 4, 8:
			in.WordSize = ws
		default:
			return "", false, mcperrors.New(mcperrors.CodeInvalidArg,
				"word_size 须为 1/2/4/8", "")
		}
		// 实测事实（gdb 15.1 探测）：该命令唯一选项是 -o（字节偏移，会把读
		// 起点整体推后——不是显示宽度！），无 -W/-l。因此发送最朴素形态
		// （gdb 7.11 同样支持），word_size 的「按字分组显示」在结果侧渲染。
		return mi("-data-read-memory-bytes " + in.Address + " " + strconv.Itoa(n))

	case "mem_write":
		if in.Address == "" || strings.TrimSpace(in.Data) == "" {
			return "", false, mcperrors.New(mcperrors.CodeInvalidArg,
				"mem_write 需要 address 与 data（十六进制字节串）", "")
		}
		hexStr, err := normalizeHex(in.Data)
		if err != nil {
			return "", false, err
		}
		if len(hexStr)/2 > 1024 {
			return "", false, mcperrors.New(mcperrors.CodeInvalidArg, "mem_write 单次上限 1024 字节", "")
		}
		return "-data-write-memory-bytes " + in.Address + " " + hexStr, true, nil

	case "var_assign":
		if expr == "" || strings.TrimSpace(in.Value) == "" {
			return "", false, mcperrors.New(mcperrors.CodeInvalidArg,
				"var_assign 需要 expression（变量）与 value（右值）", "")
		}
		// console `set var` 比 varobj 三步（create/assign/delete）稳：
		// 不引入 varobj 生命周期状态，对局部变量作用域语义与人工调试一致。
		return (`-interpreter-exec console "set var ` +
			strings.NewReplacer(`"`, `\"`, `\`, `\\`).Replace(expr) + ` = ` +
			strings.NewReplacer(`"`, `\"`, `\`, `\\`).Replace(in.Value) + `"`), true, nil

	case "env":
		if expr == "" {
			return mi(`-interpreter-exec console "show env all"`)
		}
		if name, val, ok := strings.Cut(expr, "="); ok {
			return mi(`-interpreter-exec console "set env ` + strings.TrimSpace(name) + ` ` + strings.TrimSpace(val) + `"`)
		}
		return mi(`-interpreter-exec console "show env ` + expr + `"`)

	case "signal_info":
		if expr == "" {
			return mi(`-interpreter-exec console "info handle"`)
		}
		return mi(`-interpreter-exec console "info handle ` + expr + `"`)

	case "cmd":
		if expr == "" {
			return "", false, mcperrors.New(mcperrors.CodeInvalidArg, "cmd 需要 expression（原始命令）", "")
		}
		if strings.HasPrefix(expr, "-") {
			return mi(expr) // 原样 MI 命令（逃生舱不加解释）
		}
		esc := gdbmi.EscapeConsole(expr)
		return mi(`-interpreter-exec console "` + esc + `"`)
	}
	return "", false, mcperrors.New(mcperrors.CodeInvalidArg, "未映射的 action: "+action, "")
}

func execRepeat(cmd string, count *int) string {
	if count != nil && *count > 1 {
		return cmd + " " + strconv.Itoa(*count)
	}
	return cmd
}

// normalizeHex 把 "41 42 43" / "0x41,0x42" / "4142 43" 统一成 gdb 要的连续 hex 串。
func normalizeHex(s string) (string, error) {
	r := strings.NewReplacer(" ", "", ",", "", "0x", "", "0X", "", "\n", "", "\t", "")
	hexed := strings.ToLower(r.Replace(s))
	for i := 0; i < len(hexed); i++ {
		c := hexed[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return "", mcperrors.New(mcperrors.CodeInvalidArg,
				"data 含非法字符（只允许十六进制与分隔符）: "+s, "")
		}
	}
	if len(hexed)%2 != 0 {
		return "", mcperrors.New(mcperrors.CodeInvalidArg, "data 十六进制长度须为偶数: "+s, "")
	}
	if hexed == "" {
		return "", mcperrors.New(mcperrors.CodeInvalidArg, "data 为空", "")
	}
	return hexed, nil
}

// fillActFromResult 把 MI 结果投影到 ActOutput 的结构化字段。
//
// 设计：payload 全量保留（工具层只回事实）；常用形状另给便捷字段。
func fillActFromResult(out *ActOut, action string, res *gdbmi.Result, wordSize int) {
	out.Terminal = res.TerminalType
	out.Payload = res.Payload
	out.Console = res.ConsoleText()
	out.TimedOut = res.TimedOut
	out.InferiorGone = res.EOF
	if res.Stopped != nil {
		out.Stopped = res.Stopped
	}
	for _, ev := range res.Events {
		out.Events = append(out.Events, ev.Type)
	}

	switch action {
	case "break", "watch":
		if bkpts, ok := res.Payload["bkpt"].(map[string]any); ok {
			if num, ok := bkpts["number"].(string); ok {
				out.BpNumber = num
			}
		}
		if w, ok := res.Payload["watchpoint"].(map[string]any); ok {
			if num, ok := w["number"].(string); ok {
				out.BpNumber = num
			}
		}
	case "print", "cmd":
		if v, ok := res.Payload["value"].(string); ok {
			out.Value = v
		}
	case "bt":
		if frames, ok := res.Payload["stack"].([]any); ok {
			for _, f := range frames {
				if fm, ok := f.(map[string]any); ok {
					if inner, ok := fm["frame"].(map[string]any); ok {
						out.Frames = append(out.Frames, inner)
					} else {
						out.Frames = append(out.Frames, fm)
					}
				}
			}
		}
	case "threads":
		if threads, ok := res.Payload["threads"].([]any); ok {
			for _, t := range threads {
				if tm, ok := t.(map[string]any); ok {
					out.Threads = append(out.Threads, tm)
				}
			}
		}
		if g, ok := res.Payload["group"].(map[string]any); ok {
			out.Payload = withGroup(out.Payload, g)
		}
	case "registers":
		if vals, ok := res.Payload["register-values"].([]any); ok {
			for _, v := range vals {
				if vm, ok := v.(map[string]any); ok {
					out.Registers = append(out.Registers, vm)
				}
			}
		}
	case "memory":
		if mems, ok := res.Payload["memory"].([]any); ok && len(mems) > 0 {
			if m, ok := mems[0].(map[string]any); ok {
				raw, _ := m["contents"].(string)
				out.Memory = raw
				// word_size 语义：按字分组的显示视图（不改变 gdb 请求，
				// 只是把原字节流切片——小端反转留给使用者按架构判断）。
				if wordSize > 0 && len(raw) >= wordSize*2 {
					var words []string
					for i := 0; i+wordSize*2 <= len(raw); i += wordSize * 2 {
						words = append(words, raw[i:i+wordSize*2])
					}
					if out.Payload == nil {
						out.Payload = map[string]any{}
					}
					out.Payload["words"] = words
					out.Payload["word_size"] = wordSize
				}
			}
		}
	case "frame":
		// select 成功后由主流程追加 -stack-info-frame 的当前帧事实
	}

	// interrupt 超时是实测常态（卡在 futex 的目标），给专属可操作提示
	if action == "interrupt" && res.TimedOut {
		out.Hint = "interrupt 未在超时内生效——目标可能卡在不可中断睡眠（D 态/futex）。" +
			"这是参考工程实测确认的 gdb 行为；排查卡死程序请改用 mode=attach 的新会话"
	}

	out.OK = res.OK()
	if !out.OK && out.Code == "" {
		if res.Error() != "" {
			out.Code = string(mcperrors.CodeMiProtocol)
			out.Message = res.Error()
			if action == "print" && strings.Contains(res.Error(), "no symbol table") {
				out.Hint = "先加载符号：remote/core 会话传 program 参数；或 cmd 执行 add-symbol-file"
			}
		} else if res.TimedOut {
			out.Code = string(mcperrors.CodeMiTimeout)
			out.Message = "动作 " + action + " 超时内未等到 *stopped（目标仍在运行）"
			out.Hint = "用 gdb_act {action:\"poll\"} 稍后收取停止现场，或增大 timeout_s"
		}
	}
	// 超时不是 isError：作为事实返回（对齐 EXEC_TIMEOUT 设计）
	if res.TimedOut && out.Code == string(mcperrors.CodeMiTimeout) {
		out.Code, out.Message = "", ""
		out.OK = true
	}
}

func withGroup(payload map[string]any, g map[string]any) map[string]any {
	if payload == nil {
		payload = map[string]any{}
	}
	payload["group"] = g
	return payload
}

func isKnownAction(a string) bool {
	for _, k := range Actions {
		if k == a {
			return true
		}
	}
	return false
}

func failAct(out ActOut, err error) (ActOut, error) {
	me := mcperrors.From(err)
	out.OK = false
	out.Code, out.Message, out.Hint = string(me.Code), me.Message, me.Hint
	return out, err
}
