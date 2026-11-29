# gdb-mcp 提交规范

基于 Conventional Commits 1.0，与 ssh-mcp 工程实践对齐。

## 格式

```
<type>(<scope>): <subject>
                              ← 空行
<body>                        ← 可选，说明 why 而非 what
                              ← 空行
<footer>                      ← 可选：BREAKING CHANGE / 引用
```

## type（6 种，禁自造）

| type | 用途 |
|---|---|
| `feat` | 新能力（工具、action、模式、配置键） |
| `fix` | 行为缺陷修复（含实测抓出的：MI 命令、错误映射、生命周期） |
| `docs` | README / spec / examples / skills |
| `test` | 单测、devcheck/mcpcheck/demo 驱动用例 |
| `build` | build.sh、Makefile、install/verify 脚本、打包布局 |
| `chore` | .gitignore、配置样例等杂项 |

## scope（取目录/模块名，小写）

`session` `tools` `gdbmi` `paths` `config` `cli` `mcp` `devcheck` `docs` `skills` `scripts` `root`（跨模块）

## subject 规则

- 祈使句，不加句号，≤72 字符
- 中文可用，术语保持英文（ptrace、MI、gdbserver）
- 一眼看出「改了什么行为」：✗ `fix(tools): 修改内存读取` → ✓ `fix(tools): memory 用朴素 read-memory-bytes，word_size 改结果侧分组`

## body 规则（本项目特色，强制）

**实测类提交必须引用事实编号**：修复/新增源于真机行为的，写明 `F1–F10`（docs/spec.md 实测事实表）或决策 `D1–D10`。

```
fix(session): core 加载后主动取证崩溃信号

console core-file 只回 ^done 不发 *stopped（F9），
last_stop 丢失死因。加载后取 $_siginfo.si_signo 与
-thread-info 帧投影进 last_stop；信号编号表只收
产 core 高频信号，未知不猜。

dev 主机 15.1 实测：boom.core → SIGSEGV 正确投影。
```

- 每行 ≤72 字符；说明动机与验证方式，不复述 diff
- 破坏性变更：footer `BREAKING CHANGE:` + 迁移说明（当前 0.x 阶段少用）

## 提交纪律

1. **原子提交**：一个逻辑变更一个 commit；能力+用例+文档同主题可同 commit，不同主题必须拆
2. **提交前门禁**：根目录 `./build.sh all`（vet + 单测 + 五平台出包）必过；碰 session/gdbmi/tools 的另跑 `cd code && go test -race ./...`
3. **不提交**：`dist/`、`*.log`、pid/token、`.workbuddy/`、`__pycache__/`（已在 .gitignore）
4. **禁止**：`--no-verify`、`--amend` 已推送提交、一次性 `git add .`（先 `git status` 核对清单）

## 版本发布

tag 用 `vX.Y.Z`（annotated）；版本号单一来源 `code/internal/version/version.go`，build.sh/build.cmd 从代码读取，脚本内不硬编码；发布 commit 单一职责 `build: release vX.Y.Z`。
