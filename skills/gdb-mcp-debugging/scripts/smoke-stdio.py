#!/usr/bin/env python3
"""本机部署冒烟：拉起 gdb-mcp.exe stdio，经 MCP 调试本机 Windows 程序。"""
import json, os, subprocess, sys

EXE = r"D:/workbench/apps/gdb-mcp/bin/gdb-mcp.exe"
PROG = "D:/workbench/apps/gdb-mcp/smoke/hello.exe"  # 必须绝对路径（实测约束）

p = subprocess.Popen([EXE, "serve"], cwd=os.path.dirname(EXE),
                     stdin=subprocess.PIPE, stdout=subprocess.PIPE,
                     stderr=subprocess.DEVNULL, bufsize=0)
seq = 0

def send(obj):
    global seq
    seq += 1
    if "id" in obj:
        obj["id"] = seq
    p.stdin.write(json.dumps(obj).encode() + b"\n")
    p.stdin.flush()
    if "id" not in obj:
        return None
    while True:
        line = p.stdout.readline().decode().strip()
        if not line:
            raise RuntimeError("EOF from server")
        msg = json.loads(line)
        if msg and msg.get("id") == seq:
            return msg

def call(name, args):
    r = send({"jsonrpc": "2.0", "id": None, "method": "tools/call",
              "params": {"name": name, "arguments": args}})
    if not r or "result" not in r:
        print("RPC ERROR:", json.dumps(r, ensure_ascii=False)[:300], file=sys.stderr)
        return {}
    txt = "\n".join(c.get("text", "") for c in r["result"].get("content", []))
    try:
        return json.loads(txt)
    except Exception:
        return {"text": txt}

send({"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": {
    "protocolVersion": "2025-03-26", "capabilities": {},
    "clientInfo": {"name": "local-smoke", "version": "1"}}})
send({"jsonrpc": "2.0", "method": "notifications/initialized"})
print("[1] stdio handshake OK")

r = call("gdb_start", {"mode": "run", "program": PROG, "name": "smoke", "stop_at_entry": True})
print("[2] gdb_start:", "ok" if r.get("ok") else r)
sess = r.get("session")
if not sess:
    sys.exit(1)

print("[3] break add:", call("gdb_act", {"session": sess, "action": "break", "expression": "add"}).get("ok"))
r = call("gdb_act", {"session": sess, "action": "continue", "timeout_s": 15})
print("[4] continue:", r.get("stopped", {}).get("reason"), "frame:", r.get("stopped", {}).get("frame", {}).get("func"))
print("[5] print a:", call("gdb_act", {"session": sess, "action": "print", "expression": "a"}).get("value"))
print("[6] print b:", call("gdb_act", {"session": sess, "action": "print", "expression": "b"}).get("value"))
print("[7] bt frames:", len(call("gdb_act", {"session": sess, "action": "bt"}).get("frames", [])))
print("[8] gdb_end:", call("gdb_end", {"session": sess}).get("ok"))

p.terminate()
p.wait(timeout=10)
print("=== SMOKE PASS ===")
