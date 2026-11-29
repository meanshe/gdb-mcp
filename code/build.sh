#!/usr/bin/env bash
# 兼容转发：唯一构建入口已收敛到仓库根目录 build.sh。
exec "$(dirname "$0")/../build.sh" "$@"
