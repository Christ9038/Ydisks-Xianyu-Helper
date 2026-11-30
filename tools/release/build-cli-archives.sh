#!/usr/bin/env bash
set -Eeuo pipefail

# build-cli-archives.sh 交叉编译各平台 ydxianyu-cli，并打成供 Release 单独下载的压缩包。
# CLI 是纯 Go 程序，关闭 CGO 后可在单台机器上编译全部目标。
version="${1:?用法：build-cli-archives.sh <版本号> <输出目录>}"
output="${2:?用法：build-cli-archives.sh <版本号> <输出目录>}"
if [[ ! "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$ ]]; then
  echo "版本号必须形如 1.2.3：$version" >&2
  exit 1
fi
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
mkdir -p "$output"
output="$(cd "$output" && pwd)"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

# 每项为“文件名中的系统:GOOS”；系统名与桌面安装包的叫法一致。
for system in linux:linux macos:darwin windows:windows; do
  label="${system%:*}"
  goos="${system#*:}"
  for arch in amd64 arm64; do
    stage="$work/$label-$arch"
    mkdir -p "$stage"
    binary=ydxianyu-cli
    [ "$goos" = windows ] && binary=ydxianyu-cli.exe
    (cd "$root" && CGO_ENABLED=0 GOOS="$goos" GOARCH="$arch" \
      go build -trimpath -ldflags="-s -w -X main.version=$version" -o "$stage/$binary" ./cmd/ydxianyu-cli)
    cp "$root/LICENSE" "$stage/LICENSE"
    name="ydxianyu-cli-$label-$arch-$version"
    if [ "$goos" = windows ]; then
      rm -f "$output/$name.zip"
      (cd "$stage" && zip -q "$output/$name.zip" "$binary" LICENSE)
    else
      tar -czf "$output/$name.tar.gz" -C "$stage" "$binary" LICENSE
    fi
  done
done
