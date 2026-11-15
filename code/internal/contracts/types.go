// Package contracts 集中定义 4 个工具的 In/Out struct。
//
// 本包只放类型与 json/jsonschema tag，不 import MCP SDK ——
// internal/tools/ 与 internal/mcp/ 都依赖它，两者之间不形成循环。
//
// 契约要点（继承 ssh-mcp spec.md §5.6）：
//   - In 由 SDK 自动推断 inputSchema（additionalProperties=false）；
//   - 默认值一律业务层处理（jsonschema tag 不支持 default）；
//   - 区分「未传」与「显式零值」的字段用指针（*bool/*int）；
//   - 可选参数带 omitempty，必填不带。
package contracts

// ---------------------------------------------------------------------------
// gdb_start
// ---------------------------------------------------------------------------

// SubstitutePath 是一条 DWARF 路径重映射（构建机路径 → 服务端可见路径）。
type SubstitutePath struct {
	From string `json:"from" jsonschema:"原路径前缀（DWARF 中记录的编译时路径，如 /srv/workspaces/app）"`
	To   string `json:"to" jsonschema:"替换为的路径前缀（服务端实际可见路径，如经 samba 映射后的路径）"`
}

// StartInput 是 gdb_start 的参数契约。
type StartInput struct {
	Mode    string   `json:"mode,omitempty" jsonschema:"会话模式：run→本机启动并调试程序；attach→附着到运行中的进程 pid；remote→连接 gdbserver（target host:port）；core→分析 core 文件（program+core，只读会话）。默认 run"`
	Program string   `json:"program,omitempty" jsonschema:"被调试程序路径。run/core 必填，remote 可选（提供则加载符号）。可填 Windows 路径（如 Z:/app/build/hello），命中 GDB_MCP_PATH_MAP 时自动翻译为服务端路径"`
	Args    []string `json:"args,omitempty" jsonschema:"传给被调试程序的命令行参数"`
	PID     int      `json:"pid,omitempty" jsonschema:"attach 模式：目标进程号"`
	Target  string   `json:"target,omitempty" jsonschema:"remote 模式：gdbserver 地址 host:port（如 172.16.40.127:1234）。注意 remote 会话程序已停在入口，用 continue 而不是 run"`
	Core    string   `json:"core,omitempty" jsonschema:"core 模式：core 文件路径（同样支持 Windows 路径翻译）"`

	Name string `json:"name,omitempty" jsonschema:"会话名，复用键；字母数字开头，可含 _ . -，最长 64 字符；留空自动生成 dbg-<12hex>"`

	GdbPath  string `json:"gdb_path,omitempty" jsonschema:"gdb 可执行文件；默认按 gdb-multiarch → aarch64-linux-gnu-gdb → gdb 顺序探测（GDB_MCP_GDB_CANDIDATES 可改）"`
	Cwd      string `json:"cwd,omitempty" jsonschema:"gdb 进程工作目录（inferior 继承），默认服务进程当前目录"`
	Elevated *bool  `json:"elevated,omitempty" jsonschema:"true 时用 sudo -n 启动 gdb，用于 attach 其它用户的进程；需 sudoers NOPASSWD"`

	Sysroot         string          `json:"sysroot,omitempty" jsonschema:"交叉调试：set sysroot（目标 rootfs 或其在本机的镜像路径），用于解析 libc 等共享库符号"`
	SubstitutePath  *SubstitutePath `json:"substitute_path,omitempty" jsonschema:"DWARF 源码路径重映射：构建时路径→服务端可见路径。未指定时自动注入 GDB_MCP_PATH_MAP 的反向映射"`
	ExtraSearchDirs []string        `json:"extra_search_dirs,omitempty" jsonschema:"gdb directories 追加的源文件/符号搜索目录"`
	PreCommands     []string        `json:"pre_commands,omitempty" jsonschema:"会话建立后、进入停止点前按序原样下发的命令；完整 MI 命令（以 - 开头）按 MI 执行，其余按 console 执行；任一失败则整个 start 失败"`

	StopAtEntry bool `json:"stop_at_entry,omitempty" jsonschema:"run 模式：用 starti 停在第一条指令（默认 false，直接跑到断点或首个停止点）"`
	IdleTTLS    int  `json:"idle_ttl_s,omitempty" jsonschema:"该会话空闲回收秒数，默认取全局 GDB_MCP_SESSION_TTL_S"`
}

