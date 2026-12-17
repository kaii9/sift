#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."

[ -d "/opt/homebrew/opt/node@25/bin" ] && export PATH="/opt/homebrew/opt/node@25/bin:$PATH"
[ -d "$HOME/.cargo/bin" ] && export PATH="$HOME/.cargo/bin:$PATH"
[ -d "$HOME/.local/rust/bin" ] && export PATH="$HOME/.local/rust/bin:$PATH"

APP_NAME="Sift"
ARCH="$(uname -m)"
VER="$(grep -E 'AppVersion\s*=' pan/internal/sift/settings.go | sed -E 's/.*"([^"]+)".*/\1/')"

echo "=== 1/4 编译统一 Go 1.25 引擎并准备内置 yt-dlp / ffmpeg / QuickJS（$ARCH）==="
./scripts/build_engine_mac.sh

echo "=== 2/4 编译 Sift 前端与 Tauri 2 原生宿主 ==="
pushd desktop >/dev/null
if [ ! -d "node_modules" ]; then
  npm install
fi
npm run build
npx tauri build --bundles app
popd >/dev/null

TAURI_APP="desktop/src-tauri/target/release/bundle/macos/${APP_NAME}.app"
APP_BUNDLE="dist/${APP_NAME}.app"
if [ ! -d "$TAURI_APP" ]; then
  echo "构建失败：未生成 ${TAURI_APP}" >&2
  exit 1
fi

echo "=== 3/4 组装单引擎与内置独立工具链并进行自包含依赖审计与签名 ==="
rm -rf "$APP_BUNDLE"
mkdir -p dist
cp -a "$TAURI_APP" "$APP_BUNDLE"

RES_DIR="${APP_BUNDLE}/Contents/Resources"
mkdir -p "$RES_DIR"
cp -a "pan/bin/sift-engine" "${RES_DIR}/sift-engine"
chmod +x "${RES_DIR}/sift-engine"

# 内置前端静态资源（供开启「手机远程网页访问 / PWA」时直接提供同款界面）
rm -rf "${RES_DIR}/web"
cp -a "desktop/dist" "${RES_DIR}/web"

# 内置官方 onedir yt-dlp（无 Python 常驻进程，按需启动，约 0.28s 响应）
cp -a "pan/bin/yt-dlp" "${RES_DIR}/yt-dlp"
chmod +x "${RES_DIR}/yt-dlp/yt-dlp"

# 内置静态链接版 ffmpeg / ffprobe（完全脱离本机 Homebrew 与系统环境）
FF_SRC_DIR="pan/bin/ffmpeg"
if [ -x "ffmpeg/ffmpeg" ] && [ -x "ffmpeg/ffprobe" ]; then
  FF_SRC_DIR="ffmpeg"
fi
if [ ! -x "${FF_SRC_DIR}/ffmpeg" ] || [ ! -x "${FF_SRC_DIR}/ffprobe" ]; then
  echo "构建失败：缺少静态编译版 ffmpeg / ffprobe（${FF_SRC_DIR}）" >&2
  exit 1
fi
mkdir -p "${RES_DIR}/ffmpeg"
cp -a "${FF_SRC_DIR}/ffmpeg" "${FF_SRC_DIR}/ffprobe" "${RES_DIR}/ffmpeg/"
chmod +x "${RES_DIR}/ffmpeg/ffmpeg" "${RES_DIR}/ffmpeg/ffprobe"

# 内置轻量静态 QuickJS 运行时（YouTube EJS 签名解析零本机依赖）
if [ -x "pan/bin/qjs" ]; then
  cp -a "pan/bin/qjs" "${RES_DIR}/qjs"
  chmod +x "${RES_DIR}/qjs"
fi

# 校验整个 .app 内所有关键二进制完全不依赖 /opt/homebrew 或 /usr/local
for bin in \
  "${APP_BUNDLE}/Contents/MacOS/sift" \
  "${RES_DIR}/sift-engine" \
  "${RES_DIR}/yt-dlp/yt-dlp" \
  "${RES_DIR}/ffmpeg/ffmpeg" \
  "${RES_DIR}/ffmpeg/ffprobe" \
  "${RES_DIR}/qjs"; do
  if [ -f "$bin" ] && otool -L "$bin" | grep -qE '/opt/homebrew|/usr/local|/opt/local'; then
    echo "构建失败：检测到本机外部动态库依赖：$bin" >&2
    otool -L "$bin" | grep -E '/opt/homebrew|/usr/local|/opt/local' >&2
    exit 1
  fi
done

# 清除扩展属性、逐个对内置可执行工具签名并深度签名整个 .app（Apple Silicon 必须）
xattr -cr "$APP_BUNDLE" 2>/dev/null || true
for nested in \
  "${RES_DIR}/ffmpeg/ffmpeg" \
  "${RES_DIR}/ffmpeg/ffprobe" \
  "${RES_DIR}/qjs" \
  "${RES_DIR}/yt-dlp/yt-dlp" \
  "${RES_DIR}/sift-engine"; do
  [ -f "$nested" ] && codesign --force --sign - "$nested"
done
codesign --force --deep --sign - "$APP_BUNDLE"
codesign --verify --deep --strict "$APP_BUNDLE"

echo "=== 4/4 生成 DMG 安装镜像 ==="
mkdir -p dist/installer
DMG_STAGE="$(mktemp -d)"
trap 'rm -rf "$DMG_STAGE"' EXIT
cp -a "$APP_BUNDLE" "$DMG_STAGE/"
ln -s /Applications "$DMG_STAGE/Applications"

DMG_OUT="dist/installer/Sift-${VER}-macos-${ARCH}.dmg"
rm -f "$DMG_OUT"
hdiutil create -volname "Sift" -srcfolder "$DMG_STAGE" -ov -format UDZO "$DMG_OUT"

echo ""
echo "Sift macOS (${ARCH}) 打包完成（纯 Go 1.25 单引擎 · 内置 yt-dlp + FFmpeg + QuickJS · 完全脱离本机环境）："
echo "  App: ${APP_BUNDLE}"
echo "  DMG: ${DMG_OUT}"
