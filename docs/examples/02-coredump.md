# 示例 2 · 崩溃现场分析（coredump）

**演示目标**：core 快照只读取证 → 六段式根因报告。本项目实测链路（boom.c 空指针写）。

## 你对 WorkBuddy 说

> 分析主机上 /tmp/boom.core，程序是 /tmp/boom，给出崩溃原因和修复建议。

## Agent 实际调用链

```
gdb_start  {mode:"core", program:"/tmp/boom", core:"/tmp/boom.core"}
           → read_only=true, last_stop={reason:"core-file", signal:"SIGSEGV", frame:{...}}
gdb_act    {action:"bt"}                      → #0 handle @boom.c:11 ← #1 main @19
gdb_act    {action:"print", expression:"p->ack"}  → 0x0
gdb_act    {action:"frame", expression:"1"} + print p.ack   → 上游未赋值
gdb_act    {action:"cmd", expression:"x/i $rip"}  → movl $0x1,(%rax)  ← 故障指令实锤
gdb_act    {action:"cmd", expression:"info registers rip rax rdi"}
gdb_act    {action:"memory", address:"local_buf", length:16}  → 崩溃前数据痕迹
gdb_act    {action:"continue"}                → READ_ONLY_SESSION（护栏演示）
gdb_end
```

## 预期效果判据

- 加载即带**死因信号**（SIGSEGV / si_signo=11）——本项目实测 F9：gdb 对 core-file 不发 `*stopped`，工具已主动取证投影进 last_stop
- 根因报告含「故障指令 + 寄存器 + 变量」三角证据，不是只看一行栈
- 执行/写动作全被 `READ_ONLY_SESSION` 拒绝、查询放行——现场零污染

## 提示词要点

| 写法 | 为什么好 |
|---|---|
| 「core 和程序两个路径都给」 | core 分析必须 program+core 配对（架构/符号一致），缺一个工具直接 CORE_NOT_FOUND |
| 「给出原因和修复建议」 | 触发完整证据链（只说"看看"可能只回一个 bt） |
| 板端场景加一句「core 在板上，先拉到主机」 | 引导 Agent 组合 ssh-mcp 取件 + gdb-mcp 分析 |

## 常见追问（延伸演示）

> "si_addr 是多少？确认就是写 0 地址。" → `cmd "print $_siginfo._sifields._sigfault.si_addr"`
> "handle 函数完整反汇编看看" → `cmd "disassemble handle"`