// StartOutput 是 gdb_start 的结果事实。
type StartOutput struct {
	OK             bool           `json:"ok"`
	Session        string         `json:"session"`
	Name           string         `json:"name,omitempty"`
	Mode           string         `json:"mode"`
	State          string         `json:"state"`
	GdbPath        string         `json:"gdb_path"`
	GdbVersion     string         `json:"gdb_version"`
	Elevated       bool           `json:"elevated"`
	Program        string         `json:"program,omitempty"`
	ProgramIn      string         `json:"program_in,omitempty"` // 翻译前的原样输入（回显用）
	PID            int            `json:"pid,omitempty"`
	PidInferior    int            `json:"pid_inferior,omitempty"` // run 后 gdb 报告的实际 inferior pid
	Target         string         `json:"target,omitempty"`
	Core           string         `json:"core,omitempty"`
	PathTranslated bool           `json:"path_translated,omitempty"` // 入参命中过 PATH_MAP
	ReadOnly       bool           `json:"read_only"`                 // core 会话
	LastStop       map[string]any `json:"last_stop,omitempty"`       // 初始停止现场（reason/frame）
	Hints          []string       `json:"hints,omitempty"`           // 非致命事实（如 remote 请用 continue）
	Code           string         `json:"code,omitempty"`
	Message        string         `json:"message,omitempty"`
	Hint           string         `json:"hint,omitempty"`
}

// ---------------------------------------------------------------------------
// gdb_act
// ---------------------------------------------------------------------------

// ActInput 是 gdb_act 的参数契约。字段按 action 选用，未用的忽略。
type ActInput struct {
	Session string `json:"session" jsonschema:"会话 id 或名称，必填"`
	Action  string `json:"action" jsonschema:"动作，必填。执行控制：run/continue/step/next/finish/stepi/nexti/interrupt/poll；断点：break/delete/break_list/enable/disable/watch；查询：print/bt/frame/threads/thread/registers/memory/env/cmd/output/signal_info；写入（高危）：mem_write/var_assign"`

	Expression string `json:"expression,omitempty" jsonschema:"表达式/位置：break 的 loc（函数名、file:line、*地址）；print/watch/var_assign 的变量表达式；cmd 的原始命令（MI 或 console）；frame 的帧号"`
	Value      string `json:"value,omitempty" jsonschema:"var_assign 的右值表达式"`
	WatchMode  string `json:"watch_mode,omitempty" jsonschema:"watch 类型：write（默认）/read/access"`

	BpNumbers []string `json:"bp_numbers,omitempty" jsonschema:"delete/enable/disable 的断点编号列表；省略 delete 编号且 delete_all→true 时删除全部"`
	DeleteAll bool     `json:"delete_all,omitempty" jsonschema:"delete：删除全部断点"`
	Hardware  bool     `json:"hardware,omitempty" jsonschema:"break：使用硬件断点（-break-insert -h），嵌入式目标常用"`
	Temporary bool     `json:"temporary,omitempty" jsonschema:"break：临时断点（命中即删）"`

	Count     *int `json:"count,omitempty" jsonschema:"step/next/stepi/nexti：重复次数，默认 1"`
	MaxFrames int  `json:"max_frames,omitempty" jsonschema:"bt：最多帧数，0→全部（至 bt 默认深度限制）"`

	ThreadID int `json:"thread_id,omitempty" jsonschema:"thread：切换当前线程号；thread 动作必填"`

	Address  string `json:"address,omitempty" jsonschema:"memory/mem_write：起始地址（如 0x7ffd1234、&var）"`
	Length   int    `json:"length,omitempty" jsonschema:"memory：读取字节数（1-4096）；mem_write：写入字节数（1-1024）"`
	WordSize int    `json:"word_size,omitempty" jsonschema:"memory：每行字节数 1/2/4/8，默认 4"`
	Data     string `json:"data,omitempty" jsonschema:"mem_write：十六进制字节串，如 41 42 43 或 0x41,0x42"`

	Wait     *bool `json:"wait,omitempty" jsonschema:"run/continue/step/next/finish/stepi/nexti：true（默认）阻塞等 *stopped；false 立即返回、之后用 poll 收取停止现场。长目标（卡死、死锁现场）用 false+poll"`
	TimeoutS int   `json:"timeout_s,omitempty" jsonschema:"本次动作超时秒数，默认 GDB_MCP_ACTION_TIMEOUT_S（15）；等 stopped 用 GDB_MCP_STOP_TIMEOUT_S（30）"`
}

// ActOutput 是 gdb_act 的结果事实。
type ActOutput struct {
	OK      bool   `json:"ok"`
	Session string `json:"session"`
	Action  string `json:"action"`
	State   string `json:"state"` // 动作后的会话状态

	// 协议层事实
	Terminal     string         `json:"terminal,omitempty"`      // ^done/^error/^running/^exit
	Payload      map[string]any `json:"payload,omitempty"`       // MI 结构化结果（stack/bkpts/registers/memory…）
	Console      string         `json:"console,omitempty"`       // 本命令期间 console 输出
	Stopped      map[string]any `json:"stopped,omitempty"`       // *stopped 现场
	Events       []string       `json:"events,omitempty"`        // 异步事件类型序列
	TimedOut     bool           `json:"timed_out,omitempty"`     // 超时未等到 *stopped（正常事实，非异常）
	InferiorGone bool           `json:"inferior_gone,omitempty"` // gdb 进程已退出

	// 便捷字段
	Translated string           `json:"translated,omitempty"` // remote 下 run→continue 的标注
	BpNumber   string           `json:"bp_number,omitempty"`  // break/watch 创建的断点号
	Value      string           `json:"value,omitempty"`      // print 的求值结果
	Threads    []map[string]any `json:"threads,omitempty"`    // threads 列表
	Registers  []map[string]any `json:"registers,omitempty"`  // registers 列表
	Frames     []map[string]any `json:"frames,omitempty"`     // bt 帧列表
	Memory     string           `json:"memory,omitempty"`     // memory 读取的十六进制
	MemoryAsm  []map[string]any `json:"memory_asm,omitempty"` // word_size=0 时的指令列表
	Dangerous  bool             `json:"dangerous,omitempty"`  // mem_write/var_assign 标记：不可回滚
	Output     []string         `json:"output,omitempty"`     // output：inferior 输出缓冲

	Code    string `json:"code,omitempty"`
	Message string `json:"message,omitempty"`
	Hint    string `json:"hint,omitempty"`
}

