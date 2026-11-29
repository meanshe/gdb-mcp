# 14 · 高频路径低干扰采集

目标：不修改源码、不重新编译，在高频路径上收集特定场景数据。核心是「带过滤的 printf」——打印后继续跑，几乎不打断节奏。

## 三种手段

| 手段 | 适用 | 干扰 |
|---|---|---|
| `dprintf` 动态打印 | 单次格式化输出，无需停 | 每次触发 GDB 介入 |
| `break ... if` + `commands` | 需打印后自动做更多动作（bt、多线程栈） | 条件判断有开销 |
| `ignore N M` / `tbreak` | 循环第 N 次才出错，跳过前 M 次 | 低 |
| `watch -l` | 仅变量被写时触发 | 极低（硬件） |

## 命令链

```
dprintf main.c:50, "seq=%d size=%d\n", seq, size
break decode_packet if seq == 1024
  commands → silent → printf "seq=%d\n", seq → bt 3 → continue → end
ignore 1 99                         # 前 99 次命中直接跳过
set logging file gdb-snapshot.log → set logging on
hbreak counter::increment            # 硬件断点比源码断点干扰小
catch syscall futex / catch throw    # 比在 mutex.lock() 行下断更早捕获
```

## 经验

- `silent` 必须是命令列表首行；`continue` 之后的命令不会按直觉继续执行。
- 高频循环里 `break ... if i==10000` 每次判断都引入分支和暂停 → 改用 `watch -l`。
- 快照式轮询：断点命中自动 `thread apply all bt -n 5` + `info registers rip rax` + `continue`，人看到的是滚动日志而非卡住的调试器。
- 崩溃前最后几条输出往往就是关键线索。
- 对时序极敏感的高频中断/内核驱动：`dprintf` 仍太慢，改用内存环形缓冲区——写入阶段仅内存拷贝，读取阶段空闲时再格式化输出。采集与展示解耦是分水岭。
- 与日志配合而非互斥：日志缩小模块/时间窗，GDB 在可疑函数下条件断点或观察点验证假设。

## 坑点

- dprintf 不是免费的在线埋点：仍经断点与调试器往返影响时序，远程/高频控制循环尤甚。
- 输出重定向到文件，避免长会话刷屏丢线索。
- 格式串与参数类型要匹配；C++ 对象可能需手动调成员函数。
- 指针为 NULL 打印会崩 → `ptr ? ptr : "(null)"`。
- 不需要时 `disable` 而非删除，便于复用。

## MCP 映射

`gdb_start{mode:"run"|"attach"}` → `break`/`cmd "dprintf ..."` → `wait:false`+`poll` 持续收集 → `gdb_end`。断点命令列表通过 `cmd` 透传，多行用 `\n`。

权威：`gdb-manual.pdf` → Breakpoint Command Lists / Dynamic Printf / Tracepoints。
