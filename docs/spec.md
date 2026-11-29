# gdb-mcp 设计规格（spec.md）

| 项 | 值 |
|---|---|
| 项目 | `gdb-mcp`（工作区 `E:/meanshe/gdb-mcp`） |
| 版本 | v1.0.1（Go 实现已落地并通过 dev 主机真机验收） |
| 日期 | 2026-11-15 |
| 状态 | **已实现**：本文定义接口与行为，实现代码位于 `code/`，已通过单元测试、`-race`、InMemory 集成、真实 stdio 帧与 dev 主机（Ubuntu 24.04 / gdb 15.1）真机双层验收 |
| 运行形态 | Go 静态二进制 `gdb-mcp`（`CGO_ENABLED=0`），MCP **stdio**（默认）或 **Streamable HTTP**（常驻，Bearer token），无运行时依赖 |
| 目标平台 | Ubuntu 16.04+（gdb ≥ 7.11），linux/amd64、arm64、armv5、armv7；最低兼容 16.04，22.04+ 为实测基线 |
| 参考基线 | `Z:/arm-toolkit-mcp/src/arm_debug_mcp`（GDB/MI 与会话语义）；`E:/meanshe/ssh-mcp`（工程结构 / 命名 / 配置 / 错误 / 验证规范） |

---

## 0. 结论先行

本规格交付 **4 个工具**（gdb_start / gdb_act / gdb_end / gdb_list）、**1 个 GDB/MI 客户端**、**1 个会话仓库（含 reaper）**、**1 套统一错误语义**、**1 个 Windows↔Ubuntu 路径翻译器**。MCP 协议层零自研（官方 go-sdk v1.8.0），框架接触面唯一（`internal/mcp/framework.go`）。

| # | 关键决策 | 采纳方案 | 一句话理由 |
|---|---|---|---|
| D1 | 运行拓扑 | 本机 gdb + `target remote` 连 gdbserver；**不内置 SSH** | 与 ssh-mcp 正交组合：gdbserver 由 ssh-mcp 编排，gdb-mcp 只管调试会话 |
| D2 | MCP 框架 | 官方 go-sdk v1.8.0 泛型 `AddTool` | 同 ssh-mcp D3；协议代际切换只影响一个文件 |
| D3 | 工具粒度 | 会话三件套 + 查询（`gdb_act` 内 24 个 action） | 与参考工程同构；schema 负担小，动作仍强类型投影 |
| D4 | gdb 选型 | 探测 `gdb-multiarch → aarch64-linux-gnu-gdb → gdb`，`gdb_path` 可覆盖 | x86_64 发行版 gdb 不保证有 aarch64 target；multiarch 保证全架构 |
| D5 | remote 下 run | **自动翻译 run→continue** 并标注 `translated` | 实测事实：`target remote` 后程序已由 gdbserver 启动，`-exec-run` 非法 |
| D6 | 长目标语义 | `wait:false` + `poll`（两段式：^running 受理、*stopped 完成） | 继承参考工程 gdb 9.2 实测结论，15.1 复验成立 |
| D7 | 权限模型 | `elevated` 开关（sudo -n）+ 失败时**实测值可观测**（ptrace_scope、属主比对进 hint） | 可观测性优先于开关；不替用户改系统 |
| D8 | 路径翻译 | `GDB_MCP_PATH_MAP`（默认 `Z:/=/srv/workspaces/`）入口翻译、出参反显 | Agent 只见 Windows 路径；服务端只见 Linux 路径；映射唯一真相在配置 |
| D9 | 生命周期 | 并发 4、idle 1800s（stopped 也回收但 busy 不碰）、max_lifetime 4h、`detach` 放行 inferior | 每会话一个 gdb + 一个 ptrace；远程运维「调试完业务进程要活着」是刚需 |
| D10 | 交付形态 | cobra（serve/version/token/stop）+ stdio/HTTP 双传输 + daemon；部署到 `/opt/.vin/arm-devtools/{packages,bin}` | 与 ssh-mcp v0.4.0 全套同构；arm-devtools 布局为团队约定 |

