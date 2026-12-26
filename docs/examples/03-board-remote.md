# 示例 3 · 板端远程调试（gdbserver）

**演示目标**：交叉调试闭环——ssh-mcp 在板上起 gdbserver，gdb-mcp 主机侧接管会话，调完放行进程。
**组合演示价值**：这是「gdb-mcp 不内置 SSH」架构决策（D1）的正面 showcase。

## 你对 WorkBuddy 说

> 板子 `<BOARD_IP>` 上 `<BOARD_APP>` 有问题。在板上起 gdbserver 调试它，断在 main，看几个变量，最后让 app 活着退出。

## Agent 实际调用链

```
# ① ssh-mcp（另路）：板上准备
ssh_exec  <USER>@<BOARD_IP>  "gdbserver :1234 <BOARD_APP>"  # 后台起服务

# ② gdb-mcp：调试会话
gdb_start  {mode:"remote", target:"<BOARD_IP>:1234",
            program:"<WIN_DRIVE>:/app/build/app"}   # 客户端路径自动翻译（D8，需配 GDB_MCP_PATH_MAP）
           → hints 提示：remote 下用 continue，run 非法
gdb_act    {action:"break", expression:"main"}
gdb_act    {action:"continue"}                 → breakpoint-hit
gdb_act    {action:"bt" / print / registers}   # 交叉符号由 gdb-multiarch 解析
gdb_end    {session, detach:true}              → 板上 app 继续运行（业务不断）

# ③ ssh-mcp 收尾（可选）：板上清理
```

## 预期效果判据

- `gdb_start` 的 `program_in` 回显客户端原路径、`path_translated=true`（路径翻译演示）
- 对 remote 会话发 `run` → 应答带 `translated:"continue"` 字段（实测 F1 决策演示）
- `gdb_end detach:true` 后 `ssh_exec "pgrep app"` 进程还在——detach 语义证明

## 提示词要点

| 写法 | 为什么好 |
|---|---|
| 明确「板上路径」与「主机侧符号路径」 | remote 模式 program 是**带符号的可执行体**（在主机侧加载），不是板端那份——这是最容易踩混的点 |
| 「让 app 活着退出」 | 直指 detach:true；不说这句默认 kill，工业网关上等于把业务进程停了 |
| 「断在 main 看几个变量」 | 交叉调试的典型意图密度，Agent 自选 bt/print 组合 |

## 故障注入演示（可选）

> 先不发 gdbserver，直接说"连 `<BOARD_IP>:1234`" → `TARGET_UNREACHABLE`，hint 引导 nc 探活与防火墙检查——错误可排查性 showcase。
