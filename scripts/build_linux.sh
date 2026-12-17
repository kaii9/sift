#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."

MODE="all"
RAW_ARCH="${SIFT_TARGET_ARCH:-$(uname -m)}"

while [ $# -gt 0 ]; do
  case "$1" in
    --mode)
      MODE="${2:-}"
      shift 2
      ;;
    --mode=*)
      MODE="${1#*=}"
      shift
      ;;
    --arch)
      RAW_ARCH="${2:-}"
      shift 2
      ;;
    --arch=*)
      RAW_ARCH="${1#*=}"
      shift
      ;;
    *)
      echo "未知参数：$1（用法：$0 [--mode desktop|headless|all] [--arch x86_64|arm64]）" >&2
      exit 1
      ;;
  esac
done

case "$MODE" in
  desktop|headless|all) ;;
  *)
    echo "不支持的构建模式：$MODE（仅支持 desktop / headless / all）" >&2
    exit 1
    ;;
esac

case "$RAW_ARCH" in
  x86_64|amd64|x64)
    DESKTOP_ARCH="x86_64"
    HEADLESS_ARCH="amd64"
    GO_ARCH="amd64"
    YTDLP_ASSET="yt-dlp_linux.zip"
    YTDLP_BIN="yt-dlp_linux"
    FF_ASSET="ffmpeg-master-latest-linux64-gpl.tar.xz"
    QJS_ASSET="qjs-linux-x86_64"
    ;;
  arm64|aarch64)
    DESKTOP_ARCH="arm64"
    HEADLESS_ARCH="arm64"
    GO_ARCH="arm64"
    YTDLP_ASSET="yt-dlp_linux_aarch64.zip"
    YTDLP_BIN="yt-dlp_linux_aarch64"
    FF_ASSET="ffmpeg-master-latest-linuxarm64-gpl.tar.xz"
    QJS_ASSET="qjs-linux-aarch64"
    ;;
  *)
    echo "不支持的 Linux 架构：$RAW_ARCH（仅支持 x86_64 / arm64）" >&2
    exit 1
    ;;
esac

