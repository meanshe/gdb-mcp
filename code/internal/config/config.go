// Package config 负责配置加载。
//
// 优先级：进程环境变量 > config.env 文件 > 内置默认值。
// 键名风格与 ssh-mcp 一致：大写下划线、GDB_MCP_ 前缀。
package config

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Config 是全部运行期配置。
type Config struct {
	// GdbCandidates 是 gdb 二进制探测顺序（GDB_MCP_GDB_CANDIDATES，冒号分隔）。
	GdbCandidates []string
	// SudoPath 是提权命令（GDB_MCP_SUDO_PATH，默认 sudo）。
	SudoPath string
	// AllowSudo 允许 gdb_start 使用 elevated=true（默认开）。
	AllowSudo bool

	ActionTimeout  time.Duration // MI 命令默认超时 15s（对齐参考工程 action_timeout_s）
	StopTimeout    time.Duration // 等 *stopped 记录默认超时 30s
	AttachTimeout  time.Duration // attach 等待超时 20s
	SessionTTL     time.Duration // 空闲回收 1800s
	MaxLifetime    time.Duration // 绝对存活上限 4h
	ReaperInterval time.Duration // reaper 周期 30s（gdb 会话重，节奏比 ssh-mcp 慢一倍）
	MaxSessions    int           // 默认 4：每会话占一个 ptrace + 一个 inferior
	HistorySize    int           // tombstone 保留 20 条
	CloseGrace     time.Duration // 关闭宽限 2s

	// InferiorOutputBytes 是 inferior stdout/stderr 排空缓冲的字节上限（output action）。
	InferiorOutputBytes int

	// PathMap 是 Windows↔Ubuntu 路径翻译映射（GDB_MCP_PATH_MAP）。
	PathMap string

	// HTTPAddr 是 serve --http 的默认监听地址（GDB_MCP_HTTP_ADDR）。
	// 优先级链：--addr 显式传参 > 环境变量 > config.env > 内置默认。
	HTTPAddr string

	LogLevel string // debug | info | warn | error

	// MinGdbVersion 是声明的最低兼容 gdb 版本（16.04 基线 = 7.11）。
	MinGdbMajor, MinGdbMinor int
}

// 默认值。
const (
	defaultGdbCandidates = "gdb-multiarch:aarch64-linux-gnu-gdb:gdb"
	defaultSudoPath      = "sudo"
	defaultActionTimeout = 15
	defaultStopTimeout   = 30
	defaultAttachTimeout = 20
	defaultSessionTTL    = 1800
	defaultMaxLifetime   = 14400
	defaultReaperInterva = 30
	defaultMaxSessions   = 4
	defaultHistorySize   = 20
	defaultCloseGraceMS  = 2000
	defaultOutputBytes   = 1 << 20
	defaultLogLevel      = "info"
	// 默认 HTTP 监听地址：18101 避开 arm-toolkit-mcp(8001) / ssh-mcp(8002) 等常用端口，
	// 且 >1024 免 root。开发主机局域网接入时改 GDB_MCP_HTTP_ADDR=0.0.0.0:18101。
	defaultHTTPAddr = "127.0.0.1:18101"
	// 默认路径映射：与开发主机 samba 挂载约定一致（Z: ↔ \\172.16.40.125\workspaces）。
	defaultPathMap = `Z:/=/srv/workspaces/,Z:\=/srv/workspaces/`
)

