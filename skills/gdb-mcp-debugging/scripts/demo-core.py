#!/usr/bin/env python3
"""demo-core.py — coredump 取证链演示（core 只读分析）。

前置：daemon 运行 + /tmp/boom 与 /tmp/boom.core 已按 scripts/sample-programs.md 生成。
用法：python3 demo-core.py <token> [url] [/tmp/boom] [/tmp/boom.core]

断言重点（对应实测事实 F9）：core 加载应答必须带崩溃信号事实。
"""
import sys
from mcpclient import McpHttp

def main():
    if len(sys.argv) < 2:
        print("用法: demo-core.py <token> [url] [program] [core]"); sys.exit(2)
    url = sys.argv[2] if len(sys.argv) > 2 else "http://172.16.40.125:18101/mcp"
    prog = sys.argv[3] if len(sys.argv) > 3 else "/tmp/boom"
    core = sys.argv[4] if len(sys.argv) > 4 else "/tmp/boom.core"
    c = McpHttp(url, sys.argv[1])
    fails = 0
    def ck(name, ok, detail=""):
        nonlocal fails
        print(f"[{'PASS' if ok else 'FAIL'}] {name}" + (f" | {detail}" if detail else ""))
        if not ok:
            fails += 1

    c.init("demo-core")
    sc, _ = c.call("gdb_list", {"include_closed": False})
    for s in (sc or {}).get("sessions") or []:
        if s.get("name") == "demo-core" and s.get("state") != "closed":
            c.call("gdb_end", {"session": s["session"]})

    sc, err = c.call("gdb_start", {"mode": "core", "program": prog, "core": core,
                                   "name": "demo-core"})
    sid = (sc or {}).get("session")
    ck("加载 core → 只读会话", bool(sid) and sc.get("read_only"), str(err or ""))
    if not sid:
        sys.exit(1)
    ls = sc.get("last_stop") or {}
    ck("应答带崩溃信号(F9)", ls.get("signal-name") in ("SIGSEGV", "SIGABRT", "SIGBUS", "SIGFPE", "SIGILL"),
       str({k: ls.get(k) for k in ("reason", "signal-name")}))

    sc, _ = c.call("gdb_act", {"session": sid, "action": "bt"})
    frames = (sc or {}).get("frames") or []
    ck("崩溃栈非空", len(frames) >= 1,
       str([(f.get("func"), f.get("line")) for f in frames[:3]]))

    sc, _ = c.call("gdb_act", {"session": sid, "action": "cmd",
                               "expression": "x/i $pc"})   # $pc 是跨架构别名(x86→rip/arm→pc)
    dis = (sc or {}).get("console") or ""
    print("       故障指令:", [l.strip() for l in dis.splitlines() if "=>" in l][:1] or "-")

    sc, err = c.call("gdb_act", {"session": sid, "action": "continue"})
    ck("只读护栏(执行动作被拒)", err is not None and "READ_ONLY_SESSION" in err, str(err or ""))

    sc, _ = c.call("gdb_end", {"session": sid})
    ck("gdb_end 释放", bool((sc or {}).get("closed")))

    print(f"\nDEMO_CORE {'OK' if fails == 0 else f'FAIL({fails})'}")
    sys.exit(1 if fails else 0)

if __name__ == "__main__":
    main()
