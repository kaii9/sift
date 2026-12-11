# Sift · 析流

跨平台（macOS Apple Silicon / Windows）极简全能链接解析与下载桌面端 —— **Tauri 2 + React 19 / TypeScript** 晴川日夜界面 + **纯 Go 1.25 统一单引擎 (`sift-engine`)** + 内置静态 **FFmpeg / FFprobe / QuickJS / yt-dlp**，**零 Python 常驻进程、完全脱离本机环境独立运行**。

## 核心能力

- **主流平台视频与图文全覆盖**
  - **视频 / 直播录像**：B站（含 UP 主主页 / 收藏夹 / 合集 / 4K / 杜比 / 弹幕 / 字幕）、YouTube、X (Twitter)、TikTok、抖音、快手、小红书、Instagram、微博、Reddit、Vimeo、Twitch、Facebook 等上千站点。
  - **图文帖子归档（默认 Markdown + 网页截图）**：支持小红书、抖音、快手、TikTok Photo Mode、X、微博、Instagram、Reddit 等图文/多图贴，自动保存原尺寸原图、Live Photo 实况视频、完整正文 Markdown 与原网页长图截图。
- **网盘直链 / BT / Telegram / 普通 HTTP 直链**
  - **网盘分享**：百度网盘、夸克网盘、123云盘、Mega 文件树预览、搜索勾选与多连接断点续传。
  - **BT / 磁力**：支持 `magnet:` 磁力链接与 `.torrent` 拖入挑文件下载，完成后自动做哈希校验且不后台做种。
  - **Telegram**：公开/私有频道与群组按文件类型批量高速下载。
  - **普通 HTTP 文件直链**：自动识别常见文件后缀、GitHub Release 及无后缀二进制下载流（`Content-Disposition` 探测），接入 Go 多分片高速队列。
- **清爽的文件归档与任务管理**
  - **独立打包文件夹**：每次下载按 `[<来源>-<类型>] <内容名称>/` 归档，封面、字幕、弹幕、图文资源不再散落。
  - **队列分离与防误删**：下载页拆分「未完成 / 已下载」队列，提供「删除记录（保留本地文件）」与「删除文件（记录与文件一并删除）」双操作；软件外手动移动/删除的文件自动标记为「文件被移动」并保留历史。
  - **资料库多维检索**：按「视频与图文 / 网盘 / BT·TG / 解析历史」与具体来源网站细分筛选，支持防盗链封面缓存与关键词搜索。
- **进阶工具与效率体验**：
  - **小窗模式 & 窗口置顶**：一键切换紧凑浮窗并置顶于最顶层，边逛网页边复制解析；再次点击无缝还原原有窗口位置与大小。
  - **批量导入与智能提取**：支持一次粘贴多条链接或混排段落文本（自动剔除中英文标点、识别无协议头短链），支持选择/拖拽 `.txt / .md / .csv / .urls / .list` 文本文件批量提取，并提供一键「全部下载」。
  - **中英双语切换**：内置完整中文 / English 界面，在「设置 → 外观与通用」随时切换并持久化。
  - **更多专业工具**：B站弹幕内置 FFmpeg 硬件加速硬烧录压制、视频时间片段剪裁、B站/YouTube 评论导出（HTML/CSV）、Chrome CDP 站内登录与网页媒体嗅探、Google Drive 自动上传、动态并发调度、系统完成通知、浅色/深色/OLED 主题与字体无级缩放（85%–130%）。

## 架构概览

