# 示例 4 · 卡死进程排查（attach + 异步取证）

**演示目标**：生产进程疑似卡死，attach 上去抓现场，**且不把同步等待锁死**。

## 你对 WorkBuddy 说

> 主机上 pid 是 12345 的采集进程卡死了，attach 上去看看所有线程停在哪，别把它杀了。

## Agent 实际调用链

```
gdb_start  {mode:"attach", pid:12345, name:"hang-probe"}
           → attach 成功即 stopped；state/last_stop 带回初始帧
gdb_act    {action:"threads"}                  → 全部线程清单
gdb_act    {action:"thread", expression:"3"}   → 切线程
gdb_act    {action:"bt"}                       → 每线程停点（futex? 死循环?）
gdb_act    {action:"interrupt"}                # 若进程在跑需先停——超时是事实不是错误：
           → timed_out=true + hint「目标可能 D 态/futex 不可中断」
gdb_end    {session, detach:true}              → 放行，进程继续
```

**异步流演示**（目标在运行、等某事件时）：

```
gdb_act    {action:"continue", wait:false}     → 立即返回 terminal=running
gdb_act    {action:"poll", timeout_s:10}       → 收取 *stopped 事实；超时无事则返回空
```

## 预期效果判据

- `wait:false` 的 continue **毫秒级返回** running；`poll` 才收停止事实（两段式设计 D6）
- interrupt 超时返回 `timed_out:true` 而非报错——「超时是正常事实」的产品语义
- yama 拦截时得到 `PTRACE_DENIED` + hint 内嵌**实测 ptrace_scope 值与属主比对**（可操作错误 showcase）

## 提示词要点

| 写法 | 为什么好 |
|---|---|
| 直接给 pid | attach 的唯一必需坐标；说"那个采集进程"要先 ps，多一个回合 |
| 「别把它杀了」 | 对应 detach:true；生产进程默认语义必须人声明 |
| 「所有线程停在哪」 | 引导 threads→逐个 bt，而非只抓主线程——卡死排查的关键是锁持有者 |

## 跨用户变体

> "进程是 root 起的，用 sudo 调试" → `elevated:true`；无 NOPASSWD 时报 `PERMISSION_DENIED` 并给出 sudoers 配置行模板。
