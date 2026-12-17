#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."

if ! command -v go >/dev/null 2>&1; then
  echo "没有找到 Go，请先安装 Go 1.25+：brew install go" >&2
  exit 1
fi

RAW_ARCH="${SIFT_TARGET_ARCH:-$(uname -m)}"
while [ $# -gt 0 ]; do
  case "$1" in
    --arch)
      RAW_ARCH="${2:-}"
      shift 2
      ;;
    --arch=*)
      RAW_ARCH="${1#*=}"
      shift
      ;;
    *)
      echo "未知参数：${1}（用法：${0} [--arch arm64|x86_64]）" >&2
      exit 1
      ;;
  esac
done

case "$RAW_ARCH" in
  arm64|aarch64)
    ARCH="arm64"
    GO_ARCH="arm64"
    FF_ARCH="arm64"
    QJS_ASSET="qjs-darwin-arm64"
    DESC_FF_SUFFIX="darwin-arm64"
    ;;
  x86_64|amd64|x64)
    ARCH="x86_64"
    GO_ARCH="amd64"
    FF_ARCH="amd64"
    QJS_ASSET="qjs-darwin-x86_64"
    DESC_FF_SUFFIX="darwin-x64"
    ;;
  *)
    echo "不支持的 macOS 架构：${RAW_ARCH}（仅支持 arm64 / x86_64）" >&2
    exit 1
    ;;
esac

mkdir -p pan/bin pan/bin/ffmpeg

echo "正在编译统一后台引擎 pan/bin/sift-engine（$(go version)，目标 darwin/${GO_ARCH}）..."
(
  cd pan
  GOOS=darwin GOARCH="$GO_ARCH" GOTOOLCHAIN=local CGO_ENABLED=0 go build \
    -tags nowebtorrent,purego_utp \
    -trimpath \
    -ldflags "-s -w" \
    -o bin/sift-engine \
    ./cmd/sift-engine
)
chmod +x pan/bin/sift-engine

# 校验二进制：可执行 + 零 Homebrew/本机外部 dylib 依赖 + 架构匹配目标 ARCH
check_static_macho() {
  local bin="$1"
  local want_arch="${2:-$ARCH}"
  if [ ! -x "$bin" ]; then
    return 1
  fi
  if otool -L "$bin" | grep -qE '/opt/homebrew|/usr/local|/opt/local'; then
    echo "错误：检测到非静态依赖，禁止打包依赖本机 Homebrew/usr/local 的二进制：$bin" >&2
    otool -L "$bin" | grep -E '/opt/homebrew|/usr/local|/opt/local' >&2 || true
    return 1
  fi
  if command -v lipo >/dev/null 2>&1; then
    local archs
    archs="$(lipo -archs "$bin" 2>/dev/null || true)"
    if [ -n "$archs" ] && ! echo " $archs " | grep -q " $want_arch "; then
      return 1
    fi
  fi
  return 0
}

check_static_macho "pan/bin/sift-engine" "$ARCH"

# 1. 确保官方独立版 yt-dlp (universal2 onedir，避免 macOS 每次解压开销) 已就绪
if ! check_static_macho "pan/bin/yt-dlp/yt-dlp" "$ARCH"; then
  echo "正在下载官方独立版 yt-dlp_macos.zip（universal2 · 零 Python 依赖，按需调用）..."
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
check_static_macho "pan/bin/yt-dlp/yt-dlp" "$ARCH"

