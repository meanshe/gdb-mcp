# gdb-mcp 提示词工程示例清单

> 目的：演示「自然语言 → Agent 自动编排 gdb-mcp 工具链」的最佳实践。
> 每个示例三件套：**你对 WorkBuddy 说什么**、**Agent 实际调用链**、**预期效果判据**。
> 前置：WorkBuddy 已接入 gdb-mcp（mcp.json 的 `gdb` 条目 + Trust 启用，daemon 监听 `172.16.40.125:18101`）。

## 目录

| # | 场景 | 文件 | 覆盖能力 |
|---|---|---|---|
| 1 | 本机交互调试（入门全链路） | `01-helloworld.md` | run / 断点 / 单步 / 栈 / 变量 |
| 2 | 崩溃现场分析（coredump） | `02-coredump.md` | mode=core 只读取证、根因六段式 |
| 3 | 板端远程调试（gdbserver） | `03-board-remote.md` | mode=remote、run→continue 翻译、detach 存活 |
| 4 | 卡死进程排查（异步取证） | `04-hang-attach.md` | mode=attach、wait=false + poll、interrupt |
| 5 | 内存与寄存器取证 | `05-memory-forensics.md` | memory / registers / x/i / mem_write 往返 |
| 6 | 跨用户权限调试 | `06-elevated-attach.md` | elevated、PTRACE_DENIED 可操作 hint |
| 7 | 多会话运维管理 | `07-session-ops.md` | gdb_list / 命名规范 / 额度与回收 |

## 提示词写作总则（从本项目验收中提炼）

1. **给坐标，不给猜测**：说清「主机 /tmp/boom.core，程序是 /tmp/boom」而不是「帮我看看为什么崩了」。路径、pid、target 地址是唯一需要人提供的信息，其余交给工具链。
2. **一个意图一句话**：不要写「启动然后设十个断点再跑三轮每轮打印全部变量」——给意图（"定位 fib 为什么返回 0"），断点位置让 Agent 从 bt/print 反推。
3. **危险动作显式授权**：`mem_write` / `var_assign` 属不可回滚类，提示词里带「改回原值 / 演示完还原」的授权与约束，Agent 会走 dangerous 标记链路。
4. **远程会话先问存活语义**：板端调试结尾说「别杀进程」或「让它继续跑」，对应 `gdb_end detach:true`——这是业务连续性与调试便利的开关，值得形成口头禅。
5. **报错即素材**：工具返回的 code+hint 是设计给 Agent 读的；提示词遇到失败时说「按提示处理」比「重试」更有效。
