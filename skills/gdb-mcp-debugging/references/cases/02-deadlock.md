# 02 · 死锁定位

绝大多数死锁拆到最后是「锁序不一致」：两个锁、两个执行流、两个相反的加锁方向（ABBA）。

## 先确认是死锁

| 观察 | 指向 |
|---|---|
| 全线程 CPU≈0、持续数秒 | 死锁或 I/O 阻塞 |
| 某线程 CPU≈100% | 死循环（见 10） |
| 大量线程 D 状态 | I/O 阻塞 |
| `strace -p` 全停在 `futex(FUTEX_WAIT)` | 锁等待实锤 |

易误判：`epoll_wait` 正常等 I/O、对方还在跑只是慢、单线程回调自锁。

## 命令链

```
gdb -p PID -batch -ex "thread apply all bt" > stack.txt
→ info threads → thread N → bt
→ p mutex.__data.__owner        # glibc 持锁者 tid
→ x/<n>gx &mutex                # __count=0 且 owner 非 0 = 已锁
→ 画「线程-持锁-等锁」依赖图 → 找环
```
`std::shared_mutex` 需加载对应版本 `libstdc++.so-gdb.py` 解析 `_M_state`。

## 经验

- 五步法：确认症状 → attach → `info threads` → `thread apply all bt` → 追 `__owner` → 画关系图 → 定位代码。
- 画依赖图后对照：加锁顺序是否一致、回调是否重入、是否持锁调 I/O/sleep。
- 修复三选一：统一全局加锁顺序（最常用）、`std::lock` 一次锁多把、`try_lock`+退避。
- 超时不是消除设计问题的替代品；缩短临界区、避免持锁调外部接口。
- 频繁锁等待链是架构问题：缺 lock ordering、缺 try_lock 降级、跨模块锁共享滥用。

## 坑点

- 生产 attach 会全停进程（见 09）；先摘流量或改 `gcore` 离线。
- 无 debuginfo 时 `??`；`.build-id` 符号链接要完整。
- 动态库锁对象在堆上 `can't compute CFA` → 用 `pstack` + `info sharedlibrary` 交叉验证。
- 线程过多先 `set logging on` 重定向，避免刷屏。

## MCP 映射

`gdb_start{mode:"attach", pid, elevated:true}` → `threads` → `thread N` → `bt` → `memory`/`cmd` 读锁字段 → `gdb_end{detach:true}`。

权威：`gdb-manual.pdf` → Debugging Programs with Multiple Threads / Stack。
