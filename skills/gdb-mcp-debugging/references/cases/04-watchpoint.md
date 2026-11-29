# 04 · Heisenbug / 状态篡改（观察点）

行断点监视「执行到某行」，观察点监视「某块内存被写」。间接写入（指针别名、DMA、并发线程）只有观察点拦得住。

## 何时用

变量值合法但被改成错误值、加 printf 就不复现、全局状态莫名变化。核心优势：先知道「哪个状态坏了」，不必先猜「哪个函数写坏了它」。

## 命令链

```
b main → run → p &target            # 取本次会话的地址（栈变量每次运行会变）
watch -location *$watched            # 固定字段地址；$watched 是 GDB 便利变量
watch g_status if g_status == 0xFF   # 条件收窄
rwatch buf[0]                        # 读触发
awatch flag                          # 读写都触发
continue → bt → 看 Old value / New value / 写入线程
```
`watch expr` 看表达式值变化、`watch -location expr` 看固定地址写入——写入相同数值时前者不触发，是常见误用。

## 经验

- 用 `set $watched = &state->mode` 固定地址；`watch state` 看指针本身，`watch *state` 看指向对象，三者不同。
- 硬件观察点走 CPU 调试寄存器（x86 DR0–DR7），对时序干扰极小，适合 Heisenbug。
- 触发太频就加条件或限定线程。
- 堆对象被改，优先 ASan 跑一遍查越界；观察点更适合「合法地址上的错误业务写入」。
- 抓到栈后记下，再回头改代码，别在停住时凭直觉改。

## 坑点

- x86 只有 4 个硬件调试寄存器；用完及时删，超了会失败。
- `-O2` 下变量可能驻留寄存器，`watch` 失效 → 用 `-O0`/`-Og`。
- 对象销毁、vector 扩容、内存池复用后地址可能已易主；局部变量出作用域失效；再次 `run` 要重设。
- 软件观察点靠频繁单步比较，极慢；容器/虚拟化环境可能无调试寄存器。
- 多字节/跨边界对象可能耗多个硬件资源；报「无法插入」先缩小范围，别开更宽权限。

## MCP 映射

`gdb_start{mode:"run"|"attach"}` → `var`/`cmd "watch -location ..."` → `continue` → `bt` → `gdb_end`。`wait:false`+`poll` 避免长等。

权威：`gdb-manual.pdf` → Breakpoints, Watchpoints, and Catchpoints / Data。
