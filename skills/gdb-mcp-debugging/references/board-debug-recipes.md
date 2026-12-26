# 板端调试配方（RK3568 / Hi35xx / SigmaStar 通用）

原则：板上只跑 gdbserver（瘦），符号、core 分析全在主机。

## 配方 0 · 一次性准备

- [ ] 板端放 `gdbserver`（与主机 gdb 大版本配对；Buildroot/Yocto 开 `GDB_SERVER` 或从工具链拷贝）
- [ ] 主机免密 SSH 到板（走 ssh-mcp）
- [ ] 符号文件与板端运行体同一次构建

## 配方 1 · 启动即调

```bash
gdbserver --attach :1234 $(pidof app)     # 在跑 → attach
gdbserver :1234 <BOARD_APP>               # 从头起
```
```
gdb_start {mode:"remote", target:"<BOARD_IP>:1234", program:"<WIN_DRIVE>:/build/app"}
```
判据：frame 停在 `_start` = 连接与符号均正常。

## 配方 2 · 生产崩溃 → core 回主机（推荐默认）

```bash
# 板端（重启失效；持久化进 /etc/sysctl.d/）
echo "/tmp/core.%e.%p" > /proc/sys/kernel/core_pattern
ulimit -c unlimited
scp <USER>@<BOARD_IP>:/tmp/core.app.* <WIN_DRIVE>:/cores/
```
```
gdb_start {mode:"core", program:"<WIN_DRIVE>:/build/app", core:"<WIN_DRIVE>:/cores/core.app.NNNN"}
bt → print → x/i $pc → 六段式报告
```
⚠️ aarch64 寄存器名 pc/lr/sp/x0，用 `x/i $pc`，勿照抄 x86 的 rip。

## 配方 3 · 跑飞初筛（无 core）

```
gdb_start{mode:"remote"} → threads → cmd "thread apply all bt"   # 无 -thread-apply，走 console
```
看：D 态内核栈（gdb 不可见，转 `/proc/<pid>/task/*/stack`）；死循环看 pc 是否在小地址区间反复。

## 配方 4 · 内核 vmcore —— 出 gdb-mcp 射程

kernel panic/Oops 用 `crash` utility（配 kernel-panic-handbook）。gdb 开 vmlinux 仅限静态反汇编。

## 语义备忘

| 事项 | 结论 |
|---|---|
| remote run | 自动译 continue（translated 字段），别写进脚本 |
| 收尾 | 业务要活 → `end{detach:true}`；默认 kill |
| gdbserver 掉线 | 会话变 dead；重起 gdbserver + 重新 start（会话不复用是裁定） |
| 多板并发 | 每板一会话；max_sessions=4，先 gdb_list 清场 |
| apport 管道 core_pattern | 外部 gcore 被 yama 拦；走 gdb 会话内 `gcore <path>` |
