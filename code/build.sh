#!/usr/bin/env bash
# 多架构交叉编译（对齐 ssh-mcp build.sh 与 spec §7.2）：
#
#   ./build.sh                    # 全部架构
#   ./build.sh linux/amd64       # 指定架构
#
# linux/arm 与 linux/armv7 必须区分：GOARM=5 vs GOARM=7（历史缺陷：
# 默认值把 arm 也编成 ARMv7，老硬件 Illegal instruction）。
set -euo pipefail
cd "$(dirname "$0")"

VERSION="${VERSION:-0.1.0}"
COMMIT="$(git rev-parse --short HEAD 2>/dev/null || echo dev)"
BUILD_TIME="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
LDFLAGS="-s -w -X github.com/meanshe/gdb-mcp/internal/version.Version=${VERSION} -X github.com/meanshe/gdb-mcp/internal/version.Commit=${COMMIT} -X github.com/meanshe/gdb-mcp/internal/version.BuildTime=${BUILD_TIME}"

mkdir -p dist

build_one() {
  local goos="$1" goarch="$2" goarm="$3" suffix="$4"
  echo "==> ${goos}/${goarch}${suffix:+ ($suffix)}"
  local out="dist/gdb-mcp-${goos}-${goarch}"
  [[ -n "$suffix" ]] && out="dist/gdb-mcp-${goos}-${suffix}"
  [[ "$goos" == "windows" ]] && out="$out.exe"
  CGO_ENABLED=0 GOOS="$goos" GOARCH="$goarch" GOARM="$goarm" \
    go build -trimpath -buildmode=exe -ldflags "$LDFLAGS" -o "$out" ./cmd/gdb-mcp
}

TARGETS=("$@")
if [[ ${#TARGETS[@]} -eq 0 ]]; then
  TARGETS=(linux/amd64 linux/arm64 linux/arm linux/armv7)
fi

for t in "${TARGETS[@]}"; do
  case "$t" in
    linux/amd64)  build_one linux amd64 "" "" ;;
    linux/arm64)  build_one linux arm64 "" "" ;;
    linux/arm)    build_one linux arm 5 "armv5" ;;
    linux/armv7)  build_one linux arm 7 "armv7" ;;
    windows/amd64) build_one windows amd64 "" "" ;;
    *) echo "未知目标: $t" >&2; exit 2 ;;
  esac
done

# devcheck / mcpcheck / sample（真机验收工具，仅 linux/amd64）
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o dist/gdb-mcp-devcheck ./cmd/devcheck
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o dist/gdb-mcp-mcpcheck ./cmd/devcheck/mcpcheck
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -gcflags "all=-N -l" -o dist/gdb-mcp-sample ./cmd/devcheck/sample

ls -la dist/
