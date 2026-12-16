#!/usr/bin/env bash
# 编译脚本：产出开发版与发行版两种程序。
#
#   ./scripts/build.sh            两种都出
#   ./scripts/build.sh dev        只出开发版（带控制台、带符号、版本带 -dev.<sha>）
#   ./scripts/build.sh release    只出发行版（GUI 子系统、去符号、带图标与版本资源）
#
# 可选：
#   --target windows|linux   目标平台（默认 windows；按 D-03，Linux 只保证能编译）
#   --arch amd64|arm64       目标架构（默认 amd64）
#   --verify                 先跑 go build/test/viva vet 再编译
#   --clean                  先删掉 build/dev、build/release
#
# 版本规则：
#   发行版 = viva.toml 的 [app] version（图标、版本资源都由 viva build 打包进去）；
#   cmd/devbox/main.go 的默认版本必须与之一致，脚本会校验，不一致直接报错。
#   开发版 = <版本>-dev.<git sha>[.dirty]，通过 -ldflags -X 注入，不影响清单。
#
# 产物：
#   build/dev/devbox.exe                                       （Linux：build/dev/devbox）
#   build/release/devbox.exe                                    （Linux：build/release/devbox）
#   build/release/DevBox-<版本>-windows-<arch>-setup.exe        Windows 发行版的安装包（需要 makensis；arm64 需 3.10+）
#
# 安装包默认装到 D:\Program Files\DevBox（D-28；D: 不是固定盘时退回系统 Program Files）。
# makensis 的查找顺序：$MAKENSIS → PATH → %LOCALAPPDATA%\DevBoxTools\nsis\makensis.exe；
# 都找不到就跳过安装包并给出提示（不出安装包不算构建失败）。
set -euo pipefail

ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
cd "$ROOT"

MODE=all
TARGET=windows
ARCH=amd64
VERIFY=0
CLEAN=0
INSTALLER=1
INSTALLER_OUT=""

usage() {
	cat <<'EOF'
用法: ./scripts/build.sh [dev|release|all] [选项]

  dev        开发版：保留控制台与符号，版本 <ver>-dev.<sha>[.dirty]
  release    发行版：GUI 子系统、去符号、图标与版本资源来自 viva.toml
  all        两种都出（默认）

选项:
  --target windows|linux   目标平台（默认 windows）
  --arch amd64|arm64       目标架构（默认 amd64）
  --verify                 编译前跑 go build / go test / go tool viva vet
  --clean                  先清掉 build/dev 与 build/release
  --no-installer           即使有 makensis 也不打安装包
  -h, --help               显示本帮助
EOF
}

while [ $# -gt 0 ]; do
	case "$1" in
	dev | release | all) MODE=$1 ;;
	--target)
		TARGET=${2:?--target 需要值}
		shift
		;;
	--target=*) TARGET=${1#*=} ;;
	--arch)
		ARCH=${2:?--arch 需要值}
		shift
		;;
	--arch=*) ARCH=${1#*=} ;;
	--verify) VERIFY=1 ;;
	--clean) CLEAN=1 ;;
	--no-installer) INSTALLER=0 ;;
	-h | --help)
		usage
		exit 0
		;;
	*)
		echo "未知参数: $1" >&2
		usage >&2
		exit 2
		;;
	esac
	shift
done

case "$TARGET" in
windows | linux) ;;
*)
	echo "--target 只支持 windows 或 linux（macOS 需在 macOS 上构建）" >&2
	exit 2
	;;
esac

# ---------- 版本一致性 ----------

toml_version=$(sed -n 's/^[[:space:]]*version[[:space:]]*=[[:space:]]*"\([^"]*\)".*/\1/p' viva.toml | head -1)
src_version=$(sed -n 's/^var version = "\([^"]*\)".*/\1/p' cmd/devbox/main.go | head -1)

if [ -z "$toml_version" ]; then
	echo "读不到 viva.toml 的 [app] version" >&2
	exit 1