### 已实测确认的关键事实（决定实现方式）

| # | 事实 | 后果 |
|---|---|---|
| F1 | gdb MI 表里**没有** `-starti` / `-attach` / `-thread-apply` / `-target-core-file` | 入口停点用 console `starti`；附着用 `-target-attach`；core 用 `core-file` console；无 varobj 三步 |
| F2 | 正常退出 `*stopped` reason 是 `exited-normally`（非 `exited`） | 状态机按前缀 `exited*` 判定 |
| F3 | **SDK 的 request ctx 在 tools/call 返回即 cancel** | gdb 进程绝不能 `exec.CommandContext(request ctx)`——否则 start 应答发出后 gdb 当场被杀（真实 stdio 验收抓到，进程内测试发现不了） |
| F4 | yama `ptrace_scope=1` 拒绝 gdb 子进程 attach 非子进程 | 中文报错 `ptrace: 不允许的操作` **无英文关键词**——映射按 `ptrace` 一词判定（locale 无关） |
| F5 | `sudo -n` 失败时 gdb 进程秒退、无任何 MI 输出 | 启动后 300ms 探活快速失败，报 `PERMISSION_DENIED` + sudoers 指引 |
| F6 | gdb 对已无 inferior 的 `-exec-run` 秒回 `^running` 再静默退出 | waitStop 超时后必须 `-thread-info` 探活，否则 15s 才发现 dead |
| F7 | 无 NOPASSWD sudo 时 devcheck 用兄弟进程 gcore 被拒 | core 用例改走 **gdb 会话 console `gcore`**（inferior 是 gdb 子进程，天然有 ptrace 权） |
| F8 | samba 共享 create mask 无执行位 | 路径翻译断言以「文件已定位」（含 126 不可执行）为准，不以「可运行」为准 |
| F9 | console `core-file` 只回 ^done，**不发 `*stopped`**——崩溃信号在 core 里而非事件流 | core 会话加载后主动取证：`$_siginfo.si_signo` + `-thread-info` 帧投影进 last_stop（signal-name/number/frame），否则 Agent 丢掉「死于什么信号」这一最关键事实 |
| F10 | `-data-read-memory-bytes` 唯一选项是 `-o`（**字节偏移**，会把读起点推后），无 `-W`/`-l` | 发送朴素形态 `<addr> <len>`（7.11 兼容），word_size 改为结果侧按字分组 payload.words |

---

## 1. 目标与非目标

### 1.1 目标

- [x] G1 常驻 gdb 会话全生命周期：创建（run/attach/remote/core）、查询、动作、关闭、超时回收、进程退出清理。
- [x] G2 断点管理：break（含硬件/临时）/ delete / break_list / enable / disable / watch（r/w/access）。
- [x] G3 执行控制：run / continue / step / next / finish / stepi / nexti / interrupt / poll（异步取证）。
- [x] G4 调试信息：bt / frame / threads / thread / registers / memory / print / env / signal_info / cmd 逃生舱 / output（inferior 输出排空）。
- [x] G5 高危写操作：mem_write / var_assign，`dangerous:true` 标记，不可回滚语义进 description。
- [x] G6 明确错误：GDB 不可用（`GDB_NOT_FOUND` / `GDB_VERSION_UNSUPPORTED`）、进程退出（`INFERIOR_EXITED`）、命令超时（`timed_out` 事实化）、权限不足（`PTRACE_DENIED` / `PERMISSION_DENIED`）。
- [x] G7 目录结构 / 命名 / 配置优先级 / 错误三要素 / 输出形态与 ssh-mcp 同构。
- [x] G8 单文件静态二进制，目标机零运行时依赖；`/opt/.vin/arm-devtools` 布局 + PATH 注入。
- [x] G9 16.04 最低兼容：二进制无 glibc 依赖（CGO_ENABLED=0）；gdb < 7.11 启动即报错；22.04/24.04 实测。

### 1.2 非目标

