package tools

import (
	"context"

	"github.com/meanshe/gdb-mcp/internal/contracts"
	"github.com/meanshe/gdb-mcp/internal/mcperrors"
	"github.com/meanshe/gdb-mcp/internal/session"
)

func init() { EndHandler = End }

// End 关闭一个或全部会话，返回逐会话的释放事实。
//
// detach=true 让 inferior 存活（attach/remote）——这是远程运维的刚需：
// 调试一次不能等于重启一次业务。
func End(ctx context.Context, rt *Runtime, in EndIn) (EndOut, error) {
	out := EndOut{OK: true}

	if in.Session == "" && !in.All {
		return failEnd(out, mcperrors.New(mcperrors.CodeInvalidArg,
			"必须提供 session 或 all=true", ""))
	}
	if in.Session != "" && in.All {
		return failEnd(out, mcperrors.New(mcperrors.CodeInvalidArg,
			"session 与 all 二选一，不能同时提供", ""))
	}

	opts := session.CloseOptions{Detach: in.Detach, Force: in.Force, Reason: "requested"}

	if in.All {
		opts.Reason = "close_all"
		for _, rep := range rt.Store.CloseAll(ctx, opts.Reason) {
			out.Closed = append(out.Closed, toEntry(rep))
		}
		return out, nil
	}

	sess := rt.Store.Resolve(in.Session)
	if sess == nil {
		out.NotFound = append(out.NotFound, in.Session)
		return failEnd(out, mcperrors.New(mcperrors.CodeSessionNotFound,
			"会话不存在: "+in.Session, "用 gdb_list 查看现存会话"))
	}
	if sess.State() == session.StateClosed {
		out.AlreadyClosed = append(out.AlreadyClosed, sess.ID)
		return out, nil
	}
	rep := rt.Store.Close(ctx, sess, opts)
	out.Closed = append(out.Closed, toEntry(rep))
	return out, nil
}

func toEntry(r *session.CloseReport) CloseEntry {
	return CloseEntry{
		Session: r.Session, Name: r.Name, Released: r.Released,
		Detached: r.Detached, Reason: r.Reason, State: string(r.State),
	}
}

// CloseEntry 是 contracts 的别名（保持 tools 层类型引用简短）。
type CloseEntry = contracts.CloseEntry

func failEnd(out EndOut, err error) (EndOut, error) {
	me := mcperrors.From(err)
	out.OK = false
	out.Code, out.Message, out.Hint = string(me.Code), me.Message, me.Hint
	return out, err
}
