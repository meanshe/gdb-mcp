> 中文 | [English](README.en.md)

# gdb-mcp

**GDB 调试会话管理 MCP Server**——面向嵌入式 Linux 研发工作流（Ubuntu 开发主机 + ARM 板卡）的生产级 MCP 工具。

常驻于开发主机，以 `gdb --interpreter=mi2` 为内核，向 MCP 客户端（WorkBuddy / Claude 等 Agent）提供会话化的远程调试能力：本机运行调试、attach 进程、`target remote` 连板端 gdbserver、core 文件离线分析。

与 ssh-mcp 正交组合：gdbserver 的起停与板端命令编排归 ssh-mcp，gdb-mcp 只管调试会话本身。客户端与服务端路径前缀不一致时（如 Windows Agent 经网络挂载访问开发主机），配好 `GDB_MCP_PATH_MAP` 后自动双向翻译，无需手工换算；默认不做映射，环境无关。

## 特性

- **4 个工具**：`gdb_start` / `gdb_act`（24 个调试动作）/ `gdb_end` / `gdb_list`，强类型 schema，协议层零自研（官方 [go-sdk](https://github.com/modelcontextprotocol/go-sdk) v1.8.0）
- **4 种会话模式**：`run`（本机启动）/ `attach`（附着进程，跨用户 elevated）/ `remote`（连 gdbserver，自动处理 run→continue 差异）/ `core`（只读取证）
- **异步调试流**：`wait:false` + `poll` 两段式收取 `*stopped`——gdb 实测行为（^running 只是受理），卡死目标不被同步等待锁死
- **路径自动翻译**：`GDB_MCP_PATH_MAP`（可选，默认不启用），客户端路径进、服务端路径出，回显反译
- **错误可操作**：每个错误带 code / message / hint / detail 四要素；PTRACE_DENIED 的 hint 内嵌实测 ptrace_scope 值与进程属主比对
- **权限友好**：不替你改系统——attach 被 yama 拦、sudo -n 不可用时，给出可复制的修复命令而不是黑话
- **工程化生命周期**：会话额度（默认 4）、空闲/绝对寿命回收、`detach:true` 让被调试进程存活、服务崩溃时 gdb 不留孤儿（Pdeathsig）
- **单文件部署**：`CGO_ENABLED=0` 静态二进制（amd64/arm64/armv5/armv7），Ubuntu 16.04+ 零运行时依赖；`/opt/.vin/arm-devtools` 布局 + `bin/` 软链 + PATH 幂等注入

## 快速开始

### 1. 构建（任意平台，交叉编译）

```bash
./build.sh all       # 根目录统一入口：检查 + 单测 + dev + 五平台分发包
./build.sh dev       # 仅当前平台二进制 → dist/gdb-mcp[.exe]
ls dist/packages/    # gdb-mcp-1.0.1-linux-amd64.tar.gz 等，每个附独立 .sha256
```

`build.sh` / `build.cmd` 只暴露 `all` / `dev` / `deploy` / `clean` 四个指令；版本号只改 `code/internal/version/version.go`，脚本从代码读取。归档解压后为 Unix 骨架：`bin/gdb-mcp` + `etc/gdb-mcp/` + `man/` + `skills/gdb-mcp-debugging/`（SKILL.md + references/ + scripts/）+ `lib/` + `includes/` + `logs/`。`code/build.sh` 与 `code/Makefile` 仅为兼容转发。

### 2. 安装（开发主机）

```bash
./scripts/install-ubuntu.sh              # /opt/.vin/arm-devtools/{packages,bin} + PATH
source ~/.profile                        # 或重开 shell
gdb-mcp version
```

### 3. 双击运行（Windows）= HTTP 常驻服务

双击 `bin/gdb-mcp.exe`（或终端直接运行无参数）自动启动 HTTP MCP 服务，默认 `127.0.0.1:18101`，token 自动生成于 `~/.config/gdb-mcp/token`。判定规则：stdin 是管道（MCP 客户端拉起）走 stdio；是控制台/双击走 HTTP **并自动转入后台常驻**（daemon 化脱离父进程作业对象，父窗口关闭不影响服务），pid 写 `~/.config/gdb-mcp/gdb-mcp.pid`，可用 `gdb-mcp stop` 停止。显式 `gdb-mcp serve` 不受影响，始终 stdio。

### 4. stdio 模式（客户端拉起，最简单）

```json
{ "mcpServers": { "gdb": { "command": "/opt/.vin/arm-devtools/bin/gdb-mcp", "args": ["serve"] } } }
```

### 5. 手动 HTTP 模式（推荐：开发主机常驻，Windows Agent 远程接入）

```bash
gdb-mcp token                                           # 首次生成 ~/.config/gdb-mcp/token (0600)
gdb-mcp serve --transport http --daemon                 # 默认监听 127.0.0.1:18101
gdb-mcp serve --transport http --addr 0.0.0.0:18101 --daemon  # 对局域网开放（token 鉴权仍在）
gdb-mcp stop --wait 10s                                 # 幂等停止
# --http 是 --transport http 的兼容别名；--transport stdio（默认）供 MCP 客户端拉起
```

端口解析优先级：`--addr` 显式传参 > `GDB_MCP_HTTP_ADDR` 环境变量 > config.env > 默认 `127.0.0.1:18101`。

```json
{ "mcpServers": { "gdb": { "type": "http", "url": "http://<DEV_HOST>:18101/mcp",
  "headers": { "Authorization": "Bearer <gdb-mcp token --show>" } } } }
```

## Agent 典型用法

```text
# 板端 remote 调试（gdbserver 先用 ssh-mcp 在板上起好）
gdb_start  {mode:"remote", target:"<BOARD_IP>:1234", program:"<WIN_DRIVE>:/app/build/app"}
gdb_act    {session, action:"break", expression:"main.c:42"}
gdb_act    {session, action:"continue"}                     # 命中后自动带 *stopped 现场
gdb_act    {session, action:"bt"} / print / registers / memory
gdb_end    {session, detach:true}                           # 业务进程活着退出

# 卡死排查（异步，不被 30s 同步等待锁死）
gdb_act    {action:"continue", wait:false} → 隔几秒 gdb_act {action:"poll"}

# 现场 core 分析（gdb 会话内 gcore，绕开 apport/ptrace_scope）
gdb_start  {mode:"core", program:"<WIN_DRIVE>:/app/build/app", core:"<WIN_DRIVE>:/var/crash/app.1234"}
gdb_act    {action:"bt", max_frames:50}
```

## 配置

`code/config/config.env.example`（键前缀 `GDB_MCP_`；优先级 env > config.env > 默认）。要点：

| 键 | 默认 | 说明 |
|---|---|---|
| `GDB_MCP_GDB_CANDIDATES` | `gdb-multiarch:aarch64-linux-gnu-gdb:gdb` | 探测顺序 |
| `GDB_MCP_PATH_MAP` | 空（不启用） | 客户端↔服务端路径翻译，按需配置 `<WIN_DRIVE>:/=<SERVER_ROOT>/` |
| `GDB_MCP_HTTP_ADDR` | `127.0.0.1:18101` | `serve --transport http` 默认监听地址（--addr 优先） |
| `GDB_MCP_MAX_SESSIONS` | 4 | 并发会话额度 |
| `GDB_MCP_SESSION_TTL_S` / `MAX_LIFETIME_S` | 1800 / 14400 | 空闲回收 / 绝对寿命 |
| `GDB_MCP_ALLOW_SUDO` | true | elevated 会话开关 |

## 验证与体检

```bash
./scripts/verify-ubuntu.sh        # 安装后五段体检（二进制/gdb/stdio/会话流/残留）
```

开发机上的完整验收（30+ 用例业务层 + 真实 stdio 协议层）见 `code/cmd/devcheck/`：

```bash
./gdb-mcp-devcheck -zpath                 # 全量业务用例
./gdb-mcp-mcpcheck -bin /opt/.vin/arm-devtools/bin/gdb-mcp
```

## 兼容性

| 环境 | 状态 |
|---|---|
| Ubuntu 24.04 / gdb-multiarch 15.1 | ✅ 实测全绿（run/attach/remote/core/权限/异步流/daemon） |
| Ubuntu 22.04 | 实测基线（gdb 12/13） |
| Ubuntu 16.04 / gdb 7.11 | 最低兼容声明：静态二进制可运行；gdb 版本启动时探测（<7.11 报错）；`break_list` 已内置 7.11 兼容回落。拿到实机跑 `gdb-mcp-devcheck` 即闭环 |

## 文档

- [docs/spec.md](docs/spec.md) —— 设计规格：架构决策（D1–D10）、实测事实（F1–F10）、工具契约、状态机、错误码表、配置、验收记录
- [docs/examples/](docs/examples/README.md) —— **提示词工程示例清单**（7 场景：入门调试/coredump/板端 remote/卡死 attach/内存取证/权限/多会话运维，每个含话术→调用链→判据）
- [skills/gdb-mcp-debugging/](skills/gdb-mcp-debugging/SKILL.md) —— **可复用技能包**：SKILL 工作流 + references（实测事实/提示词模式/板端配方）+ scripts（MCP 客户端库/断言式演示脚本/样本程序）
- `code/config/config.env.example` —— 全量配置注释样例
- `code/.mcp.json.stdio.example` / `.mcp.json.http.example` —— MCP 接入配置

## 工程结构

```
code/cmd/gdb-mcp        入口（cobra：serve / token / stop / version）
code/internal/mcp       唯一 SDK 接触面（注册 4 工具 + 错误边界）
code/internal/tools     纯业务 Handler（不 import SDK）
code/internal/session   会话状态机 / gdb spawn / reaper / ptrace 取证
code/internal/gdbmi     MI2 协议客户端（流抽象，单测用假管道驱动）
code/internal/paths     客户端↔服务端双向路径翻译
code/internal/config    GDB_MCP_* env > config.env > 默认
```

## 参与

提交规范与工程纪律见 [CONTRIBUTING.md](CONTRIBUTING.md)。

## License

[Apache-2.0](LICENSE)