- 不内置 SSH / 不管 gdbserver 起停（ssh-mcp 职责）；不做板端部署/编译（arm-toolkit-mcp 职责）。
- 不做 GUI/TUI 终端仿真；不做 varobj 树（print 用 `-data-evaluate-expression`，无状态更稳）。
- 不做「一键诊断」（服务端只回事实，推理归 Agent，同参考工程「取证与结论分离」）。

---

## 2. 架构

```
Windows WorkBuddy ──MCP HTTP(:18101, Bearer)──▶ Ubuntu 开发主机 gdb-mcp（daemon）
      │                                            │ exec: gdb-multiarch --interpreter=mi2
      │ ssh-mcp（另路）：板上起 gdbserver            │        │
      ▼                                            ▼        ▼
   ARM 板 172.16.40.127:1234 ◀──────────────────── target remote ─┘
```

### 2.1 目录树（与 ssh-mcp 同构）

```
E:/meanshe/gdb-mcp/
├── README.md / LICENSE
├── docs/spec.md                  # 本文
├── code/
│   ├── go.mod                    # module github.com/meanshe/gdb-mcp
│   ├── Makefile / build.sh       # build/dist/test/race/vet/check；多架构交叉编译
│   ├── .mcp.json.stdio.example / .mcp.json.http.example
│   ├── config/config.env.example
│   ├── scripts/
│   │   ├── install-ubuntu.sh     # /opt/.vin 布局 + bin 软链 + bashrc/profile PATH（幂等）
│   │   └── verify-ubuntu.sh      # 五段体检（二进制/gdb/stdio 冒烟/会话流/残留）
│   ├── cmd/
│   │   ├── gdb-mcp/main.go       # 入口：版本注入 + panic 兜底 + cli.Execute
│   │   └── devcheck/             # 真机验收：main.go（业务层 30 用例）
│   │       ├── mcpcheck/         # 协议层（真实子进程 stdio 帧）
│   │       └── sample/           # Go 被调试样本（含符号，-N -l 编译）
│   └── internal/
│       ├── version/ cli/ config/ logx/ mcperrors/ paths/ contracts/ mcp/
│       ├── gdbmi/                # MI2 解析器 + Client（流抽象，可注入假管道）
│       ├── session/              # DebugStore + 状态机 + reaper + gdb spawn + ptrace hint
│       └── tools/                # 4 个纯业务 Handler（不 import SDK）
│       └── tests/                # InMemory 端到端 + 真实 stdio 握手守护
```

### 2.2 分层约束

| 层 | 允许 | 禁止 |
|---|---|---|
| go-sdk | 注册/校验/schema/调度/stdio 帧/生命周期 | 知道 gdb 的存在 |
| `cmd` / `internal/mcp` | 装配、注册、错误边界 | 承载业务 |
| `internal/tools` | 参数语义、状态门控、事实渲染 | import SDK、直接持有 gdb 进程 |
| `internal/session` | 进程生命周期、MI 引导、状态机、reaper | 知道 MCP/JSON-RPC |
| `internal/gdbmi` | MI 协议、流、超时 | 知道会话概念 |

---

## 3. 接口定义

### 3.1 工具契约（强类型 In/Out，SDK 自动推断 schema）

#### `gdb_start`

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `mode` | enum | | `run`(默认)/`attach`/`remote`/`core` |
| `program` | string | run/core | 被调试程序（支持 Windows 路径翻译）；remote 可选作符号文件 |
| `args` | []string | | inferior 命令行参数 |
| `pid` | int | attach | 目标进程号 |
| `target` | string | remote | gdbserver `host:port` |
| `core` | string | core | core 文件路径 |
| `name` | string | | 会话名（`NAME_RE`），已存在且存活 → `SESSION_EXISTS`（不静默复用——调试会话不知道停在哪，隐式复用比新建危险） |
| `gdb_path` | string | | 覆盖探测顺序 |
| `elevated` | *bool | | sudo -n 起 gdb（跨用户 attach） |
| `sysroot` / `substitute_path` / `extra_search_dirs` | | | 交叉调试符号/源码辅助（显式建模） |
| `pre_commands` | []string | | 早期原样下发（MI 或 console），失败即 start 失败（通用逃生舱） |
| `stop_at_entry` | bool | | run 模式 console `starti` 停在第一条指令（默认直接跑） |
| `idle_ttl_s` | int | | 覆盖全局空闲回收 |

