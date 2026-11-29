# 05 · 越界 / UAF / 堆踩踏

崩溃点不是故障点。崩在 `operator delete`、`_int_free` 内部，说明堆块头被更早的越界写破坏了。

## 症状 → 工具选型

| 症状 | 首选工具 |
|---|---|
| 能重新编译、怀疑越界/UAF/double free | ASan（直接给分配栈+释放栈） |
| 已现场崩溃无法复现 | Core Dump + GDB 事后分析 |
| 未初始化值 / 莫名逻辑异常 | Valgrind `--track-origins=yes` |
| 堆碎片化、malloc 失败 | GDB `x` 原始字节审计 heap metadata |

## 命令链

```
ASan: gcc -g -O1 -fsanitize=address -fno-omit-frame-pointer
      ASAN_OPTIONS=detect_leaks=1:abort_on_error=1 ./app
GDB:  bt → 定位崩溃对象地址 → x/8gx $rsp → x/16xb <addr>
      → 看 chunk size 字段低位是否被篡改
glibc: MALLOC_CHECK_=3 或 GLIBC_TUNABLES=glibc.malloc.check=3
       （新版本需 LD_PRELOAD=libc_malloc_debug.so）
不改构建：valgrind --leak-check=full ./app
```

## 经验

- 常见根因：多模块共用结构体但头文件各自维护，申请按旧 size、赋值按新定义 → 稳定越界。
- ASan redzone 让越界写立刻报 `heap-buffer-overflow`，比事后猜快。
- 堆踩踏「 silent failure」：可能几小时后才崩，只有踩到关键数据才暴露。
- 分层防御：开发/单测常开 ASan → 集成测试 Valgrind → 长稳 heaptrack → 线上 core。
- 最忌「猜」：看到指针可疑就加 if 或 cout 只会碰运气；先让工具暴露调用栈、访问类型、内存归属。

## 坑点

- ASan 内存涨 2–3 倍、速度降约一半，只放测试/CI。
- Valgrind 慢 10–50×，依赖运行路径，未覆盖分支查不到。
- `MALLOC_CHECK_` 替代分配器更慢且写 stderr，别长期挂生产。
- 栈越界比堆越界更易崩溃、定位更明显；堆常覆盖元数据后 silent failure。
- 崩溃在库内部时查本模块的大块 memcpy/memset/超长下标写。

## MCP 映射

`gdb_start{mode:"run"|"core"}` → `bt` → `memory{addr,length}` → `cmd "p/x *(long*)..."` → `gdb_end`。读原始字节用 `memory`，结果侧按 wordSize 分组。

权威：`gdb-manual.pdf` → Data / Examining the Symbol Table。
