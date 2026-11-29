# GDB 官方手册 · 场景路由

一手权威：`gdb-manual.pdf`（Debugging with GDB，sourceware.org，3.2 MB）。
来源：https://sourceware.org/gdb/current/onlinedocs/gdb.pdf

本文件只做「场景 → 手册章节」路由；具体命令与判据见 `cases/*.md`。

## 章节路由

| 场景 | 手册章节（章名原文） |
|---|---|
| 01 崩溃复盘 / Core Dump | `Core Files`；`Stack`；`Data`；`Signals` |
| 02 死锁 | `Debugging Programs with Multiple Threads`；`Stack` |
| 03 竞态 / 数据竞争 | `Debugging Programs with Multiple Threads`；`Stopping and Continuing` |
| 04 Heisenbug / 状态篡改 | `Breakpoints, Watchpoints, and Catchpoints`；`Data` |
| 05 越界 / UAF / 踩踏 | `Data`；`Examining the Symbol Table` |
| 06 内存泄漏 | `Data`；`Altering Execution` |
| 07 OOM vs 崩溃 | `Operating System Information`；`Core Files` |
| 08 反向调试 | `Reverse Execution`；`Process Record and Replay` |
| 09 线上 Attach | `Debugging an Already-running Process`；`Signals` |
| 10 卡死 / 死循环 / CPU | `Debugging an Already-running Process`；`Stack` |
| 11 无符号 / stripped | `Symbols`；`Source`；`Debugging Optimized Code`；`Debuginfod` |
| 12 嵌入式 gdbserver | `Remote Debugging`；`Targets`；`GDB Remote Serial Protocol` |
| 13 栈溢出 / 栈破坏 | `Stack`；`Data`；`Signals` |
| 14 高频低干扰采集 | `Breakpoint Command Lists`；`Dynamic Printf`；`Tracepoints` |

## 跨场景基础章

- `Compiling for Debugging` — `-g` / `-Og` / `debuginfod` 前置条件
- `Break Conditions` — 条件断点，降噪第一手段
- `Altering Execution` — `set var` / `call` 验证假设
- `Extending GDB` / `GDB/MI` — 脚本化与本 MCP 的协议面

## 使用纪律

- 手册为权威；`cases/*.md` 为实战提炼，冲突以手册为准。
- PDF 定位靠章节名检索，不凭页码（版本会变）。
