#!/usr/bin/env python3
"""demo-hello.py — 交互调试全链路演示（run/断点/命中/栈/单步/变量/退出）。

前置：daemon 运行 + /tmp/hello 已按 scripts/sample-programs.md 编译。
用法：python3 demo-hello.py <token> [http://172.16.40.125:18101/mcp]

断言式输出：每步 PASS/FAIL + 关键事实；退出码非 0 即链路回归失败。
（与 devcheck 的分工：devcheck 验服务端，本脚本验「Agent 视角的可用语义」。）
"""
import sys
from mcpclient import McpHttp

def main():
    if len(sys.argv) < 2:
        print("用法: demo-hello.py <token> [url]"); sys.exit(2)
    url = sys.argv[2] if len(sys.argv) > 2 else "http://172.16.40.125:18101/mcp"
    c = McpHttp(url, sys.argv[1])
    fails = 0
    def ck(name, ok, detail=""):
        nonlocal fails
        print(f"[{'PASS' if ok else 'FAIL'}] {name}" + (f" | {detail}" if detail else ""))
        if not ok:
            fails += 1

    c.init("demo-hello")
    # 预清场：只收掉**本演示名**的历史会话（all:true 会误杀其他用户的会话——禁止）
    sc, _ = c.call("gdb_list", {"include_closed": False})
    for s in (sc or {}).get("sessions") or []:
        if s.get("name") == "demo-hello" and s.get("state") != "closed":
            c.call("gdb_end", {"session": s["session"]})

    sc, err = c.call("gdb_start", {"mode": "run", "program": "/tmp/hello",
                                   "stop_at_entry": True, "name": "demo-hello"})
    sid = (sc or {}).get("session")
    ck("gdb_start(run, 停入口)", bool(sid) and sc.get("state") == "stopped", str(err or ""))
    if not sid:
        sys.exit(1)

    sc, err = c.call("gdb_act", {"session": sid, "action": "break", "expression": "fib"})
    ck("break fib", bool(sc) and sc.get("ok") and sc.get("bp_number"), str(err or sc))

    sc, _ = c.call("gdb_act", {"session": sid, "action": "continue"})
    st = (sc or {}).get("stopped") or {}
    args = ((st.get("frame") or {}).get("args")) or []
    ck("continue 命中且应答自带实参", st.get("reason") == "breakpoint-hit"
       and any(a.get("name") == "n" and a.get("value") == "10" for a in args))

    sc, _ = c.call("gdb_act", {"session": sid, "action": "bt"})
    funcs = [f.get("func") for f in (sc or {}).get("frames") or []]
    ck("bt 含 fib←main 两级", "fib" in funcs and "main" in funcs, str(funcs))

    sc, _ = c.call("gdb_act", {"session": sid, "action": "print", "expression": "n"})
    ck("print 实参 n=10", (sc or {}).get("value") == "10")

    lines = []
    for _ in range(3):
        sc, _ = c.call("gdb_act", {"session": sid, "action": "next"})
        lines.append(((sc or {}).get("stopped") or {}).get("frame", {}).get("line"))
    ck("next×3 行号推进", len(set(filter(None, lines))) >= 2, str(lines))

    sc, _ = c.call("gdb_act", {"session": sid, "action": "delete", "bp_numbers": ["1"]})
    ck("delete 断点", (sc or {}).get("ok"))
    sc, _ = c.call("gdb_act", {"session": sid, "action": "continue", "timeout_s": 60})
    ck("跑完自然退出", (sc or {}).get("state") == "exited"
       or str(((sc or {}).get("stopped") or {}).get("reason", "")).startswith("exited"))

    sc, _ = c.call("gdb_end", {"session": sid})
    ck("gdb_end 释放", bool((sc or {}).get("closed")))

    print(f"\nDEMO_HELLO {'OK' if fails == 0 else f'FAIL({fails})'}")
    sys.exit(1 if fails else 0)

if __name__ == "__main__":
    main()
