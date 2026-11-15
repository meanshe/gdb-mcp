#!/usr/bin/env python3
"""gdb-mcp 演示驱动：走 MCP HTTP 协议（与 WorkBuddy 相同的接入方式），
对 /tmp/hello 逐步演示 启动/断点/运行/单步/栈/变量/寄存器/内存/退出。
"""
import json, sys, urllib.request

URL = "http://172.16.40.125:18101/mcp"
TOK = "e4rUmXYKkCuxkLJwkO6BEhGzaSH0-f5ooA-pCzgD3IU"
SID = None
nid = 0

def rpc(method, params=None, notify=False):
    global nid, SID
    body = {"jsonrpc": "2.0", "method": method}
    if params is not None: body["params"] = params
    if not notify:
        nid += 1; body["id"] = nid
    req = urllib.request.Request(URL, data=json.dumps(body).encode(), headers={
        "Authorization": "Bearer " + TOK,
        "Content-Type": "application/json",
        "Accept": "application/json, text/event-stream",
        **({"Mcp-Session-Id": SID} if SID else {}),
    })
    resp = urllib.request.urlopen(req, timeout=90)
    sid_h = resp.headers.get("mcp-session-id")
    if sid_h: SID = sid_h
    if notify: return None
    raw = resp.read().decode()
    for line in raw.splitlines():
        if line.startswith("data: "):
            msg = json.loads(line[6:])
            if msg.get("id") == nid: return msg.get("result", {})
    return {}

def call(tool, args):
    r = rpc("tools/call", {"name": tool, "arguments": args})
    sc = r.get("structuredContent") or {}
    return sc

def step(title, obj):
    print("\n" + "=" * 62)
    print("### " + title)
    print(json.dumps(obj, ensure_ascii=False, indent=1)[:2600])

# 握手
rpc("initialize", {"protocolVersion": "2025-06-18", "capabilities": {},
                   "clientInfo": {"name": "demo", "version": "1.0"}})
rpc("notifications/initialized", notify=True)
step("0. 环境探测（gdb_list：gdb 可用性 + 会话额度）",
     call("gdb_list", {}))

# 1. 启动：停在入口
out = call("gdb_start", {"mode": "run", "program": "/tmp/hello",
                         "stop_at_entry": True, "name": "hello-demo"})
sid_sess = out.get("session")
step("1. 启动会话 stop_at_entry（gdb_start）", out)

# 2. 设断点
out = call("gdb_act", {"session": sid_sess, "action": "break", "expression": "hello.c:7"})
step("2. 设置断点 hello.c:7（循环体内 t=a+b）", out)

# 3. 运行 → 命中断点，自动带停止现场
out = call("gdb_act", {"session": sid_sess, "action": "continue"})
step("3. 运行（gdb_act continue）→ 命中断点现场", out)

# 4. 查看调用栈
out = call("gdb_act", {"session": sid_sess, "action": "bt"})
step("4. 查看调用栈（gdb_act bt）", out)

# 5. 查看变量
out = call("gdb_act", {"session": sid_sess, "action": "print", "expression": "i"})
step("5a. 局部变量 i（print）", out)
out = call("gdb_act", {"session": sid_sess, "action": "print", "expression": "a"})
step("5b. 局部变量 a（print）", out)
out = call("gdb_act", {"session": sid_sess, "action": "print", "expression": "g_counter"})
step("5c. 全局变量 g_counter（print）", out)

# 6. 单步 next ×3
for k in range(1, 4):
    out = call("gdb_act", {"session": sid_sess, "action": "next"})
    fr = (out.get("stopped") or {}).get("frame") or {}
    print(f"\n--- next #{k}: 行 {fr.get('line')} 函数 {fr.get('func')} ---")

# 7. 寄存器
out = call("gdb_act", {"session": sid_sess, "action": "registers"})
regs = out.get("registers") or []
step(f"7. 寄存器快照（{len(regs)} 个，节选前 6）",
     {"ok": out.get("ok"), "sample": regs[:6]})

# 8. 内存：读 g_counter
out = call("gdb_act", {"session": sid_sess, "action": "memory",
                       "address": "&g_counter", "length": 16, "word_size": 4})
step("8. 查看内存 &g_counter 16 字节（gdb_act memory）", out)

# 8b. 危险动作演示：改内存（写回原值，可逆）
mem = out.get("memory", "")
out = call("gdb_act", {"session": sid_sess, "action": "mem_write",
                       "address": "&g_counter", "data": mem})
step("8b. 内存写回危险动作演示（mem_write 原值往返，dangerous 标记）", out)

# 9. 断点管理：列出→禁用→删除
out = call("gdb_act", {"session": sid_sess, "action": "break_list"})
step("9a. 断点列表（break_list）", out)
# -break-info 应答形态: payload={"num":"1","bkpts":[{"bkpt":{...}}]}
def first_bp_num(payload):
    for b in (payload or {}).get("bkpts") or []:
        bb = b.get("bkpt") if isinstance(b, dict) else None
        if isinstance(bb, dict) and bb.get("number"):
            return bb["number"]
    return ""
bp = first_bp_num(out.get("payload")) or "1"
out = call("gdb_act", {"session": sid_sess, "action": "disable", "bp_numbers": [bp]})
step(f"9b. 禁用断点 #{bp}", out)
out = call("gdb_act", {"session": sid_sess, "action": "delete", "bp_numbers": [bp]})
step(f"9c. 删除断点 #{bp}", out)

# 10. 跑完 → 自然退出事实
out = call("gdb_act", {"session": sid_sess, "action": "continue"})
step("10. 剩余流程跑完（continue → exited 事实）", out)

# 11. inferior 输出取证
out = call("gdb_act", {"session": sid_sess, "action": "output"})
step("11. 程序 stdout 取证（output）", out)

# 12. 错误演示：对已退出会话做 bt
out = call("gdb_act", {"session": sid_sess, "action": "bt"})
step("12. 错误语义演示：退出后 bt（INFERIOR_EXITED + hint）", out)

# 13. 收尾
out = call("gdb_end", {"session": sid_sess})
step("13. 关闭会话（gdb_end）", out)
out = call("gdb_list", {"include_closed": True})
step("14. 会话账本（gdb_list：closed 可查不可复用）",
     {"total": out.get("total"), "active": out.get("active"),
      "last": (out.get("sessions") or [{}])[-1]})
print("\nDEMO_DONE")
