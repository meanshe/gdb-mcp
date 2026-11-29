# 07 · OOM vs 程序崩溃

进程消失先分性质：core 解释「程序怎么错的」，dmesg 解释「内核为什么动手」。两条路径完全不同，务必先看 dmesg。

## 判据表

| 特征 | 结论 |
|---|---|
| 退出码 137、无 core、`Out of memory: Kill process` | OOM killer |
| 退出码 139/134、有 core | 程序自身崩溃（见 01） |
| `segfault at 0` | 空指针解引用 |
| SIGKILL + cgroup memory.max 触顶 | 容器 OOM（退出码也可能是 137） |
| 进程还在但不处理请求、心跳超时 | watchdog 重启，非崩溃 |

137 不一定是 OOM，可能是外部信号或 cgroup 限额，必须看 dmesg 那条写明「哪个进程、占多少、剩余可用」的记录。

## 命令链

```
dmesg -T | grep -i "oom\|killed process"     # 时间戳转可读
dmesg -T | grep segfault                      # segfault at 0
journalctl -xe --since "1 hour ago" | grep -i segfault
cat /sys/fs/cgroup/.../memory.max             # cgroup 限额
systemctl show SERVICE | grep -i memory
echo $?                                       # 退出码
```

## 经验

- OOM 根因往往不在被杀的进程：缓存吃满、日志读进内存、批处理拉太多行，被杀的只是恰好最占内存的。按时间点对齐各进程内存曲线，看谁在涨。
- OOM 前的 `Mem-Info` 段列各区 free/anon/slab，判断是应用膨胀还是内核 slab 泄漏。
- 时间对齐：dmesg、systemd、应用日志按时间戳还原崩溃前后几十秒事件链。
- 确认 OOM 后查容量与限制：memory.max、容器 limit、swap 是否禁用、缓存是否无上限。
- 日志突然截断（半句话）≈ 崩溃瞬间；往前找最近一次改动或新流量形态。
- 治理：systemd-coredump、符号归档、coredumpctl 巡检、`Restart=on-failure`、限容独立分区。

## 坑点

- 容器 core 写在内部临时文件系统，重启即丢 → 必须挂宿主持久卷。
- 137 不唯一定位 OOM（见上）。
- watchdog 场景进程没死、不生成 core，只能靠请求耗时和线程栈推断。
- 堆越大越要关注 32 位地址空间上限。

## MCP 映射

OOM 判定本身不走 gdb-mcp（用 ssh-mcp 查 dmesg/cgroup）；确认是崩溃后转 `gdb_start{mode:"core"}` 走 01。

权威：`gdb-manual.pdf` → Operating System Information / Core Files。
