#!/usr/bin/env python3
"""端到端实验：MCP 客户端经 HTTP 调试远程主机上的程序。

用法：GDB_MCP_TOKEN=$(gdb-mcp token --show) python3 demo-win-remote.py [url] [program]
"""
import urllib.request, json, sys, time, os

URL = sys.argv[1] if len(sys.argv) > 1 else "http://<DEV_HOST>:18101/mcp"
TOK = os.environ.get("GDB_MCP_TOKEN", "<TOKEN>")
PROGRAM = sys.argv[2] if len(sys.argv) > 2 else "<WIN_DRIVE>:/gdb-mcp-lab/lab"
SID = None
SEQ = 0

def post(body):
    global SID, SEQ
    h = {"Content-Type": "application/json",
         "Accept": "application/json, text/event-stream",
         "Authorization": "Bearer " + TOK}
    if SID:
        h["Mcp-Session-Id"] = SID
    req = urllib.request.Request(URL, data=json.dumps(body).encode(), headers=h, method="POST")
    with urllib.request.urlopen(req, timeout=30) as r:
        sid = r.headers.get("Mcp-Session-Id")
        if sid and not SID:
            SID = sid
        raw = r.read().decode()
    if not raw.strip():
        return {}
    line = next((l for l in raw.splitlines() if l.startswith("data:")), raw)
    return json.loads(line[5:].strip())

def req(body):
    global SEQ
    SEQ += 1
    body["id"] = SEQ
    return post(body)

def call(name, args):
    res = req({"jsonrpc": "2.0", "method": "tools/call",
               "params": {"name": name, "arguments": args}})
    if "error" in res:
        return {"ERR": res["error"]}
    content = res.get("result", {}).get("content", [])
    txt = "\n".join(c.get("text", "") for c in content if c.get("type") == "text")
    try:
        return json.loads(txt)
    except Exception:
        return {"text": txt}

def show(label, obj, limit=1400):
    s = json.dumps(obj, ensure_ascii=False, default=str)
    print("\n### " + label)
    print(s[:limit] + (" ...(truncated)" if len(s) > limit else ""))

# 0. 握手
req({"jsonrpc": "2.0", "method": "initialize",
     "params": {"protocolVersion": "2025-03-26", "capabilities": {},
                "clientInfo": {"name": "win-mcp-lab", "version": "1.0"}}})
post({"jsonrpc": "2.0", "method": "notifications/initialized"})
print("MCP handshake OK, session:", SID)

# 1. 启动：用客户端路径，验证服务端路径翻译（需配 GDB_MCP_PATH_MAP）
r = call("gdb_start", {"mode": "run", "program": PROGRAM,
                       "name": "win-lab", "stop_at_entry": True})
show("1. gdb_start (client path -> server)", r)
sess = r.get("session") or r.get("payload", {}).get("session")
if not sess:
    print("!! no session, abort"); sys.exit(1)

# 2. 断点 main 与 fib
show("2a. break main", call("gdb_act", {"session": sess, "action": "break", "expression": "main"}))
show("2b. break fib", call("gdb_act", {"session": sess, "action": "break", "expression": "fib"}))
show("2c. break_list", call("gdb_act", {"session": sess, "action": "break_list"}))

# 3. 运行（命中入口 stop_at_entry 后 continue 到 main 断点）
show("3. continue -> main", call("gdb_act", {"session": sess, "action": "continue", "timeout_s": 15}))

# 4. 栈
show("4. bt", call("gdb_act", {"session": sess, "action": "bt", "max_frames": 8}))

# 5. 变量 / 全局
show("5a. print i", call("gdb_act", {"session": sess, "action": "print", "expression": "i"}))
show("5b. print arr", call("gdb_act", {"session": sess, "action": "print", "expression": "arr"}))
show("5c. print p", call("gdb_act", {"session": sess, "action": "print", "expression": "p"}))
show("5d. print g_counter", call("gdb_act", {"session": sess, "action": "print", "expression": "g_counter"}))

# 6. 内存（朴素 -data-read-memory-bytes 实测，result 侧分组）
show("6. memory @arr 20 bytes", call("gdb_act", {"session": sess, "action": "memory", "address": "arr", "length": 20, "word_size": 4}))

# 7. next 单步 + continue 到 fib
show("7a. next", call("gdb_act", {"session": sess, "action": "next"}))
show("7b. continue -> fib", call("gdb_act", {"session": sess, "action": "continue", "timeout_s": 15}))
show("7c. bt @fib", call("gdb_act", {"session": sess, "action": "bt", "max_frames": 8}))
show("7d. print n", call("gdb_act", {"session": sess, "action": "print", "expression": "n"}))

# 8. 寄存器 + 反汇编当前 PC
show("8a. registers", call("gdb_act", {"session": sess, "action": "registers"}))
show("8b. x/i $pc", call("gdb_act", {"session": sess, "action": "cmd", "expression": "x/i $pc"}))

# 9. 结束
show("9. gdb_end", call("gdb_end", {"session": sess}))
print("\n=== DONE ===")
