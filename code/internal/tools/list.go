package tools

import (
	"context"

	"github.com/meanshe/gdb-mcp/internal/contracts"
	"github.com/meanshe/gdb-mcp/internal/session"
)

func init() { ListHandler = List }

// List 返回会话快照与环境观察面（gdb 探测结果、PATH_MAP）。
//
// 「可排查问题」的落点：不起会话也能确认服务端的 gdb 是否可用、
// 路径映射是否生效——这两个是 90% 的 start 失败根因。
func List(ctx context.Context, rt *Runtime, in contracts.ListInput) (contracts.ListOutput, error) {
	limit := in.Limit
	if limit <= 0 {
		limit = 50
	}
	infos := rt.Store.List(in.IncludeClosed)
	if len(infos) > limit {
		infos = infos[:limit]
	}

	out := contracts.ListOutput{
		OK:              true,
		Total:           len(infos),
		Active:          rt.Store.Count(),
		MaxSessions:     rt.Config.MaxSessions,
		ReaperIntervalS: int(rt.Config.ReaperInterval.Seconds()),
		SessionTTLS:     int(rt.Config.SessionTTL.Seconds()),
	}
	for _, si := range infos {
		out.Sessions = append(out.Sessions, toSessionInfo(si))
	}
	for _, m := range rt.Paths.Maps() {
		out.PathMap = append(out.PathMap, contracts.PathMapEntry{Win: m.Win, Linux: m.Linux})
	}

	// gdb 探测：不起会话的可用性事实
	probe := contracts.GdbProbe{Candidates: rt.Config.GdbCandidates}
	path, ver, err := session.FindGdb(rt.Config, "")
	if err != nil {
		probe.OK = false
		probe.Error = err.Error()
	} else {
		probe.OK = true
		probe.Resolved = path
		probe.Version = ver
	}
	out.GdbProbe = probe
	return out, nil
}

func toSessionInfo(s session.Info) contracts.SessionInfo {
	return contracts.SessionInfo{
		Session: s.Session, Name: s.Name, Mode: s.Mode, Program: s.Program,
		PID: s.PID, Target: s.Target, Core: s.Core,
		GdbPath: s.GdbPath, GdbVersion: s.GdbVersion, Elevated: s.Elevated,
		State: string(s.State), ReadOnly: s.ReadOnly, LastStop: s.LastStop,
		ExitCode: s.ExitCode, Signal: s.Signal,
		CreatedAt: s.CreatedAt, LastUsedAt: s.LastUsedAt, IdleS: s.IdleS,
		LastError: s.LastError,
	}
}
