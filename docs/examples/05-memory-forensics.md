# 示例 5 · 内存与寄存器取证

**演示目标**：底层问题定位三板斧——读内存、看寄存器、反汇编故障指令；以及危险写动作的受控往返。

## 你对 WorkBuddy 说

> 调试 /tmp/hello，停在 main 第 16 行之后，把 g_counter 的内存原样读出来，然后演示一次内存改写并还原。

## Agent 实际调用链

```
gdb_start  {mode:"run", program:"/tmp/hello", stop_at_entry:true}
gdb_act    {action:"break", expression:"hello.c:16"} → continue 命中
gdb_act    {action:"memory", address:"&g_counter", length:8, word_size:4}
           → payload.words=["0a000000",...]（小端 10）+ begin 与 print &g_counter 地址一致
gdb_act    {action:"mem_write", address:"&g_counter", data:"ff"*8}
           → dangerous:true；复读确认真写入
gdb_act    {action:"mem_write", ...原值}             → 还原往返
gdb_act    {action:"print", expression:"&g_counter"} # 表达式地址核对
gdb_act    {action:"cmd", expression:"x/4xw &g_counter"}  # 控制台等价写法对照
gdb_act    {action:"registers"}                      → 全量机器面
gdb_act    {action:"cmd", expression:"info registers rip rax rdi rsi"}  # 名称对照
```

## 预期效果判据

- `memory` 的 begin **精确等于** `print &变量` 的地址（本项目修复项：`-data-read-memory-bytes` 的 `-o` 是字节偏移不是显示宽度，word_size 走结果侧分组——实测 F10）
- `mem_write` 返回带 `dangerous:true` 标记——不可回滚动作显式声明
- 寄存器双视角：`registers` 全量机器面（本项目 x86-64 共 143 个）+ `cmd info registers` 名称对照

## 提示词要点

| 写法 | 为什么好 |
|---|---|
| 「原样读出来」 | 拿 contents 原始 hex 而非格式化视图，取证要保真 |
| 「演示改写并还原」 | 显式授权危险动作 + 自带回滚约束——这是 dangerous 类动作的正确打开方式 |
| 「小端」 | 跨架构取证声明字节序预期（板端 aarch64 同为小端，但 big-endian MIPS 样本时必须说） |

## 延伸

> "看 rsp 往下 64 字节是不是被踩了" → memory 栈区取证（缓冲区溢出初筛）
