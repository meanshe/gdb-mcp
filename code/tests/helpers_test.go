package tests

import (
	"os"
	"os/exec"
)

// 跨平台小辅助：stdio 测试用。

func getenv(k string) string { return os.Getenv(k) }

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

func commandFor(bin string) *exec.Cmd { return exec.Command(bin, "serve") }
