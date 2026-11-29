#!/usr/bin/env bash
# 统一构建入口。产物一律输出到根目录 dist/。
#   ./build.sh          等价于 all
#   ./build.sh all      检查 + 单测 + dev + deploy
#   ./build.sh dev      只构建当前平台二进制（快速迭代）
#   ./build.sh deploy   全平台交叉编译 + Unix 风格分发包 + 独立 SHA256
#   ./build.sh clean    删除 dist/
#
# 分发包命名：gdb-mcp-<版本><阶段>-<OS>-<架构>[-<语言标签>].<扩展名>
#   阶段：STAGE=alpha|beta|rc|final（默认 final），STAGE_NUM=1..n 可选
#   语言：默认省略表示默认中文；非中文设 LOCALE=en_US 等 CLDR 下划线形式
# 平台列表可用 PLATFORMS 覆盖，如 PLATFORMS="linux/amd64 linux/arm64" ./build.sh deploy
set -euo pipefail

ROOT="$(cd "$(dirname "$0")" && pwd)"
DIST="$ROOT/dist"
PKG="$DIST/packages"
CODE="$ROOT/code"

PRODUCT="gdb-mcp"
APP_DIR="gdb-mcp"
MODULE="github.com/meanshe/gdb-mcp"
VERSION_FILE="$CODE/internal/version/version.go"
CMD="./cmd/gdb-mcp"
PLATFORMS="${PLATFORMS:-linux/amd64 linux/arm64 linux/armv5 linux/armv7 windows/amd64}"

VERSION="$(sed -n 's/^var Version = "\([^"]*\)"/\1/p' "$VERSION_FILE" | head -1)"
if [ -z "$VERSION" ]; then echo "无法从 $VERSION_FILE 读取 Version" >&2; exit 1; fi
COMMIT="$(git -C "$ROOT" rev-parse --short HEAD 2>/dev/null || echo dev)"
BUILD_TIME="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
LDFLAGS="-s -w -X $MODULE/internal/version.Version=$VERSION -X $MODULE/internal/version.Commit=$COMMIT -X $MODULE/internal/version.BuildTime=$BUILD_TIME"

STAGE="$(printf '%s' "${STAGE:-final}" | tr '[:upper:]' '[:lower:]')"
STAGE_NUM="${STAGE_NUM:-}"
TAG=""
case "$STAGE" in
  alpha|beta|rc) TAG="-${STAGE}${STAGE_NUM}" ;;
  final|release|"") ;;
  *) echo "未知 STAGE: $STAGE（可选 alpha|beta|rc|final）" >&2; exit 1 ;;
esac

LOCALE="${LOCALE:-}"
if [ -z "$LOCALE" ] || [ "$LOCALE" = none ]; then
  LOCALE=""
elif [[ ! "$LOCALE" =~ ^[a-z]{2,3}(_[A-Z][a-z]{3})?(_[A-Z]{2}|_[0-9]{3})?$ ]]; then
  echo "非法 LOCALE: $LOCALE（需 CLDR 下划线形式，如 zh_CN、en_US）" >&2; exit 1
fi
LOCALE_TAG=""; [ -n "$LOCALE" ] && LOCALE_TAG="-${LOCALE}"

cd "$CODE"

TMP_STAGE=""
cleanup_stage() {
  [ -n "$TMP_STAGE" ] && [ -d "$TMP_STAGE" ] || return 0
  python3 -c "import shutil,sys; shutil.rmtree(sys.argv[1], ignore_errors=True)" "$TMP_STAGE" 2>/dev/null || true
}
trap cleanup_stage EXIT

cmd_dev() {
  mkdir -p "$DIST"
  local os arch out
  os="$(go env GOOS)"; arch="$(go env GOARCH)"
  out="$DIST/$PRODUCT"; [ "$os" = windows ] && out="$out.exe"
  echo "==> dev ${os}/${arch}"
  local bmode=""; [ "$os" = windows ] && bmode="-buildmode=exe"
  CGO_ENABLED=0 go build -trimpath $bmode -ldflags "$LDFLAGS" -o "$out" "$CMD"
  echo "    -> $out"
}

make_layout() {
  local stage="$1" os="$2" bin="$3"
  mkdir -p "$stage/bin" "$stage/etc/$APP_DIR" "$stage/man" "$stage/skills" \
           "$stage/lib" "$stage/includes" "$stage/logs"
  # skills 资产：工程根 skills/ 整树复制，保留 SKILL.md/references/scripts 结构。
  if [ -d "$ROOT/skills" ]; then
    cp -R "$ROOT/skills/." "$stage/skills/"
  else
    : > "$stage/skills/.gitkeep"
  fi
  if [ "$os" = windows ]; then
    cp "$bin" "$stage/bin/$PRODUCT.exe"
  else
    cp "$bin" "$stage/bin/$PRODUCT"; chmod +x "$stage/bin/$PRODUCT"
  fi
  cp "$CODE/.mcp.json.http.example" "$stage/etc/$APP_DIR/"
  cp "$CODE/.mcp.json.stdio.example" "$stage/etc/$APP_DIR/"
  cp "$CODE/config/config.env.example" "$stage/etc/$APP_DIR/"
  cp "$ROOT/README.md" "$stage/"
  cp "$ROOT/LICENSE" "$stage/"
  : > "$stage/lib/.gitkeep"
  : > "$stage/includes/.gitkeep"
  : > "$stage/logs/.gitkeep"
  cat > "$stage/man/$PRODUCT.1" <<MAN
.TH ${PRODUCT^^} 1 "$(date -u +%Y-%m-%d)" "$PRODUCT $VERSION" "User Commands"
.SH NAME
$PRODUCT \- GDB debug session manager for MCP clients
.SH SYNOPSIS
.B $PRODUCT
[\fIversion\fR|\fIserve\fR|\fIstop\fR|\fItoken\fR] [options]
.SH DESCRIPTION
Resident GDB MI2 session manager exposing start/act/end/list tools over
stdio or Streamable HTTP. Supports run, attach, remote and core modes.
.SH FILES
bin/$PRODUCT, etc/$APP_DIR/, man/$PRODUCT.1, skills/, lib/, includes/, logs/
.SH ENVIRONMENT
GDB_MCP_HTTP_ADDR, GDB_MCP_MAX_SESSIONS, GDB_MCP_PATH_MAP
.SH VERSION
$VERSION$TAG
MAN
}

