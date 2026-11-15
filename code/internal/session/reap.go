package session

import (
	"context"
	"time"

	"github.com/meanshe/gdb-mcp/internal/logx"
)

// StartReaper 启动空闲回收循环。
//
// 回收策略（与 ssh-mcp 的差异源于会话性质）：
//   - stopped 会话被 idle_ttl 回收：**否**。停在断点上可能正是取证对象。
//     但超过 max_lifetime（默认 4h）无条件回收——僵尸会话不能永生。
//     （被 gdb 停住的 inferior 一直占内存与 ptrace；Agent 忘了关是常态）
//   - running 会话不回收： inferior 在跑，杀 gdb 牵涉业务进程。
//     同样受 max_lifetime 约束；到点只杀 gdb、gdb 退出按 gdbserver 语义
//     断开，事实记入 tombstone。
//   - dead/exited：立即回收（无资源可保护了）。
func (s *Store) StartReaper(ctx context.Context) {
	s.mu.Lock()
	if s.reaperDone != nil {
		s.mu.Unlock()
		return // 已启动
	}
	s.reaperDone = make(chan struct{})
	stop := s.reaperStop
	s.mu.Unlock()

	go func() {
		defer close(s.reaperDone)
		t := time.NewTicker(s.cfg.ReaperInterval)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-stop:
				return
			case <-t.C:
				s.reap()
			}
		}
	}()
}

// reap 执行一轮回收。导出给测试注入用。
func (s *Store) reap() {
	now := time.Now()
	s.mu.RLock()
	live := make([]*Session, 0, len(s.active))
	for _, v := range s.active {
		live = append(live, v)
	}
	s.mu.RUnlock()

	for _, sess := range live {
		sess.mu.Lock()
		idle := now.Sub(sess.lastUsed)
		age := now.Sub(sess.createdAt)
		state := sess.state
		ttl := s.cfg.SessionTTL
		if sess.Spec.IdleTTL > 0 {
			ttl = sess.Spec.IdleTTL
		}
		sess.mu.Unlock()

		// 死亡/已退出的会话没有任何被保护的资源，立即回收
		if state == StateDead || state == StateExited {
			logx.Info("reaping_dead", "session", sess.ID, "state", state)
			s.Close(context.Background(), sess, CloseOptions{Force: true, Reason: "reaped_dead"})
			continue
		}
		// 绝对上限：所有状态无差别回收
		if age > s.cfg.MaxLifetime {
			logx.Info("reaping_max_lifetime", "session", sess.ID, "age_s", int64(age.Seconds()))
			s.Close(context.Background(), sess, CloseOptions{Force: true, Reason: "max_lifetime"})
			continue
		}
		// 空闲回收：starting/stopping 之外，只有 stopped 参与 idle 判定
		// （running 的"空闲"没有意义——inferior 在跑；dead 上面已处理）
		if state == StateStopped && idle > ttl {
			logx.Info("reaping_idle", "session", sess.ID, "idle_s", int64(idle.Seconds()))
			s.Close(context.Background(), sess, CloseOptions{Force: true, Reason: "idle_timeout"})
		}
	}
}
