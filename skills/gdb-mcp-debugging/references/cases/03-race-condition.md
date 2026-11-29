# 03 · 竞态 / 数据竞争

竞态是偶发、时序敏感的 bug。GDB 单步会改变时序，先分清「用工具抓」还是「用工具复现」。

## 症状 → 工具决策

| 症状 | 首选 |
|---|---|
| 开发阶段怀疑竞争 | TSan：`-fsanitize=thread -g`，性价比最高 |
| 彻底卡死 | GDB attach + `thread apply all bt` |
| 单线程逻辑隔离 | GDB `set scheduler-locking on` |
| 难复现 / 时序敏感 | 带微秒时间戳 + 线程 ID 的结构化日志 |
| 生产崩溃 | Core Dump 事后验尸 |

## 命令链

```
set scheduler-locking on        # 只跑当前线程，其余冻结
break foo.c:123 thread 2 if x > 100
watch -l shared_var             # 写触发
thread apply all bt
```
TSan 报错直接指竞争点，给两侧调用栈；开销 5–15×，低于 Helgrind/Valgrind 的 100×。

## 经验

- `scheduler-locking on` 是串行模拟，不是并发本身——结论仅用于逻辑推理，不作时序证据。
- 软件断点插入 INT3 会拉长竞争窗口；硬件观察点（`watch -l`）对时序干扰最小。
- 日志用线程安全库（spdlog），不要 `std::cout`；必须带微秒时间戳 + 线程 ID。
- 轻量 L3 日志（约 1ns 单次、7ns 带原子索引）替代 printf 可显著降低扰动。
- 从工具链协作：TSan 定位竞争点 → GDB 在临界区验证变量与线程状态。
- 把 TSan 进 CI，比事后调试更省。

## 坑点

- 断点/单步改变原始并发图景：缓存一致性、编译器重排、store buffer 行为都不可还原。
- `thread apply all bt` 是快照，不反映内存访问的真实先后顺序。
- 避免对高频路径下条件断点（每次判断都引入暂停），改用 `watch -l`。

## MCP 映射

`gdb_start{mode:"run"|"attach"}` → `threads`/`thread N` → `cmd "set scheduler-locking on"` → `break` → `continue` → `bt` → `gdb_end`。

权威：`gdb-manual.pdf` → Debugging Programs with Multiple Threads / Stopping and Continuing。
