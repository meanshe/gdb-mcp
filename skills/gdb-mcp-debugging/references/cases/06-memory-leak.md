# 06 · 内存泄漏定位

泄漏定位的核心是找「分配点」而非「丢失点」。关注所有 `if (error) return;` 分支——多数泄漏在异常路径。

## 症状 → 工具选型

| 场景 | 首选 |
|---|---|
| 小程序 / 可快速退出 | ASan+LeakSanitizer 或 Valgrind |
| 长期运行、内存缓慢上涨 | heaptrack 或 gdb 动态断点 |
| 只拿到可执行文件、不能重编 | Valgrind（无需重编） |
| 不能重启的线上服务 | `gdb -p` + break malloc + commands，或采样 RSS/smaps |

## 命令链

```
Valgrind: valgrind --leak-check=full --track-origins=yes ./app
          关注 "definitely lost" 后带文件名行号的分配点
GDB 动态: gdb -p PID
          break malloc
          commands → silent → bt 3 → continue → end
          # 或 catch syscall mmap / break operator new
组合:     终端1 valgrind --vgdb=yes --vgdb-error=0 ./app
          终端2 gdb ./app → target remote | vgdb
```
`--vgdb` 让 Valgrind 检测到的瞬间自动停入 GDB，直接看第一现场的栈与变量。

## 经验

- 一个函数五个 `return`、`delete` 只在最后一个之前 → 高概率泄漏点。
- Valgrind 告诉「哪里 + 什么类型」，GDB 告诉「现场变量」——组合最有效。
- `definitely lost` 是真泄漏；`possibly lost` 多因指针偏移技巧。
- `smaps` 看 PSS 比 RSS 准；增长曲线单调不回落即判定泄漏。
- 32 位进程注意虚拟地址空间上限，「内存没满」也可能因地址耗尽崩溃。
- 极端嵌入式（不能 Valgrind 也不敢 ASan）：重载 `operator new` 自建账本记 size/file/line。

## 坑点

- Valgrind 只跟踪 malloc/new 系列，不监控 mmap/brk。
- `-O2` 内联和变量优化会掩盖真实分配点 → 用 `-g -O0`。
- suppressions 写错会漏报真泄漏。
- 生产 `break malloc` 会高频命中，必须加条件 + 忽略计数；先摘流量。
- Valgrind 检测不到未执行的分支。

## MCP 映射

`gdb_start{mode:"attach", pid}` → `break malloc` → `cmd "commands ... bt 3 ... continue ... end"` → `wait:false`+`poll` 收集 → `gdb_end{detach:true}`。

权威：`gdb-manual.pdf` → Data / Altering Execution / Breakpoint Command Lists。