# 2. 确保静态链接版 ffmpeg + ffprobe 已就绪（无 Homebrew/系统 dylib 依赖且匹配目标架构）
download_mac_ffmpeg() {
  local tmpf
  tmpf="$(mktemp -d)"
  trap 'rm -rf "$tmpf"' RETURN

  # 优先尝试 martin-riedl.de release -> snapshot（arm64 release 常驻，amd64 常用 snapshot）
  for channel in release snapshot; do
    if curl -fsSL "https://ffmpeg.martin-riedl.de/redirect/latest/macos/${FF_ARCH}/${channel}/ffmpeg.zip" -o "$tmpf/ffmpeg.zip" \
      && curl -fsSL "https://ffmpeg.martin-riedl.de/redirect/latest/macos/${FF_ARCH}/${channel}/ffprobe.zip" -o "$tmpf/ffprobe.zip"; then
      mkdir -p "$tmpf/out"
      unzip -oq "$tmpf/ffmpeg.zip" -d "$tmpf/out"
      unzip -oq "$tmpf/ffprobe.zip" -d "$tmpf/out"
      if [ -f "$tmpf/out/ffmpeg" ] && [ -f "$tmpf/out/ffprobe" ]; then
        cp -f "$tmpf/out/ffmpeg" "pan/bin/ffmpeg/ffmpeg"
        cp -f "$tmpf/out/ffprobe" "pan/bin/ffmpeg/ffprobe"
        echo "已从 martin-riedl.de (${FF_ARCH}/${channel}) 获取静态 ffmpeg / ffprobe"
        return 0
      fi
    fi
  done

  # 兜底：GitHub descriptinc/ffmpeg-ffprobe-static
  echo "martin-riedl.de 未提供 ${FF_ARCH}，改用 descriptinc/ffmpeg-ffprobe-static (${DESC_FF_SUFFIX})..."
  curl -fsSL "https://github.com/descriptinc/ffmpeg-ffprobe-static/releases/latest/download/ffmpeg-${DESC_FF_SUFFIX}" -o "pan/bin/ffmpeg/ffmpeg"
  curl -fsSL "https://github.com/descriptinc/ffmpeg-ffprobe-static/releases/latest/download/ffprobe-${DESC_FF_SUFFIX}" -o "pan/bin/ffmpeg/ffprobe"
}

if ! check_static_macho "pan/bin/ffmpeg/ffmpeg" "$ARCH" || ! check_static_macho "pan/bin/ffmpeg/ffprobe" "$ARCH"; then
  if [ -f "ffmpeg/ffmpeg" ] && [ -f "ffmpeg/ffprobe" ] \
    && check_static_macho "ffmpeg/ffmpeg" "$ARCH" \
    && check_static_macho "ffmpeg/ffprobe" "$ARCH"; then
    echo "使用项目根目录提供的静态 ffmpeg / ffprobe（${ARCH}）..."
    cp -f "ffmpeg/ffmpeg" "pan/bin/ffmpeg/ffmpeg"
    cp -f "ffmpeg/ffprobe" "pan/bin/ffmpeg/ffprobe"
  else
    echo "正在下载静态编译版 macOS (${ARCH}) ffmpeg 与 ffprobe..."
    download_mac_ffmpeg
  fi
  chmod +x pan/bin/ffmpeg/ffmpeg pan/bin/ffmpeg/ffprobe
  xattr -cr pan/bin/ffmpeg 2>/dev/null || true
fi

check_static_macho "pan/bin/ffmpeg/ffmpeg" "$ARCH"
check_static_macho "pan/bin/ffmpeg/ffprobe" "$ARCH"

# 3. 确保轻量静态 JS 运行时 QuickJS (qjs ~1.3MB) 已就绪，支持 YouTube 零本机依赖解析
if ! check_static_macho "pan/bin/qjs" "$ARCH"; then
  echo "正在下载轻量静态 JS 运行时 ${QJS_ASSET}..."
  curl -fSL "https://github.com/quickjs-ng/quickjs/releases/latest/download/${QJS_ASSET}" -o "pan/bin/qjs"
  chmod +x "pan/bin/qjs"
  xattr -cr "pan/bin/qjs" 2>/dev/null || true
fi
check_static_macho "pan/bin/qjs" "$ARCH"

echo "完成（${ARCH}）：pan/bin/sift-engine + pan/bin/yt-dlp/yt-dlp + pan/bin/ffmpeg/{ffmpeg,ffprobe} + pan/bin/qjs"
