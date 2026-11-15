// Package paths 做 Windows↔Ubuntu 双向路径翻译。
//
// 背景：Agent 在 Windows 上工作，工程目录经 samba 挂载为 Z: 盘；
// gdb-mcp 进程跑在 Ubuntu 上，同一个文件在 Ubuntu 侧是 /srv/smb/win/...。
// 调用方（Agent）只知道 Windows 路径，服务端只知道 Linux 路径，
// 两套路径的映射关系只存在于挂载配置里。
//
// 规则来自配置 GDB_MCP_PATH_MAP，格式：
//
//	"Z:/=/srv/smb/win/,Z:\\=/srv/smb/win/"
//
// 逗号分隔，每项 "winPrefix=linuxPrefix"。前缀比较不区分大小写
// （Windows 盘符大小写不敏感），且同时接受 / 与 \ 作为分隔符。
//
// ToLinux：入参翻译（Agent → 服务端），命中前缀则替换并归一为 / 分隔。
// ToWindows：出参反译（服务端 → 回显），用最长 linux 前缀换回 Windows 前缀。
//
// 翻译是纯函数、幂等失败安全：没有命中任何前缀时原样返回，
// 因此不使用 samba 的环境零影响。
package paths

import (
	"sort"
	"strings"
)

// Map 是一条 Windows↔Linux 前缀映射。
type Map struct {
	Win   string // Windows 前缀，如 "Z:/"
	Linux string // Linux 前缀，如 "/srv/smb/win/"
}

// Translator 按有序映射表做双向翻译。
type Translator struct {
	maps []Map
	// byWinLen 按 Windows 前缀长度降序：最长前缀优先匹配，
	// 避免 "Z:/work" 映射被 "Z:/" 映射抢先命中。
	byWin []Map
	byLin []Map
}

// NewTranslator 从原始映射串构建翻译器。空串产生恒等翻译器。
func NewTranslator(spec string) *Translator {
	var ms []Map
	seen := map[Map]bool{}
	for _, part := range strings.Split(spec, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		win, lin, ok := strings.Cut(part, "=")
		if !ok || strings.TrimSpace(win) == "" || strings.TrimSpace(lin) == "" {
			continue
		}
		win = normalizeWin(strings.TrimSpace(win))
		lin = normalizeLin(strings.TrimSpace(lin))
		m := Map{Win: win, Linux: lin}
		// "Z:/" 与 "Z:\" 归一化后等价，去重——否则回显里出现两条相同映射。
		if seen[m] {
			continue
		}
		seen[m] = true
		ms = append(ms, m)
	}

	t := &Translator{maps: ms}
	t.byWin = append([]Map(nil), ms...)
	sort.Slice(t.byWin, func(i, j int) bool { return len(t.byWin[i].Win) > len(t.byWin[j].Win) })
	t.byLin = append([]Map(nil), ms...)
	sort.Slice(t.byLin, func(i, j int) bool { return len(t.byLin[i].Linux) > len(t.byLin[j].Linux) })
	return t
}

// normalizeWin 统一 Windows 前缀为 "X:/" 形态（正斜杠、带尾缀）。
func normalizeWin(p string) string {
	p = strings.ReplaceAll(p, "\\", "/")
	if !strings.HasSuffix(p, "/") {
		p += "/"
	}
	return p
}

// normalizeLin 统一 Linux 前缀（带尾 /）。
func normalizeLin(p string) string {
	if !strings.HasSuffix(p, "/") {
		p += "/"
	}
	return p
}

// Identity 返回不做任何翻译的翻译器（配置缺省时的安全默认）。
func Identity() *Translator { return &Translator{} }

// ToLinux 把 Windows 路径翻译为服务端本地路径；未命中前缀时原样返回。
//
// 注意：只处理「前缀命中」的情况。裸相对路径、~ 展开、盘符外绝对路径
// （如 C:/Windows/...）不在映射表里时一律原样透传，由调用方/ gdb 报错，
// 翻译器不做猜测——猜错路径比路径不存在更难排查。
func (t *Translator) ToLinux(p string) string {
	if p == "" || len(t.byWin) == 0 {
		return p
	}
	slashed := strings.ReplaceAll(p, "\\", "/")
	lower := strings.ToLower(slashed)
	for _, m := range t.byWin {
		if strings.HasPrefix(lower, strings.ToLower(m.Win)) {
			return m.Linux + slashed[len(m.Win):]
		}
	}
	// 盘符根路径的特殊形态："Z:"（无尾斜杠）
	for _, m := range t.byWin {
		root := strings.TrimSuffix(m.Win, "/")
		if strings.EqualFold(slashed, root) {
			return m.Linux
		}
	}
	return p
}

// ToWindows 把服务端本地路径反译为调用方熟悉的 Windows 路径；
// 未命中时原样返回。回显场景用最长 Linux 前缀优先。
func (t *Translator) ToWindows(p string) string {
	if p == "" || len(t.byLin) == 0 {
		return p
	}
	for _, m := range t.byLin {
		if strings.HasPrefix(p, m.Linux) {
			return m.Win + p[len(m.Linux):]
		}
	}
	return p
}

// Maps 返回映射表快照，供 gdb_list / 配置 Redact 回显。
func (t *Translator) Maps() []Map {
	out := make([]Map, len(t.maps))
	copy(out, t.maps)
	return out
}
