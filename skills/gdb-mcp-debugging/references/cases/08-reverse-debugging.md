# 08 · 反向调试 / 定位「何时变错」

反向调试让程序倒着走，消除已执行代码的效果。适合「变量变错了但不知哪一步改的」、调用栈全是问号、难复现逻辑错误。

## 命令链

```
start → record full → continue → 发现状态不对 → p var
→ reverse-step / reverse-next / reverse-continue / reverse-finish
→ watch var → reverse-continue 直接回退到它被改写的那一行
→ record save / record restore 保存恢复轨迹
```
栈全是问号时：崩溃后看 `$rsp` → `set can-use-hw-watchpoints 0`（部分版本反向时硬件断点失效）→ 在 `$rsp` 设观察点 → `reverse-continue` → 停在写坏栈的那一行。

## 经验

- `record` 必须在目标代码路径执行前开启，否则回退不到。
- 配合观察点效果最佳：先记录，再 watch，再 `reverse-continue`。
- 适用：难复现 bug、复杂数据流、多线程并发、内存踩踏/泄漏/重复释放、栈损坏。
- 分段记录：只录感兴趣区间，用 `set record full insn-number-max` 控上限（默认 200000）。
- rr 才是真正可靠的反向调试：它录制所有非确定性输入（系统调用、信号、时间），回放 100% 精确；gdb 的 reverse 是快照回滚，仅适合单线程、无系统调用、无浮点的小程序。

## 坑点

- 开销大：慢 10–100 倍，记录日志可达 GB 级（默认记录在内存）。
- 多线程只可靠记录主线程；系统调用、信号、mmap、ptrace 可能中断记录。
- `reverse-continue` 无效排查：是否 record full、是否在支持架构（x86/x86_64）、gdb≥7.0、fork/exec 后失效、断点是否在记录区间内。
- 报错 `Target child does not support reverse debugging` 时改用 rr。

## MCP 映射

当前 MCP action 无反向专用动作，用 `cmd "record full"` / `cmd "reverse-continue"` 透传；会话名标注 `-reverse`；长录制用 `wait:false`+`poll`。

权威：`gdb-manual.pdf` → Reverse Execution / Process Record and Replay。
