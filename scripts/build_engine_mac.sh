#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."

if ! command -v go >/dev/null 2>&1; then
  echo "没有找到 Go，请先安装 Go 1.25+：brew install go" >&2
  exit 1
fi

ARCH="$(uname -m)"
case "$ARCH" in
  arm64|aarch64)
    FF_ARCH="arm64"
    QJS_ASSET="qjs-darwin-arm64"
    ;;
  x86_64)
    FF_ARCH="amd64"
    QJS_ASSET="qjs-darwin-x86_64"
    ;;
  *)
    echo "不支持的 macOS 架构：$ARCH" >&2
    exit 1
    ;;
esac

mkdir -p pan/bin pan/bin/ffmpeg

echo "正在编译统一后台引擎 pan/bin/sift-engine（$(go version)）..."
(
  cd pan
  GOTOOLCHAIN=local CGO_ENABLED=0 go build \
    -tags nowebtorrent,purego_utp \
    -trimpath \
    -ldflags "-s -w" \
    -o bin/sift-engine \
    ./cmd/sift-engine
)
chmod +x pan/bin/sift-engine

# 1. 确保官方独立版 yt-dlp (onedir，避免 macOS 每次解压开销) 已就绪
if [ ! -x "pan/bin/yt-dlp/yt-dlp" ]; then
  echo "正在下载官方独立版 yt-dlp_macos.zip（零 Python 依赖，按需调用）..."
  TMPZ="$(mktemp -d)"
  curl -fSL "https://github.com/yt-dlp/yt-dlp/releases/latest/download/yt-dlp_macos.zip" -o "$TMPZ/yt-dlp_macos.zip"
  unzip -q "$TMPZ/yt-dlp_macos.zip" -d "$TMPZ/out"
  rm -rf pan/bin/yt-dlp
  mkdir -p pan/bin/yt-dlp
  cp -a "$TMPZ/out/"* pan/bin/yt-dlp/
  if [ -f "pan/bin/yt-dlp/yt-dlp_macos" ]; then
    mv pan/bin/yt-dlp/yt-dlp_macos pan/bin/yt-dlp/yt-dlp
  fi
  rm -rf "$TMPZ"
  chmod +x pan/bin/yt-dlp/yt-dlp
  xattr -cr pan/bin/yt-dlp 2>/dev/null || true
fi

# 2. 确保静态链接版 ffmpeg + ffprobe 已就绪（无 Homebrew/系统 dylib 依赖）
check_static_macho() {
  local bin="$1"
  if [ ! -x "$bin" ]; then
    return 1
  fi
  if otool -L "$bin" | grep -qE '/opt/homebrew|/usr/local|/opt/local'; then
    echo "错误：检测到非静态依赖，禁止打包依赖本机 Homebrew/usr/local 的二进制：$bin" >&2
    otool -L "$bin" | grep -E '/opt/homebrew|/usr/local|/opt/local' >&2 || true
    return 1
  fi
  return 0
}

if ! check_static_macho "pan/bin/ffmpeg/ffmpeg" || ! check_static_macho "pan/bin/ffmpeg/ffprobe"; then
  if [ -f "ffmpeg/ffmpeg" ] && [ -f "ffmpeg/ffprobe" ] && check_static_macho "ffmpeg/ffmpeg" && check_static_macho "ffmpeg/ffprobe"; then
    echo "使用项目根目录提供的静态 ffmpeg / ffprobe..."
    cp -f "ffmpeg/ffmpeg" "pan/bin/ffmpeg/ffmpeg"
    cp -f "ffmpeg/ffprobe" "pan/bin/ffmpeg/ffprobe"
  else
    echo "正在下载静态编译版 macOS (${FF_ARCH}) ffmpeg 与 ffprobe..."
    TMPF="$(mktemp -d)"
    curl -fSL "https://ffmpeg.martin-riedl.de/redirect/latest/macos/${FF_ARCH}/release/ffmpeg.zip" -o "$TMPF/ffmpeg.zip"
    curl -fSL "https://ffmpeg.martin-riedl.de/redirect/latest/macos/${FF_ARCH}/release/ffprobe.zip" -o "$TMPF/ffprobe.zip"
    unzip -oq "$TMPF/ffmpeg.zip" -d "$TMPF/out"
    unzip -oq "$TMPF/ffprobe.zip" -d "$TMPF/out"
    cp -f "$TMPF/out/ffmpeg" "pan/bin/ffmpeg/ffmpeg"
    cp -f "$TMPF/out/ffprobe" "pan/bin/ffmpeg/ffprobe"
    rm -rf "$TMPF"
  fi
  chmod +x pan/bin/ffmpeg/ffmpeg pan/bin/ffmpeg/ffprobe
  xattr -cr pan/bin/ffmpeg 2>/dev/null || true
fi

check_static_macho "pan/bin/ffmpeg/ffmpeg"
check_static_macho "pan/bin/ffmpeg/ffprobe"

# 3. 确保轻量静态 JS 运行时 QuickJS (qjs ~1.3MB) 已就绪，支持 YouTube 零本机依赖解析
if ! check_static_macho "pan/bin/qjs"; then
  echo "正在下载轻量静态 JS 运行时 ${QJS_ASSET}..."
  curl -fSL "https://github.com/quickjs-ng/quickjs/releases/latest/download/${QJS_ASSET}" -o "pan/bin/qjs"
  chmod +x "pan/bin/qjs"
  xattr -cr "pan/bin/qjs" 2>/dev/null || true
fi
check_static_macho "pan/bin/qjs"

echo "完成：pan/bin/sift-engine + pan/bin/yt-dlp/yt-dlp + pan/bin/ffmpeg/{ffmpeg,ffprobe} + pan/bin/qjs"
