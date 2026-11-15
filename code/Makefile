# gdb-mcp — GDB 调试会话管理 MCP Server
#
# 目标运行环境：Ubuntu 16.04+（x86_64 / arm64 / armv7），纯静态二进制零运行时依赖。

VERSION   ?= 0.1.0
COMMIT    ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo dev)
BUILD_TIME?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
LDFLAGS   := -s -w \
  -X github.com/meanshe/gdb-mcp/internal/version.Version=$(VERSION) \
  -X github.com/meanshe/gdb-mcp/internal/version.Commit=$(COMMIT) \
  -X github.com/meanshe/gdb-mcp/internal/version.BuildTime=$(BUILD_TIME)

.PHONY: build dist test race vet check clean

build:
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o dist/gdb-mcp-$(go env GOOS)-$(go env GOARCH) ./cmd/gdb-mcp

dist:
	./build.sh

test:
	go test ./...

race:
	go test -race ./...

vet:
	go vet ./...

check: vet test race

clean:
	rm -rf dist/
