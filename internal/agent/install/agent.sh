#!/bin/sh
# Shione 反向后端一键安装脚本。
#
#   curl -fsSL '<控制端地址>/install/agent.sh' | sudo sh -s -- --server '<控制端地址>' --code '<注册码>'
#   curl -fsSL '<控制端地址>/install/agent.sh' | sudo sh -s -- uninstall [--purge]
#
# 安装流程：检查系统 → 下载轻量 agent 发行包（shione-agent-linux-<arch>.tar.gz）与
# SHA256SUMS 并校验 → 安装程序 → 首次安装时用注册码向控制端注册 → 写入并启动
# systemd 服务。任何一步失败都会回滚本次改动，注册失败时不会写入服务。重复执行只
# 更新程序并重启服务，不会重复注册；旧版（由主程序 tideecho 运行）的安装会被原地
# 迁移到轻量 agent，凭据与数据目录保持不变。
#
# 本脚本由控制端 GET /install/agent.sh 提供，也随 GitHub Release 发布以便审阅。
set -eu
umask 077

DEFAULT_VERSION='@@SHIONE_DEFAULT_VERSION@@'
DEFAULT_REPO='@@SHIONE_DEFAULT_REPO@@'

SERVICE=shione-agent
SERVICE_USER=shione-agent
# SHIONE_INSTALL_ROOT 为所有系统路径加前缀，仅供安装脚本的自动化测试使用；正常安装请勿设置。
ROOT=${SHIONE_INSTALL_ROOT:-}
INSTALL_DIR_REAL=/opt/shione-agent
DATA_DIR_REAL=/var/lib/shione-agent
INSTALL_DIR="$ROOT$INSTALL_DIR_REAL"
BIN="$INSTALL_DIR/bin/shione-agent"
# 旧版安装脚本安装的主程序，迁移成功后删除。
LEGACY_BIN="$INSTALL_DIR/bin/tideecho"
DATA_DIR="$ROOT$DATA_DIR_REAL"
UNIT="$ROOT/etc/systemd/system/$SERVICE.service"

ACTION=install
SERVER=
CODE=
VERSION=$DEFAULT_VERSION
REPO=$DEFAULT_REPO
DOWNLOAD_BASE=
PURGE=0

TMP=
COMMITTED=0
CHANGED=0
CREATED_INSTALL_DIR=0
CREATED_DATA_DIR=0
CREATED_USER=0
CREATED_UNIT=0
CREATED_BIN=0
BACKUP=
UNIT_BACKUP=

log() { printf 'shione-agent: %s\n' "$*" >&2; }
warn() { printf 'shione-agent: 注意：%s\n' "$*" >&2; }
die() {
	printf 'shione-agent: 错误：%s\n' "$*" >&2
	exit 1
}

usage() {
	cat <<'EOF'
用法：
  sh agent.sh [install] --server URL --code CODE [--version TAG] [--repo OWNER/NAME] [--download-base URL]
  sh agent.sh uninstall [--purge]

  --server URL         控制端地址（http:// 或 https://），首次安装必填
  --code CODE          Web「执行后端」生成的一次性注册码，首次安装必填
  --version TAG        安装的发行版本，默认与控制端一致（latest 表示最新稳定版）
  --repo OWNER/NAME    下载发行包的 GitHub 仓库
  --download-base URL  镜像地址：其下需包含 shione-agent-linux-<arch>.tar.gz 与 SHA256SUMS
  --purge              卸载时同时删除数据目录（含凭据）与系统用户

已安装（存在 /var/lib/shione-agent/agent.json 凭据）时再次执行只更新程序并重启服务。
EOF
}

need_value() {
	[ "$#" -ge 2 ] && [ -n "$2" ] || die "参数 $1 需要一个值。"
}

while [ "$#" -gt 0 ]; do
	case $1 in
	install) ACTION=install ;;
	uninstall) ACTION=uninstall ;;
	--server) need_value "$@"; SERVER=$2; shift ;;
	--server=*) SERVER=${1#*=} ;;
	--code) need_value "$@"; CODE=$2; shift ;;
	--code=*) CODE=${1#*=} ;;
	--version) need_value "$@"; VERSION=$2; shift ;;
	--version=*) VERSION=${1#*=} ;;
	--repo) need_value "$@"; REPO=$2; shift ;;
	--repo=*) REPO=${1#*=} ;;
	--download-base) need_value "$@"; DOWNLOAD_BASE=$2; shift ;;
	--download-base=*) DOWNLOAD_BASE=${1#*=} ;;
	--purge) PURGE=1 ;;
	-h | --help) usage; exit 0 ;;
	*) usage >&2; die "未知参数：$1" ;;
	esac
	shift
