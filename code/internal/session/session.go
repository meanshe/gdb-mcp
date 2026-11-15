// Package session 管理 gdb 调试会话的生命周期。
//
// 一个会话持有：
//   - 一个本机 gdb 进程（--interpreter=mi2，经 sudo -n 提权可选）；
//   - 一个 gdbmi.Client 驱动 MI 流；
//   - 会话事实：mode（run/attach/remote/core）、program/pid/target、
//     停止现场（reason/signal/frame）、退出码等。
//
// 会话存活在服务端进程里，不随 Agent 的 MCP 连接断开而消失；
// 由 gdb_end、idle reaper 或服务退出显式释放（对齐参考工程语义）。
package session

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/meanshe/gdb-mcp/internal/config"
	"github.com/meanshe/gdb-mcp/internal/gdbmi"
	"github.com/meanshe/gdb-mcp/internal/logx"
	"github.com/meanshe/gdb-mcp/internal/mcperrors"
)

// NAME_RE 是 Agent 可指定会话名的形态（继承 ssh-mcp 约定）。
var NAME_RE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.\-]{0,63}$`)

// ValidateName 校验会话名。
func ValidateName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", nil
	}
	if !NAME_RE.MatchString(name) {
		return "", mcperrors.New(mcperrors.CodeInvalidArg,
			fmt.Sprintf("会话名不合法: %q", name),
			"只允许字母数字开头，可含 _ . -，总长 1-64")
	}
	return name, nil
}

// State 是会话状态机取值。
type State string

const (
	StateStarting State = "starting" // gdb 已起，未进入初始停止点
	StateStopped  State = "stopped"  // inferior 停在断点/入口，可执行调试动作
	StateRunning  State = "running"  // run/continue 在途
	StateExited   State = "exited"   // inferior 已退出（gdb 仍在）
	StateDead     State = "dead"     // gdb 进程死亡
	StateClosing  State = "closing"
	StateClosed   State = "closed"
)

// Spec 是一次会话的创建参数（已由工具层完成路径翻译与默认值填充）。
type Spec struct {
	Name       string
	Mode       string // run | attach | remote | core
	Program    string // run/core：被调试程序；core 时与 Core 同用
	Args       []string
	PID        int    // attach
	Target     string // remote：host:port
	Core       string // core 文件路径
	Cwd        string // gdb 进程工作目录（inferior 默认继承）
	GdbPath    string // 已解析的 gdb 可执行文件
	Elevated   bool   // sudo -n 起 gdb
	Sysroot    string
	Dirs       []string          // -gdb-set directories
	SubstPath  [][2]string       // substitute-path from→to 对
	PreCommand []string          // 启动早期原样下发的 MI/console 命令
	StopNow    bool              // run 模式是否停在入口（set starti-style；默认 false）
	IdleTTL    time.Duration     // 0 = 用全局
}

// Session 是一个逻辑调试会话。
type Session struct {
	ID   string
	Name string
	Spec Spec

	mu       sync.Mutex
	state    State
	createdAt time.Time
	lastUsed  time.Time
	lastError string

	// 运行事实
	gdbVersion  string
	lastStop    map[string]any // 最近一次 *stopped payload
	exitCode    *int
	signalName  string
	command     *exec.Cmd
	client      *gdbmi.Client
	doneCh      <-chan struct{} // gdb 进程 Wait 完成后 close
	breakCount  int           // 本会话创建的断点数（事实计数，不做真相源）

	// execMu 串行化同会话 MI 命令（客户端内部另有 cmdMu，
	// 这层锁把「状态迁移 + 命令 + 状态更新」做成临界区）。
	execMu sync.Mutex
}

// NewSession 构造会话对象（时间戳初始化的唯一入口）。
func NewSession(id, name string, spec Spec) *Session {
	now := time.Now()
	return &Session{
		ID:        id,
		Name:      name,
		Spec:      spec,
		state:     StateStarting,
		createdAt: now,
		lastUsed:  now,
	}
}

// Store 是会话仓库：active + history + reaper。
type Store struct {
	cfg *config.Config

	mu      sync.RWMutex
	active  map[string]*Session
	history []*Session
	closed  bool

	reaperStop chan struct{}
	reaperDone chan struct{}
}

// NewStore 构造会话仓库。
func NewStore(cfg *config.Config) *Store {
	return &Store{
		cfg:        cfg,
		active:     map[string]*Session{},
		reaperStop: make(chan struct{}),
	}
}

// NewID 生成会话 id：dbg-<12hex>。
func (s *Store) NewID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return "dbg-" + hex.EncodeToString(b)
}

// Resolve 按 id 或 name 找会话。
func (s *Store) Resolve(ref string) *Session {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if sess, ok := s.active[ref]; ok {
		return sess
	}
	for _, sess := range s.active {
		if sess.Name == ref {
			return sess
		}
	}
	// history 里的 tombstone 也允许被 resolve（用于「会话已退出」类错误附带状态）
	for _, sess := range s.history {
		if sess.ID == ref || (sess.Name != "" && sess.Name == ref) {
			return sess
		}
	}
	return nil
}

// CanStart 报告是否还能创建新会话。
func (s *Store) CanStart() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.active) < max(1, s.cfg.MaxSessions)
}

// Count 返回活动会话数。
func (s *Store) Count() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.active)
}

// Register 把已启动的会话入库。
func (s *Store) Register(sess *Session) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return mcperrors.New(mcperrors.CodeInternal, "服务正在退出", "")
	}
	if sess.Name != "" {
		for _, other := range s.active {
			if other.Name == sess.Name {
				return mcperrors.New(mcperrors.CodeSessionExists,
					"同名会话已存在: "+sess.Name,
					"先 gdb_end 关闭旧会话，或换一个 name")
			}
		}
	}
	if len(s.active) >= max(1, s.cfg.MaxSessions) {
		return mcperrors.New(mcperrors.CodeSessionLimit,
			fmt.Sprintf("已达最大并发会话数 %d", s.cfg.MaxSessions),
			"用 gdb_end 释放不再需要的会话，或调大 GDB_MCP_MAX_SESSIONS")
	}
	s.active[sess.ID] = sess
	return nil
}

// Remove 把会话从 active 摘除并压入 history。
func (s *Store) Remove(sess *Session) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.active, sess.ID)
	s.history = append(s.history, sess)
	if lim := s.cfg.HistorySize; lim > 0 && len(s.history) > lim {
		s.history = s.history[len(s.history)-lim:]
	}
}

// List 返回会话快照列表。
func (s *Store) List(includeClosed bool) []Info {
	s.mu.RLock()
	sess := make([]*Session, 0, len(s.active))
	for _, v := range s.active {
		sess = append(sess, v)
	}
	var hist []*Session
	if includeClosed {
		hist = append(hist, s.history...)
	}
	s.mu.RUnlock()

	out := make([]Info, 0, len(sess)+len(hist))
	for _, v := range sess {
		out = append(out, v.Describe())
	}
	for _, v := range hist {
		out = append(out, v.Describe())
	}
	return out
}

// ---------------------------------------------------------------------------
// 会话方法
// ---------------------------------------------------------------------------

// touch 更新活跃时间戳（reaper 依据）。
func (s *Session) touch() {
	s.mu.Lock()
	s.lastUsed = time.Now()
	s.mu.Unlock()
}

// State 返回当前状态。
func (s *Session) State() State {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state
}

// Alive 报告 gdb 进程与 MI 流是否健在。
func (s *Session) Alive() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state == StateClosed || s.state == StateClosing {
		return false
	}
	if s.client == nil {
		return false
	}
	select {
	case <-s.doneCh:
		return false
	default:
		return s.client.Alive()
	}
}

func (s *Session) setState(st State) {
	s.mu.Lock()
	s.state = st
	s.mu.Unlock()
}

// LastStop 返回最近一次停止现场。
func (s *Session) LastStop() map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lastStop == nil {
		return map[string]any{}
	}
	out := make(map[string]any, len(s.lastStop))
	for k, v := range s.lastStop {
		out[k] = v
	}
	return out
}

// RecordStop 更新停止现场（工具层在收到 *stopped 后调用）。
func (s *Session) RecordStop(stop map[string]any) {
	s.mu.Lock()
	if s.lastStop == nil {
		s.lastStop = map[string]any{}
	}
	for k, v := range stop {
		s.lastStop[k] = v
	}
	// reason 形态（gdb 实测）：exited / exited-normally / exited-exited /
	// signal-received / breakpoint-hit / end-stepping-range / watchpoint-triggered…
	reason, _ := stop["reason"].(string)
	switch {
	case strings.HasPrefix(reason, "exited"):
		code := (*int)(nil)
		if raw, ok := stop["exit-code"].(string); ok {
			if n, err := strconv.Atoi(raw); err == nil {
				code = &n
			}
		}
		s.exitCode = code
		s.state = StateExited
	case reason == "signal-received":
		s.signalName, _ = stop["signal-name"].(string)
	case reason == "disconnected":
		s.state = StateDead
		s.lastError = "target disconnected"
	}
	s.mu.Unlock()
}

// MarkRunning 把状态迁移为 running（run/continue 受理后）。
func (s *Session) MarkRunning() {
	s.mu.Lock()
	s.state = StateRunning
	s.mu.Unlock()
}

// MarkStopped 把状态迁移为 stopped（收到 *stopped 后）。
func (s *Session) MarkStopped() {
	s.mu.Lock()
	if s.state == StateRunning || s.state == StateStarting {
		s.state = StateStopped
	}
	s.mu.Unlock()
}

// Info 是 gdb_list 的会话快照（snake_case，JSON 边界友好）。
type Info struct {
	Session      string         `json:"session"`
	Name         string         `json:"name,omitempty"`
	Mode         string         `json:"mode"`
	Program      string         `json:"program,omitempty"`
	PID          int            `json:"pid,omitempty"`
	Target       string         `json:"target,omitempty"`
	Core         string         `json:"core,omitempty"`
	GdbPath      string         `json:"gdb_path"`
	GdbVersion   string         `json:"gdb_version"`
	Elevated     bool           `json:"elevated"`
	State        State          `json:"state"`
	ReadOnly     bool           `json:"read_only"`
	LastStop     map[string]any `json:"last_stop,omitempty"`
	ExitCode     *int           `json:"exit_code,omitempty"`
	Signal       string         `json:"signal,omitempty"`
	CreatedAt    int64          `json:"created_at"`
	LastUsedAt   int64          `json:"last_used_at"`
	IdleS        int64          `json:"idle_s"`
	LastError    string         `json:"last_error,omitempty"`
}

// Describe 返回会话事实快照。
func (s *Session) Describe() Info {
	s.mu.Lock()
	defer s.mu.Unlock()
	info := Info{
		Session:    s.ID,
		Name:       s.Name,
		Mode:       s.Spec.Mode,
		Program:    s.Spec.Program,
		PID:        s.Spec.PID,
		Target:     s.Spec.Target,
		Core:       s.Spec.Core,
		GdbPath:    s.Spec.GdbPath,
		GdbVersion: s.gdbVersion,
		Elevated:   s.Spec.Elevated,
		State:      s.state,
		ReadOnly:   s.Spec.Mode == "core",
		CreatedAt:  s.createdAt.UnixMilli(),
		LastUsedAt: s.lastUsed.UnixMilli(),
		IdleS:      int64(time.Since(s.lastUsed).Seconds()),
		Signal:     s.signalName,
		ExitCode:   s.exitCode,
		LastError:  s.lastError,
	}
	if s.lastStop != nil {
		info.LastStop = make(map[string]any, len(s.lastStop))
		for k, v := range s.lastStop {
			info.LastStop[k] = v
		}
	}
	return info
}

// ErrIfNotStopped 校验「动作要求 stopped」的前置条件。
// core 会话与 exited/dead 状态给各自的专属错误码。
func (s *Session) ErrIfNotStopped(action string) error {
	s.mu.Lock()
	state := s.state
	readOnly := s.Spec.Mode == "core"
	lastErr := s.lastError
	s.mu.Unlock()

	// core 只读会话：拦执行类动作，放行查询类（bt/registers/memory/frame 等）。
	// 执行类清单与 tools 层 execActions + 断点写操作保持一致，
	// 在 session 层判一次即可——这里不放动作白名单，只放「改目标状态」的黑名单。
	if readOnly && isMutatingAction(action) {
		return mcperrors.New(mcperrors.CodeReadOnlySession,
			"core 只读会话不支持动作 "+action,
			"core 会话可用：bt / frame / print / registers / memory / threads / cmd（只读类）").WithSession(s.ID)
	}

	switch state {
	case StateClosed, StateClosing:
		return mcperrors.New(mcperrors.CodeSessionClosed, "会话已关闭",
			"用 gdb_start 重新创建会话").WithSession(s.ID)
	case StateDead:
		return mcperrors.New(mcperrors.CodeInferiorExited, "gdb 进程已退出",
			firstNonEmpty(lastErr, "用 gdb_start 重新创建会话")).WithSession(s.ID)
	case StateExited:
		detail := "无退出事实"
		if s.exitCode != nil {
			detail = fmt.Sprintf("exit code %d", *s.exitCode)
		} else if s.signalName != "" {
			detail = "signal " + s.signalName
		}
		return mcperrors.New(mcperrors.CodeInferiorExited,
			"被调试进程已退出（"+detail+"）",
			"bt/registers/memory 在退出后不可用；重启程序请 gdb_end 后重新 gdb_start").WithSession(s.ID)
	case StateRunning:
		return mcperrors.New(mcperrors.CodeGdbNotStopped,
			fmt.Sprintf("目标正在运行，动作 %s 需要先停下", action),
			"先 gdb_act {action:\"interrupt\"} 或用 gdb_act {action:\"poll\"} 收取停止现场").WithSession(s.ID)
	case StateStarting:
		return mcperrors.New(mcperrors.CodeGdbNotStopped, "会话尚未进入初始停止点",
			"稍后用 gdb_act {action:\"poll\"} 收取停止现场").WithSession(s.ID)
	}
	return nil
}

// isMutatingAction 报告动作是否会改变目标/调试器状态。
// core 会话只允许查询类动作。
func isMutatingAction(action string) bool {
	switch action {
	case "run", "continue", "step", "next", "finish", "stepi", "nexti", "interrupt",
		"break", "delete", "enable", "disable", "watch", "thread",
		"mem_write", "var_assign", "env":
		return true
	}
	return false
}

// ErrIfReadOnly 供只读动作（bt/print/memory…）检查：core 会话也允许这些，
// 只拦 closed/dead/exited。
func (s *Session) ErrIfGone(action string) error {
	switch s.State() {
	case StateClosed, StateClosing:
		return mcperrors.New(mcperrors.CodeSessionClosed, "会话已关闭",
			"用 gdb_start 重新创建会话").WithSession(s.ID)
	case StateDead:
		return mcperrors.New(mcperrors.CodeInferiorExited, "gdb 进程已退出",
			"用 gdb_start 重新创建会话").WithSession(s.ID)
	case StateExited:
		// gdb 进程还在：core 分析场景甚至希望进程在；bt/registers 直接交给 MI 报错，
		// 这里不拦——gdb 自己会回 "No registers."，原样返回事实。
		return nil
	}
	return nil
}

// DoMI 在会话互斥下执行一条 MI 命令并做状态收敛。
//
// 返回值是协议层事实；错误只用于会话级异常（gone/closed），
// gdb 的 ^error 原样放在 Result 里——工具层只回事实，不做归因。
func (s *Session) DoMI(ctx context.Context, command string, timeout, stopTimeout time.Duration, waitStop bool) (*gdbmi.Result, error) {
	if err := s.ErrIfGone(command); err != nil {
		return nil, err
	}
	s.execMu.Lock()
	defer s.execMu.Unlock()

	res := s.client.Command(command, timeout, stopTimeout, waitStop)
	s.touch()
	s.applyResult(command, res)
	return res, nil
}

// applyResult 把 MI 结局投影到会话状态（唯一的迁移入口）。
func (s *Session) applyResult(command string, res *gdbmi.Result) {
	switch {
	case res.EOF:
		s.mu.Lock()
		if s.state != StateClosed {
			s.state = StateDead
			s.lastError = "gdb 进程管道已断开"
			if t := s.client.StderrText(); t != "" {
				s.lastError += "；stderr: " + truncate(t, 200)
			}
		}
		s.mu.Unlock()
	case res.Stopped != nil:
		s.RecordStop(res.Stopped)
		s.MarkStopped()
	case res.TerminalType == "running":
		// 受理但未停：等 poll / waitStop
		if strings.HasPrefix(command, "-exec-") {
			s.MarkRunning()
		}
	}
}

// DrainStop 非/短阻塞收取待决 *stopped（poll 动作）。
func (s *Session) DrainStop(timeout time.Duration) map[string]any {
	s.execMu.Lock()
	defer s.execMu.Unlock()
	stop := s.client.DrainStop(timeout)
	if stop != nil {
		s.RecordStop(stop)
		s.MarkStopped()
		s.touch()
	}
	return stop
}

// Client 暴露 MI 客户端（output / console 取证用）。
func (s *Session) Client() *gdbmi.Client { return s.client }

// GdbVersion 返回探测到的版本字符串。
func (s *Session) GdbVersion() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.gdbVersion
}

// ConsoleLog 返回 inferior/console 输出缓冲。
func (s *Session) ConsoleLog(maxLines int) []string { return s.client.ConsoleLog(maxLines) }

// attachGdb 把已构造的进程与客户端挂到会话（启动流程末尾调用）。
// done 是会话层在 cmd.Wait() 完成后 close 的通道——Close 路径靠它判断 gdb 已退。
func (s *Session) attachGdb(cmd *exec.Cmd, client *gdbmi.Client, version string, done <-chan struct{}) {
	s.mu.Lock()
	s.command = cmd
	s.client = client
	s.doneCh = done
	s.gdbVersion = version
	s.state = StateStarting
	s.mu.Unlock()
}

// ---------------------------------------------------------------------------
// gdb 二进制探测与版本
// ---------------------------------------------------------------------------

var gdbVersionRe = regexp.MustCompile(`\((?:[^)]*)\)\s*(\d+)\.(\d+)`)

// FindGdb 按候选顺序解析可用的 gdb 可执行文件，
// 并返回 `--version` 首行。全部失败 → GDB_NOT_FOUND。
func FindGdb(cfg *config.Config, explicit string) (string, string, error) {
	candidates := cfg.GdbCandidates
	if explicit != "" {
		candidates = []string{explicit}
	}
	var tried []string
	for _, cand := range candidates {
		path, err := exec.LookPath(cand)
		if err != nil {
			tried = append(tried, cand+"(不在 PATH)")
			continue
		}
		out, err := exec.Command(path, "--version").Output()
		if err != nil {
			tried = append(tried, path+"(--version 失败)")
			continue
		}
		first := strings.SplitN(strings.TrimSpace(string(out)), "\n", 2)[0]
		ver := parseGdbVersion(first)
		if ver.major > 0 && (ver.major < cfg.MinGdbMajor ||
			(ver.major == cfg.MinGdbMajor && ver.minor < cfg.MinGdbMinor)) {
			return "", "", mcperrors.New(mcperrors.CodeGdbVersionOld,
				fmt.Sprintf("%s 版本过低: %s（最低支持 %d.%d）", cand, first, cfg.MinGdbMajor, cfg.MinGdbMinor),
				"Ubuntu 16.04 自带 gdb 7.11 是最低基线；请升级目标机上的 gdb")
		}
		return path, first, nil
	}
	return "", "", mcperrors.New(mcperrors.CodeGdbNotFound,
		"未找到可用的 gdb（依次尝试: "+strings.Join(tried, ", ")+")",
		"apt install gdb-multiarch（交叉调试）或 gdb（本机调试）；也可用 gdb_path 显式指定")
}

type gdbVer struct{ major, minor int }

func parseGdbVersion(line string) gdbVer {
	m := gdbVersionRe.FindStringSubmatch(line)
	if m == nil {
		return gdbVer{}
	}
	major, _ := strconv.Atoi(m[1])
	minor, _ := strconv.Atoi(m[2])
	return gdbVer{major, minor}
}

// ---------------------------------------------------------------------------
// 启动流程
// ---------------------------------------------------------------------------

// Start 按 Spec 起 gdb 并走到「可交互」状态。
//
// 失败路径保证不残留：spawn 成功但 MI 引导失败时 kill gdb 再返错。
func Start(ctx context.Context, cfg *config.Config, sess *Session) error {
	spec := sess.Spec

	// 1. 前置校验
	if spec.Mode == "run" || spec.Mode == "core" {
		if spec.Program == "" {
			return mcperrors.New(mcperrors.CodeInvalidArg, "mode="+spec.Mode+" 需要 program", "")
		}
		if fi, err := os.Stat(spec.Program); err != nil || fi.IsDir() {
			return mcperrors.New(mcperrors.CodeProgramNotFound,
				fmt.Sprintf("被调试程序不存在: %s", spec.Program),
				"Windows 路径需命中 GDB_MCP_PATH_MAP（如 Z:/...）；服务端路径必须是绝对路径").WithDetail(errString(err))
		}
	}
	if spec.Mode == "core" {
		if fi, err := os.Stat(spec.Core); err != nil || fi.IsDir() {
			return mcperrors.New(mcperrors.CodeCoreNotFound,
				fmt.Sprintf("core 文件不存在: %s", spec.Core), "").WithDetail(errString(err))
		}
	}
	if spec.Mode == "attach" && spec.PID <= 0 {
		return mcperrors.New(mcperrors.CodeInvalidArg, "mode=attach 需要正整数 pid", "")
	}
	if spec.Mode == "remote" && spec.Target == "" {
		return mcperrors.New(mcperrors.CodeInvalidArg, "mode=remote 需要 target（host:port）", "")
	}

	// 2. 组命令
	args := []string{"-q", "-nx", "--interpreter=mi2"}
	var cmd *exec.Cmd
	// 关键：gdb 进程生命周期绝不绑在单次 MCP 请求的 ctx 上——SDK 的
	// request ctx 在 tools/call 返回即 cancel，用 CommandContext(request ctx)
	// 会让 gdb 在 start 响应发出后被当场杀掉（协议层真实 stdio 验收踩到，
	// 进程内测试无法发现）。gdb 的生死归 Store 管辖：
	// 显式 gdb_end / reaper / 服务退出 CloseAll 三条路径。
	if spec.Elevated {
		if !cfg.AllowSudo {
			return mcperrors.New(mcperrors.CodePermissionDenied,
				"服务端已禁用提权（GDB_MCP_ALLOW_SUDO=false）",
				"以目标进程同权限用户运行服务，或在配置里重新开启")
		}
		cmd = exec.Command(cfg.SudoPath, append([]string{"-n", spec.GdbPath}, args...)...)
	} else {
		cmd = exec.Command(spec.GdbPath, args...)
	}
	if spec.Cwd != "" {
		cmd.Dir = spec.Cwd
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return mcperrors.New(mcperrors.CodeInternal, "创建 gdb stdin 管道失败", "").WithDetail(err.Error())
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return mcperrors.New(mcperrors.CodeInternal, "创建 gdb stdout 管道失败", "").WithDetail(err.Error())
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return mcperrors.New(mcperrors.CodeInternal, "创建 gdb stderr 管道失败", "").WithDetail(err.Error())
	}
	detachProcessForGdb(cmd) // 平台相关：Unix 上 Pdeathsig 防孤儿 gdb
	if err := cmd.Start(); err != nil {
		return mcperrors.New(mcperrors.CodeInternal,
			fmt.Sprintf("启动 %s 失败", spec.GdbPath), "确认 gdb 可执行与权限").WithDetail(err.Error())
	}
	waitDone := make(chan struct{})
	go func() {
		err := cmd.Wait()
		if err != nil {
			logx.Debug("gdb_wait", "session", sess.ID, "err", err)
		}
		close(waitDone)
	}()

	client := gdbmi.NewClient(stdin, stdout, stderr, waitDone)
	sess.attachGdb(cmd, client, versionOf(spec, cfg), waitDone)

	// sudo -n 失败的特征：进程秒退、^error 都没有。快速探测。
	if spec.Elevated {
		select {
		case <-waitDone:
			time.Sleep(50 * time.Millisecond)
			return failStart(sess, mcperrors.New(mcperrors.CodePermissionDenied,
				"sudo -n 启动 gdb 失败",
				"为服务账号配置 sudoers NOPASSWD: "+cfg.SudoPath+" * 或直接以目标进程同权限账号运行"))
		case <-time.After(300 * time.Millisecond):
		}
	}

	// 3. 基础设定（非致命失败不阻断：老 gdb 可能不认个别 set）
	boot := func(cmdLine string) {
		res := client.Command(cmdLine, cfg.ActionTimeout, 0, false)
		if !res.OK() && res.Error() != "" {
			logx.Debug("gdb_boot", "session", sess.ID, "cmd", cmdLine, "err", res.Error())
		}
	}
	boot("-gdb-set confirm off")
	boot("-gdb-set pagination off")
	// inferior 退出后 gdb 仍在：保持会话可查退出事实
	boot("-gdb-set debug infra-thread-events off")

	// 4. 跨架构辅助
	if spec.Sysroot != "" {
		boot("-gdb-set sysroot " + spec.Sysroot)
	}
	for _, d := range spec.Dirs {
		boot("-gdb-set directories " + d)
	}
	for _, pair := range spec.SubstPath {
		boot(fmt.Sprintf(`-gdb-set substitute-path "%s" "%s"`, pair[0], pair[1]))
	}
	for _, pc := range spec.PreCommand {
		res := client.Command(pc, cfg.ActionTimeout, 0, false)
		if res.TerminalType == "error" {
			return failStart(sess, mcperrors.New(mcperrors.CodeMiProtocol,
				fmt.Sprintf("pre_commands 执行失败: %s", pc),
				"pre_commands 需是完整 MI 命令或 -interpreter-exec console 包裹的 console 命令").WithDetail(res.Error()))
		}
	}

	// 5. 模式专属引导
	switch spec.Mode {
	case "run":
		if res := client.Command("-file-exec-and-symbols "+miQuote(spec.Program),
			cfg.ActionTimeout, 0, false); res.TerminalType == "error" {
			return failStart(sess, mcperrors.New(mcperrors.CodeProgramNotFound,
				"gdb 无法加载程序: "+spec.Program, "确认文件存在且架构与 gdb 匹配").WithDetail(res.Error()))
		}
		if len(spec.Args) > 0 {
			client.Command("-exec-arguments "+strings.Join(spec.Args, " "), cfg.ActionTimeout, 0, false)
		}
		// StopNow：实测事实——gdb 没有 `-starti` 这个 MI 命令（--help 与
		// 真机试探均为 Undefined MI command），但 console `starti` 存在，
		// 走 -interpreter-exec console 通道。它设临时断点后执行，停在
		// 第一条指令，不依赖符号表里的入口符号（x86/aarch64 通用）。
		runCmd := "-exec-run"
		if spec.StopNow {
			runCmd = `-interpreter-exec console "starti"`
		}
		res := client.Command(runCmd, cfg.StopTimeout, cfg.StopTimeout, true)
		if res.Stopped != nil {
			// 启动等待窗口内到达的 *stopped 是第一批事实：
			// 程序可能已自然退出（exited-normally）或命中早期断点。
			// RecordStop 先投影退出/信号事实，MarkStopped 只推进非终态。
			sess.RecordStop(res.Stopped)
		}
		if res.TimedOut && res.TerminalType == "running" {
			// 程序跑起来了没停：异步流。但还有一种可能——
			// gdb 对「已无 inferior」的 -exec-run 秒回 ^running 再静默退出，
			// 必须探测确认目标真的在跑，否则 15s 后才发现 dead。
			probe := client.Command("-thread-info", cfg.ActionTimeout, 0, false)
			if probe.EOF || !client.Alive() {
				return failStart(sess, mcperrors.New(mcperrors.CodeInferiorExited,
					"程序启动后立即退出", "检查程序依赖与参数；用 stop_at_entry=true 停在入口再逐步排查").WithDetail(client.StderrText()))
			}
			sess.MarkRunning()
		} else if res.Error() != "" {
			return failStart(sess, translateGdbError(spec, res.Error()))
		} else {
			sess.MarkStopped()
		}
	case "core":
		// MI 没有标准的 core 加载命令（实测命令表里没有 -target-core-file），
		// 正确路径：先 -file-exec-and-symbols 载可执行体，再 console core-file。
		if res := client.Command("-file-exec-and-symbols "+miQuote(spec.Program),
			cfg.ActionTimeout, 0, false); res.TerminalType == "error" {
			return failStart(sess, mcperrors.New(mcperrors.CodeProgramNotFound,
				"gdb 无法加载程序: "+spec.Program, "确认文件存在且架构与 gdb 匹配").WithDetail(res.Error()))
		}
		res := client.Command(`-interpreter-exec console "core-file `+spec.Core+`"`,
			cfg.StopTimeout, 0, false)
		if res.Error() != "" {
			return failStart(sess, mcperrors.New(mcperrors.CodeCoreNotFound,
				"gdb 加载 core 失败", "确认 program 与 core 来自同一构建产物；检查文件可读").WithDetail(res.Error()))
		}
		sess.MarkStopped() // core 会话恒为 stopped（只读可查）

		// 实测事实：console core-file 只回 ^done，**不发 *stopped 事件**
		// （与 -exec-run 后不同）——崩溃信号必须主动取证，否则 Agent
		// 看到的 last_stop 是空的，丢掉最关键的「死于什么信号」事实。
		stop := map[string]any{"reason": "core-file", "source": spec.Core}
		if sigRes := client.Command("-data-evaluate-expression $_siginfo.si_signo",
			cfg.ActionTimeout, 0, false); sigRes.TerminalType == "done" {
			if raw, ok := sigRes.Payload["value"].(string); ok {
				if n, err := strconv.Atoi(raw); err == nil {
					stop["signal-number"] = n
					if name := linuxSignalName(n); name != "" {
						stop["signal-name"] = name
					}
				}
			}
		}
		if th := client.Command("-thread-info", cfg.ActionTimeout, 0, false); th.TerminalType == "done" {
			if threads, ok := th.Payload["threads"].([]any); ok && len(threads) > 0 {
				if t, ok := threads[0].(map[string]any); ok {
					if fr, ok := t["frame"].(map[string]any); ok {
						stop["frame"] = fr
					}
				}
			}
		}
		sess.RecordStop(stop)
	case "attach":
		if !pidExists(spec.PID) {
			return failStart(sess, mcperrors.New(mcperrors.CodeInferiorExited,
				fmt.Sprintf("目标进程 %d 不存在", spec.PID),
				"ps -p "+strconv.Itoa(spec.PID)+" 确认；容器内 pid 与宿主机不同"))
		}
		// MI 命令名实测：-target-attach（-attach 是 console 命令，不在 MI 表）。
		res := client.Command(fmt.Sprintf("-target-attach %d", spec.PID),
			cfg.AttachTimeout, cfg.AttachTimeout, true)
		if res.Error() != "" {
			return failStart(sess, translateGdbError(spec, res.Error()))
		}
		if res.TimedOut {
			return failStart(sess, mcperrors.New(mcperrors.CodeMiTimeout,
				fmt.Sprintf("attach 进程 %d 超时", spec.PID),
				"目标可能卡在不可中断睡眠（D 态）；先查 /proc/<pid>/status 的 State"))
		}
		sess.MarkStopped()
	case "remote":
		// 符号文件可选：给了就加载（板端 ELF 经 samba 在本地可见），
		// 不给则 bt 只有地址——remote 模式允许纯地址级调试。
		if spec.Program != "" {
			if res := client.Command("-file-exec-and-symbols "+miQuote(spec.Program),
				cfg.ActionTimeout, 0, false); res.TerminalType == "error" {
				return failStart(sess, mcperrors.New(mcperrors.CodeProgramNotFound,
					"gdb 无法加载符号文件: "+spec.Program,
					"确认文件存在且架构与 gdb 匹配").WithDetail(res.Error()))
			}
		}
		res := client.Command("-target-select remote "+spec.Target,
			cfg.ActionTimeout, 0, false)
		if res.Error() != "" || (!res.OK() && res.TerminalType != "connected") {
			detail := res.Error()
			code := mcperrors.CodeTargetUnreachable
			hint := fmt.Sprintf("确认 gdbserver 已在 %s 监听；本机可先 nc -zv %s 探活；防火墙需放行", spec.Target, spec.Target)
			if strings.Contains(detail, "undefined debug reason") || strings.Contains(detail, "ptrace") {
				code = mcperrors.CodePtraceDenied
			}
			return failStart(sess, mcperrors.New(code,
				fmt.Sprintf("连接 gdbserver %s 失败", spec.Target), hint).WithDetail(detail))
		}
		sess.MarkStopped() // gdbserver 连接后 inferior 停在入口
	}

	sess.touch()
	return nil
}

// failStart 是启动失败统一收尾：杀 gdb、置 dead。
//
// 不依赖 Store——Start 是包级函数，会话此时已在 Store.active 里，
// 由调用方（tools 层）负责 Remove；这里只保证不残留 gdb 进程。
func failStart(sess *Session, err *mcperrors.Error) error {
	sess.killGdb()
	return err.WithSession(sess.ID)
}

// killGdb 强杀 gdb 进程并把会话置 dead（Close 之外的快速失败路径用）。
func (s *Session) killGdb() {
	s.mu.Lock()
	cmd := s.command
	client := s.client
	if s.state != StateClosed {
		s.state = StateDead
	}
	s.mu.Unlock()
	if client != nil {
		client.Close()
	}
	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
}

// translateGdbError 把 gdb 的 ^error 原文映射到业务错误码。
// 只做「有明确语义」的映射，其余原样透传（工具层只回事实）。
func translateGdbError(spec Spec, msg string) *mcperrors.Error {
	low := strings.ToLower(msg)
	switch {
	case strings.Contains(low, "ptrace"):
		// locale 无关：中文 Ubuntu 上 gdb 报 "ptrace: 不允许的操作"，
		// 英文报 "ptrace: Operation not permitted"——两者都含 ptrace 一词，
		// 且 gdb 消息里出现 ptrace 的场景只有 attach 权限被内核拒绝。
		hint := ptraceHint(spec.PID)
		return mcperrors.New(mcperrors.CodePtraceDenied,
			"attach 被内核拒绝: "+msg, hint)
	case strings.Contains(low, "no such file or directory"):
		return mcperrors.New(mcperrors.CodeProgramNotFound, "gdb 报告文件不存在: "+msg,
			"Windows 路径需命中 GDB_MCP_PATH_MAP；服务端路径必须是绝对路径")
	case strings.Contains(low, "not in a program being debugged"),
		strings.Contains(low, "you can't do that without a process to debug"):
		return mcperrors.New(mcperrors.CodeInferiorExited, "gdb 无有效目标: "+msg,
			"remote 模式用 continue 而不是 run；attach/core 模式不支持重新运行")
	default:
		return mcperrors.New(mcperrors.CodeMiProtocol, "gdb 返回错误: "+msg, "")
	}
}

// miQuote 给 MI 命令里的路径加引号（MI c-string 语法）。
func miQuote(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`)
	return `"` + r.Replace(s) + `"`
}

// linuxSignalName 把常见会产 core 的信号编号映射为名字。
// 只收录产生 core dump 的高频信号；未知编号返回空串（不猜测）。
func linuxSignalName(n int) string {
	switch n {
	case 4:
		return "SIGILL"
	case 5:
		return "SIGTRAP"
	case 6:
		return "SIGABRT"
	case 7:
		return "SIGBUS"
	case 8:
		return "SIGFPE"
	case 11:
		return "SIGSEGV"
	case 13:
		return "SIGPIPE"
	case 31:
		return "SIGSYS"
	}
	return ""
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

func versionOf(spec Spec, cfg *config.Config) string {
	out, err := exec.Command(spec.GdbPath, "--version").Output()
	if err != nil {
		return ""
	}
	return strings.SplitN(strings.TrimSpace(string(out)), "\n", 2)[0]
}
