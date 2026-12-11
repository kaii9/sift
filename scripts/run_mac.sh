#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."

# Ensure modern Node & local Rust toolchain are on PATH if present
[ -d "/opt/homebrew/opt/node@25/bin" ] && export PATH="/opt/homebrew/opt/node@25/bin:$PATH"
[ -d "$HOME/.cargo/bin" ] && export PATH="$HOME/.cargo/bin:$PATH"
[ -d "$HOME/.local/rust/bin" ] && export PATH="$HOME/.local/rust/bin:$PATH"

if [ ! -x "pan/bin/sift-engine" ] || [ ! -x "pan/bin/yt-dlp/yt-dlp" ] || [ ! -x "pan/bin/ffmpeg/ffmpeg" ] || [ ! -x "pan/bin/ffmpeg/ffprobe" ] || [ ! -x "pan/bin/qjs" ]; then
  ./scripts/build_engine_mac.sh
fi

cd desktop
if [ ! -d "node_modules" ]; then
  npm install
fi

exec npx tauri dev "$@"
