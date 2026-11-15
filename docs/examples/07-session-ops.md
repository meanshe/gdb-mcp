# 示例 7 · 多会话运维管理

**演示目标**：多人/多任务共用一台调试主机的治理面——会话账本、额度、回收、故障自诊断。

## 你对 WorkBuddy 说

> 看看现在有哪些调试会话在跑、gdb 环境有没有问题，把不要的都收掉。

## Agent 实际调用链

```
gdb_list   {include_closed:true}
  → sessions[]（state/pid/idle_s/ttl_left_s）+ 环境观察面：
    gdb_probe{resolved, version, candidates, error}   # 调试失败第一站
    max_sessions / session_ttl_s / path_map 回显
gdb_end    {all:true}                                  # 批量回收
```

## 演示点剧本

| 场景 | 操作 | 预期 |
|---|---|---|
| 会话复用陷阱 | 同名再 start：`gdb_start {name:"demo"}` ×2 | 第二次 `SESSION_EXISTS`——调试会话不知道停在哪，隐式复用比新建危险（设计裁定） |
| 额度治理 | 起 5 个会话（默认 max=4） | 第 5 个 `SESSION_LIMIT` + hint 调 `GDB_MCP_MAX_SESSIONS` |
| 空闲回收 | start 后晾着（TTL 1800s；演示时 env `GDB_MCP_SESSION_TTL_S=60` 缩短） | gdb_list 里 idle_s 增长→reaper 收掉，closed 进 tombstone（history 20 条可查） |
| 环境自诊断 | gdb_list 的 gdb_probe.error | 没装 gdb-multiarch 时直接给 apt 命令 |

## 提示词要点

| 写法 | 为什么好 |
|---|---|
| 会话起名带上场景（`name:"ticket-42-debug"`） | 账本可读性——多任务并行的运维刚需，对应「给坐标」总则 |
| 「不要的都收掉」 | 引导 all:true 批量 end 而非逐个问；如需保留特定会话，点名说「除了 xx」 |

## 运维延伸（非工具能力，但同框演示工作流）

- daemon 生命周期：`gdb-mcp serve --http --addr 0.0.0.0:18101 --daemon` / `gdb-mcp stop --wait 15s`（优雅关闭上限 10s，wait 给足）
- 端口配置链：`--addr` > `GDB_MCP_HTTP_ADDR` > config.env > 默认 `127.0.0.1:18101`
- 体检：`scripts/verify-ubuntu.sh` 五段式（二进制/gdb/stdio/会话流/残留）