输出事实：`session`/`state`/`gdb_path`/`gdb_version`/`last_stop`/`path_translated`/`program_in`（原样输入回显）/`hints`（如 remote 请用 continue、attach 结束想要目标活着传 detach=true）。

#### `gdb_act`（24 个 action）

执行控制：`run`（remote 会话自动→continue，`translated` 标注）/`continue`/`step`/`next`/`finish`/`stepi`/`nexti`/`interrupt`/`poll`
断点：`break`（hardware/temporary 标志）/`delete`（编号或 all）/`break_list`/`enable`/`disable`/`watch`（write/read/access）
查询：`print`/`bt`（max_frames）/`frame`（select+回报）/`threads`/`thread`/`registers`/`memory`（address/length 1-4096/word_size 1|2|4|8）/`env`/`cmd`（MI 或 console 逃生舱）/`output`/`signal_info`
写入（dangerous）：`mem_write`（≤1024B，`dangerous:true`）/`var_assign`（console `set var`）

通用字段：`wait`(*bool，默认 true 阻塞等 `*stopped`；false 立即返回 `^running` 之后 poll)、`timeout_s`。

**超时是正常事实不是异常**：`timed_out:true` + hint（poll 收取 / 增大 timeout），`isError=false`——对齐 ssh-mcp EXEC_TIMEOUT 设计。

#### `gdb_end`

`session` 或 `all`；`detach:true` 先 `-target-detach` 放行 inferior（attach/remote 有效）再退 gdb；`force` 跳过宽限。逐会话 `CloseReport{released[], detached, reason, state}`。

#### `gdb_list`

会话快照（含 tombstone `include_closed`）+ **环境观察面**：`gdb_probe`（解析结果/版本/候选/失败原因）+ `path_map` 回显。排查 start 失败第一站。

### 3.2 会话状态机

```
gdb_start ──▶ starting ──初始停止──▶ stopped ◀──*stopped──┐
                │                    │  ▲                 │
                │               run/continue 受理         │
                │                    ▼  │                 │
                │                  running ──poll/*stopped─┘
                │                    │
        目标自然/异常退出             ├──interrupt 超时（futex 卡死，事实化）
                ▼                    │
              exited ──查询仍可用──  │ gdb 进程死亡
                │                    ▼
                └──────────────▶ dead ──reaper 立即回收
任意态 ──gdb_end/reaper/shutdown──▶ closing ──▶ closed（tombstone，history 20 条）
```

`closed/dead → SESSION_CLOSED / INFERIOR_EXITED`；`running → GDB_NOT_STOPPED`；core 会话执行类动作 → `READ_ONLY_SESSION`（查询类放行——实测验收用例）。

### 3.3 错误码表

| code | 触发 | hint 要点 |
|---|---|---|
| `GDB_NOT_FOUND` | 候选全不可用 | `apt install gdb-multiarch`；gdb_path 显式指定 |
| `GDB_VERSION_UNSUPPORTED` | 版本 < 7.11 | 16.04 基线说明 |
| `SESSION_NOT_FOUND/CLOSED/EXISTS/BUSY/LIMIT` | 会话语义 | gdb_list / 换 name / 调 GDB_MCP_MAX_SESSIONS |
| `PROGRAM_NOT_FOUND`/`CORE_NOT_FOUND` | 文件不存在或加载失败 | PATH_MAP 提醒；架构匹配提醒 |
| `TARGET_UNREACHABLE` | -target-select 失败 | nc 探活、防火墙、gdbserver 存活 |
| `INFERIOR_EXITED` | 目标退出/gdb 死亡 | 附 exit code / signal 事实 |
| `MI_TIMEOUT` | waitStop 超时 | **事实化**：`timed_out:true`，非 isError |
| `MI_PROTOCOL` | gdb ^error / 管道断裂 | 原样 gdb msg |
| `GDB_NOT_STOPPED` | running 态执行需停动作 | interrupt / poll 指引 |
| `READ_ONLY_SESSION` | core 会话执行类动作 | 可用动作清单 |
| `PTRACE_DENIED` | attach 被内核拒 | **实测值进 hint**：ptrace_scope 当前值、属主比对、elevated 方案 |
| `PERMISSION_DENIED` | sudo -n 不可用 / ALLOW_SUDO 关闭 | sudoers NOPASSWD 行模板 |
| `INVALID_ARG` | 参数语义 | 具体字段与合法值 |
| `INTERNAL` | 未知异常 | 堆栈只进 stderr |

