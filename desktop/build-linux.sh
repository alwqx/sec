#!/bin/bash
# 在 Linux 上编译带窗口（GTK3 + WebKitGTK）的桌面程序 sec-desktop。
#
#   bash desktop/build-linux.sh <输出路径> [-- 额外的 go build 参数]
#
# 需要 cgo（gcc/g++）、pkg-config 与开发包：
#   Debian/Ubuntu：sudo apt install build-essential pkg-config libgtk-3-dev libwebkit2gtk-4.1-dev
#   Fedora：      sudo dnf install gcc-c++ pkgconf-pkg-config gtk3-devel webkit2gtk4.1-devel
#   Arch：        sudo pacman -S base-devel gtk3 webkit2gtk-4.1
# webview_go 的 cgo 指令固定查找 webkit2gtk-4.0；Ubuntu 24.04、Debian 13 等只提供 4.1（API 相同，只是改链 libsoup3），
# 系统没有 4.0 而有 4.1 时，用临时 pkg-config 文件把 webkit2gtk-4.0 指向 4.1。
# 环境变量 SEC_VERSION、SEC_BUILD_TIME、SEC_SHORT_SHA、SEC_TELEMETRY_ENDPOINT 存在时注入，和其他平台一致。
# 前端需先 npm run build，否则只内嵌占位页面。
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
OUTPUT="${1:?用法：bash desktop/build-linux.sh <输出路径> [-- 额外的 go build 参数]}"
shift
[[ "${1:-}" == "--" ]] && shift

command -v pkg-config >/dev/null || {
	echo "缺少 pkg-config，安装方法见脚本开头注释" >&2
	exit 1
}
pkg-config --exists gtk+-3.0 || {
	echo "缺少 GTK3 开发包（gtk+-3.0），安装方法见脚本开头注释" >&2
	exit 1
}

if ! pkg-config --exists webkit2gtk-4.0; then
	if ! pkg-config --exists webkit2gtk-4.1; then
		echo "缺少 WebKitGTK 开发包（webkit2gtk-4.1 或 webkit2gtk-4.0），安装方法见脚本开头注释" >&2
		exit 1
	fi
	SHIM_DIR="$(mktemp -d)"
	trap 'rm -rf "${SHIM_DIR}"' EXIT
	cat >"${SHIM_DIR}/webkit2gtk-4.0.pc" <<'PC'
Name: webkit2gtk-4.0
Description: sec Desktop 构建用的兼容层，指向 webkit2gtk-4.1
Version: 4.1
Requires: webkit2gtk-4.1
PC
	export PKG_CONFIG_PATH="${SHIM_DIR}${PKG_CONFIG_PATH:+:${PKG_CONFIG_PATH}}"
	echo "系统只有 webkit2gtk-4.1，已通过临时 pkg-config 文件让 webview_go 链接 4.1"
fi

LDFLAGS=""
[[ -n "${SEC_VERSION:-}" ]] && LDFLAGS+=" -X github.com/alwqx/sec/version.Version=${SEC_VERSION}"
[[ -n "${SEC_BUILD_TIME:-}" ]] && LDFLAGS+=" -X github.com/alwqx/sec/version.BuildTime=${SEC_BUILD_TIME}"
[[ -n "${SEC_SHORT_SHA:-}" ]] && LDFLAGS+=" -X github.com/alwqx/sec/version.GitCommit=${SEC_SHORT_SHA}"
[[ -n "${SEC_TELEMETRY_ENDPOINT:-}" ]] && LDFLAGS+=" -X github.com/alwqx/sec/telemetry.Endpoint=${SEC_TELEMETRY_ENDPOINT}"

CGO_ENABLED=1 go build -tags webkitgtk -ldflags "${LDFLAGS# }" "$@" -o "${OUTPUT}" "${SCRIPT_DIR}"
if [[ -n "${SEC_TELEMETRY_ENDPOINT:-}" ]]; then
	go version -m "${OUTPUT}" | grep -qF "telemetry.Endpoint=${SEC_TELEMETRY_ENDPOINT}" || {
		echo "构建产物缺少 telemetry.Endpoint 注入" >&2
		exit 1
	}
fi
echo "已生成 ${OUTPUT}"
