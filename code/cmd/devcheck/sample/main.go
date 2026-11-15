// gdb-mcp-sample：devcheck 的被调试样本（非生产产物）。
//
// 设计约束（让验收用例都能落到真实调试语义上）：
//   - 有 main / worker 两级符号，供 break/bt/frame；
//   - worker 带局部变量 n（volatile 防优化）与全局 g_keep，
//     供 print / mem_write 往返；
//   - 运行 N 秒后自然 return 0，供 continue → *stopped reason=exited；
//   - 纯 Go 无 cgo，交叉编译 linux/amd64 静态，板卡/容器都能跑。
package main

import (
	"fmt"
	"os"
	"strconv"
	"time"
)

// keep 全局变量：供 break/watch/print 用例引用。
var g_keep int64 = 0x1122334455667788

//go:noinline
func worker(n int) int64 {
	local := int64(n) * 3
	g_keep = local
	return local
}

//go:noinline
func main() {
	secs := 30
	if len(os.Args) > 1 {
		if v, err := strconv.Atoi(os.Args[1]); err == nil {
			secs = v
		}
	}
	end := time.Now().Add(time.Duration(secs) * time.Second)
	i := 0
	for time.Now().Before(end) {
		i++
		worker(i)
		time.Sleep(200 * time.Millisecond)
		if i%10 == 0 {
			fmt.Fprintf(os.Stderr, "tick %d\n", i)
		}
	}
	os.Exit(0)
}
