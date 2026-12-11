# Sift 统一后台引擎 (`sift-engine`)

本目录为 Sift（析流）的纯 Go 1.25（`CGO_ENABLED=0`）统一后台引擎，以 NDJSON（stdin/stdout）协议与 Tauri 2 桌面宿主通信，整合了视频/图文解析队列与网盘/BT/Telegram/直链多连接下载核心。

## 模块结构

- `cmd/sift-engine/`：统一引擎入口，处理 NDJSON RPC 与事件推送。
- `internal/sift/`：媒体与图文原生解析（抖音、快手、小红书、TikTok 图文、X、微博、Instagram、Reddit 等）、`yt-dlp`/`ffmpeg`/`qjs` 调度、Markdown + Chrome CDP 网页截图导出、B站收藏夹/UP主/弹幕、评论导出、SQLite 资料库、AES-256-GCM / DPAPI 凭据加密与官方版本更新检查。
- `internal/core/`、`internal/engine/`、`internal/queue/`、`internal/share/`：网盘/BT/Telegram/HTTP 直链多连接分片下载、断点续传与完整性校验。
- `internal/provider/`：百度网盘、夸克网盘、123云盘、Mega、BitTorrent、Telegram 与普通 HTTP 直链提供方。

## 编译与测试

```bash
cd pan
gofmt -l .
go vet -tags nowebtorrent,purego_utp ./...
go test -race -tags nowebtorrent,purego_utp ./...
CGO_ENABLED=0 go build -tags nowebtorrent,purego_utp -trimpath -ldflags "-s -w" -o bin/sift-engine ./cmd/sift-engine
```