done

rollback() {
	[ "$CHANGED" = 1 ] || return 0
	log "安装未完成，正在回滚本次改动……"
	rm -f "$UNIT.tmp" "$BIN.new"
	if [ "$CREATED_UNIT" = 1 ] && [ -f "$UNIT" ]; then
		systemctl disable --now "$SERVICE.service" >/dev/null 2>&1 || true
		rm -f "$UNIT"
		systemctl daemon-reload >/dev/null 2>&1 || true
	fi
	if [ -n "$UNIT_BACKUP" ] && [ -f "$UNIT_BACKUP" ]; then
		mv -f "$UNIT_BACKUP" "$UNIT"
		systemctl daemon-reload >/dev/null 2>&1 || true
	fi
	if [ -n "$BACKUP" ] && [ -f "$BACKUP" ]; then
		mv -f "$BACKUP" "$BIN"
	elif [ "$CREATED_BIN" = 1 ]; then
		rm -f "$BIN"
	fi
	if [ "$CREATED_UNIT" = 0 ] && [ -f "$UNIT" ]; then
		systemctl restart "$SERVICE.service" >/dev/null 2>&1 || true
	fi
	if [ "$CREATED_INSTALL_DIR" = 1 ]; then
		rm -rf "$INSTALL_DIR"
	fi
	if [ "$CREATED_DATA_DIR" = 1 ]; then
		rm -rf "$DATA_DIR"
	fi
	if [ "$CREATED_USER" = 1 ]; then
		userdel "$SERVICE_USER" >/dev/null 2>&1 || true
	fi
}

cleanup() {
	status=$?
	trap - EXIT INT TERM HUP
	if [ "$status" -ne 0 ] && [ "$COMMITTED" = 0 ]; then
		rollback || true
	fi
	if [ -n "$TMP" ]; then
		rm -rf "$TMP"
	fi
	exit "$status"
}
trap cleanup EXIT
trap 'exit 129' HUP
trap 'exit 130' INT
trap 'exit 143' TERM

have() { command -v "$1" >/dev/null 2>&1; }

check_linux() {
	os=$(uname -s)
	[ "$os" = Linux ] || die "仅支持 Linux（当前系统：$os）。其他系统请使用 Docker 命令接入。"
}

check_arch() {
	machine=$(uname -m)
	case $machine in
	x86_64 | amd64) ARCH=amd64 ;;
	aarch64 | arm64) ARCH=arm64 ;;
	*) die "不支持的处理器架构：$machine。仅支持 amd64（x86_64）与 arm64（aarch64）。" ;;
	esac
}

check_systemd() {
	if [ ! -d "$ROOT/run/systemd/system" ] || ! have systemctl; then
		die "未检测到正在运行的 systemd（需要 /run/systemd/system 与 systemctl）。没有 systemd 的系统请使用 Docker 命令接入。"
	fi
}

check_root() {
	[ "$(id -u)" = 0 ] || die "需要 root 权限。请在命令中使用 sudo：curl -fsSL '<地址>/install/agent.sh' | sudo sh -s -- ..."
}

check_tools() {
	if have curl; then
		FETCH=curl
	elif have wget; then
		FETCH=wget
	else
		die "需要 curl 或 wget 下载发行包，请先安装其一。"
	fi
	for tool in sha256sum tar install mktemp; do
		have "$tool" || die "缺少命令 $tool，请先安装 coreutils 与 tar。"
	done
}

enrolled() {
	[ -f "$DATA_DIR/agent.json" ] && grep -q '"credential"' "$DATA_DIR/agent.json"
}

fetch() {
	if [ "$FETCH" = curl ]; then
		curl -fsSL --retry 3 --connect-timeout 20 -o "$2" "$1"
	else
		wget -q -T 20 -O "$2" "$1"
	fi
}

