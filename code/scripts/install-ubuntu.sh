#!/usr/bin/env bash
# gdb-mcp 开发主机安装脚本（Ubuntu 16.04+，x86_64/arm64/armv7）
#
# 布局（arm-devtools 约定）：
#   /opt/.vin/arm-devtools/packages/gdb-mcp/<version>/gdb-mcp-<arch>   实际二进制
#   /opt/.vin/arm-devtools/bin/gdb-mcp                                  软链
#   PATH 追加 ~/.bashrc 与 ~/.profile（幂等，grep 守卫）
#
# 用法：
#   ./scripts/install-ubuntu.sh [gdb-mcp二进制路径] [--arch linux-amd64] [--version 1.0.1]
#
# 默认取仓库根目录 dist/gdb-mcp-<当前arch>（兼容新布局：dist/packages/ 归档内 bin/gdb-mcp）。
# /opt 写入需要 sudo；脚本内部按需提权。
set -euo pipefail

PREFIX="/opt/.vin/arm-devtools"
PKG_DIR="${PREFIX}/packages/gdb-mcp"
BIN_DIR="${PREFIX}/bin"
VERSION="1.0.1"
SRC=""
ARCH=""

while [[ $# -gt 0 ]]; do
  case "$1" in
    --arch)    ARCH="$2"; shift 2 ;;
    --version) VERSION="$2"; shift 2 ;;
    --prefix)  PREFIX="$2"; PKG_DIR="${PREFIX}/packages/gdb-mcp"; BIN_DIR="${PREFIX}/bin"; shift 2 ;;
    -h|--help)
      sed -n '2,14p' "$0"; exit 0 ;;
    *) SRC="$1"; shift ;;
  esac
done

# 架构识别：交叉产物命名 gdb-mcp-linux-<amd64|arm64|armv5|armv7>
if [[ -z "$ARCH" ]]; then
  case "$(uname -m)" in
    x86_64)        ARCH=linux-amd64 ;;
    aarch64|arm64) ARCH=linux-arm64 ;;
    armv7l|armv7*) ARCH=linux-armv7 ;;
    armv5*|armv6*) ARCH=linux-armv5 ;;
    *) echo "未识别的架构: $(uname -m)，用 --arch 指定" >&2; exit 1 ;;
  esac
fi

if [[ -z "$SRC" ]]; then
  ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
  SRC="${ROOT}/dist/gdb-mcp-${ARCH}"
  # 新布局：deploy 只产出 dist/packages/<归档>，从归档里取 bin/gdb-mcp
  if [[ ! -f "$SRC" ]]; then
    ARCHIVE="${ROOT}/dist/packages/gdb-mcp-${VERSION}-${ARCH}.tar.gz"
    if [[ -f "$ARCHIVE" ]]; then
      TMP_EXTRACT="$(mktemp -d)"
      tar -xzf "$ARCHIVE" -C "$TMP_EXTRACT" ./bin/gdb-mcp
      SRC="${TMP_EXTRACT}/bin/gdb-mcp"
      trap 'rm -rf "$TMP_EXTRACT"' EXIT
    fi
  fi
fi
if [[ ! -f "$SRC" ]]; then
  echo "找不到二进制: $SRC" >&2
  echo "先在构建机跑 ./build.sh all 或 ./build.sh dev，或显式传二进制路径" >&2
  exit 1
fi

echo "==> 安装 gdb-mcp ${VERSION} (${ARCH})"
SUDO=""
if [[ "$(id -u)" != "0" ]] && [[ ! -w "${PREFIX}" ]]; then
  # /opt/.vin 不存在时看父目录可写性
  PARENT="${PREFIX}"
  while [[ ! -e "$PARENT" && "$PARENT" != "/" ]]; do PARENT="$(dirname "$PARENT")"; done
  [[ -w "$PARENT" ]] || SUDO="sudo"
fi

$SUDO mkdir -p "${PKG_DIR}/${VERSION}" "$BIN_DIR"
$SUDO cp -f "$SRC" "${PKG_DIR}/${VERSION}/gdb-mcp-${ARCH}"
$SUDO chmod 0755 "${PKG_DIR}/${VERSION}/gdb-mcp-${ARCH}"

# 软链：bin/gdb-mcp → ../packages/gdb-mcp/<version>/gdb-mcp-<arch>
$SUDO ln -sfn "../packages/gdb-mcp/${VERSION}/gdb-mcp-${ARCH}" "${BIN_DIR}/gdb-mcp"
echo "    ${BIN_DIR}/gdb-mcp -> packages/gdb-mcp/${VERSION}/gdb-mcp-${ARCH}"

# PATH 注入（幂等）：用实际 BIN_DIR，自定义 --prefix 时也正确
LINE="export PATH=\"${BIN_DIR}:\$PATH\""
for rc in "$HOME/.bashrc" "$HOME/.profile"; do
  touch "$rc"
  if ! grep -Fq "$LINE" "$rc"; then
    printf '\n# arm-devtools (gdb-mcp)\n%s\n' "$LINE" >> "$rc"
    echo "    PATH 已追加到 $rc"
  else
    echo "    PATH 已在 $rc 中，跳过"
  fi
done

# gdb-multiarch（交叉调试符号解析主力；本机调试退而用 gdb）
if ! command -v gdb-multiarch >/dev/null 2>&1; then
  echo "==> 提示：未装 gdb-multiarch。交叉调试（aarch64 等）推荐安装："
  echo "    sudo apt-get install -y gdb-multiarch"
fi

# 常驻服务（可选）：serve --http 守护
echo
echo "==> 启动常驻 HTTP 服务（默认 127.0.0.1:18101，token 鉴权；GDB_MCP_HTTP_ADDR/--addr 可改）"
echo "    先 source ~/.bashrc 或直接用绝对路径："
echo "    ${BIN_DIR}/gdb-mcp token"
echo "    ${BIN_DIR}/gdb-mcp serve --http --daemon                      # 默认 :18101"
echo "    ${BIN_DIR}/gdb-mcp serve --http --addr 0.0.0.0:18101 --daemon # 局域网接入"
echo "    停止：${BIN_DIR}/gdb-mcp stop --wait 10s"
echo "    验证：./scripts/verify-ubuntu.sh"
echo
echo "安装完成。"
