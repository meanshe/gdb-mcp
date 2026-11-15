package cli

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// tokenBytes 是生成 token 时的随机字节数（32B=256bit，base64url 后 43 字符）。
const tokenBytes = 32

// DefaultTokenPath 返回 token 默认路径：~/.config/gdb-mcp/token。
func DefaultTokenPath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".config", "gdb-mcp", "token")
}

// GenerateToken 用 crypto/rand + base64url 生成不可预测 token。
func GenerateToken() (string, error) {
	buf := make([]byte, tokenBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("生成随机 token 失败: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// WriteToken 写 token：先删后建 + 显式 chmod，权限严格 0600 / 目录 0700。
func WriteToken(path, token string) error {
	if strings.TrimSpace(path) == "" {
		return errors.New("token 路径为空")
	}
	if strings.TrimSpace(token) == "" {
		return errors.New("token 内容为空")
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("创建目录 %s 失败: %w", dir, err)
	}
	_ = os.Remove(path)
	if err := os.WriteFile(path, []byte(token+"\n"), 0o600); err != nil {
		return fmt.Errorf("写入 token 文件 %s 失败: %w", path, err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		return fmt.Errorf("设置 token 文件权限失败: %w", err)
	}
	return nil
}

// ReadToken 读 token；文件不存在返回空串与 nil。
func ReadToken(path string) (string, error) {
	if strings.TrimSpace(path) == "" {
		return "", nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", fmt.Errorf("读取 token 文件 %s 失败: %w", path, err)
	}
	return strings.TrimSpace(string(raw)), nil
}

// EnsureToken 幂等：存在则原样返回，不存在则生成落盘。
func EnsureToken(path string) (string, error) {
	if strings.TrimSpace(path) == "" {
		return GenerateToken()
	}
	tok, err := ReadToken(path)
	if err != nil {
		return "", err
	}
	if tok != "" {
		return tok, nil
	}
	tok, err = GenerateToken()
	if err != nil {
		return "", err
	}
	if err := WriteToken(path, tok); err != nil {
		return "", err
	}
	return tok, nil
}

// RotateToken 强制生成新 token 并覆盖写入。
func RotateToken(path string) (string, error) {
	tok, err := GenerateToken()
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(path) == "" {
		return tok, nil
	}
	if err := WriteToken(path, tok); err != nil {
		return "", err
	}
	return tok, nil
}

// TokenMatches 恒定时间比较，防时间侧信道逐字节猜测。
func TokenMatches(got, want string) bool {
	g := strings.TrimSpace(got)
	w := strings.TrimSpace(want)
	if g == "" || w == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(g), []byte(w)) == 1
}