fi
if [ "$toml_version" != "$src_version" ]; then
	echo "版本不一致：viva.toml=$toml_version，cmd/devbox/main.go=$src_version" >&2
	echo "先把两处改成同一个版本再构建（发行版的版本资源取自 viva.toml，关于页取自 main.go）。" >&2
	exit 1
fi

sha=$(git rev-parse --short HEAD 2>/dev/null || echo nogit)
dirty=""
if ! git diff --quiet --ignore-submodules 2>/dev/null || ! git diff --cached --quiet --ignore-submodules 2>/dev/null; then
	dirty=".dirty"
fi
dev_version="${toml_version}-dev.${sha}${dirty}"

exe_suffix=""
if [ "$TARGET" = "windows" ]; then
	exe_suffix=".exe"
fi

# 只有「目标平台与架构都等于宿主」时产物才能在本机跑 `-version` 自检；
# 在 x64 宿主上交叉编 arm64 时不能尝试执行。
host_os=$(go env GOHOSTOS)
host_arch=$(go env GOHOSTARCH)

DEV_OUT="$ROOT/build/dev/devbox${exe_suffix}"
REL_OUT="$ROOT/build/release/devbox${exe_suffix}"

# ---------- 编译前检查 ----------

if [ "$CLEAN" = "1" ]; then
	rm -rf "$ROOT/build/dev" "$ROOT/build/release"
	echo "已清理 build/dev、build/release"
fi

if [ "$VERIFY" = "1" ]; then
	echo "== 编译前检查 =="
	go build ./...
	# -linkmode=external：Go 1.27 的内置链接器在 Windows 上构建
	# 「viva + golang.org/x/sys/windows」的 PIE 测试二进制时会产出 init 即退出的产物
	# （fixdoc/2026-12-06-平台包测试二进制异常退出.md）。外部链接可绕过，不影响优化。
	go test -ldflags=-linkmode=external ./...
	go vet -tags visual ./...
	go tool viva vet ./...
	echo "检查通过"
fi

size_of() {
	if [ -f "$1" ]; then
		du -h "$1" | awk '{print $1}'
	else
		echo "-"
	fi
}

# ---------- 开发版 ----------

build_dev() {
	mkdir -p "$(dirname "$DEV_OUT")"
	echo "== 开发版 =="
	echo "版本 $dev_version（控制台保留、符号保留）"
	CGO_ENABLED=0 GOOS="$TARGET" GOARCH="$ARCH" \
		go build -trimpath \
		-ldflags "-X main.version=${dev_version}" \
		-o "$DEV_OUT" ./cmd/devbox
	echo "→ $DEV_OUT  ($(size_of "$DEV_OUT"))"

	# 在本机跑一次 -version，确认注入真的进了二进制（跨平台/跨架构构建跑不了）。
	if [ "$TARGET" = "$host_os" ] && [ "$ARCH" = "$host_arch" ]; then
		got=$("$DEV_OUT" -version)
		if [ "$got" != "devbox $dev_version" ]; then
			echo "版本校验失败：程序自报 '$got'，期望 'devbox $dev_version'" >&2
			exit 1
		fi
	fi
}

# ---------- 发行版 ----------