ensure_user() {
	if id "$SERVICE_USER" >/dev/null 2>&1; then
		return 0
	fi
	shell=/usr/sbin/nologin
	if [ ! -x "$shell" ]; then
		shell=/sbin/nologin
	fi
	if [ ! -x "$shell" ]; then
		shell=/bin/false
	fi
	if have useradd; then
		useradd --system --user-group --home-dir "$DATA_DIR_REAL" --no-create-home --shell "$shell" "$SERVICE_USER" ||
			die "无法创建系统用户 $SERVICE_USER。"
	else
		die "缺少 useradd，无法创建系统用户 $SERVICE_USER。"
	fi
	CREATED_USER=1
}

write_unit() {
	mkdir -p "$(dirname "$UNIT")"
	cat >"$UNIT.tmp" <<EOF
[Unit]
Description=Shione reverse agent
Documentation=https://github.com/$REPO
Wants=network-online.target
After=network-online.target

[Service]
Type=simple
User=$SERVICE_USER
Group=$SERVICE_USER
Environment=SHIONE_DATA_DIR=$DATA_DIR_REAL
Environment=HOME=$DATA_DIR_REAL
WorkingDirectory=$DATA_DIR_REAL
ExecStart=$INSTALL_DIR_REAL/bin/shione-agent run
Restart=always
RestartSec=5
RestartPreventExitStatus=78

[Install]
WantedBy=multi-user.target
EOF
	chmod 0644 "$UNIT.tmp"
	if [ "$CREATED_UNIT" = 0 ] && [ -f "$UNIT" ]; then
		cp -p "$UNIT" "$UNIT.bak"
		UNIT_BACKUP="$UNIT.bak"
	fi
	mv -f "$UNIT.tmp" "$UNIT"
}

do_uninstall() {
	check_linux
	check_root
	if have systemctl; then
		systemctl disable --now "$SERVICE.service" >/dev/null 2>&1 || true
	fi
	rm -f "$UNIT"
	if have systemctl; then
		systemctl daemon-reload >/dev/null 2>&1 || true
	fi
	rm -rf "$INSTALL_DIR"
	if [ "$PURGE" = 1 ]; then
		rm -rf "$DATA_DIR"
		if id "$SERVICE_USER" >/dev/null 2>&1; then
			userdel "$SERVICE_USER" >/dev/null 2>&1 || warn "无法删除系统用户 $SERVICE_USER，请手动处理。"
		fi
		log "已卸载服务、程序、数据目录与系统用户。"
	else
		log "已卸载服务与程序，保留了 $DATA_DIR_REAL（含后端凭据与执行记录）；彻底删除请加 --purge。"
	fi
	log "如不再使用该后端，请在 Web「管理 → 执行后端」中删除它以吊销凭据。"
}

