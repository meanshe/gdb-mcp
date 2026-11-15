# 示例 1 · 本机交互调试（入门全链路）

**演示目标**：一次对话走完 启动→断点→运行→命中→看栈→看变量→单步→退出。

## 你对 WorkBuddy 说

> 用 gdb 调一下开发主机上的 /tmp/hello，停在 fib 函数入口，看看传进去的参数，然后单步走三步，最后跑完退出。

## Agent 实际调用链

```
gdb_start  {mode:"run", program:"/tmp/hello", stop_at_entry:true, name:"hello-1"}
gdb_act    {session, action:"break", expression:"fib"}          → bp_number, 命中位置
gdb_act    {session, action:"continue"}                          → stopped.reason=breakpoint-hit, frame.args=[{n:10}]
gdb_act    {session, action:"bt"}                                → 帧列表 [fib, main]
gdb_act    {session, action:"print", expression:"a"}             → 局部变量值
gdb_act    {session, action:"next"}  ×3                          → 行号轨迹 7→8→9
gdb_act    {session, action:"continue"}                          → state=exited, reason=exited-normally
gdb_end    {session}
```

## 预期效果判据

- `stop_at_entry` 回显停在 `_start`（signal 0 是入口停点的正常形态）
- `continue` 应答**自带停止现场**（frame 含实参 n=10），无需再查
- 退出事实 reason 为 `exited-normally`（本项目实测 F2）

## 提示词要点

| 写法 | 为什么好 |
|---|---|
| 「停在 fib 函数入口」 | 断点表达式明确，Agent 不用猜位置 |
| 「看传进去的参数」 | 意图导向——命中后 frame.args 自动带出，不需要点名调用 print |
| 「单步走三步」 | next 而非 step：不进库函数，演示噪音小 |
| 「跑完退出」 | 触发完整状态机（exited → INFERIOR_EXITED 语义） |

## 反例对比

- ✗ "帮我调试 hello" → Agent 会反问停哪里；给坐标省一个回合
- ✗ "在 main 设断点然后运行看看" → 若样本 strip 掉 main（如 /bin/sleep），会得到 `Function "main" not defined`——先让 Agent `cmd "info functions"` 或直接停入口