build_release() {
	mkdir -p "$(dirname "$REL_OUT")"
	echo "== 发行版 =="
	echo "版本 $toml_version（GUI 子系统、去符号、图标与版本资源来自 viva.toml）"

	icon_path=""
	if [ "$TARGET" = "windows" ]; then
		icon_path=$(sed -n 's/^[[:space:]]*icon[[:space:]]*=[[:space:]]*"\([^"]*\)".*/\1/p' viva.toml | head -1)
		if [ -z "$icon_path" ]; then
			echo "viva.toml 没配 [app] icon，发行版会退回系统默认图标；先补上再构建。" >&2
			exit 1
		fi
		if [ ! -f "$icon_path" ]; then
			echo "图标文件不存在：$icon_path（可用 go run tools/brandgen/main.go 重新生成）" >&2
			exit 1
		fi
	fi

	# viva build 负责 trimpath、去符号、Windows GUI 子系统、图标与版本资源。
	# 输出先收进变量再打印：既能在失败时原样回放，也省掉临时文件。
	if ! build_log=$(go tool viva build -target "$TARGET" -arch "$ARCH" -o "$REL_OUT" ./cmd/devbox 2>&1); then
		printf '%s\n' "$build_log" >&2
		echo "viva build 失败" >&2
		exit 1
	fi
	printf '%s\n' "$build_log"
	if grep -q "no icon" <<<"$build_log"; then
		echo "viva 报告图标没打进去（检查 $icon_path 是否为正方形 PNG ≥128px）" >&2
		exit 1
	fi
	echo "→ $REL_OUT  ($(size_of "$REL_OUT"))"

	if [ "$TARGET" = "$host_os" ] && [ "$ARCH" = "$host_arch" ]; then
		got=$("$REL_OUT" -version)
		if [ "$got" != "devbox $toml_version" ]; then
			echo "版本校验失败：程序自报 '$got'，期望 'devbox $toml_version'" >&2
			exit 1
		fi
	fi
}

# ---------- 安装包 ----------

# find_makensis 依次找 $MAKENSIS、PATH、%LOCALAPPDATA%\DevBoxTools\nsis\makensis.exe。
# 最后那个是「便携版」位置：NSIS 官方 zip 解压即用，不需要管理员安装。
find_makensis() {
	if [ -n "${MAKENSIS:-}" ] && [ -x "$MAKENSIS" ]; then
		printf '%s\n' "$MAKENSIS"
		return 0
	fi
	if command -v makensis >/dev/null 2>&1; then
		command -v makensis
		return 0
	fi
	if [ -n "${LOCALAPPDATA:-}" ]; then
		portable="$LOCALAPPDATA/DevBoxTools/nsis/makensis.exe"
		if [ -x "$portable" ]; then
			printf '%s\n' "$portable"
			return 0
		fi
	fi
	return 1
}