write_sha256() {
  local archive="$1"
  python3 - "$archive" <<'PY'
import hashlib, sys
archive = sys.argv[1]
h = hashlib.sha256()
with open(archive, "rb") as f:
    for chunk in iter(lambda: f.read(1024 * 1024), b""):
        h.update(chunk)
with open(archive + ".sha256", "w", encoding="ascii", newline="\n") as out:
    out.write("%s  %s\n" % (h.hexdigest(), archive.rsplit("/", 1)[-1]))
PY
}

cmd_deploy() {
  mkdir -p "$PKG"
  python3 - "$PKG" "$DIST" "$PRODUCT" <<'PY' 2>/dev/null || true
import os, re, shutil, sys
pkg, dist, product = sys.argv[1:]
for n in os.listdir(pkg):
    f = os.path.join(pkg, n)
    shutil.rmtree(f, ignore_errors=True) if os.path.isdir(f) else os.remove(f)
# 仅清理历史交叉编译裸二进制；保留 dev 产物 dist/<product>[.exe]
cross = re.compile(r"^%s-(?:linux|windows|darwin)-[a-z0-9]+(?:\.exe)?$" % re.escape(product))
for n in os.listdir(dist):
    f = os.path.join(dist, n)
    if os.path.isfile(f) and cross.match(n):
        os.remove(f)
PY

  local p os plat arch goarm suffix goos stage bin out
  for p in $PLATFORMS; do
    os="${p%/*}"; plat="${p##*/}"
    arch="$plat"; goarm=""; suffix="$plat"
    case "$p" in
      */armv7) arch=arm; goarm=7 ;;
      */armv5) arch=arm; goarm=5; suffix=armv5 ;;
      */arm)   arch=arm; goarm=5; suffix=armv5 ;;
    esac
    goos="$os"
    echo "==> ${goos}/${arch} GOARM=${goarm:-n/a}"

    TMP_STAGE="$(mktemp -d)"
    stage="$TMP_STAGE"
    bin="$stage/build-bin"
    local bmode=""; [ "$goos" = windows ] && bmode="-buildmode=exe"
    CGO_ENABLED=0 GOOS="$goos" GOARCH="$arch" GOARM="$goarm" \
      go build -trimpath $bmode -ldflags "$LDFLAGS" -o "$bin" "$CMD"
    make_layout "$stage/layout" "$goos" "$bin"

    if [ "$goos" = windows ]; then
      out="$PKG/$PRODUCT-${VERSION}${TAG}-${goos}-${suffix}${LOCALE_TAG}.zip"
      if command -v bsdtar >/dev/null 2>&1; then
        (cd "$stage/layout" && bsdtar -a -cf "$(realpath -m "$out")" .)
      else
        python3 - "$stage/layout" "$out" <<'PY'
import os, sys, zipfile
src, out = sys.argv[1], sys.argv[2]
with zipfile.ZipFile(out, "w", zipfile.ZIP_DEFLATED) as z:
    for root, _, files in os.walk(src):
        for f in files:
            p = os.path.join(root, f)
            z.write(p, os.path.relpath(p, src))
PY
      fi
    else
      out="$PKG/$PRODUCT-${VERSION}${TAG}-${goos}-${suffix}${LOCALE_TAG}.tar.gz"
      (cd "$stage/layout" && tar -czf "$(realpath -m "$out")" .)
    fi
    write_sha256 "$out"
    python3 - "$stage" <<'PY' 2>/dev/null || true
import shutil, sys
shutil.rmtree(sys.argv[1], ignore_errors=True)
PY
    echo "    -> $out"
    echo "    -> $out.sha256"
  done
}

cmd_clean() {
  python3 - "$DIST" <<'PY' 2>/dev/null || true
import shutil, sys
shutil.rmtree(sys.argv[1], ignore_errors=True)
PY
  echo "==> 已清理 $DIST"
}

case "${1:-all}" in
  all)
    go vet ./...
    go test ./... -count=1
    cmd_dev
    cmd_deploy
    ;;
  dev)    cmd_dev ;;
  deploy) cmd_deploy ;;
  clean)  cmd_clean ;;
  *) echo "用法: $0 {all|dev|deploy|clean}" >&2; exit 1 ;;
esac
