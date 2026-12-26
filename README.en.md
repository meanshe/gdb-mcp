> [中文](README.md) | English

# gdb-mcp

**GDB Debug Session Manager MCP Server** — a production-grade MCP server for embedded Linux development workflows (Ubuntu dev host + ARM board).

Resident on the dev host and powered by `gdb --interpreter=mi2`, it exposes session-based remote debugging to MCP clients (WorkBuddy / Claude and other agents): local run debugging, attach to a live process, `target remote` to a board-side gdbserver, and offline core-file analysis.

Orthogonal to ssh-mcp: starting/stopping gdbserver and orchestrating board-side commands belong to ssh-mcp; gdb-mcp owns only the debug session. When the client and server use different path prefixes (e.g. a Windows agent editing code over a network mount on the dev host), configure `GDB_MCP_PATH_MAP` for automatic bidirectional translation with no manual conversion; translation is off by default and environment-agnostic.

## Features

- **4 tools**: `gdb_start` / `gdb_act` (24 debug actions) / `gdb_end` / `gdb_list`, strongly typed schemas, zero custom protocol layer (official [go-sdk](https://github.com/modelcontextprotocol/go-sdk) v1.8.0)
- **4 session modes**: `run` (local launch) / `attach` (process attach, cross-user elevated) / `remote` (gdbserver, auto-translates run→continue) / `core` (read-only post-mortem)
- **Async debug flow**: `wait:false` + `poll` two-phase `*stopped` collection — matches observed gdb behavior (`^running` only acknowledges), so hung targets never block a synchronous wait
- **Automatic path translation**: `GDB_MCP_PATH_MAP` (optional, off by default), client paths in, server paths out, responses reverse-translated
- **Actionable errors**: every error carries code / message / hint / detail; the PTRACE_DENIED hint embeds the measured ptrace_scope value and process owner comparison
- **Permission-friendly**: never changes your system — when yama blocks attach or `sudo -n` is unavailable, it gives copy-paste fix commands instead of jargon
- **Engineered lifecycle**: session quota (default 4), idle/absolute TTL reclamation, `detach:true` keeps the inferior alive, no orphan gdb on service crash (Pdeathsig)
- **Single-file deployment**: `CGO_ENABLED=0` static binary (amd64/arm64/armv5/armv7), zero runtime dependencies on Ubuntu 16.04+; `/opt/.vin/arm-devtools` layout + `bin/` symlink + idempotent PATH injection

## Quick Start

### 1. Build (any platform, cross-compile)

```bash
./build.sh all       # root unified entry: vet + unit tests + dev + 5-platform packages
./build.sh dev       # current-platform binary only → dist/gdb-mcp[.exe]
ls dist/packages/    # gdb-mcp-1.0.1-linux-amd64.tar.gz etc., each with its own .sha256
```

`build.sh` / `build.cmd` expose only four commands: `all` / `dev` / `deploy` / `clean`; the version has a single source of truth in `code/internal/version/version.go`, read by the scripts. Extracting an archive yields a Unix layout: `bin/gdb-mcp` + `etc/gdb-mcp/` + `man/` + `skills/gdb-mcp-debugging/` (SKILL.md + references/ + scripts/) + `lib/` + `includes/` + `logs/`. `code/build.sh` and `code/Makefile` are compatibility forwarders only.

### 2. Install (dev host)

```bash
./scripts/install-ubuntu.sh              # /opt/.vin/arm-devtools/{packages,bin} + PATH
source ~/.profile                        # or reopen shell
gdb-mcp version
```

### 3. Double-click to run (Windows) = resident HTTP service

Double-click `bin/gdb-mcp.exe` (or run with no arguments in a terminal) to start the HTTP MCP service, default `127.0.0.1:18101`, token auto-generated at `~/.config/gdb-mcp/token`. Detection rule: stdin is a pipe (launched by an MCP client) → stdio; console/double-click → HTTP **and auto-daemonized** (detached from the parent job object, so closing the parent window does not kill the service), pid written to `~/.config/gdb-mcp/gdb-mcp.pid`, stop with `gdb-mcp stop`. Explicit `gdb-mcp serve` is unaffected and always stdio.

### 4. stdio mode (launched by client, simplest)

```json
{ "mcpServers": { "gdb": { "command": "/opt/.vin/arm-devtools/bin/gdb-mcp", "args": ["serve"] } } }
```

### 5. Manual HTTP mode (recommended: resident on dev host, remote access from Windows agent)

```bash
gdb-mcp token                                           # first run: generate ~/.config/gdb-mcp/token (0600)
gdb-mcp serve --transport http --daemon                 # default listen 127.0.0.1:18101
gdb-mcp serve --transport http --addr 0.0.0.0:18101 --daemon  # expose to LAN (token auth still on)
gdb-mcp stop --wait 10s                                 # idempotent stop
# --http is a compatibility alias for --transport http; --transport stdio (default) is for MCP clients
```

Port resolution priority: `--addr` explicit > `GDB_MCP_HTTP_ADDR` env > config.env > default `127.0.0.1:18101`.

```json
{ "mcpServers": { "gdb": { "type": "http", "url": "http://<DEV_HOST>:18101/mcp",
  "headers": { "Authorization": "Bearer <gdb-mcp token --show>" } } } }
```

## Typical Agent Usage

```text
# Board-side remote debugging (start gdbserver on the board via ssh-mcp first)
gdb_start  {mode:"remote", target:"<BOARD_IP>:1234", program:"<WIN_DRIVE>:/app/build/app"}
gdb_act    {session, action:"break", expression:"main.c:42"}
gdb_act    {session, action:"continue"}                     # returns *stopped snapshot on hit
gdb_act    {session, action:"bt"} / print / registers / memory
gdb_end    {session, detach:true}                           # leave the target process alive

# Hang diagnosis (async, never locked by a 30s synchronous wait)
gdb_act    {action:"continue", wait:false} → a few seconds later gdb_act {action:"poll"}

# On-site core analysis (gcore inside a gdb session, bypassing apport/ptrace_scope)
gdb_start  {mode:"core", program:"<WIN_DRIVE>:/app/build/app", core:"<WIN_DRIVE>:/var/crash/app.1234"}
gdb_act    {action:"bt", max_frames:50}
```

## Configuration

`code/config/config.env.example` (keys prefixed `GDB_MCP_`; priority env > config.env > default). Key entries:

| Key | Default | Description |
|---|---|---|
| `GDB_MCP_GDB_CANDIDATES` | `gdb-multiarch:aarch64-linux-gnu-gdb:gdb` | Probe order |
| `GDB_MCP_PATH_MAP` | empty (off) | Client↔server path translation, configure `<WIN_DRIVE>:/=<SERVER_ROOT>/` as needed |
| `GDB_MCP_HTTP_ADDR` | `127.0.0.1:18101` | Default listen address for `serve --transport http` (--addr takes precedence) |
| `GDB_MCP_MAX_SESSIONS` | 4 | Concurrent session quota |
| `GDB_MCP_SESSION_TTL_S` / `MAX_LIFETIME_S` | 1800 / 14400 | Idle reclamation / absolute lifetime |
| `GDB_MCP_ALLOW_SUDO` | true | Elevated session switch |

## Verification & Health Check

```bash
./scripts/verify-ubuntu.sh        # 5-stage post-install check (binary/gdb/stdio/session flow/leftovers)
```

Full acceptance on the dev host (30+ business-layer cases + real stdio protocol layer) lives in `code/cmd/devcheck/`:

```bash
./gdb-mcp-devcheck -zpath                 # full business cases
./gdb-mcp-mcpcheck -bin /opt/.vin/arm-devtools/bin/gdb-mcp
```

## Compatibility

| Environment | Status |
|---|---|
| Ubuntu 24.04 / gdb-multiarch 15.1 | ✅ All green in field tests (run/attach/remote/core/permissions/async flow/daemon) |
| Ubuntu 22.04 | Tested baseline (gdb 12/13) |
| Ubuntu 16.04 / gdb 7.11 | Minimum compatibility claim: static binary runs; gdb version probed at startup (<7.11 errors); `break_list` has a built-in 7.11 fallback. Run `gdb-mcp-devcheck` on real hardware to close the loop |

## Documentation

- [docs/spec.md](docs/spec.md) — Design spec: architecture decisions (D1–D10), measured facts (F1–F10), tool contracts, state machine, error code table, configuration, acceptance records
- [docs/examples/](docs/examples/README.md) — **Prompt engineering example catalog** (7 scenarios: intro debugging / coredump / board remote / hang attach / memory forensics / permissions / multi-session ops, each with prompt → call chain → criteria)
- [skills/gdb-mcp-debugging/](skills/gdb-mcp-debugging/SKILL.md) — **Reusable skill pack**: SKILL workflow + references (measured facts / prompt patterns / board recipes) + scripts (MCP client library / assertion-based demo scripts / sample programs)
- `code/config/config.env.example` — Fully commented config sample
- `code/.mcp.json.stdio.example` / `.mcp.json.http.example` — MCP integration configs

## Project Layout

```
code/cmd/gdb-mcp        Entry point (cobra: serve / token / stop / version)
code/internal/mcp       Single SDK contact surface (registers 4 tools + error boundary)
code/internal/tools     Pure business handlers (no SDK import)
code/internal/session   Session state machine / gdb spawn / reaper / ptrace forensics
code/internal/gdbmi     MI2 protocol client (stream abstraction, fake-pipe driven unit tests)
code/internal/paths     Client↔server bidirectional path translation
code/internal/config    GDB_MCP_* env > config.env > default
```

## Contributing

Commit conventions and engineering discipline: [CONTRIBUTING.md](CONTRIBUTING.md).

## License

[Apache-2.0](LICENSE)
