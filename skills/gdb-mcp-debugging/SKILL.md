---
name: gdb-mcp-debugging
description: "gdb-mcp 会话化远程调试。用于调试 Linux 主机/ARM 板程序：交互调试、coredump 分析、板端 gdbserver 远程、卡死 attach 排查、内存寄存器取证、多会话运维。触发词：调试、断点、崩溃、coredump、段错误、gdb、gdbserver、attach、卡死。"
---

# gdb-mcp 调试工作流

四个工具：`gdb_start` / `gdb_act` / `gdb_end` / `gdb_list`。服务端只回事实，推理归 Agent。gdb 行为以 `references/mi-facts.md` 为准，不臆测。

## 预检

- `gdb_list` → `gdb_probe.ok=false` 时按 hint 装 gdb-multiarch 或查 daemon。
- Windows 路径（`Z:/…`）自动翻译，`path_map` 核对；板端用板端原生路径。

## 剧本

### A · 交互调试

```
start{mode:"run", program, stop_at_entry:true, name:"场景-工单号"}
break{file.c:NN|func} → continue → bt/print/next/step/finish → end
```
- continue 应答自带停止现场（frame+args），不补查。
- 卡死/长循环走异步：`wait:false` + `poll`，不同步死等。

### B · coredump 分析

```
start{mode:"core", program, core} → bt → print → frame N → cmd "x/i $pc"
```
- program 与 core 同构建产物；交叉 core 用 gdb-multiarch。
- 只读会话：写/执行动作报 `READ_ONLY_SESSION`，是护栏非故障。
- 报告六段式：现象→假设→排查命令→根因→修复→验证。

### C · 板端远程（gdbserver 起停归 ssh-mcp）

```
start{mode:"remote", target:"板IP:1234", program:"主机侧符号文件"}
break → continue → … → end{detach:true}
```
- remote 下 `run` 自动译 `continue`（应答带 translated）。
- 板上路径、主机符号路径是两个坐标，分开给。
- 业务要活就 detach；默认 kill，先问。

### D · 卡死 / 跨用户

```
start{mode:"attach", pid, elevated:true(root 进程)} → threads → thread N → bt
```
- interrupt `timed_out:true` 是事实（D 态/futex），转 poll。
- `PTRACE_DENIED` hint 含实测 ptrace_scope 与属主，照 hint 给方案，不猜权限。

## 纪律

- `mem_write`/`var_assign` 不可回滚：先读原值→写→回读→还原；生产未授权不下写。
- 同名活会话不复用是设计（`SESSION_EXISTS`），换名或先 end。
- 会话名带场景/工单号。

## 错误速查

| code | 动作 |
|---|---|
| SESSION_LIMIT | gdb_list 清僵尸，或调 `GDB_MCP_MAX_SESSIONS` |
| GDB_NOT_STOPPED | 先 interrupt |
| INFERIOR_EXITED | 读 exit code/signal；重启用 end+start |
| TARGET_UNREACHABLE | nc 探活 + 查板上 gdbserver |
| MI_TIMEOUT | 转 poll 或加 timeout_s |

## 资产

- `references/mi-facts.md` — F1–F10 实测事实，改调用前先读
- `references/prompt-patterns.md` — 话术→调用链模式
- `references/board-debug-recipes.md` — 板端配方
- `scripts/mcpclient.py` — MCP 客户端库
- `scripts/demo-hello.py` / `demo-core.py` — 断言式回归演示
- `scripts/sample-programs.md` — hello/boom 样本与 core 获取