do_install() {
	check_linux
	check_arch
	check_systemd
	check_root
	check_tools

	case $VERSION in
	'' | dev | @@*) VERSION=latest ;;
	esac
	case $VERSION in
	*[!A-Za-z0-9._+-]*) die "版本号不合法：$VERSION" ;;
	esac
	case $REPO in
	'' | @@*) REPO=sakullla/Shione ;;
	esac
	case $REPO in
	*/*/* | */ | /* | *[!A-Za-z0-9._/-]*) die "仓库名不合法：$REPO（格式 OWNER/NAME）" ;;
	*/*) ;;
	*) die "仓库名不合法：$REPO（格式 OWNER/NAME）" ;;
	esac

	if enrolled; then
		UPDATE=1
		if [ -n "$CODE" ]; then
			log "已存在 $DATA_DIR_REAL/agent.json 中的凭据，跳过注册（本次的注册码未被使用）。"
		fi
	else
		UPDATE=0
		[ -n "$SERVER" ] || die "首次安装需要 --server（控制端地址）。"
		[ -n "$CODE" ] || die "首次安装需要 --code（在 Web「执行后端」生成的注册码）。"
		case $SERVER in
		https://*) ;;
		http://*) warn "控制端地址使用 http，注册码与凭据将以明文传输。" ;;
		*) die "控制端地址必须以 http:// 或 https:// 开头。" ;;
		esac
	fi

	if [ -n "$DOWNLOAD_BASE" ]; then
		base=${DOWNLOAD_BASE%/}
	elif [ "$VERSION" = latest ]; then
		base="https://github.com/$REPO/releases/latest/download"
	else
		base="https://github.com/$REPO/releases/download/$VERSION"
	fi
	asset="shione-agent-linux-$ARCH.tar.gz"

	TMP=$(mktemp -d "${TMPDIR:-/tmp}/shione-agent.XXXXXX")
	log "下载 $base/$asset"
	fetch "$base/$asset" "$TMP/$asset" || die "下载 $asset 失败。"
	fetch "$base/SHA256SUMS" "$TMP/SHA256SUMS" || die "下载 SHA256SUMS 失败。"
	expected=$(awk -v f="$asset" '$2 == f || $2 == "*" f { print tolower($1); exit }' "$TMP/SHA256SUMS")
	[ -n "$expected" ] || die "SHA256SUMS 中没有 $asset 的摘要，已停止安装。"
	actual=$(sha256sum "$TMP/$asset" | awk '{ print tolower($1) }')
	[ "$expected" = "$actual" ] || die "$asset 的 SHA-256 校验和不符（期望 $expected，实际 $actual），已停止安装，未改动系统。"
	log "SHA-256 校验通过。"

	mkdir "$TMP/x"
	tar -xzf "$TMP/$asset" -C "$TMP/x" || die "解压 $asset 失败。"
	new="$TMP/x/shione-agent-linux-$ARCH/shione-agent"
	[ -f "$new" ] || die "发行包中没有 shione-agent-linux-$ARCH/shione-agent。"
	chmod 0755 "$new"
	"$new" -version >/dev/null 2>&1 || die "下载的程序无法在本机运行。"

	# 以下步骤会改动系统；失败时由 cleanup 回滚。
	CHANGED=1
	if [ ! -d "$INSTALL_DIR" ]; then
		CREATED_INSTALL_DIR=1
	fi
	if [ ! -d "$DATA_DIR" ]; then
		CREATED_DATA_DIR=1
	fi
	if [ ! -f "$UNIT" ]; then
		CREATED_UNIT=1
	fi
	ensure_user
	install -d -m 0755 "$INSTALL_DIR" "$INSTALL_DIR/bin"
	if [ -f "$BIN" ]; then
		cp -p "$BIN" "$BIN.bak"
		BACKUP="$BIN.bak"
	else
		CREATED_BIN=1
	fi
	install -m 0755 "$new" "$BIN.new"
	mv -f "$BIN.new" "$BIN"
	mkdir -p "$DATA_DIR"

	if [ "$UPDATE" = 0 ]; then
		log "正在向控制端注册……"
		status=0
		SHIONE_AGENT_SERVER=$SERVER SHIONE_AGENT_CODE=$CODE "$BIN" enroll --data-dir "$DATA_DIR" || status=$?
		if [ "$status" -ne 0 ]; then
			if [ "$status" = 78 ]; then
				die "控制端拒绝了注册码（已使用、过期、撤销或不存在）。请在 Web「执行后端」重新生成接入命令。未写入服务。"
			fi
			die "注册失败（退出码 $status），请检查控制端地址与网络（经反向代理时需允许 WebSocket 升级）。未写入服务。"
		fi
		# 注册成功后凭据已生效，后续失败时保留数据目录与系统用户，修复后重新执行本命令即可（无需新的注册码）。
		CREATED_DATA_DIR=0
		CREATED_USER=0
	fi
	chown -R "$SERVICE_USER:$SERVICE_USER" "$DATA_DIR"
	chmod 0700 "$DATA_DIR"

	write_unit
	systemctl daemon-reload
	systemctl enable "$SERVICE.service" >/dev/null 2>&1 || systemctl enable "$SERVICE.service"
	systemctl restart "$SERVICE.service"
	COMMITTED=1
	for f in "$BACKUP" "$UNIT_BACKUP"; do
		if [ -n "$f" ]; then
			rm -f "$f"
		fi
	done
	if [ -f "$LEGACY_BIN" ]; then
		rm -f "$LEGACY_BIN"
		log "已从主程序 tideecho 迁移到轻量 agent（shione-agent），凭据与数据目录未变。"
	fi

	if [ "$UPDATE" = 1 ]; then
		log "已更新程序并重启 $SERVICE 服务。"
	else
		log "安装完成，$SERVICE 服务已启动。稍后在 Web「执行后端」中可看到该后端在线。"
	fi
	log "查看状态：systemctl status $SERVICE；查看日志：journalctl -u $SERVICE -f"
}

case $ACTION in
uninstall) do_uninstall ;;
*) do_install ;;
esac
