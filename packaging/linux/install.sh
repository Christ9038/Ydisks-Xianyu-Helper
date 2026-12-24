#!/usr/bin/env bash
set -Eeuo pipefail

APP_NAME="ydisks-xianyu-helper"
INSTALL_DIR="/opt/$APP_NAME"
DATA_DIR="/var/lib/$APP_NAME"
CONFIG_DIR="/etc/$APP_NAME"
LOG_DIR="/var/log/$APP_NAME"
SERVICE_NAME="$APP_NAME.service"
SCRIPT_DIR="$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)"

if [[ "$(id -u)" -ne 0 ]]; then
  echo "请使用 root 运行：sudo $0" >&2
  exit 1
fi

if ! command -v systemctl >/dev/null 2>&1; then
  echo "当前系统没有 systemd，安装脚本暂不支持。" >&2
  exit 1
fi

SERVER_SOURCE="${XIANYU_SERVER_SOURCE:-$SCRIPT_DIR/xianyu-server}"
BROWSER_SOURCE="${XIANYU_BROWSER_INSTALL_SOURCE:-$SCRIPT_DIR/browser-install}"
CLI_SOURCE="${XIANYU_CLI_SOURCE:-$SCRIPT_DIR/ydxianyu-cli}"
RUNTIME_SOURCE="${XIANYU_PLAYWRIGHT_RUNTIME_SOURCE:-$SCRIPT_DIR/playwright-runtime}"
ICON_SOURCE="${XIANYU_ICON_SOURCE:-$SCRIPT_DIR/icon.png}"
if [[ ! -x "$SERVER_SOURCE" ]]; then
  echo "找不到 xianyu-server：$SERVER_SOURCE" >&2
  exit 1
fi
if [[ ! -x "$BROWSER_SOURCE" ]]; then
  echo "找不到 browser-install：$BROWSER_SOURCE" >&2
  exit 1
fi
if [[ ! -x "$CLI_SOURCE" ]]; then
  echo "找不到 ydxianyu-cli：$CLI_SOURCE" >&2
  exit 1
fi
case "$(uname -m)" in
  x86_64|amd64) RUNTIME_ARCH="amd64" ;;
  aarch64|arm64) RUNTIME_ARCH="arm64" ;;
  *) echo "不支持的 Linux 架构：$(uname -m)" >&2; exit 1 ;;
esac
if [[ ! -d "$RUNTIME_SOURCE/$RUNTIME_ARCH/playwright-driver" ]] || \
   [[ ! -d "$RUNTIME_SOURCE/$RUNTIME_ARCH/playwright-browsers" ]]; then
  echo "找不到 $RUNTIME_ARCH 架构的 Playwright runtime：$RUNTIME_SOURCE/$RUNTIME_ARCH" >&2
  exit 1
fi
if [[ ! -f "$ICON_SOURCE" ]]; then
  echo "找不到应用图标：$ICON_SOURCE" >&2
  exit 1
fi

if ! getent group "$APP_NAME" >/dev/null; then
  groupadd --system "$APP_NAME"
fi
if ! id "$APP_NAME" >/dev/null 2>&1; then
  useradd --system --gid "$APP_NAME" --home-dir "$DATA_DIR" --no-create-home --shell /usr/sbin/nologin "$APP_NAME"
fi

# 只有数据目录、没有配置文件，说明是从备份恢复：新生成的密钥无法解密原有凭证，必须先放回原密钥。
if [[ ! -f "$CONFIG_DIR/config.env" && -z "${XIANYU_DATA_KEY:-}" && ! -s "$DATA_DIR/data-key" ]] && \
   [[ -s "$DATA_DIR/data/xianyu_data.db" ]]; then
  echo "检测到已有数据 $DATA_DIR，但缺少 $CONFIG_DIR/config.env（内含数据密钥）。" >&2
  echo "请先恢复原来的 config.env，或通过环境变量 XIANYU_DATA_KEY 提供原密钥后重新安装。" >&2
  exit 1
fi

# 系统依赖在停止旧服务前安装：软件源不可用时直接退出，正在运行的服务不受影响。
if [[ "${XIANYU_SKIP_BROWSER_DEPS:-0}" != "1" ]]; then
  "$BROWSER_SOURCE" \
    -driver-dir "$RUNTIME_SOURCE/$RUNTIME_ARCH/playwright-driver" \
    -deps-only
fi

systemctl stop "$SERVICE_NAME" >/dev/null 2>&1 || true
install -d -m 0755 "$INSTALL_DIR"
install -d -o "$APP_NAME" -g "$APP_NAME" -m 0750 "$DATA_DIR"
install -d -o "$APP_NAME" -g "$APP_NAME" -m 0750 "$LOG_DIR"
rm -rf "$INSTALL_DIR/playwright-runtime"
install -d -m 0755 "$INSTALL_DIR/playwright-runtime"
cp -R "$RUNTIME_SOURCE/." "$INSTALL_DIR/playwright-runtime/"
chmod -R a+rX "$INSTALL_DIR/playwright-runtime"
install -d -m 0750 "$CONFIG_DIR"
install -m 0755 "$SERVER_SOURCE" "$INSTALL_DIR/xianyu-server"
install -m 0755 "$BROWSER_SOURCE" "$INSTALL_DIR/browser-install"
install -m 0755 "$CLI_SOURCE" "$INSTALL_DIR/ydxianyu-cli"
ln -sfn "$INSTALL_DIR/ydxianyu-cli" /usr/local/bin/ydxianyu-cli
install -D -m 0644 "$ICON_SOURCE" "/usr/share/icons/hicolor/512x512/apps/$APP_NAME.png"
install -m 0644 "$SCRIPT_DIR/ydisks-xianyu-helper.service" "/etc/systemd/system/$SERVICE_NAME"

if [[ ! -f "$CONFIG_DIR/config.env" ]]; then
  umask 077
  if [[ -n "${XIANYU_DATA_KEY:-}" ]]; then
    data_key="$XIANYU_DATA_KEY"
  elif [[ -s "$DATA_DIR/data-key" ]]; then
    data_key="$(tr -d '\r\n' < "$DATA_DIR/data-key")"
  elif command -v openssl >/dev/null 2>&1; then
    data_key="$(openssl rand -base64 48 2>/dev/null | tr -d '\n')"
  else
    data_key="$(head -c 48 /dev/urandom | base64 | tr -d '\n')"
  fi
  {
    printf 'XIANYU_DATA_KEY=%s\n' "$data_key"
    printf 'LOG_FORMAT=json\n'
  } > "$CONFIG_DIR/config.env"
fi

chown -R "$APP_NAME:$APP_NAME" "$DATA_DIR"
chmod 0600 "$CONFIG_DIR/config.env"

systemctl daemon-reload
systemctl enable --now "$SERVICE_NAME"
systemctl --no-pager --full status "$SERVICE_NAME" || true
echo "安装完成：systemctl status $SERVICE_NAME"
