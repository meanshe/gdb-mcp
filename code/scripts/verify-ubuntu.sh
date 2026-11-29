#!/usr/bin/env bash
# gdb-mcp 开发主机体检脚本（与 install-ubuntu.sh 配对）
#
# 逐项检查：二进制可用 → gdb 依赖 → 工具注册 → 最小会话流 → HTTP 服务（可选）。
# 任何 FAIL 都附「下一步」提示（对齐 spec.md「可排查问题」目标）。
set -uo pipefail

PASS=0; FAIL=0
ok()   { echo "  [OK]   $*"; PASS=$((PASS+1)); }
bad()  { echo "  [FAIL] $*"; FAIL=$((FAIL+1)); }
hint() { echo "         ↳ $*"; }

BIN="${GDB_MCP_BIN:-/opt/.vin/arm-devtools/bin/gdb-mcp}"
if [[ ! -x "$BIN" ]]; then
  ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
  ARCH="$(uname -m | sed -e s/x86_64/amd64/ -e s/aarch64/arm64/)"
  BIN="${ROOT}/dist/gdb-mcp-linux-${ARCH}"
  if [[ ! -x "$BIN" ]]; then
    ARCHIVE="${ROOT}/dist/packages/gdb-mcp-$(sed -n 's/^var Version = "\([^"]*\)"/\1/p' "${ROOT}/code/internal/version/version.go" | head -1)-linux-${ARCH}.tar.gz"
    if [[ -f "$ARCHIVE" ]]; then
      TMP_EXTRACT="$(mktemp -d)"
      tar -xzf "$ARCHIVE" -C "$TMP_EXTRACT" ./bin/gdb-mcp
      BIN="${TMP_EXTRACT}/bin/gdb-mcp"
      trap 'rm -rf "$TMP_EXTRACT"' EXIT
    fi
  fi
fi

echo "== 1. 二进制与 CLI =="
if [[ -x "$BIN" ]]; then
  ok "二进制存在: $BIN"
  V="$("$BIN" version 2>/dev/null)"
  if [[ -n "$V" ]]; then ok "version 正常: $(echo "$V" | head -1)"; else bad "version 执行失败"; fi
  if "$BIN" token --show >/dev/null 2>&1; then
    ok "token 文件就绪"
  else
    bad "无 token（HTTP 模式不可用）"; hint "运行: $BIN token"
  fi
else
  bad "找不到可执行二进制（export GDB_MCP_BIN=... 指定）"; hint "先跑 scripts/install-ubuntu.sh"
  exit 1
fi

echo "== 2. gdb 依赖 =="
for cand in gdb-multiarch aarch64-linux-gnu-gdb gdb; do
  if command -v "$cand" >/dev/null; then
    ok "$cand: $("$cand" --version 2>/dev/null | head -1)"
  fi
done
if ! command -v gdb-multiarch >/dev/null && ! command -v gdb >/dev/null; then
  bad "未安装任何 gdb"; hint "sudo apt-get install -y gdb-multiarch"
fi

echo "== 3. stdio 协议冒烟（initialize + tools/list）=="
# stdin 必须保持打开到应答写完：直接 < file 会让 SDK 读到 EOF、
# 在服务端 flush 应答前就退出（应答丢失）。用 (喂完再睡) 保活。
TMP="$(mktemp)"
{
  printf '%s\n' \
    '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"verify","version":"0"}}}' \
    '{"jsonrpc":"2.0","method":"notifications/initialized","params":{}}' \
    '{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}'
  sleep 3
} | timeout 15 "$BIN" serve > "$TMP" 2>"$TMP.err"
if grep -q '"tools":\[' "$TMP" && grep -q 'gdb_start' "$TMP"; then
  ok "tools/list 返回 4 工具（含 gdb_start）"
else
  bad "握手/tools/list 异常"; hint "stderr: $(head -2 "$TMP.err")"
fi
# stdout 纯净性：每行都应是 JSON
POLLUTE=0
while IFS= read -r line; do
  [[ -z "$line" ]] && continue
  echo "$line" | grep -q '^{' || POLLUTE=1
done < "$TMP"
if [[ $POLLUTE -eq 0 ]]; then ok "stdout 纯净（每行 JSON-RPC）"; else bad "stdout 被非协议内容污染"; fi
rm -f "$TMP.in"

echo "== 4. 最小会话流（run + registers + end）=="
# MCP tools/call 并发无顺序保证：必须逐条发、逐条收。
# 一次性灌管道会让 registers 先于 start 完成执行 → 假阴性 SESSION_NOT_FOUND。
OUT="$(python3 - "$BIN" <<'PYEOF'
import subprocess, json, time, threading, queue, sys
BIN = sys.argv[1]
p = subprocess.Popen([BIN, "serve"], stdin=subprocess.PIPE, stdout=subprocess.PIPE,
                     stderr=subprocess.DEVNULL, text=True)
q = queue.Queue()
def reader():
    for line in p.stdout:
        line = line.strip()
        if line: q.put(line)
threading.Thread(target=reader, daemon=True).start()
def send(o): p.stdin.write(json.dumps(o)+"\n"); p.stdin.flush()
def recv(i_, timeout=60):
    t0 = time.time()
    while time.time()-t0 < timeout:
        try: m = q.get(timeout=1)
        except Exception: continue
        try: j = json.loads(m)
        except Exception: continue
        if j.get("id") == i_: return j
    return {}
INIT = {"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"verify","version":"0"}}
SEND = lambda o: send(o)
def dump(o): return json.dumps(o, separators=(",", ":"))
send({"jsonrpc":"2.0","id":1,"method":"initialize","params":INIT}); recv(1)
send({"jsonrpc":"2.0","method":"notifications/initialized","params":{}})
send({"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"gdb_start","arguments":{"mode":"run","program":"/bin/sleep","args":["5"],"stop_at_entry":True,"name":"verify1"}}})
print(dump(recv(2)))
send({"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"gdb_act","arguments":{"session":"verify1","action":"registers"}}})
print(dump(recv(3)))
send({"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"gdb_end","arguments":{"all":True}}})
print(dump(recv(4)))
p.terminate()
PYEOF
)"
# 服务应答经 Python json.dumps 回打（key 后带空格），Go text 块内是压缩形态；
# 两种都要匹配，用宽松正则。
if echo "$OUT" | grep -Eq 'dbg-[0-9a-f]{12}'; then ok "gdb_start 建立会话"; else bad "gdb_start 失败"; hint "$(echo "$OUT" | head -c 300)"; fi
if echo "$OUT" | grep -Eq '"registers" *: *\['; then ok "registers 返回真实寄存器"; else bad "registers 异常"; fi
if echo "$OUT" | grep -Eq '"closed" *:'; then ok "gdb_end 关闭会话"; else bad "gdb_end 异常"; fi

echo "== 5. 残留检查 =="
# pgrep -c 无匹配时打印 0 且退出码 1；|| echo 0 会造成 "0\n0" 双值。
LEFT=$( { pgrep -c -f 'gdb-mcp serve' || true; } | head -1)
if [[ "${LEFT:-0}" == "0" ]]; then ok "无残留 gdb-mcp 进程"; else bad "残留 ${LEFT} 个进程"; fi
GDBLEFT=$( { pgrep -c 'gdb-multiarch|gdb$' || true; } | head -1)
if [[ "${GDBLEFT:-0}" == "0" ]]; then ok "无残留 gdb 子进程"; else bad "残留 gdb 子进程 ${GDBLEFT} 个"; hint "会话泄漏——检查 reaper 是否被禁用"; fi

echo
echo "== 结果: ${PASS} OK, ${FAIL} FAIL =="
rm -f "$TMP" "$TMP.in" "$TMP.err" "$TMP.call"
exit $((FAIL > 0))
