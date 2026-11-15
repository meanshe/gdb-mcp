package tools

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/meanshe/gdb-mcp/internal/mcperrors"
	"github.com/meanshe/gdb-mcp/internal/session"
)

func init() { StartHandler = Start }

// Start 创建 gdb 调试会话：探测 gdb → spawn → MI 引导 → 走到初始停止点。
//
// 同名会话的处置沿用参考工程语义：已存在且存活 → SESSION_EXISTS（不做静默复用，
// gdb 会话状态复杂，隐式复用一个「不知道停在哪儿」的会话比新建更危险）。
func Start(ctx context.Context, rt *Runtime, in StartIn) (StartOut, error) {
	out := StartOut{OK: false}

	mode := strings.TrimSpace(in.Mode)
	if mode == "" {
		mode = "run"
	}
	switch mode {
	case "run", "attach", "remote", "core":
	default:
		return failStart(out, mcperrors.New(mcperrors.CodeInvalidArg,
			"mode 非法: "+in.Mode, "可用：run / attach / remote / core"))
	}

	name, err := session.ValidateName(in.Name)
	if err != nil {
		return failStart(out, err)
	}
	if name != "" {
		if existing := rt.Store.Resolve(name); existing != nil && existing.State() != session.StateClosed {
			return failStart(out, mcperrors.New(mcperrors.CodeSessionExists,
				"同名会话已存在: "+name,
				"先 gdb_end 关闭它，或换 name；用 gdb_list 查看其状态"))
		}
	}

	// 路径翻译（program / core / cwd / sysroot / dirs / substitute_path）
	translatedAny := false
	t := rt.Paths
	toLinux := func(p string) string {
		if p == "" {
			return p
		}
		lp := t.ToLinux(p)
		if lp != p {
			translatedAny = true
		}
		return lp
	}
	program := toLinux(strings.TrimSpace(in.Program))
	core := toLinux(strings.TrimSpace(in.Core))
	cwd := toLinux(in.Cwd)
	sysroot := toLinux(in.Sysroot)
	var dirs []string
	for _, d := range in.ExtraSearchDirs {
		dirs = append(dirs, toLinux(d))
	}

	var subst [][2]string
	substIn := in.SubstitutePath
	if substIn != nil && (substIn.From != "" || substIn.To != "") {
		subst = append(subst, [2]string{substIn.From, substIn.To})
	} else if substIn == nil {
		// 未显式指定：自动注入 PATH_MAP 的反向映射。
		// 动机：交叉编译时 DWARF 记录的是构建机路径（往往就是服务端本地
		// /srv/workspaces/... 经 samba 又映射为 Z:/...）。若入参被翻译过
		// （Z:/x → /srv/x），DWARF 里的 Z:/x 形式要能换回 /srv/x 才找得到源码。
		for _, m := range t.Maps() {
			subst = append(subst, [2]string{m.Win, m.Linux})
			subst = append(subst, [2]string{strings.TrimSuffix(m.Win, "/"), m.Linux})
		}
	}

	spec := session.Spec{
		Name:       name,
		Mode:       mode,
		Program:    program,
		Args:       in.Args,
		PID:        in.PID,
		Target:     strings.TrimSpace(in.Target),
		Core:       core,
		Cwd:        cwd,
		Elevated:   in.Elevated != nil && *in.Elevated,
		Sysroot:    sysroot,
		Dirs:       dirs,
		SubstPath:  subst,
		PreCommand: in.PreCommands,
		StopNow:    in.StopAtEntry,
	}
	if in.IdleTTLS > 0 {
		spec.IdleTTL = time.Duration(in.IdleTTLS) * time.Second
	}

	// gdb 探测
	gdbPath, gdbVer, err := session.FindGdb(rt.Config, in.GdbPath)
	if err != nil {
		return failStart(out, err)
	}
	spec.GdbPath = gdbPath

	id := rt.Store.NewID()
	sess := session.NewSession(id, name, spec)
	if err := rt.Store.Register(sess); err != nil {
		return failStart(out, err)
	}

	if err := session.Start(ctx, rt.Config, sess); err != nil {
		// Start 内部 killGdb 已保证进程不残留；这里把死会话摘出 active，
		// 压入 tombstone——否则失败的 starting/dead 会话会占住 max_sessions 额度
		// 直到 reaper 下一轮才回收。
		rt.Store.Remove(sess)
		return failStart(out, err)
	}

	info := sess.Describe()
	out = StartOut{
		OK: true, Session: id, Name: name, Mode: mode,
		State: string(info.State), GdbPath: gdbPath, GdbVersion: gdbVer,
		Elevated: spec.Elevated, Program: program, ProgramIn: in.Program,
		PID: in.PID, Target: spec.Target, Core: core,
		PathTranslated: translatedAny, ReadOnly: mode == "core",
		LastStop: info.LastStop,
	}
	if pid := inferiorPid(sess); pid > 0 {
		out.PidInferior = pid
	}
	switch mode {
	case "remote":
		out.Hints = append(out.Hints,
			"remote 会话的程序已由 gdbserver 启动并停在入口，用 action=continue 起跑，run 会被自动翻译为 continue",
			"若板端二进制与本机符号不一致，用 sysroot/substitute_path 或 program 参数加载构建产物 ELF")
	case "attach":
		out.Hints = append(out.Hints, "attach 会话结束前如需目标存活，gdb_end 传 detach=true")
	case "core":
		out.Hints = append(out.Hints, "core 是只读会话：bt/frame/print/registers/memory 可用，执行类动作会报 READ_ONLY_SESSION")
	}
	return out, nil
}

// inferiorPid 查询 run/attach 会话的实际 inferior pid（事实补充，非必需）。
func inferiorPid(sess *session.Session) int {
	res, err := sess.DoMI(context.Background(), "-thread-info", 5*time.Second, 0, false)
	if err != nil || !res.OK() {
		return 0
	}
	threads, _ := res.Payload["threads"].([]any)
	for _, th := range threads {
		m, _ := th.(map[string]any)
		if m == nil {
			continue
		}
		tg, _ := m["target-id"].(string)
		if strings.HasPrefix(tg, "process ") {
			if n, err := strconv.Atoi(strings.TrimPrefix(tg, "process ")); err == nil {
				return n
			}
		}
	}
	return 0
}

// failStart 统一失败出口：填充 Out 的三要素（供未来切换 structuredContent
// 方案零改动），错误文本本身也带全三要素（当前 SDK 只回文本块）。
func failStart(out StartOut, err error) (StartOut, error) {
	me := mcperrors.From(err)
	out.OK = false
	out.Code, out.Message, out.Hint = string(me.Code), me.Message, me.Hint
	return out, err
}