渲染统一走 `mcperrors.Error`：`CODE: message \n 提示：hint \n 原始错误：detail[≤512B] \n 会话：id`。

### 3.4 配置（GDB_MCP_*，env > config.env > 默认）

| 键 | 默认 | 说明 |
|---|---|---|
| `GDB_MCP_GDB_CANDIDATES` | `gdb-multiarch:aarch64-linux-gnu-gdb:gdb` | 探测顺序 |
| `GDB_MCP_SUDO_PATH` / `GDB_MCP_ALLOW_SUDO` | `sudo` / true | 提权开关 |
| `GDB_MCP_ACTION_TIMEOUT_S` / `STOP_TIMEOUT_S` / `ATTACH_TIMEOUT_S` | 15 / 30 / 20 | MI 超时矩阵 |
| `GDB_MCP_MAX_SESSIONS` | 4 | 每会话 1 gdb + 1 ptrace |
| `GDB_MCP_SESSION_TTL_S` / `MAX_LIFETIME_S` / `REAPER_INTERVAL_S` | 1800 / 14400 / 30 | 回收策略 |
| `GDB_MCP_PATH_MAP` | `Z:/=/srv/workspaces/,Z:\=/srv/workspaces/` | 双向翻译（归一化去重、最长前缀、大小写不敏感、未命中透传） |
| `GDB_MCP_HTTP_ADDR` | `127.0.0.1:18101` | `serve --transport http` 监听地址；优先级 `--addr` > env > config.env > 默认 |
| `GDB_MCP_LOG_LEVEL` | info | 全部 stderr；stdout 仅协议帧 |
| `GDB_MCP_TOKEN_FILE` | `~/.config/gdb-mcp/token` | HTTP 凭据 |

### 3.5 CLI 与部署

```
gdb-mcp                          # stdin 管道→stdio（客户端拉起）；控制台/双击→HTTP 后台常驻（daemon 化脱离父作业对象）
gdb-mcp serve                    # stdio（默认传输，不受 stdin 判定影响）
gdb-mcp serve --transport stdio  # stdio（显式）
gdb-mcp serve --transport http --daemon  # 常驻（默认 127.0.0.1:18101；GDB_MCP_HTTP_ADDR / --addr 可改）
gdb-mcp serve --http --daemon    # 兼容别名，等价于 --transport http
gdb-mcp token [--show|--rotate]
gdb-mcp version [--short]
gdb-mcp stop [--wait 10s]    # 幂等：缺文件/死进程/残留清理全成功
```

- token：32B crypto/rand → 43 字符 base64url，`0600`/先删后建/恒定时间比较；四级路径优先级。
- daemon：pid 与日志分文件；父进程等 pid 落盘才退出（消除 `daemon && stop` 竞态）。
- 安装：`packages/gdb-mcp/<ver>/gdb-mcp-<arch>` + `bin/gdb-mcp` 软链 + `.bashrc`/`.profile` grep 守卫幂等 PATH。
- Windows daemon 探活走 Win32 `OpenProcess`+`GetExitCodeProcess`（STILL_ACTIVE），不做 tasklist 文本匹配（ssh-mcp 实测教训继承）。

