# 12 · 嵌入式 gdbserver 交叉调试

板子只跑轻量 gdbserver，符号表和完整 gdb 留在宿主机。这是嵌入式/IoT/底层开发的基石技能。

## 连通前置（按顺序验）

```
板端: cat /proc/cpuinfo | grep -E "model name|cpu arch"   # armv7l or aarch64
      gdbserver :2345 --attach $(pidof app) 或 :2345 ./app
宿主机: nc -zv 板IP 2345
      aarch64-linux-gnu-gdb ./app → target remote 板IP:2345
```
工具链严格匹配架构：ARM32 → `arm-linux-gnueabihf-gdb` + 同链 gdbserver；ARM64 → `aarch64-linux-gnu-*`；通用 fallback `gdb-multiarch`（不支持部分 target feature，如硬件单步）。gdbserver 必须与 gcc 同一工具链编译，不能混用 Buildroot/Yocto/手动二进制。

## 命令链

```
file ./app                          # 宿主机带符号 ELF
target remote 板IP:2345
set solib-absolute-prefix <rootfs>  # 或 set sysroot
set substitute-path <编译路径> <本地路径>
break main → continue → bt → print
add-symbol-file module.ko <text_addr> -s .data <addr> -s .bss <addr>
```

## 经验

- 板上路径与主机符号路径是两个坐标，分开给；board ELF 经 samba 对宿主机可见即可。
- 内核模块调试：板端 `cat /sys/module/<m>/sections/{.text,.data,.bss}` 取地址，主机 `add-symbol-file` 加载，就能在驱动函数下断点——比 printk 刷日志省编译部署时间。
- TFTP/NFS 打通传输：编译输出挂到板端 `/mnt/nfs`，避免反复 scp。
- 断点打不上：确认程序未 strip；内核模块须等模块加载后再设断点。
- `list` 看不到源码：`-g` + 源码路径映射 `set substitute-path`。
- 内核调试还要备好对应版本 `vmlinux`，否则地址全是十六进制乱码。

## 坑点

- 版本错配：用 aarch64 gdb 连 arm32 gdbserver 会卡在 `Remote debugging from host` 后无响应；反向报 `Packet received is too long` 或拒连。
- `No such file or directory` 而文件确实存在：工具链 glibc 版本与板子不匹配，或动态库路径错。
- gdb 自身崩（`Cannot access memory at address`）：宿主机 gdb 问题，别在板上跑完整 gdb。
- `-O2` 下变量显示 `<optimized out>`，查不到内存地址。
- 防火墙挡 gdbserver 端口。

## MCP 映射

`gdb_start{mode:"remote", target:"板IP:1234", program:"主机侧符号文件"}` → `break` → `continue` → … → `gdb_end{detach:true}`。
remote 下 `run` 自动译为 `continue`（应答带 `translated`）；业务要活就 detach，默认 kill 先问。

权威：`gdb-manual.pdf` → Remote Debugging / Targets / GDB Remote Serial Protocol。