// Load 按 env > config.env > 默认值 的优先级加载配置。
// path 为空时依次尝试 ./config/config.env、./config.env、~/.config/gdb-mcp/config.env。
func Load(path string) (*Config, error) {
	fileVals, err := loadFile(path)
	if err != nil {
		return nil, err
	}

	c := &Config{
		GdbCandidates:       splitCandidates(defaultGdbCandidates),
		SudoPath:            defaultSudoPath,
		AllowSudo:           true,
		ActionTimeout:       defaultActionTimeout * time.Second,
		StopTimeout:         defaultStopTimeout * time.Second,
		AttachTimeout:       defaultAttachTimeout * time.Second,
		SessionTTL:          defaultSessionTTL * time.Second,
		MaxLifetime:         defaultMaxLifetime * time.Second,
		ReaperInterval:      defaultReaperInterva * time.Second,
		MaxSessions:         defaultMaxSessions,
		HistorySize:         defaultHistorySize,
		CloseGrace:          defaultCloseGraceMS * time.Millisecond,
		InferiorOutputBytes: defaultOutputBytes,
		PathMap:             defaultPathMap,
		HTTPAddr:            defaultHTTPAddr,
		LogLevel:            defaultLogLevel,
		MinGdbMajor:         7,
		MinGdbMinor:         11,
	}

	str := func(key string, dst *string) {
		if v, ok := os.LookupEnv(key); ok {
			*dst = v
			return
		}
		if v, ok := fileVals[key]; ok {
			*dst = v
		}
	}
	num := func(key string, dst *int) error {
		raw, ok := os.LookupEnv(key)
		if !ok {
			if v, ok := fileVals[key]; ok {
				raw = v
			} else {
				return nil
			}
		}
		n, err := strconv.Atoi(strings.TrimSpace(raw))
		if err != nil {
			return fmt.Errorf("配置 %s=%q 不是合法整数", key, raw)
		}
		*dst = n
		return nil
	}
	secs := func(key string, dst *time.Duration) error {
		raw, ok := os.LookupEnv(key)
		if !ok {
			if v, ok := fileVals[key]; ok {
				raw = v
			} else {
				return nil
			}
		}
		n, err := strconv.Atoi(strings.TrimSpace(raw))
		if err != nil {
			return fmt.Errorf("配置 %s=%q 不是合法整数", key, raw)
		}
		*dst = time.Duration(n) * time.Second
		return nil
	}
	boolVal := func(key string, dst *bool) {
		raw, ok := os.LookupEnv(key)
		if !ok {
			if v, ok := fileVals[key]; ok {
				raw = v
			} else {
				return
			}
		}
		switch strings.ToLower(strings.TrimSpace(raw)) {
		case "1", "true", "yes", "on":
			*dst = true
		default:
			*dst = false
		}
	}

	var candidates, sudo string
	str("GDB_MCP_GDB_CANDIDATES", &candidates)
	if candidates != "" {
		c.GdbCandidates = splitCandidates(candidates)
	}
	str("GDB_MCP_SUDO_PATH", &sudo)
	if sudo != "" {
		c.SudoPath = sudo
	}
	str("GDB_MCP_PATH_MAP", &c.PathMap)
	str("GDB_MCP_HTTP_ADDR", &c.HTTPAddr)
	str("GDB_MCP_LOG_LEVEL", &c.LogLevel)

	boolVal("GDB_MCP_ALLOW_SUDO", &c.AllowSudo)

	if err := num("GDB_MCP_MAX_SESSIONS", &c.MaxSessions); err != nil {
		return nil, err
	}
	if err := num("GDB_MCP_HISTORY_SIZE", &c.HistorySize); err != nil {
		return nil, err
	}
	if err := num("GDB_MCP_MAX_OUTPUT_BYTES", &c.InferiorOutputBytes); err != nil {
		return nil, err
	}
	if err := secs("GDB_MCP_ACTION_TIMEOUT_S", &c.ActionTimeout); err != nil {
		return nil, err
	}
	if err := secs("GDB_MCP_STOP_TIMEOUT_S", &c.StopTimeout); err != nil {
		return nil, err
	}
	if err := secs("GDB_MCP_ATTACH_TIMEOUT_S", &c.AttachTimeout); err != nil {
		return nil, err
	}
	if err := secs("GDB_MCP_SESSION_TTL_S", &c.SessionTTL); err != nil {
		return nil, err
	}
	if err := secs("GDB_MCP_MAX_LIFETIME_S", &c.MaxLifetime); err != nil {
		return nil, err
	}
	if err := secs("GDB_MCP_REAPER_INTERVAL_S", &c.ReaperInterval); err != nil {
		return nil, err
	}
	msecs := func(key string, dst *time.Duration) error {
		raw, ok := os.LookupEnv(key)
		if !ok {
			if v, ok := fileVals[key]; ok {
				raw = v
			} else {
				return nil
			}
		}
		n, err := strconv.Atoi(strings.TrimSpace(raw))
		if err != nil {
			return fmt.Errorf("配置 %s=%q 不是合法整数", key, raw)
		}
		*dst = time.Duration(n) * time.Millisecond
		return nil
	}
	if err := msecs("GDB_MCP_CLOSE_GRACE_MS", &c.CloseGrace); err != nil {
		return nil, err
	}
	return c, nil
}