| 层级 | 技术栈 | 职责 |
| --- | --- | --- |
| 桌面宿主与前端 | Tauri 2 (Rust) + React 19 + TypeScript + Tailwind CSS v4 + Framer Motion | `desktop/` — 晴川日夜界面、系统托盘、全局快捷键与原生窗口生命周期 |
| 统一后台引擎 | Go 1.25 (`pan/cmd/sift-engine`, `CGO_ENABLED=0`) | 视频/图文原生解析、队列与分片下载、SQLite 资料库、网盘/BT/Telegram、CDP 登录嗅探与网页截图 |
| 内置独立工具链 | 官方 onedir `yt-dlp` + 静态 `ffmpeg`/`ffprobe` + 轻量静态 `qjs` (QuickJS) | 随应用一并打入 `Sift.app` / 便携包，仅按需短暂调用，完全不依赖本机 Homebrew / Python / Node / FFmpeg |

用户配置、历史数据库与加密凭据统一保存于系统应用数据目录，版本升级不丢失：
- **macOS**：`~/Library/Application Support/VideoDownloader`（本机独立密钥 `.master.key` 0600 + AES-256-GCM 加密，无钥匙串弹窗）
- **Windows**：`%APPDATA%\VideoDownloader`（Windows DPAPI 加密）

## 本地开发与构建

### 环境依赖
- **Go 1.25+**
- **Node.js 22+**
- **Rust（stable）**

### macOS（Apple Silicon / arm64）

```bash
# 开发模式（热重载）
./scripts/run_mac.sh

# 单独编译 Go 引擎并拉取内置 yt-dlp / 静态 ffmpeg+ffprobe / QuickJS
./scripts/build_engine_mac.sh

# 一键打包自包含签名版 dist/Sift.app 与 dist/installer/Sift-<ver>-macos-arm64.dmg
./scripts/build_mac.sh
```

> `./scripts/build_mac.sh` 会自动审计 `.app` 内所有二进制确保零 `/opt/homebrew` / `/usr/local` 动态库依赖，并对内置工具与主应用执行深度签名验证。

### Windows（x64）

```powershell
# 一键编译 sift-engine.exe、拉取独立版 yt-dlp / ffmpeg+ffprobe / qjs 并构建 Tauri 2 安装包与便携目录
.\scripts\build_win.ps1
```

## 目录结构

```text
├── .github/workflows/ci.yml   # macOS + Windows 双平台 CI（Go / Frontend / Rust）
├── desktop/                   # Tauri 2 (Rust) + React 19 / TypeScript 桌面端
├── pan/                       # Go 1.25 统一后台引擎 (sift-engine) 及核心模块
├── scripts/                   # macOS / Windows 自动化构建与签名脚本
├── LICENSE                    # GNU General Public License v3.0
└── README.md
```

## 发布前配置项（可选）

1. **官方版本更新检查**：已在 [pan/internal/sift/update.go](pan/internal/sift/update.go) 默认配置官方仓库 `kaii9/sift`（也可通过环境变量 `SIFT_UPDATE_REPO="owner/repo"` 覆盖），支持在「设置 → 关于与更新」中自动检测 GitHub Releases 新版安装包。
2. **Telegram 内置 API 凭据**：默认引导用户在账号中心填写自己的 `api_id` / `api_hash`；如需打包内置，请参考 [pan/internal/provider/telegram/builtin/README.md](pan/internal/provider/telegram/builtin/README.md)。
3. **macOS 公证签名**：本地构建默认使用 Ad-hoc 签名（`codesign --sign -`）；对外公开分发给其他 macOS 用户时，建议使用 Apple Developer ID 证书签名并执行 `notarytool` 公证，避免 Gatekeeper 拦截。

## 开源协议与致谢

本项目基于 **GNU General Public License v3.0**（详见 [LICENSE](LICENSE)）发布。

- 打包内置或依赖的优秀开源组件：[yt-dlp](https://github.com/yt-dlp/yt-dlp)、[FFmpeg](https://ffmpeg.org/)（macOS 静态构建来自 [Martin Riedl](https://ffmpeg.martin-riedl.de/)，Windows 来自 [yt-dlp/FFmpeg-Builds](https://github.com/yt-dlp/FFmpeg-Builds)）、[quickjs-ng](https://github.com/quickjs-ng/quickjs)、[Tauri](https://v2.tauri.app/)。