VER="$(grep -E 'AppVersion\s*=' pan/internal/sift/settings.go | sed -E 's/.*"([^"]+)".*/\1/')"

echo "=== 1/4 编译统一 Go 1.25 引擎 (linux/${GO_ARCH}) 并准备内置 yt-dlp / FFmpeg / QuickJS ==="
mkdir -p pan/bin pan/bin/ffmpeg dist/installer

ARCH_MARKER="pan/bin/.linux-arch"
PREV_ARCH=""
[ -f "$ARCH_MARKER" ] && PREV_ARCH="$(cat "$ARCH_MARKER" | tr -d '[:space:]')"
if [ "$PREV_ARCH" != "$GO_ARCH" ]; then
  rm -rf pan/bin/yt-dlp pan/bin/ffmpeg/ffmpeg pan/bin/ffmpeg/ffprobe pan/bin/qjs
fi

(
  cd pan
  GOOS=linux GOARCH="$GO_ARCH" CGO_ENABLED=0 go build \
    -tags nowebtorrent,purego_utp \
    -trimpath \
    -ldflags "-s -w" \
    -o bin/sift-engine \
    ./cmd/sift-engine
)
chmod +x pan/bin/sift-engine

if [ ! -x "pan/bin/yt-dlp/yt-dlp" ]; then
  echo "正在下载官方独立版 ${YTDLP_ASSET}..."
  TMPZ="$(mktemp -d)"
  curl -fsSL "https://github.com/yt-dlp/yt-dlp/releases/latest/download/${YTDLP_ASSET}" -o "$TMPZ/ytdlp.zip"
  unzip -q "$TMPZ/ytdlp.zip" -d "$TMPZ/out"
  rm -rf pan/bin/yt-dlp
  mkdir -p pan/bin/yt-dlp
  cp -a "$TMPZ/out/"* pan/bin/yt-dlp/
  if [ -f "pan/bin/yt-dlp/${YTDLP_BIN}" ] && [ ! -f "pan/bin/yt-dlp/yt-dlp" ]; then
    mv "pan/bin/yt-dlp/${YTDLP_BIN}" "pan/bin/yt-dlp/yt-dlp"
  fi
  rm -rf "$TMPZ"
  chmod +x pan/bin/yt-dlp/yt-dlp
fi

if [ ! -x "pan/bin/ffmpeg/ffmpeg" ] || [ ! -x "pan/bin/ffmpeg/ffprobe" ]; then
  echo "正在下载静态编译版 Linux (${GO_ARCH}) FFmpeg + FFprobe (${FF_ASSET})..."
  TMPF="$(mktemp -d)"
  curl -fsSL "https://github.com/yt-dlp/FFmpeg-Builds/releases/download/latest/${FF_ASSET}" -o "$TMPF/ffmpeg.tar.xz"
  tar -xJf "$TMPF/ffmpeg.tar.xz" -C "$TMPF"
  FF_BIN="$(find "$TMPF" -type f -name ffmpeg | head -n 1)"
  FP_BIN="$(find "$TMPF" -type f -name ffprobe | head -n 1)"
  if [ -z "$FF_BIN" ] || [ -z "$FP_BIN" ]; then
    echo "错误：未在 ${FF_ASSET} 中找到 ffmpeg / ffprobe" >&2
    rm -rf "$TMPF"
    exit 1
  fi
  cp -f "$FF_BIN" pan/bin/ffmpeg/ffmpeg
  cp -f "$FP_BIN" pan/bin/ffmpeg/ffprobe
  chmod +x pan/bin/ffmpeg/ffmpeg pan/bin/ffmpeg/ffprobe
  rm -rf "$TMPF"
fi

if [ ! -x "pan/bin/qjs" ]; then
  echo "正在下载轻量静态 JS 运行时 ${QJS_ASSET}..."
  curl -fsSL "https://github.com/quickjs-ng/quickjs/releases/latest/download/${QJS_ASSET}" -o pan/bin/qjs
  chmod +x pan/bin/qjs
fi
printf '%s' "$GO_ARCH" > "$ARCH_MARKER"

echo "=== 2/4 编译 React/TS 前端（桌面端与无头 Web/PWA 共用）==="
pushd desktop >/dev/null
if [ ! -d "node_modules" ]; then
  npm ci 2>/dev/null || npm install
fi
npm run build
popd >/dev/null

if [ "$MODE" = "headless" ] || [ "$MODE" = "all" ]; then
  echo "=== 3/4 打包 Linux 无头服务端版（${HEADLESS_ARCH}）==="
  HL_NAME="Sift-${VER}-linux-${HEADLESS_ARCH}-headless"
  HL_STAGE="$(mktemp -d)"
  HL_DIR="${HL_STAGE}/${HL_NAME}"
  mkdir -p "${HL_DIR}/ffmpeg"
  cp -a pan/bin/sift-engine "${HL_DIR}/sift-engine"
  cp -a desktop/dist "${HL_DIR}/web"
  cp -a pan/bin/yt-dlp "${HL_DIR}/yt-dlp"
  cp -a pan/bin/ffmpeg/ffmpeg pan/bin/ffmpeg/ffprobe "${HL_DIR}/ffmpeg/"
  cp -a pan/bin/qjs "${HL_DIR}/qjs"
  cat > "${HL_DIR}/start.sh" << 'EOF'
#!/usr/bin/env bash
set -euo pipefail
DIR="$(cd "$(dirname "$0")" && pwd)"
exec "${DIR}/sift-engine" -headless -web-dir "${DIR}/web" "$@"
EOF
  chmod +x "${HL_DIR}/start.sh" "${HL_DIR}/sift-engine" "${HL_DIR}/yt-dlp/yt-dlp" "${HL_DIR}/ffmpeg/ffmpeg" "${HL_DIR}/ffmpeg/ffprobe" "${HL_DIR}/qjs"
  cat > "${HL_DIR}/README-headless.txt" << 'EOF'
Sift (析流) Linux Headless Edition
==================================

快速启动（默认监听 127.0.0.1:8787，自动生成随机访问令牌并打印在日志中）：
  ./start.sh

监听局域网 / Tailscale 并指定固定访问令牌与数据目录：
  SIFT_WEB_TOKEN="your-strong-token" ./start.sh -http 0.0.0.0:8787 -data ~/.local/share/sift

内置组件（零本机环境依赖）：
  - sift-engine         纯 Go 1.25 统一后台引擎（含 Web/PWA、飞书/Telegram 机器人遥控）
  - web/                前端静态页面
  - yt-dlp/             官方独立版 yt-dlp
  - ffmpeg/             静态编译版 ffmpeg + ffprobe
  - qjs                 轻量静态 QuickJS 运行时
EOF

  HL_OUT="dist/installer/${HL_NAME}.tar.gz"
  rm -f "$HL_OUT"
  tar -czf "$HL_OUT" -C "$HL_STAGE" "$HL_NAME"
  rm -rf "$HL_STAGE"
  echo "  Headless: ${HL_OUT}"
fi

if [ "$MODE" = "desktop" ] || [ "$MODE" = "all" ]; then
  echo "=== 4/4 构建 Linux 桌面端（.AppImage 与 .deb · ${DESKTOP_ARCH}）==="
  # Ubuntu 24.04 的 .relr.dyn 段会导致 linuxdeploy 内置旧版 strip 失败，设置 NO_STRIP=true 规避；
  # 同时开启 APPIMAGE_EXTRACT_AND_RUN=1 以兼容无 FUSE 的 CI/容器环境。
  export NO_STRIP=true
  export APPIMAGE_EXTRACT_AND_RUN=1
  pushd desktop >/dev/null
  npx tauri build --bundles deb,appimage --config src-tauri/tauri.linux.conf.json
  popd >/dev/null

  DEB_SRC="$(find desktop/src-tauri/target/release/bundle/deb -maxdepth 1 -type f -name '*.deb' | head -n 1)"
  AI_SRC="$(find desktop/src-tauri/target/release/bundle/appimage -maxdepth 1 -type f -name '*.AppImage' | head -n 1)"
  if [ -z "$DEB_SRC" ] || [ -z "$AI_SRC" ]; then
    echo "构建失败：未找到生成的 .deb (${DEB_SRC:-missing}) 或 .AppImage (${AI_SRC:-missing})" >&2
    exit 1
  fi

  DEB_OUT="dist/installer/Sift-${VER}-linux-${DESKTOP_ARCH}.deb"
  AI_OUT="dist/installer/Sift-${VER}-linux-${DESKTOP_ARCH}.AppImage"
  cp -f "$DEB_SRC" "$DEB_OUT"
  cp -f "$AI_SRC" "$AI_OUT"
  chmod +x "$AI_OUT"
  echo "  DEB     : ${DEB_OUT}"
  echo "  AppImage: ${AI_OUT}"
fi

echo "Linux (${MODE} · ${DESKTOP_ARCH}) 打包完成。"
