#!/bin/bash
# 构建带应用图标、版本信息和清单（高 DPI、长路径）的 Windows 桌面程序 sec-desktop.exe。
#
#   bash desktop/build-windows.sh <输出.exe路径> [版本号]
#
# 需要 cgo 和 MinGW-w64 编译器（GitHub windows runner 自带）；在其他系统交叉编译时自行设置 CC/CXX。
# 环境变量 SEC_VERSION、SEC_BUILD_TIME、SEC_SHORT_SHA 存在时注入到 version 包，和 CLI、macOS 版一致。
# 环境变量 SEC_TELEMETRY_ENDPOINT 存在时注入 telemetry.Endpoint（Release 构建必须设置），构建后校验已写入二进制。
# 前端需先 npm run build，否则只内嵌占位页面。
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
OUTPUT="${1:?用法：bash desktop/build-windows.sh <输出.exe路径> [版本号]}"
VERSION="${2:-0.0.0}"

# Windows 资源里的版本号只能是最多四段数字：v0.4.9、0.4.9-3-gabc 都取 0.4.9，提交号等无法解析的取 0.0.0。
NUMERIC_VERSION="$(printf '%s' "${VERSION#v}" | grep -oE '^[0-9]+(\.[0-9]+){0,3}' || true)"
NUMERIC_VERSION="${NUMERIC_VERSION:-0.0.0}"

# go-winres 生成 rsrc_windows_<arch>.syso，go build 会自动链接进 desktop 包；构建完删除，不入库。
cleanup() { rm -f "${SCRIPT_DIR}"/rsrc_windows_*.syso; }
trap cleanup EXIT
(
	cd "${SCRIPT_DIR}"
	go run github.com/tc-hib/go-winres@v0.3.3 make \
		--in winres/winres.json --out rsrc --arch "${GOARCH:-amd64}" \
		--product-version "${NUMERIC_VERSION}" --file-version "${NUMERIC_VERSION}"
)

# -H windowsgui：作为窗口程序启动，不额外弹出控制台窗口。
LDFLAGS="-H windowsgui"
[[ -n "${SEC_VERSION:-}" ]] && LDFLAGS+=" -X github.com/alwqx/sec/version.Version=${SEC_VERSION}"
[[ -n "${SEC_BUILD_TIME:-}" ]] && LDFLAGS+=" -X github.com/alwqx/sec/version.BuildTime=${SEC_BUILD_TIME}"
[[ -n "${SEC_SHORT_SHA:-}" ]] && LDFLAGS+=" -X github.com/alwqx/sec/version.GitCommit=${SEC_SHORT_SHA}"
[[ -n "${SEC_TELEMETRY_ENDPOINT:-}" ]] && LDFLAGS+=" -X github.com/alwqx/sec/telemetry.Endpoint=${SEC_TELEMETRY_ENDPOINT}"

GOOS=windows GOARCH="${GOARCH:-amd64}" CGO_ENABLED=1 go build -ldflags "${LDFLAGS}" -o "${OUTPUT}" "${SCRIPT_DIR}"
if [[ -n "${SEC_TELEMETRY_ENDPOINT:-}" ]]; then
	go version -m "${OUTPUT}" | grep -qF "telemetry.Endpoint=${SEC_TELEMETRY_ENDPOINT}" || {
		echo "构建产物缺少 telemetry.Endpoint 注入" >&2
		exit 1
	}
fi
echo "已生成 ${OUTPUT}（版本 ${NUMERIC_VERSION}）"
