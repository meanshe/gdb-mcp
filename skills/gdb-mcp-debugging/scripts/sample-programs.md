# 调试样本（教学与回归两用）

两段样本：hello（正常调试）、boom（崩溃取证）。均 `-g -O0`。

## hello.c — 交互调试

```c
#include <stdio.h>

int g_counter = 0;

int fib(int n) {
    int a = 0, b = 1;
    for (int i = 0; i < n; i++) {
        int t = a + b;   /* L7: 循环体断点位 */
        a = b;
        b = t;
    }
    return a;
}

int main(void) {
    g_counter = 10;
    int r = fib(g_counter);
    printf("hello, world! fib(%d)=%d\n", g_counter, r);
    return 0;
}
```
`gcc -g -O0 -o /tmp/hello hello.c`
演示面：bt/frame 两级切换、print（a/b/i）、memory（&g_counter）、`fib(10)=55` 正确性锚点。

## boom.c — 空指针写崩溃

```c
#include <stdio.h>
#include <string.h>

struct packet { int seq; char tag[16]; int *ack; };

static void handle(struct packet *p) {
    char local_buf[32];
    memset(local_buf, 0xAB, sizeof(local_buf));  /* 内存痕迹锚点 */
    strcpy(p->tag, "frame-42");
    printf("handling seq=%d\n", p->seq);
    *(p->ack) = 1;              /* L11: ack=NULL → SIGSEGV */
}

int main(void) {
    struct packet p;
    p.seq = 42;
    p.ack = NULL;               /* 根因：调用方未初始化 */
    memset(p.tag, 0, sizeof(p.tag));
    handle(&p);
    return 0;
}
```

取证五层：死因（last_stop.signal）→ 故障指令（`x/i $pc`）→ 直接变量（p->ack）→ 根因上游（frame 1）→ 旁证（memory local_buf）。

## core 获取

```bash
# A（推荐，无 root 依赖）：gdb 会话内 gcore，见 mi-facts F7
gdb-multiarch -q -batch -ex run -ex "gcore /tmp/boom.core" -ex quit /tmp/boom

# B（原生落盘，重启失效）
ulimit -c unlimited
echo "/tmp/core.%e.%p" | sudo tee /proc/sys/kernel/core_pattern
/tmp/boom
```

## 交叉变体

```bash
aarch64-linux-gnu-gcc -g -O0 -o /tmp/boom-arm64 boom.c
```
板端 core 分析话术差异：寄存器 pc/lr/sp（非 rip），故障指令 `x/i $pc`。