// LookupFileValue 在配置候选文件里查找 key，返回其值与是否找到。
//
// 与 Load 的区别：不构造完整 Config，供 CLI 层读取少量与运行期无关的键
// （如 token 文件路径）。找不到或解析失败返回 ("", false)，不让命令失败。
func LookupFileValue(path, key string) (string, bool) {
	vals, err := loadFile(path)
	if err != nil {
		return "", false
	}
	v, ok := vals[key]
	if !ok {
		return "", false
	}
	return v, true
}

// Redact 返回可安全写日志的配置快照。本配置不含任何凭据。
func (c *Config) Redact() map[string]any {
	return map[string]any{
		"gdb_candidates":  c.GdbCandidates,
		"sudo_path":       c.SudoPath,
		"allow_sudo":      c.AllowSudo,
		"action_timeout":  c.ActionTimeout.String(),
		"stop_timeout":    c.StopTimeout.String(),
		"max_sessions":    c.MaxSessions,
		"session_ttl":     c.SessionTTL.String(),
		"max_lifetime":    c.MaxLifetime.String(),
		"reaper_interval": c.ReaperInterval.String(),
		"path_map":        c.PathMap,
		"http_addr":       c.HTTPAddr,
		"log_level":       c.LogLevel,
	}
}

// splitCandidates 解析冒号分隔的候选列表。
func splitCandidates(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ":") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// ExpandHome 把路径开头的 ~ 展开为用户主目录。
func ExpandHome(p string) string {
	if p == "" {
		return p
	}
	if p != "~" && !strings.HasPrefix(p, "~/") {
		return p
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return p
	}
	if p == "~" {
		return home
	}
	return filepath.Join(home, p[2:])
}

// loadFile 读取 shell 风格的 KEY="value" 配置文件。
// path 为空时按候选路径依次尝试；文件不存在不算错误。
func loadFile(path string) (map[string]string, error) {
	candidates := []string{}
	if path != "" {
		candidates = append(candidates, path)
	} else {
		candidates = append(candidates,
			filepath.Join("config", "config.env"),
			filepath.Join(".", "config.env"),
		)
		if home, err := os.UserHomeDir(); err == nil {
			candidates = append(candidates, filepath.Join(home, ".config", "gdb-mcp", "config.env"))
		}
	}

	for _, c := range candidates {
		vals, err := parseEnvFile(c)
		if err != nil {
			return nil, err
		}
		if vals != nil {
			return vals, nil
		}
	}
	return map[string]string{}, nil
}

// parseEnvFile 解析单个文件；文件不存在时返回 (nil, nil)。
func parseEnvFile(path string) (map[string]string, error) {
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("打开配置文件 %s: %w", path, err)
	}
	defer f.Close()

	vals := map[string]string{}
	sc := bufio.NewScanner(f)
	line := 0
	for sc.Scan() {
		line++
		raw := strings.TrimSpace(sc.Text())
		if raw == "" || strings.HasPrefix(raw, "#") {
			continue
		}
		raw = strings.TrimPrefix(raw, "export ")
		k, v, ok := strings.Cut(raw, "=")
		if !ok {
			return nil, fmt.Errorf("配置文件 %s 第 %d 行格式错误: %q", path, line, raw)
		}
		key := strings.TrimSpace(k)
		val := strings.TrimSpace(v)
		val = strings.Trim(val, `"'`)
		vals[key] = os.ExpandEnv(val)
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("读取配置文件 %s: %w", path, err)
	}
	return vals, nil
}
