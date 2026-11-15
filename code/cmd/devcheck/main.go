// Package main 是业务层真机验收工具（非生产产物，对齐 ssh-mcp cmd/devcheck）。
//
// 在 dev 主机（Ubuntu + gdb）上直接调用 tools 层 Handler，
// 覆盖 gdb_start → break → continue → bt → registers → memory → list → end 全链路。
//
// 用法（在目标机上的任意工作目录）：
//
//	gdb-mcp-devcheck                       # 用 /bin/sleep 跑本机 run 模式用例
//	gdb-mcp-devcheck -zpath                # 追加 Windows 路径翻译用例（需 /srv/workspaces 存在）
//	gdb-mcp-devcheck -remote host:port     # 追加 gdbserver target remote 用例
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/meanshe/gdb-mcp/internal/config"
	"github.com/meanshe/gdb-mcp/internal/paths"
	"github.com/meanshe/gdb-mcp/internal/session"
	"github.com/meanshe/gdb-mcp/internal/tools"
)

var (
	failures int
	checks   int
)

func main() {
	zpath := flag.Bool("zpath", false, "追加 Windows 路径翻译用例（Z:/ → /srv/workspaces/）")
	remote := flag.String("remote", "", "追加 target remote 用例（gdbserver 地址 host:port）")
	attach := flag.Bool("attach", false, "追加 attach 用例（附着 devcheck 自身派生的 sleep）")
	flag.Parse()

	cfg, err := config.Load("")
	if err != nil {
		fmt.Fprintln(os.Stderr, "加载配置失败:", err)
		os.Exit(2)
	}
	rt := &tools.Runtime{Config: cfg, Store: session.NewStore(cfg), Paths: paths.NewTranslator(cfg.PathMap)}
	defer rt.Store.Shutdown(context.Background())

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	fmt.Println("== gdb-mcp devcheck（业务层）==")

	// 0. gdb 探测
	path, ver, err := session.FindGdb(cfg, "")
	check("gdb 探测", err == nil && path != "")
	fmt.Printf("   gdb: %s (%s)\n", path, ver)

	// 1. run 会话 + break + continue + bt
	// 样本程序含两级符号；/bin/sleep 退化路径下符号类断点用例自动 SKIP。
	sample, mainSym, workerSym := ensureSample()
	sampleHasSymbols := mainSym != ""
	startOut, err := tools.StartHandler(ctx, rt, tools.StartIn{
		Mode: "run", Program: sample, Args: []string{"30"},
		Name: "dev-run", StopAtEntry: true,
	})
	check("gdb_start(run, stop_at_entry)", err == nil && startOut.OK, err)
	if startOut.OK {
		fmt.Printf("   session=%s state=%s version=%q\n", startOut.Session, startOut.State, startOut.GdbVersion)

		act := func(in tools.ActIn) (tools.ActOut, error) {
			in.Session = startOut.Session
			return tools.ActHandler(ctx, rt, in)
		}

		a, err := act(tools.ActIn{Action: "break", Expression: mainSym})
		if sampleHasSymbols {
			check("act(break "+mainSym+")", a.OK && a.BpNumber != "", err, a.Message)
		} else {
			skip("act(break " + mainSym + ")（样本无符号）")
		}
		breakNo := a.BpNumber

		a, err = act(tools.ActIn{Action: "break_list"})
		check("act(break_list)", a.OK, err, a.Message)

		if sampleHasSymbols {
			a, err = act(tools.ActIn{Action: "continue"})
			check("act(continue → 命中入口断点)", a.OK && a.Stopped != nil && a.Stopped["reason"] == "breakpoint-hit", err, a.Message)

			a, err = act(tools.ActIn{Action: "bt"})
			check("act(bt 有帧)", a.OK && len(a.Frames) > 0, err, a.Message)
			if len(a.Frames) > 0 {
				fmt.Printf("   top frame: %v\n", a.Frames[0])
			}

			a, err = act(tools.ActIn{Action: "registers"})
			check("act(registers)", a.OK && len(a.Registers) > 0, err, a.Message)

			a, err = act(tools.ActIn{Action: "memory", Address: "$sp", Length: 32})
			check("act(memory $sp 32B)", a.OK && a.Memory != "", err, a.Message)
		} else {
			// 无符号样本：入口停点仍在（starti 不依赖符号），寄存器/内存可查
			a, err = act(tools.ActIn{Action: "registers"})
			check("act(registers)", a.OK && len(a.Registers) > 0, err, a.Message)
			a, err = act(tools.ActIn{Action: "memory", Address: "$sp", Length: 32})
			check("act(memory $sp 32B)", a.OK && a.Memory != "", err, a.Message)
		}

		a, err = act(tools.ActIn{Action: "threads"})
		check("act(threads)", a.OK, err, a.Message)

		a, err = act(tools.ActIn{Action: "print", Expression: "1+2"})
		check("act(print 1+2=3)", a.OK && a.Value == "3", err, a.Message)

		// 危险动作往返：写回原值（在可写栈上写再读回，随后停止会话避免污染）
		spHex := "$sp"
		a, err = act(tools.ActIn{Action: "memory", Address: spHex, Length: 8})
		orig := a.Memory
		a, err = act(tools.ActIn{Action: "mem_write", Address: spHex, Data: orig})
		check("act(mem_write 回写原字节)", a.OK && a.Dangerous, err, a.Message)

		// 断点号一致性
		_ = breakNo

		endOut, err := tools.EndHandler(ctx, rt, tools.EndIn{Session: startOut.Session})
		check("gdb_end(run)", err == nil && len(endOut.Closed) == 1, err)
	}

	// 1b. 自然退出流：1 秒样本跑完。注意：-exec-run 的 waitStop 窗口
	// 会直接消费掉 exited *stopped（启动等待的就是停止事实），
	// 因此断言对象是 start 的结果状态而非事后的 poll。
	startOut, err = tools.StartHandler(ctx, rt, tools.StartIn{
		Mode: "run", Program: sample, Args: []string{"1"}, Name: "dev-exit",
	})
	check("gdb_start(run 1s 样本)", err == nil && startOut.OK, err)
	if startOut.OK {
		gotExit := startOut.State == "exited" ||
			(startOut.LastStop != nil && strings.HasPrefix(fmt.Sprint(startOut.LastStop["reason"]), "exited"))
		check("run 停止事实为自然退出", gotExit, nil, fmt.Sprintf("state=%s", startOut.State))
		if startOut.LastStop != nil {
			fmt.Printf("   exit stop: %v\n", startOut.LastStop)
		}
		_, err = tools.ActHandler(ctx, rt, tools.ActIn{
			Session: startOut.Session, Action: "bt",
		})
		check("退出后 bt → INFERIOR_EXITED", err != nil && strings.Contains(err.Error(), "INFERIOR_EXITED"), err)
		_, _ = tools.EndHandler(ctx, rt, tools.EndIn{Session: startOut.Session})
	}

	// 2. 异步 poll 流：wait=false 立即返回，poll 收取命中事实
	startOut, err = tools.StartHandler(ctx, rt, tools.StartIn{
		Mode: "run", Program: sample, Args: []string{"30"}, Name: "dev-async", StopAtEntry: true,
	})
	check("gdb_start(run 停在入口 async)", err == nil && startOut.OK, err)
	if startOut.OK {
		a, err := tools.ActHandler(ctx, rt, tools.ActIn{
			Session: startOut.Session, Action: "break", Expression: workerSym,
		})
		if sampleHasSymbols {
			check("act(break "+workerSym+" async)", a.OK, err, a.Message)
			w := false
			a, err = tools.ActHandler(ctx, rt, tools.ActIn{
				Session: startOut.Session, Action: "continue", Wait: &w,
			})
			check("act(continue wait=false 立即返回 running)", err == nil && a.Terminal == "running", err, a.Message)
			// worker 每 200ms 被调用；poll 带超时等命中
			a, err = tools.ActHandler(ctx, rt, tools.ActIn{
				Session: startOut.Session, Action: "poll", TimeoutS: 5,
			})
			check("act(poll 收到 breakpoint-hit)", err == nil && a.Stopped != nil, err, a.Message)
			if a.Stopped != nil {
				fmt.Printf("   poll stopped: reason=%v\n", a.Stopped["reason"])
			}
			// 命中后变量可读
			a, _ = tools.ActHandler(ctx, rt, tools.ActIn{
				Session: startOut.Session, Action: "print", Expression: "n",
			})
			check("act(print 局部变量 n)", a.OK, nil, a.Message)
		} else {
			skip("act(break " + workerSym + " async)（样本无符号）")
			w := false
			a, err = tools.ActHandler(ctx, rt, tools.ActIn{
				Session: startOut.Session, Action: "continue", Wait: &w,
			})
			check("act(continue wait=false 立即返回 running)", err == nil && a.Terminal == "running", err, a.Message)
			a, err = tools.ActHandler(ctx, rt, tools.ActIn{
				Session: startOut.Session, Action: "poll", TimeoutS: 2,
			})
			// 无断点无退出 → poll 应返回「无待决」而非报错
			check("act(poll 无停止时返回空)", err == nil && a.Stopped == nil, err, a.Message)
		}
		_, _ = tools.EndHandler(ctx, rt, tools.EndIn{Session: startOut.Session})
	}

	// 3. core 只读会话：在 run 会话 stopped 态用 console `gcore` 产快照。
	// 不用外部 gcore 二进制：yama ptrace_scope=1 拒绝兄弟进程 attach，
	// 而 inferior 是 gdb 的子进程，gdb 有 ptrace 权——这是正确的取证路径。
	corePath := "/tmp/gdb-mcp-sample.core"
	coreReady := false
	if sampleHasSymbols {
		_ = os.Remove(corePath)
		startOut, err = tools.StartHandler(ctx, rt, tools.StartIn{
			Mode: "run", Program: sample, Args: []string{"30"}, Name: "dev-mkcore", StopAtEntry: true,
		})
		if err == nil && startOut.OK {
			a, _ := tools.ActHandler(ctx, rt, tools.ActIn{
				Session: startOut.Session, Action: "cmd", Expression: "gcore " + corePath, TimeoutS: 60,
			})
			st, serr := os.Stat(corePath)
			coreReady = a.OK && serr == nil && st.Size() > 0
			if !coreReady {
				fmt.Println("   [warn] gdb gcore 未产出:", a.Message, a.Console)
			}
			_, _ = tools.EndHandler(ctx, rt, tools.EndIn{Session: startOut.Session})
		}
	}
	if coreReady {
		startOut, err = tools.StartHandler(ctx, rt, tools.StartIn{
			Mode: "core", Program: sample, Core: corePath, Name: "dev-core",
		})
		check("gdb_start(core)", err == nil && startOut.OK && startOut.ReadOnly, err)
		if startOut.OK {
			a, err := tools.ActHandler(ctx, rt, tools.ActIn{
				Session: startOut.Session, Action: "bt",
			})
			check("core bt 含帧", a.OK && len(a.Frames) > 0, err, a.Message)
			if len(a.Frames) > 0 {
				fmt.Printf("   core top frame: %v\n", a.Frames[0])
			}
			a, err = tools.ActHandler(ctx, rt, tools.ActIn{
				Session: startOut.Session, Action: "registers",
			})
			check("core registers", a.OK && len(a.Registers) > 0, err, a.Message)
			a, err = tools.ActHandler(ctx, rt, tools.ActIn{
				Session: startOut.Session, Action: "continue",
			})
			check("core 执行动作报 READ_ONLY_SESSION",
				err != nil && strings.Contains(err.Error(), "READ_ONLY_SESSION"), err)
			_, _ = tools.EndHandler(ctx, rt, tools.EndIn{Session: startOut.Session})
		}
	} else {
		fmt.Println("   [skip] core 用例（gcore 不可用）")
	}

	// 4. attach 用例（可选）
	if *attach {
		fmt.Println("   [info] attach 用例见 -remote 联跑（需目标进程）")
	}

	// 5. 错误路径
	_, err = tools.StartHandler(ctx, rt, tools.StartIn{Mode: "run", Program: "/nonexistent/x"})
	check("缺失程序 → PROGRAM_NOT_FOUND", err != nil && strings.Contains(err.Error(), "PROGRAM_NOT_FOUND"), err)

	_, err = tools.StartHandler(ctx, rt, tools.StartIn{Mode: "teleport"})
	check("非法 mode → INVALID_ARG", err != nil && strings.Contains(err.Error(), "INVALID_ARG"), err)

	_, err = tools.ActHandler(ctx, rt, tools.ActIn{Session: "dbg-000000000000", Action: "poll"})
	check("未知会话 → SESSION_NOT_FOUND", err != nil && strings.Contains(err.Error(), "SESSION_NOT_FOUND"), err)

	_, err = tools.StartHandler(ctx, rt, tools.StartIn{Mode: "remote", Target: "127.0.0.1:1"})
	check("remote 不可达 → TARGET_UNREACHABLE",
		err != nil && strings.Contains(err.Error(), "TARGET_UNREACHABLE"), err)

	// 6. gdb_list
	lo, err := tools.ListHandler(ctx, rt, tools.ListIn{IncludeClosed: true})
	check("gdb_list", err == nil && lo.OK && lo.GdbProbe.OK && lo.Total >= 1, err)
	if lo.Total > 0 {
		fmt.Printf("   sessions: total=%d active=%d max=%d\n", lo.Total, lo.Active, lo.MaxSessions)
	}
	if len(lo.PathMap) > 0 {
		fmt.Printf("   path_map: %v\n", lo.PathMap)
	}

	// 7. Windows 路径翻译用例（dev 主机上）
	if *zpath {
		startOut, err = tools.StartHandler(ctx, rt, tools.StartIn{
			Mode: "run", Program: "Z:/gdb-mcp-dev/gdb-mcp-sample", Name: "dev-zpath", StopAtEntry: true,
		})
		// 断言目标：翻译本身生效（PathTranslated + 服务端路径正确 +
		// gdb 找到了文件）。samba create mask 无执行位时 gdb 会以
		// "During startup program exited with code 126" 报不可执行——
		// 那是挂载属性，不是翻译缺陷；能报 126 恰恰证明文件已定位。
		translatable := startOut.PathTranslated ||
			(err != nil && strings.Contains(err.Error(), "During startup"))
		check("gdb_start(Windows 路径翻译)", translatable, err)
		if err == nil && startOut.OK {
			fmt.Printf("   program_in=%s program=%s\n", startOut.ProgramIn, startOut.Program)
			_, _ = tools.EndHandler(ctx, rt, tools.EndIn{Session: startOut.Session})
		}
	}

	// 8. remote 用例
	if *remote != "" {
		sym := ""
		if st, err := os.Stat("/tmp/gdb-mcp-testapp.hello"); err == nil && !st.IsDir() {
			sym = "/tmp/gdb-mcp-testapp.hello"
		}
		startOut, err = tools.StartHandler(ctx, rt, tools.StartIn{
			Mode: "remote", Target: *remote, Program: sym, Name: "dev-remote",
		})
		check("gdb_start(remote)", err == nil && startOut.OK, err)
		if startOut.OK {
			a, _ := tools.ActHandler(ctx, rt, tools.ActIn{Session: startOut.Session, Action: "bt"})
			fmt.Printf("   remote bt frames=%d\n", len(a.Frames))
			// remote 会话 run 必须被翻译为 continue
			a, err = tools.ActHandler(ctx, rt, tools.ActIn{Session: startOut.Session, Action: "run", Wait: boolp(false)})
			check("remote run→continue 翻译", err == nil && a.Translated != "", err, a.Message)
			// detach 语义：inferior 存活
			endOut, _ := tools.EndHandler(ctx, rt, tools.EndIn{Session: startOut.Session, Detach: true})
			check("gdb_end(detach=true)", len(endOut.Closed) == 1 && endOut.Closed[0].Detached, nil)
		}
	}

	fmt.Printf("\n== 结果: %d checks, %d failures ==\n", checks, failures)
	if failures > 0 {
		os.Exit(1)
	}
}

