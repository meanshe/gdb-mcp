# 09 · 线上进程 Attach（不重启）

attach 是 PTRACE_ATTACH：所有线程被强制置 TASK_TRACED 并收 SIGSTOP。生产高负载进程上，这是「mini 事故」——先看门狗超时、连接断连。

## 权限判据

`cat /proc/sys/kernel/yama/ptrace_scope`

| 值 | 谁能 attach |
|---|---|
| 0 | 同 UID 或有 CAP_SYS_PTRACE |
| 1（多数默认） | tracee 祖先进程 / prctl 白名单 / CAP_SYS_PTRACE |
| 2 | 仅 CAP_SYS_PTRACE，通常要 sudo |
| 3 | 任何人含 root 都不行，gdb/gcore 全失效 |

scope 1/2 下 `sudo gdb -p` 通常成功；3 下无解，只能改配置或换非 ptrace 手段。

## 命令链

```
ps -ef | grep app → gdb -p PID（或 gdb ./app PID 自动加载符号）
→ info threads → bt → thread N → bt → info proc mappings
→ 需要长期分析：gcore -o /tmp/core.PID PID → detach
→ detach（必须！直接 quit 会终止被调试进程）
```
`gcore` 比持续 attach 安全：生成 core 后原进程立刻恢复，core 大小≈进程 RSS，路径需 app 用户可写且磁盘充足。

## 经验

- 先摘流量再 attach；心跳/负载均衡服务尤其小心瞬时停顿触发 watchdog。
- 优先「观察」而非「干扰」：先 `thread apply all bt` 全局快照，别急着下断点。
- 线程多先 `set logging on` 重定向，减小调试器内存开销。
- 场景策略：高 CPU 采样 backtrace 找热点；I/O 阻塞看 syscall 栈；死锁对比锁链与持有者。
- `bt` 里的 `??` 说明缺 debuginfo，提前部署 `.debug` 包。
- 二进制必须与线上完全一致（含 build-id），否则符号错乱、`No symbol table loaded`。

## 坑点

- 生产单线程断点等于冻结服务一个线程池。
- 忘记 `detach` 直接退出 → 进程被终止。
- 权限报错先看 scope 值和属主，别猜。
- core 写满根分区引发连锁故障；独立分区并限容。

## MCP 映射

`gdb_start{mode:"attach", pid, elevated:true(root 进程)}` → `threads` → `thread N` → `bt` → `gdb_end{detach:true}`。
`PTRACE_DENIED` hint 含实测 ptrace_scope 与属主，照 hint 给方案；`interrupt timed_out:true` 是 D 态/futex 事实，转 poll。

权威：`gdb-manual.pdf` → Debugging an Already-running Process / Signals。
