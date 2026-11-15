# 示例 6 · 跨用户权限调试（elevated 与可操作错误）

**演示目标**：调试不属于当前用户的进程时的权限链路，以及「错误即向导」的产品能力。

## 你对 WorkBuddy 说

> attach 板上 root 进程 8123 调试一下。

## Agent 实际调用链与三种结局

```
gdb_start {mode:"attach", pid:8123, elevated:true}
```

| 环境状态 | 结果 | 价值演示 |
|---|---|---|
| sudo 免密（NOPASSWD 配好） | 会话 OK，gdb 以 root 跑 | 正常链路 |
| sudo 要密码 | `PERMISSION_DENIED`，hint 给出 sudoers 行模板：`pi ALL=(ALL) NOPASSWD: /usr/bin/gdb-multiarch` | **不替你改系统**，给可复制的修复命令 |
| yama ptrace_scope=1 且未提权 | `PTRACE_DENIED`，hint 内嵌**实测值**（当前 scope、目标属主 vs 运行用户）+ 两个选项：elevated:true 或 sysctl 临时放开（附回滚命令） | 可观测性优先于开关 |

## 提示词要点

| 写法 | 为什么好 |
|---|---|
| 直说「root 进程」 | Agent 会自动带 elevated:true 试路径；不说可能先撞一次 PTRACE_DENIED 再绕 |
| 追问「怎么配免密调试」 | 触发 hint 链路——工具返回的 sudoers 模板原样给你，含作用域最小化建议 |

## 本项目实测事实（为什么这是演示重点）

- 中文 locale 的 gdb 报 `ptrace: 不允许的操作`——**无英文关键词**，错误映射按 ptrace 一词判定才 locale 无关（实测 F4）；demo 里把主机切中文环境更能体现稳健性
- dev 主机 ptrace_scope=1 + 无 NOPASSWD 双条件齐备，这条错误链路每一环都可现场复现
