package cli

import (
	"runtime"

	"github.com/meanshe/gdb-mcp/internal/version"
)

// BuildInfo 是 version 子命令展示的完整构建信息。
type BuildInfo struct {
	Version   string
	Commit    string
	BuildTime string
	GoVersion string
	Platform  string
}

// Current 返回当前构建信息（版本号单一来源：internal/version）。
func Current() BuildInfo {
	return BuildInfo{
		Version:   version.Version,
		Commit:    version.Commit,
		BuildTime: version.BuildTime,
		GoVersion: runtime.Version(),
		Platform:  runtime.GOOS + "/" + runtime.GOARCH,
	}
}