### 3.6 隔离与并发

| 状态 | 归属 | 机制 |
|---|---|---|
| gdb 进程/MI 管道 | 每会话独立 | 不共享 stdin/stdout；`execMu` 串行同会话命令 |
| 会话名 | 全局唯一（活会话内） | `SESSION_EXISTS` 显式拒绝 |
| reaper | 单 goroutine + Ticker | Shutdown 时 `Stop()` + WaitGroup 等待退出 |
| gdb 死亡 | `Pdeathsig=SIGKILL`（Unix） | 服务被 kill -9 时不留孤儿 gdb 占 ptrace |
| tombstone | history 环形 ≤ 20 | 已关闭会话可查询不可复用 |

---

## 4. 测试与验收（v0.1.0 实测记录）

| 层 | 载体 | 结果 |
|---|---|---|
| 单测 | `go test ./...`（MI 解析/客户端假管道/paths/config/state 门/token/stop 矩阵） | ✅ 全绿 |
| 并发 | `go test -race ./...` | ✅ 零告警（7 包） |
| 装配 | InMemoryTransports：4 工具注册、additionalProperties=false、错误三要素、未知字段拦截 | ✅ |
| 协议 | 真实子进程 stdio 帧（mcpcheck + stdio_unix_test 守护「stdin 单读者」） | ✅ |
| 业务 | dev 主机 `gdb-mcp-devcheck -zpath`：29+1 用例 | ✅ 30/30 |
| 体检 | `scripts/verify-ubuntu.sh`（安装后五段） | ✅ 12/12 |

### devcheck 覆盖矩阵（真机，gdb-multiarch 15.1 / Ubuntu 24.04）

run+starti 停入口 / break main.main / break_list / continue 命中 / bt / registers / memory $sp / threads / print / mem_write 回写往返 / 自然退出 exited-normally→INFERIOR_EXITED / wait=false+poll 异步命中 / 局部变量读取 / gdb console `gcore`→core 只读会话 bt+registers+执行动作 READ_ONLY_SESSION / 错误路径 4 条 / Windows 路径翻译 / gdb_list 环境面。
独立验证：attach→`PTRACE_DENIED`（yama=1 中文报错正确映射）、elevated→`PERMISSION_DENIED`+sudoers hint、detach 后目标存活、daemon HTTP 401/200、stop 幂等。

### 16.04 兼容声明（未实机，按声明交付）

二进制 `CGO_ENABLED=0` 无 glibc 依赖（16.04 = glibc 2.23 可跑）；运行时探测 gdb < 7.11 报 `GDB_VERSION_UNSUPPORTED`。已知差异：7.11 用 `-break-list`（v0.12+ 改 `-break-info`）——break_list 已内置回落 console `info breakpoints`；其余命令集（-target-attach/-data-*/-exec-*/-break-*）7.11 均存在。**拿到 16.04 实机后跑 `./gdb-mcp-devcheck` 即可闭环。**

### 待办（板端上线后）

`-remote` 端到端：ssh-mcp 在 172.16.40.127 起 `gdbserver :1234 /home/pi/app`，`gdb-mcp-devcheck -remote 172.16.40.127:1234` 验证 run→continue 翻译与 detach 存活（当前已验证 TARGET_UNREACHABLE 错误路径与本地 gdbserver 不可用时的降级行为）。

---

## 5. 与参考基线的差异裁定记录

1. **同名会话不静默复用**（参考工程 arm_session 有 reuse 语义）：调试会话状态复杂，复用「不知道停在哪」的会话风险高于收益 → `SESSION_EXISTS` 显式失败，换名或先 end。
2. **core 会话放行查询动作**（初版实现误拦 bt）：core 的存在意义就是离线看栈/寄存器/内存，按动作变更性分流而非按模式一刀切。
3. **attach 权限失败的可观测性优先**：hint 内嵌实测 `ptrace_scope` 值与属主比对，Agent 可据此直接给出下一步（对齐「不输出无信息量建议」）。
