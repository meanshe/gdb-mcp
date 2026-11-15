package session

import (
	"context"
	"time"

	"github.com/meanshe/gdb-mcp/internal/logx"
	"github.com/meanshe/gdb-mcp/internal/mcperrors"
)

// CloseOptions 控制关闭行为。
type CloseOptions struct {
	// Detach：先 -target-detach 让 inferior 脱离调试继续存活，再退 gdb。
	// 远程运维刚需——"调试完让业务进程活下来"。run/core 模式无意义自动降级 false。
	Detach bool
	// Force：跳过宽限期立即中止在途 MI 命令。
	Force bool
	// Reason：报告里的关闭原因（requested/close_all/replaced/reaped/start_failed）。
	Reason string
}

// CloseReport 是关闭后的事实报告。
type CloseReport struct {
	Session  string   `json:"session"`
	Name     string   `json:"name,omitempty"`
	Released []string `json:"released"` // 释放的资源：detach/gdb/process
	Detached bool     `json:"detached"` // inferior 是否被放行存活
	Reason   string   `json:"reason"`
	State    State    `json:"state"`
}

// Close 释放会话全部资源：MI 层优雅退出 → 杀 gdb →（detach 时先放行 inferior）。
// 幂等：已关闭的会话直接返回事实。
func (s *Store) Close(ctx context.Context, sess *Session, opts CloseOptions) *CloseReport {
	report := &CloseReport{Session: sess.ID, Name: sess.Name, Reason: opts.Reason}

	sess.mu.Lock()
	if sess.state == StateClosed {
		sess.mu.Unlock()
		report.State = StateClosed
		report.Reason = "already_closed"
		return report
	}
	sess.state = StateClosing
	client := sess.client
	command := sess.command
	doneCh := sess.doneCh
	detachable := sess.Spec.Mode == "attach" || sess.Spec.Mode == "remote"
	sess.mu.Unlock()

	// 1. detach：让 inferior 活下来。必须在 kill gdb 之前。
	if opts.Detach && detachable && client != nil {
		sess.execMu.Lock()
		res := client.Command("-target-detach", 5*time.Second, 0, false)
		sess.execMu.Unlock()
		if res.OK() || res.EOF {
			report.Detached = true
			report.Released = append(report.Released, "detach")
		} else {
			logx.Warn("detach_failed", "session", sess.ID, "err", res.Error())
			// 不阻断关闭：detached=false 如实报告
		}
	}

	// 2. 优雅退出 gdb：-gdb-exit，宽限后升级 Kill。
	if client != nil && doneCh != nil {
		gone := func() bool {
			select {
			case <-doneCh:
				return true
			default:
				return false
			}
		}
		if !gone() {
			_ = client.Send("-gdb-exit")
			select {
			case <-doneCh:
			case <-time.After(s.cfg.CloseGrace):
				// 宽限未到：进程卡死（如 inferior 卡在 D 态的 ptrace 关系），强杀
				if command != nil && command.Process != nil {
					_ = command.Process.Kill()
					select {
					case <-doneCh:
					case <-time.After(2 * time.Second):
						logx.Warn("gdb_kill_stuck", "session", sess.ID)
					}
				}
			}
			report.Released = append(report.Released, "gdb")
		}
		client.Close()
	}
	if command != nil && command.Process != nil && report.Detached {
		// detach 成功后 inferior 归 init 接管，与 gdb 进程无关
		report.Released = append(report.Released, "inferior-released")
	}

	// 3. 摘除、入 tombstone。
	sess.mu.Lock()
	sess.state = StateClosed
	sess.mu.Unlock()
	s.Remove(sess)

	report.State = StateClosed
	return report
}

// CloseRef 按 id/name 关闭，供 gdb_end 使用。
func (s *Store) CloseRef(ctx context.Context, ref string, opts CloseOptions) (*CloseReport, error) {
	sess := s.Resolve(ref)
	if sess == nil {
		return nil, mcperrors.New(mcperrors.CodeSessionNotFound,
			"会话不存在: "+ref, "用 gdb_list 查看现存会话")
	}
	// history 里的已关闭会话：Resolve 命中但状态 closed → Close() 会如实返回
	return s.Close(ctx, sess, opts), nil
}

// CloseAll 关闭全部活动会话（服务退出 / gdb_end all）。
func (s *Store) CloseAll(ctx context.Context, reason string) []*CloseReport {
	s.mu.RLock()
	live := make([]*Session, 0, len(s.active))
	for _, v := range s.active {
		live = append(live, v)
	}
	s.mu.RUnlock()
	out := make([]*CloseReport, 0, len(live))
	for _, v := range live {
		out = append(out, s.Close(ctx, v, CloseOptions{Force: true, Reason: reason}))
	}
	return out
}

// Shutdown 停 reaper 并关闭全部会话（SIGTERM / 进程退出路径）。
//
// reaper 必须显式停：Go 的 GC 不回收运行中的 goroutine/ticker，
// 不停会导致进程挂住不退出（spec.md 同款约束）。
func (s *Store) Shutdown(ctx context.Context) {
	s.mu.Lock()
	s.closed = true
	stop := s.reaperStop
	done := s.reaperDone
	s.mu.Unlock()

	if stop != nil {
		select {
		case <-stop: // 已停过
		default:
			close(stop)
		}
	}
	if done != nil {
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			logx.Warn("reaper_shutdown_timeout")
		}
	}
	for _, r := range s.CloseAll(ctx, "shutdown") {
		logx.Info("session_closed", "session", r.Session, "released", r.Released)
	}
}