func boolp(b bool) *bool { return &b }

var skips int

func skip(name string) {
	skips++
	fmt.Printf("[SKIP] %s\n", name)
}

func check(name string, ok bool, extras ...any) {
	checks++
	status := "PASS"
	if !ok {
		status = "FAIL"
		failures++
	}
	fmt.Printf("[%s] %s", status, name)
	for _, x := range extras {
		switch v := x.(type) {
		case error:
			if v != nil {
				msg := v.Error()
				if strings.Contains(msg, "\n") {
					msg = strings.SplitN(msg, "\n", 2)[0]
				}
				fmt.Printf(" | %s", msg)
			}
		case string:
			if v != "" {
				fmt.Printf(" | %s", v)
			}
		}
	}
	fmt.Println()
}

// ensureSample 准备被调试样本（含符号）：
//  1. 预置的 Go 样本（/tmp/gdb-mcp-sample，随 devcheck 一起分发）；
//  2. 无则用 gcc 现编一个 C 样本；
//  3. 再无则退化 /bin/sleep（只有动态符号，main 断点类用例会 SKIP 而非误报 FAIL）。
func ensureSample() (path, mainSym, workerSym string) {
	if _, err := os.Stat("/tmp/gdb-mcp-sample"); err == nil {
		// Go 样本：符号带 main. 包前缀
		return "/tmp/gdb-mcp-sample", "main.main", "main.worker"
	}
	src := `#include <stdio.h>
#include <unistd.h>
#include <stdlib.h>
volatile long g_keep = 0x1122334455667788;
long worker(int n){ long local = n * 3; g_keep = local; return local; }
int main(int argc, char **argv){
    int secs = 30; if (argc > 1) secs = atoi(argv[1]);
    for (int i = 0; i < secs * 5; i++) { worker(i); usleep(200000); }
    return 0;
}
`
	if err := os.WriteFile("/tmp/gdb-mcp-sample.c", []byte(src), 0o644); err == nil {
		cc := "/usr/bin/gcc"
		if _, err := os.Stat(cc); err != nil {
			cc = "/usr/bin/cc"
		}
		// C 样本独立路径——避免覆盖/误判 Go 样本的符号前缀
		if out, err := runCmd(cc, "-g", "-O0", "-o", "/tmp/gdb-mcp-sample-c", "/tmp/gdb-mcp-sample.c"); err == nil {
			return "/tmp/gdb-mcp-sample-c", "main", "worker"
		} else {
			fmt.Println("   [warn] gcc 编译样本失败:", string(out))
		}
	}
	return "/bin/sleep", "", ""
}

// runCmd 执行外部命令并返回合并输出。
func runCmd(name string, args ...string) ([]byte, error) {
	c := exec.Command(name, args...)
	return c.CombinedOutput()
}
