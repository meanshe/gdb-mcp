# gdb-mcp 实测事实（F1–F10）

> 来源：Ubuntu 24.04 + gdb-multiarch 15.1 真机探测。与本文冲突时先实测再改。

## F1 · 不存在的 MI 命令与等价路径

| 想做的 | ❌ 不存在的 MI 命令 | ✅ 正确路径 |
|---|---|---|
| 入口停点 | `-starti` | console `starti`（signal 0 停 _start，正常形态） |
| 附着进程 | `-attach` | `-target-attach <pid>` |
| 加载 core | `-target-core-file` | `-file-exec-and-symbols <exe>` + console `core-file <core>` |
| 按线程应用命令 | `-thread-apply` | console `thread apply all bt`（cmd 动作） |

## F2 · 停止事实 reason 形态（gdb 12+/15.1 实测）

`exited-normally`（非 `exited`！）/ `breakpoint-hit` / `signal-received` / `end-stepping-range` / `watchpoint-triggered`。
状态机按前缀 `exited*` 判退出。`-exec-run` 对已无 inferior 秒回 `^running` 再静默死亡 → 必须 `-thread-info` 探活。

## F3 · MCP SDK 生命周期（本项目最贵的一课）

SDK 的 request ctx 在 tools/call **返回即 cancel**。被管进程（gdb）绝不能用 `exec.CommandContext(request ctx)`——stdio 验收抓到「start 应答发出后 gdb 当场被杀」。进程生死归服务端 Store：显式 end / TTL 回收 / 服务退出三条路。

## F4 · 中文 locale 错误映射

`ptrace: 不允许的操作` 无英文关键词。按 `ptrace` 一词判定即可 locale 无关（该词在 gdb 消息里只出现于 attach 权限被内核拒）。通用规则：**错误分类按「唯一出现词」而非「整句关键词」**。

## F5 · sudo -n 快速失败

无 NOPASSWD 时 gdb 秒退且无 MI 输出 → 启动后 300ms 探活，报 PERMISSION_DENIED + sudoers 模板，别让 Agent 对着空管道猜。

## F6 · 两段式执行语义

`-exec-continue` 受理回 `^running`（**不是完成**），完成是异步 `*stopped`。因此 `wait:false` 语义=「受理即返回」，`poll` 收取停止事实。同步 wait 只是帮你等这两段。

## F7 · core 获取通道（Ubuntu 16.04–24.04）

- apport 管道化 `core_pattern`（`|/usr/share/apport/apport…`）吞传统崩溃 core，/var/crash 可能空。
- 可靠通道：**gdb 会话内 console `gcore <path>`**（inferior 是 gdb 子进程，天然 ptrace 权）；外部 `gcore` 二进制会被 yama ptrace_scope=1 拦兄弟进程。
- 16.04 无 apport 场景走 `/proc/sys/kernel/core_pattern` 原生命名（core.%p），分析侧透明。

## F8 · samba 挂载执行位

dev 主机 Z: 盘 create mask 无执行位 → 从 Z: 直接 run 报 126（`During startup program exited with code 126`）。**这恰证明路径翻译成功**（文件已定位）。部署到 ~ 下 chmod +x 再 run。

## F9 · core-file 不发 *stopped（core 会话信号取证）

console `core-file` 只回 `^done`，无停止事件——崩溃信号藏在 core 里。工具在加载后主动：
`-data-evaluate-expression $_siginfo.si_signo` → 11→SIGSEGV（编号表只收产 core 高频信号，未知不猜）+ `-thread-info` 取崩溃帧，一并投影进 `last_stop`。

## F10 · -data-read-memory-bytes 选项真相

gdb 15.1 实测：**唯一选项是 `-o <bytes>`=起始偏移**（会把读起点整体推后！），无 `-W`/`-l`。
正确姿势：朴素形态 `-data-read-memory-bytes <addr> <len>`（7.11 同支持），word_size 在结果侧按字分组（payload.words）。
验证判据：`begin` 必须与 `print &var` 地址一致。

## 附 · x86-64 寄存器取证正确姿势

机器面 `registers`（-data-list-register-values x）返回**编号序 143 项**，编号→名称映射随 gdb 配置，**不要背表**（臆断 rip=#16 实测错，rip=#32 才对该表）。
要名称对照走 cmd：`info registers rip rax rdi rsi`；要故障指令走 cmd：`x/i $rip`；要故障地址走 `$_siginfo._sifields._sigfault.si_addr`。