# build_installer 用 NSIS 打安装包（脚本见 scripts/installer.nsi）。
build_installer() {
	if [ "$INSTALLER" = "0" ]; then
		echo "== 安装包 =="
		echo "已跳过（--no-installer）"
		return
	fi
	if [ "$TARGET" != "windows" ]; then
		return
	fi

	makensis=$(find_makensis) || makensis=""
	if [ -z "$makensis" ]; then
		echo "== 安装包 =="
		echo "没找到 makensis，跳过安装包。安装方式（任选一种）：" >&2
		echo "  1) winget install NSIS.NSIS（需要管理员）" >&2
		echo "  2) 把 NSIS 3.x 的 zip 解压到 %LOCALAPPDATA%\\DevBoxTools\\nsis" >&2
		echo "  3) 设置环境变量 MAKENSIS 指向 makensis.exe" >&2
		return
	fi

	# ARM64 安装包需要 NSIS 3.10+（安装器里的 IsWow64Process2 架构校验与 ARM64 支持）。
	if [ "$ARCH" = "arm64" ]; then
		makensis_ver=$("$makensis" -VERSION 2>/dev/null | tr -d '\r')
		makensis_ok=0
		if [[ "$makensis_ver" =~ v([0-9]+)\.([0-9]+) ]]; then
			ver_major=$((10#${BASH_REMATCH[1]}))
			ver_minor=$((10#${BASH_REMATCH[2]}))
			if [ "$ver_major" -gt 3 ] || { [ "$ver_major" -eq 3 ] && [ "$ver_minor" -ge 10 ]; }; then
				makensis_ok=1
			fi
		fi
		if [ "$makensis_ok" != "1" ]; then
			echo "== 安装包 =="
			echo "makensis 版本 ${makensis_ver:-未知} 不支持 ARM64 安装包（需要 3.10+），已跳过" >&2
			return
		fi
	fi

	echo "== 安装包 =="
	# 4 段数字版本号：NSIS 的 VIProductVersion 只接受 a.b.c.d。
	# 预发布版本（0.2.0-beta.1）的数字部分取 0.2.0：后缀只出现在文件名与显示文案里。
	ver_base=${toml_version%%-*}
	case "$ver_base" in
	*.*.*.*) ver_num=$ver_base ;;
	*.*.*) ver_num="$ver_base.0" ;;
	*.*) ver_num="$ver_base.0.0" ;;
	*) ver_num="$ver_base.0.0.0" ;;
	esac

	icon_rel=$(sed -n 's/^[[:space:]]*icon[[:space:]]*=[[:space:]]*"\([^"]*\)".*/\1/p' viva.toml | head -1)
	# 安装程序的 MUI 图标要 .ico：用与 exe 图标同源的编码器（viva 的 winpkg）现转一份。
	go run tools/icogen/main.go "$icon_rel" "$ROOT/build/release/app.ico"

	installer="$ROOT/build/release/DevBox-${toml_version}-windows-${ARCH}-setup.exe"
	out_rel="..\\build\\release\\$(basename "$installer")"

	# 注意：makensis 的路径必须给**反斜杠的 Windows 相对路径**（相对 scripts/）。
	# 写 `../build/...` 或绝对路径都会得到 "no files found"（NSIS 只按反斜杠归一化）。
	if ! installer_log=$("$makensis" -V2 \
		"-DAPP_VERSION=$toml_version" \
		"-DAPP_VERSION_NUMERIC=$ver_num" \
		'-DSRC_EXE=..\build\release\devbox.exe' \
		'-DSRC_ICON=..\build\release\app.ico' \
		"-DOUT_FILE=$out_rel" \
		scripts/installer.nsi 2>&1); then
		printf '%s\n' "$installer_log" >&2
		echo "makensis 失败" >&2
		exit 1
	fi
	printf '%s\n' "$installer_log"
	if [ ! -f "$installer" ]; then
		echo "makensis 报告成功但没产出 $installer" >&2
		exit 1
	fi
	# 完整性自检：makensis 被中断、或两次构建同时写同一个 OUT_FILE 时，会留下
	# 「文件存在但被截断」的安装包；这种包直到用户双击才报
	# "Installer integrity check has failed"。按体积比例与 7z 测试兜底。
	exe_bytes=$(wc -c < "$ROOT/build/release/devbox.exe")
	setup_bytes=$(wc -c < "$installer")
	if [ "$setup_bytes" -lt 1048576 ] || [ $((setup_bytes * 100)) -lt $((exe_bytes * 25)) ]; then
		echo "安装包不完整：$installer 只有 $setup_bytes 字节（程序 $exe_bytes 字节）" >&2
		echo "常见原因是 makensis 被中断，或同时跑了多个打包进程；请重新执行 scripts/build.sh release" >&2
		exit 1
	fi
	if command -v 7z >/dev/null 2>&1; then
		if ! 7z t "$installer" >/dev/null 2>&1; then
			echo "安装包完整性测试失败（7z t）：$installer" >&2
			exit 1
		fi
	fi
	INSTALLER_OUT="$installer"
	echo "→ $installer  ($(size_of "$installer"))"
	echo "  默认安装位置：D:\\Program Files\\DevBox（D: 不是固定盘时退回系统 Program Files）"
}

BUILT_DEV=0
BUILT_REL=0

case "$MODE" in
dev)
	build_dev
	BUILT_DEV=1
	;;
release)
	build_release
	BUILT_REL=1
	;;
all)
	build_dev
	build_release
	BUILT_DEV=1
	BUILT_REL=1
	;;
esac

if [ "$BUILT_REL" = "1" ]; then
	build_installer
fi

echo
echo "完成。产物："
[ "$BUILT_DEV" = "1" ] && echo "  开发版  $DEV_OUT  $(size_of "$DEV_OUT")"
[ "$BUILT_REL" = "1" ] && echo "  发行版  $REL_OUT  $(size_of "$REL_OUT")"
[ -n "$INSTALLER_OUT" ] && echo "  安装包  $INSTALLER_OUT  $(size_of "$INSTALLER_OUT")"
exit 0
