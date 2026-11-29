# 10 · 卡死 / 死循环 / CPU 100%

卡死先分性质：全线程 CPU≈0 是锁等待或 I/O 阻塞（见 02）；单线程 CPU≈100% 是用户态忙等死循环。

## 命令链

```
top -Hp PID                         # 找高 CPU 的 TID（单核满载 = 忙循环）
gdb -p PID → info threads → thread N → bt → frame 0 → list
→ p <flag>                          # 看忙等条件当前值
→ 切到潜在写者线程 → bt             # 看它卡在哪（锁/IO/初始化）
→ set var flag=true                 # 验证假设：CPU 是否立刻回落
```
轻量替代：`pstack PID`（本质是 `gdb -batch -ex "thread apply all bt" -p`），侵入更低。

## 经验

- 标准套路：top 找 PID → `gdb -p` 挂起 → `info threads` 扫全局 → 切忙碌线程 `bt` → `frame 0`+`list` 看现场。
- 典型形态：业务线程停在 `spin_wait()` / `steady_clock::now()`，纯用户态循环无 sleep。
- 一死一等组合：忙等线程 + 卡在 `pthread_mutex_lock`/资源初始化的写者线程 → flag 永不被置位。
- 验证用 `set var` 临时改值：CPU 从 100% 回落即实锤，再改代码。
- 自旋等待必须有退出机制：超时、`cpu_relax()`、超阈值转 sleep/wait、或直接改条件变量。
- busy spin 比阻塞危险：阻塞最多卡流程，自旋几秒打满整台机器。

## 坑点

- 不要一看 CPU 高就只查业务逻辑；`top -Hp` + `gdb -p` + `thread bt` 十几秒定位 80% 问题。
- 无 `-g` 时 pstack 输出十六进制地址，需 `addr2line`/`objdump` 反解。
- watchdog 判定无响应而重启：进程还在、不生成 core，只能靠请求耗时和线程栈推断。
- 生产 attach 风险见 09；确认性质后考虑 `gcore` 离线。

## MCP 映射

`gdb_start{mode:"attach", pid}` → `threads` → `thread N` → `bt` → `var`/`cmd "p flag"` → `var_assign{...}` 验证（先读原值、回读、还原）→ `gdb_end{detach:true}`。

权威：`gdb-manual.pdf` → Debugging an Already-running Process / Stack。