// ---------------------------------------------------------------------------
// gdb_end
// ---------------------------------------------------------------------------

// EndInput 是 gdb_end 的参数契约。
type EndInput struct {
	Session string `json:"session,omitempty" jsonschema:"会话 id 或名称；与 all 二选一"`
	All     bool   `json:"all,omitempty" jsonschema:"关闭全部活动会话"`
	Detach  bool   `json:"detach,omitempty" jsonschema:"true 时先 -target-detach 让 inferior 脱离调试继续存活（attach/remote 模式有效），再退 gdb；默认 false 即连 inferior 一起终止"`
	Force   bool   `json:"force,omitempty" jsonschema:"跳过关闭宽限期立即中止在途 MI 命令"`
}

// CloseEntry 是 gdb_end 报告里的单会话关闭事实。
type CloseEntry struct {
	Session  string   `json:"session"`
	Name     string   `json:"name,omitempty"`
	Released []string `json:"released"`
	Detached bool     `json:"detached"`
	Reason   string   `json:"reason"`
	State    string   `json:"state"`
}

// EndOutput 是 gdb_end 的结果事实。
type EndOutput struct {
	OK            bool         `json:"ok"`
	Closed        []CloseEntry `json:"closed"`
	AlreadyClosed []string     `json:"already_closed"`
	NotFound      []string     `json:"not_found"`
	Code          string       `json:"code,omitempty"`
	Message       string       `json:"message,omitempty"`
	Hint          string       `json:"hint,omitempty"`
}

// ---------------------------------------------------------------------------
// gdb_list
// ---------------------------------------------------------------------------

// ListInput 是 gdb_list 的参数契约。
type ListInput struct {
	IncludeClosed bool `json:"include_closed,omitempty" jsonschema:"是否包含已关闭会话的历史记录（tombstone）"`
	Limit         int  `json:"limit,omitempty" jsonschema:"最多返回条数，默认 50"`
}

// GdbProbe 是「不起会话直接探测 gdb 可用性」的事实，排查问题入口。
type GdbProbe struct {
	OK         bool     `json:"ok"`
	Resolved   string   `json:"resolved,omitempty"`
	Version    string   `json:"version,omitempty"`
	Candidates []string `json:"candidates"`
	Error      string   `json:"error,omitempty"`
}

// ListOutput 是 gdb_list 的结果事实（兼作环境观察面）。
type ListOutput struct {
	OK              bool           `json:"ok"`
	Sessions        []SessionInfo  `json:"sessions"`
	Total           int            `json:"total"`
	Active          int            `json:"active"`
	MaxSessions     int            `json:"max_sessions"`
	ReaperIntervalS int            `json:"reaper_interval_s"`
	SessionTTLS     int            `json:"session_ttl_s"`
	PathMap         []PathMapEntry `json:"path_map"`
	GdbProbe        GdbProbe       `json:"gdb_probe"`
	Code            string         `json:"code,omitempty"`
	Message         string         `json:"message,omitempty"`
	Hint            string         `json:"hint,omitempty"`
}

// PathMapEntry 回显一条 Windows↔Ubuntu 路径映射。
type PathMapEntry struct {
	Win   string `json:"win"`
	Linux string `json:"linux"`
}

// SessionInfo 是会话快照（snake_case 字段，供 gdb_list 输出 schema）。
type SessionInfo struct {
	Session    string         `json:"session"`
	Name       string         `json:"name,omitempty"`
	Mode       string         `json:"mode"`
	Program    string         `json:"program,omitempty"`
	PID        int            `json:"pid,omitempty"`
	Target     string         `json:"target,omitempty"`
	Core       string         `json:"core,omitempty"`
	GdbPath    string         `json:"gdb_path,omitempty"`
	GdbVersion string         `json:"gdb_version,omitempty"`
	Elevated   bool           `json:"elevated,omitempty"`
	State      string         `json:"state"`
	ReadOnly   bool           `json:"read_only,omitempty"`
	LastStop   map[string]any `json:"last_stop,omitempty"`
	ExitCode   *int           `json:"exit_code,omitempty"`
	Signal     string         `json:"signal,omitempty"`
	CreatedAt  int64          `json:"created_at"`
	LastUsedAt int64          `json:"last_used_at"`
	IdleS      int64          `json:"idle_s"`
	LastError  string         `json:"last_error,omitempty"`
}
