#!/usr/bin/env python3
"""mcpclient.py — 极简可复用 MCP 客户端（Streamable HTTP，stdlib-only）。

用途：演示/回归/自动化脚本的公共底座；与 WorkBuddy 走完全相同的协议链路。

用法（作为库）:
    from mcpclient import McpHttp
    c = McpHttp("http://172.16.40.125:18101/mcp", token="<gdb-mcp token --show>")
    c.init()
    sc, err = c.call("gdb_list", {})
    # sc: structuredContent(dict)；err: 业务错误的三要素文本（isError 场景）

设计要点（实测教训固化，详见 references/mi-facts.md）:
    * 响应双形态兼容：SSE(event/data 行) 与裸 JSON 单帧。
    * Mcp-Session-Id 响应头自动持有并随后续请求携带。
    * 每调用一条完整 JSON-RPC 往返——**禁止一次性灌管道**：
      tools/call 并发无顺序保证，批量下发会产生假阴性（verify 脚本实测教训）。
"""
import json
import urllib.request


class McpHttp:
    def __init__(self, url, token, timeout=120):
        self.url, self.token, self.timeout = url, token, timeout
        self.sid = None
        self._nid = 0

    # ---- 对外 ----

    def init(self, client_name="mcpclient"):
        """标准三段式握手：initialize → 应答 → initialized 通知。"""
        self._rpc("initialize", {
            "protocolVersion": "2025-06-18", "capabilities": {},
            "clientInfo": {"name": client_name, "version": "1.0"}})
        self._rpc("notifications/initialized", {}, notify=True)

    def call(self, tool, args):
        """tools/call 便捷面。返回 (structuredContent|None, errText|None)。"""
        m = self._rpc("tools/call", {"name": tool, "arguments": args})
        if m is None:
            return None, "no matching frame"
        if "error" in m:
            return None, "protocol: " + json.dumps(m["error"], ensure_ascii=False)
        res = m.get("result", {}) or {}
        sc = res.get("structuredContent")
        if sc:
            return sc, None
        if res.get("isError"):
            txt = "".join(c.get("text", "") for c in res.get("content", [])
                          if c.get("type") == "text")
            return None, txt
        return res, None

    # ---- 内部 ----

    def _rpc(self, method, params=None, notify=False):
        body = {"jsonrpc": "2.0", "method": method}
        if params is not None:
            body["params"] = params
        if not notify:
            self._nid += 1
            body["id"] = self._nid
        req = urllib.request.Request(
            self.url, data=json.dumps(body).encode(),
            headers={
                "Authorization": "Bearer " + self.token,
                "Content-Type": "application/json",
                "Accept": "application/json, text/event-stream",
                **({"Mcp-Session-Id": self.sid} if self.sid else {}),
            })
        resp = urllib.request.urlopen(req, timeout=self.timeout)
        h = resp.headers.get("mcp-session-id")
        if h:
            self.sid = h
        if notify:
            return None
        raw = resp.read().decode()
        frames = [l[6:] for l in raw.splitlines() if l.startswith("data: ")]
        if not frames and raw.strip():
            frames = [raw.strip()]
        for f in frames:
            try:
                m = json.loads(f)
            except json.JSONDecodeError:
                continue
            if m.get("id") == body.get("id"):
                return m
        return None


if __name__ == "__main__":
    import sys
    tok = sys.argv[1] if len(sys.argv) > 1 else ""
    url = sys.argv[2] if len(sys.argv) > 2 else "http://172.16.40.125:18101/mcp"
    c = McpHttp(url, tok)
    c.init()
    sc, err = c.call("gdb_list", {})
    print(json.dumps(sc or err, ensure_ascii=False, indent=1))
