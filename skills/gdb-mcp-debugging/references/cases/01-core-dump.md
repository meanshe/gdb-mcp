# 01 · 崩溃 / Core Dump 事后复盘

core 是死亡瞬间的快照，不是死亡过程的录像。补齐日志时间线才有完整叙事。

## 信号判据

| 退出码 | 信号 | 常见根因 |
|---|---|---|
| 139 | SIGSEGV | 空/野指针、越界、栈溢出 |
| 134 | SIGABRT | assert、double free、未捕获异常 |
| 136 | SIGFPE | 除零、INT_MIN/-1 |
| 132 | SIGILL | 非法指令、函数指针被篡改 |
| 137 | SIGKILL | OOM 或被外部杀（见 07） |

栈特征：`bt` 全是 `??` → 栈被破坏（见 13）；同一组帧无限重复 → 递归栈溢出；地址混乱 → 返回地址被写坏。

## 前置

`ulimit -c unlimited`；`core_pattern` 带元数据命名并指向持久卷，容器需挂载宿主目录；发布归档带符号二进制，build-id 与线上一致。

## 命令链

```
gdb ./app core → bt full → frame N → info locals / info args
→ info registers → x/16i $pc-32 → info threads / thread apply all bt
```
三命令主体解剖：`bt` 定死因、`info locals` 看数据、`info threads` 拿全员口供。

## 经验

- 栈顶常在 libc，向下找第一个自己的帧；崩溃点打补丁治标，追坏值来源才治本。
- 四种死因模式：SIGSEGV 悬空指针 / SIGABRT 主动自杀 / 栈坏 / 堆早已内伤崩在分配器。
- `0x0` 查初始化，`0xcccccccc`/`0xcdcdcdcd` 查未初始化或 UAF。
- 堆内伤类 core 只能证明死相，真凶回测试环境用 ASan 重演。
- 三段接力：事前 ASan/TSan 布控 → 事中日志/低扰动采样 → 事后 core + GDB。

## 坑点

- 未在分析前删 core；磁盘告急先压缩或移离线。
- 线上二进制 strip 过 → 栈帧全 `??`（见 11）。
- 交叉 core 用宿主 `addr2line` → 架构错位，须用工具链自带版本。

## MCP 映射

`gdb_start{mode:"core", program, core}` → `bt` → `frame N` → `print` → `cmd "x/i $pc"` → `gdb_end`。
只读会话写动作报 `READ_ONLY_SESSION`，是护栏。六段式报告：现象→假设→命令→根因→修复→验证。

权威：`gdb-manual.pdf` → Core Files / Stack / Data / Signals。
