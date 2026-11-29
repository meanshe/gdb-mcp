# 13 · 栈溢出 / 栈破坏

先分清两个概念：递归过深（Stack Overflow，合法使用但空间不够）与栈缓冲区越界（Stack Buffer Overflow，非法写入破坏数据）。症状类似、排查方向完全不同。

## 症状判据

| 症状 | 指向 |
|---|---|
| `bt` 全是 `??` | 帧指针/返回地址被破坏 |
| 同一组帧无限重复、几百上千层 | 递归失控 |
| 崩在函数入口第一条指令 | 栈空间被吃光，压栈触底 |
| 返回地址 `0x4141414141414141` | 典型缓冲区溢出覆盖 |
| 启动即崩、偶发 | 栈上大数组越界 |

## 命令链

```
bt → info frame → info registers（看 rip/rsp 是否非法）
x/64gx $rsp                          # 原始栈快照，找代码段地址、校验 RBP 链
x/16gx $rsp-32                       # 崩溃点之前，找异常重复模式
watch *(long*)<返回地址槽>            # 谁写坏了返回地址
ulimit -s                            # 栈大小（通常 8MB）
```
FPO 下 bt 失效：依赖 DWARF `.debug_frame`/`.eh_frame`，或 `-fno-omit-frame-pointer` 重建。

## 经验

- `-fstack-protector-strong` 是免费错误检测器：canary 把未定义行为提前暴露（`*** stack smashing detected ***`），比事后追返回地址省事。
- `bt` 帧地址不单调递增、出现跳变 → 链断了；用 `info frame` 逐个核对，或扫栈上有效返回地址手工拼路径。
- 栈问题重启即丢证据，先留 core 再分析。
- 外部输入/协议解析/固定缓冲区拷贝处，调试版加运行时边界断言。
- 递归必须设深度上限或改显式栈迭代；线程栈太小用 `pthread_attr_setstacksize` 加大。

## 坑点

- core 与二进制、符号 build-id 不一致 → 符号「看着能用但全错」。
- `-O2`/`-O3` 的尾调用优化让中间函数从栈中消失。
- 多线程在信号处理里直接 `bt` 可能抓错线程。
- 「崩溃地址在可控内存区」≠ 可利用：优化后寄存器分配会让人高估。
- 同一 PoC 在测试机与目标机表现不同，先核对 libc 版本与分配器。

## MCP 映射

`gdb_start{mode:"core"|"run"}` → `bt` → `registers` → `memory{addr:$rsp,length:512}` → `cmd "x/i $pc"` → `gdb_end`。反向配合见 08。

权威：`gdb-manual.pdf` → Stack / Data / Signals。
