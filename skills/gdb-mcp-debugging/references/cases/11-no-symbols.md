# 11 · 无符号 / stripped 二进制崩溃

线上为体积和安全 strip 掉符号后，`bt` 只剩裸地址和 `??`。符号不可丢，只可「离线保管」。

## 前置（最重要）

```
objcopy --only-keep-debug app app.debug     # 抽调试信息
strip --strip-debug -o app.stripped app     # 发布版
gdb ./app.stripped -ex "symbol-file app.debug"
addr2line -e app.debug 0x400520 -f -C       # 地址→函数+行号
```
构建产物、符号文件、版本号三者按同一版本归档；`build-id` 必须一致（`readelf -n` 比对），版本看错了符号会「看着能用但行号全错」。

## 命令链

```
info proc mappings / info sharedlibrary     # 模块基址
disassemble / x/10i $pc-0x20                # 反汇编崩溃指令附近
info registers                              # ABI：x86-64 System V 前六参 RDI,RSI,RDX,RCX,R8,R9
stepi / ni                                  # 指令级单步
set $pc=... / set {int}addr=0x90909090      # 必要时改 PC / 填 NOP
```
`addr2line` 相对偏移 = 崩溃地址 − 模块加载基址；动态库崩溃必须指定对应 `.so` 的符号文件。

## 经验

- 崩溃在 `.so` 却把地址丢给主程序的 addr2line → 毫无意义。
- 跨架构：ARM/MIPS 崩溃须用工具链自带 `aarch64-linux-gnu-addr2line`，宿主 `/usr/bin/addr2line` 会罢工或给错结果。
- `-O3` 过度优化导致行号偏移 → 用 `-Og` 重建，别拿 `-O3` 硬磕。
- 有地址无函数名可用 `info symbol 0x...`（若仍有部分符号表）。
- 通过字符串引用定位功能、观察系统调用模式、看调用约定与参数传递。
- 无符号只能靠寄存器和汇编推断，效率低——优先补符号，其次才逆向。

## 坑点

- 直接对 stripped 文件用 addr2line 会失败（缺符号与源码路径）。
- FPO（`-O2`/`-O3` 省略帧指针）让 RBP 链回溯失效，bt 可能错。
- 动态库未加载 / 热加载时符号对不上。
- JIT 代码、动态生成指令无法静态反解。

## MCP 映射

`gdb_start{mode:"core"|"run", program}` → `cmd "disassemble"` → `registers` → `memory{addr}` → `cmd "x/i $pc"`。符号文件通过服务端配置或 `cmd "symbol-file ..."` 加载。

权威：`gdb-manual.pdf` → Symbols / Source / Debugging Optimized Code / Debuginfod。
