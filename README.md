# Sift · 析流

跨平台（**macOS** `arm64` / `x86_64` · **Windows** `x64` / `arm64` · **Linux** 桌面版 & 无头服务端版）极简全能链接解析与下载工具 —— **Tauri 2 + React 19 / TypeScript** 晴川日夜界面 + **纯 Go 1.25 统一单引擎 (`sift-engine`)** + 内置静态 **FFmpeg / FFprobe / QuickJS / yt-dlp**，**零 Python 常驻进程、完全脱离本机环境独立运行**，同时内置手机端 PWA 远程访问与飞书 / Telegram 机器人遥控。

## 核心能力

- **稳健高速下载引擎（v2.8.0 性能优化）**
  - **短时复用解析结果秒启下载**：解析成功后在内存短时缓存脱敏后的 yt-dlp 信息 JSON（3 分钟自动过期与退出清理，彻底剥离明文 Cookie），3 分钟内点击下载直接 `--load-info-json` 免二次网页解析；遇到链接失效 / 403 / 410、片段剪裁异常或重启恢复任务时自动无缝回退原链接重新解析。
  - **常规下载提速与原生流多连接加速**：常规 yt-dlp 下载默认启用 `--http-chunk-size 10M`（规避 YouTube 单连接节流）及 `--retries 5 --fragment-retries 5`；小红书 / 抖音 / 快手 / X / 微博等原生直链视频在支持 `Accept-Ranges: bytes` 且体积超过 `8 MB` 时自动启用多连接分段下载与断点续传，小文件与不支持 Range 的流使用 `256 KB` 缓冲单流下载。
  - **后处理全并发 & HTTP 连接池复用**：图文任务 6 并发下载原图并与 Chrome 网页长图截图并行执行；视频主轨合并后外挂字幕抓取与 B站弹幕 XML 转换并发执行；全站按代理共享复用 HTTP/2 连接池减少重复 TLS 握手。
  - **统一全局下载限速**：在「设置 → 下载与媒体」提供一键限速预设（不限速 / 2 / 5 / 10 / 20 MB/s）与自定义 MB/s 输入，网盘、直链与原生视频流即时热生效，yt-dlp 任务自动透传 `--limit-rate`。
- **主流平台视频与图文全覆盖**
  - **视频 / 直播录像**：B站（含 UP 主主页 / 收藏夹 / 合集 / 4K / 杜比 / 弹幕 / 外挂与 AI 字幕）、YouTube（外挂字幕自动避开 429 限流）、X (Twitter)、TikTok、抖音、快手、小红书、Instagram、微博、Reddit、Vimeo、Twitch、Facebook 等上千站点；支持多音轨选择与原生流 / yt-dlp 双模式片段剪裁（帧级精确重编码 vs 无损直切，片段字幕自动时间轴对齐）。
  - **图文帖子归档（默认 Markdown + 网页截图）**：支持小红书、抖音、快手、TikTok Photo Mode、X、微博、Instagram、Reddit 等图文/多图贴，自动保存原尺寸原图、Live Photo 实况视频、完整正文 Markdown 与原网页长图截图。
- **网盘直链 / BT / Telegram / 普通 HTTP 直链**
  - **网盘分享**：百度网盘、夸克网盘、123云盘、Mega 文件树预览、搜索勾选与多连接断点续传。
  - **BT / 磁力**：支持 `magnet:` 磁力链接与 `.torrent` 拖入挑文件下载，完成后自动做哈希校验且不后台做种。
  - **Telegram**：公开/私有频道与群组按文件类型批量高速下载。
  - **普通 HTTP 文件直链**：自动识别常见文件后缀、GitHub Release 及无后缀二进制下载流（`Content-Disposition` 探测），接入 Go 多分片高速队列，并按扩展名准确归类视频/音频/图片与进行跨来源 SHA-256 重复文件提醒。
- **手机端 PWA 远程访问、机器人遥控与 Linux 无头部署**
  - **零 App 手机访问**：在「设置 → 网络与手机访问」一键开启远程 Web / PWA 界面，支持**仅本机**、**家庭局域网**、**Tailscale 私有内网**（可选同机 Tailscale 免密直连）以及内置 **Cloudflare Quick Tunnel 一键临时公网域名**，手机扫码即可添加到主屏幕并支持 iOS 快捷指令直达与在线视频预览。
  - **飞书 & Telegram 机器人遥控**：在「设置 → 机器人遥控」直接配置飞书（WebSocket 长连接，无需公网 IP）或 Telegram Bot（Long Polling + 内联画质按钮），随时给机器人发链接远程解析并触发下载，内置白名单鉴权与 AES-256-GCM 凭据加密。
  - **Linux 无头服务端版（NAS / VPS / 树莓派）**：提供 `linux-amd64-headless.tar.gz` 与 `linux-arm64-headless.tar.gz`，解压即含 `sift-engine`、`web/` 与全套静态工具链，一行 `./start.sh` 即可启动完整 Web/PWA 与机器人下载服务。
- **清爽的文件归档、检索与批量管理**
  - **独立打包文件夹**：每次下载按 `[<来源>-<类型>] <内容名称>/` 归档，封面、字幕、弹幕、图文资源不再散落；删除文件时自动清理仅剩 `.DS_Store` / `Thumbs.db` 等系统元数据的空目录。
  - **队列分离、多选与防误删**：下载页拆分「未完成 / 已下载」双队列，下载页与资料库全部分类均支持单选、Shift 连选、全选与批量操作；提供「删除记录（保留本地文件）」与「删除文件（记录与文件一并删除）」双操作；软件外手动移动/删除的文件自动标记为「文件被移动」并保留历史。
  - **资料库多维检索与字幕全文搜索**：按「视频与图文 / 网盘 / BT·TG / 解析历史」与具体来源网站细分筛选，支持防盗链封面缓存，并自动索引 `.srt / .vtt / .ass / .ssa / .lrc` 字幕文件，输入台词关键词即可精准定位到对应视频与时间码。
- **进阶工具与效率体验**
  - **小窗模式 & 窗口置顶**：一键切换紧凑浮窗并置顶于最顶层（展示封面、来源网站与实时进度），边逛网页边复制解析；再次点击无缝还原原有窗口位置与大小。
  - **批量导入与拼接链接智能提取**：支持一次粘贴多条链接、紧贴无空格拼接链接或混排段落文本（自动剔除中英文标点、识别无协议头短链），支持选择/拖拽 `.txt / .md / .csv / .urls / .list` 文本文件批量提取，并提供一键勾选批量下载。
  - **中英双语切换**：内置完整中文 / English 界面，在「设置 → 外观与通用」随时切换并持久化。
  - **更多专业工具**：B站弹幕内置 FFmpeg 硬件加速硬烧录压制、B站/YouTube 评论导出（HTML/CSV）、Chrome CDP 站内登录与网页媒体嗅探、Google Drive 自动上传、动态并发调度、系统完成通知与 Top-Layer 软件内通知、浅色/深色/OLED 主题与字体无级缩放（85%–130%）。

## 首次运行说明（无付费商业签名）

本项目开源免费分发，未购买 Apple / Microsoft 商业代码签名证书，首次启动时各系统可能会出现来源安全提示：

- **macOS（`arm64` Apple Silicon / `x86_64` Intel）**：
  - 将 `Sift.app` 拖入「应用程序」后，若提示「无法验证开发者」或「已损坏」，请在终端执行以下命令清除隔离属性后打开：
    ```bash
    xattr -cr /Applications/Sift.app
    ```
    也可在「访达」中右键 `Sift.app` → 点击「打开」完成首次放行。
- **Windows（`x64` / `arm64` 安装版与便携版）**：
  - 首次运行安装程序或便携版 `Sift.exe` 若弹出 Windows Defender SmartScreen 蓝屏拦截，请点击**「更多信息」→「仍要运行」**即可。
  - Windows ARM64 版原生编译 Go 引擎、Tauri 宿主与 FFmpeg；部分尚未发布 win-arm64 原生版的辅助工具（如 QuickJS）通过 Windows 11 Prism 自动兼容运行。
- **Linux 桌面版（`.AppImage` / `.deb`）**：
  - `.AppImage` 首次运行需赋予可执行权限：
    ```bash
    chmod +x Sift-*-linux-*.AppImage
    ./Sift-*-linux-*.AppImage
    ```
  - `.deb` 可通过 `sudo apt install ./Sift-*-linux-*.deb` 安装。
- **Linux 无头服务端版（`-headless.tar.gz`，适用于 NAS / VPS / 树莓派）**：
  ```bash
  tar -xzf Sift-*-linux-amd64-headless.tar.gz   # 树莓派 / ARM64 请使用 arm64 包
  cd Sift-*-linux-*-headless
  # 方式 1：默认监听 127.0.0.1:8787（配合 Tailscale / Cloudflare Tunnel / 反向代理）
  ./start.sh
  # 方式 2：指定固定访问令牌、监听地址与数据目录
  SIFT_WEB_TOKEN="your-strong-token" ./start.sh -http 0.0.0.0:8787 -data ~/.local/share/sift
  ```

> **平台账号提示**：B站 4K/杜比画质与外挂/AI 字幕、百度网盘 / 夸克网盘文件下载依赖平台登录态，请在右上角「账号中心」完成扫码或站内登录后使用。

## 架构概览

| 层级 | 技术栈 | 职责 |
| --- | --- | --- |
| 桌面宿主与前端 | Tauri 2 (Rust) + React 19 + TypeScript + Tailwind CSS v4 + Framer Motion | `desktop/` — 晴川日夜界面、系统托盘、全局快捷键、小窗切换与原生窗口生命周期 |
| 统一后台引擎 | Go 1.25 (`pan/cmd/sift-engine`, `CGO_ENABLED=0`) | 视频/图文原生解析、队列与分片下载、SQLite 资料库与字幕检索、网盘/BT/Telegram、远程 Web/SSE/PWA、Cloudflare 隧道、飞书/Telegram 机器人与 CDP 嗅探 |
| 内置独立工具链 | 官方 onedir `yt-dlp` + 静态 `ffmpeg`/`ffprobe` + 轻量静态 `qjs` (QuickJS) | 随应用一并打入各平台安装包 / 便携包 / 无头包，仅按需短暂调用，完全不依赖本机 Homebrew / Python / Node / FFmpeg |

用户配置、历史数据库与加密凭据统一保存于系统应用数据目录，版本升级不丢失：
- **macOS**：`~/Library/Application Support/VideoDownloader`（本机独立密钥 `.master.key` 0600 + AES-256-GCM 加密，无钥匙串弹窗）
- **Windows**：`%APPDATA%\VideoDownloader`（Windows DPAPI 加密）
- **Linux**：`~/.local/share/VideoDownloader`（AES-256-GCM 本地加密）

## 本地开发与构建

### 环境依赖
- **Go 1.25+**
- **Node.js 22+**
- **Rust（stable）**

### macOS（`arm64` & `x86_64`）

```bash
# 开发模式（热重载）
./scripts/run_mac.sh

# 一键打包自包含签名版 dist/Sift.app 与 dist/installer/Sift-<ver>-macos-<arch>.dmg
./scripts/build_mac.sh                 # 默认构建当前本机架构
./scripts/build_mac.sh --arch arm64    # 指定构建 Apple Silicon (arm64)
./scripts/build_mac.sh --arch x86_64   # 指定构建 Intel (x86_64)
```

> `./scripts/build_mac.sh` 会自动审计 `.app` 内所有二进制确保零 `/opt/homebrew` / `/usr/local` 动态库依赖、校验目标架构匹配，并对内置工具与主应用执行深度签名验证。

### Windows（`x64` & `arm64`）

```powershell
# 一键编译 sift-engine.exe、拉取独立版 yt-dlp / ffmpeg+ffprobe / qjs 并构建 NSIS 安装包与便携压缩包
.\scripts\build_win.ps1                # 默认当前主机架构
.\scripts\build_win.ps1 -Arch x64      # 输出 Sift-<ver>-windows-x64-setup.exe 与 .zip
.\scripts\build_win.ps1 -Arch arm64    # 输出 Sift-<ver>-windows-arm64-setup.exe 与 .zip
```

### Linux（`x86_64` & `arm64` 桌面版与无头版）

```bash
# 构建桌面版（.AppImage + .deb）与无头版（-headless.tar.gz）
./scripts/build_linux.sh --mode all --arch x86_64
./scripts/build_linux.sh --mode all --arch arm64

# 仅构建无头服务端版（无需 GTK / WebKit2GTK 依赖）
./scripts/build_linux.sh --mode headless --arch amd64
```

## 目录结构

```text
├── .github/workflows/ci.yml      # macOS + Windows 双平台 CI（Go / Frontend / Rust / Windows 实机安装包验收）
├── .github/workflows/release.yml # 全平台自动发布流水线（macOS / Windows / Linux 桌面与无头 + SHA256SUMS.txt）
├── desktop/                      # Tauri 2 (Rust) + React 19 / TypeScript 桌面端与 PWA 前端
├── pan/                          # Go 1.25 统一后台引擎 (sift-engine) 及核心模块
├── scripts/                      # macOS / Windows / Linux 自动化构建、签名与验收脚本
├── LICENSE                       # GNU General Public License v3.0
└── README.md
```

## 发布与自定义配置

1. **全平台自动发布**：推送 `v*` 标签（如 `git tag v2.8.0 && git push origin v2.8.0`）或在 GitHub Actions 手动触发 `Release` 工作流，即可自动并行构建 12 份全平台产物及 `SHA256SUMS.txt` 并发布至 GitHub Releases。
2. **官方版本更新检查**：已在 [pan/internal/sift/update.go](pan/internal/sift/update.go) 默认配置官方仓库 `kaii9/sift`（支持 macOS / Windows / Linux 双架构匹配，也可通过环境变量 `SIFT_UPDATE_REPO="owner/repo"` 覆盖）。
3. **Telegram 内置 API 凭据**：默认引导用户在账号中心填写自己的 `api_id` / `api_hash`；如需打包内置，请参考 [pan/internal/provider/telegram/builtin/README.md](pan/internal/provider/telegram/builtin/README.md)。

## 开源协议与致谢

本项目基于 **GNU General Public License v3.0**（详见 [LICENSE](LICENSE)）发布。

- 打包内置或依赖的优秀开源组件：[yt-dlp](https://github.com/yt-dlp/yt-dlp)、[FFmpeg](https://ffmpeg.org/)（macOS 静态构建来自 [Martin Riedl](https://ffmpeg.martin-riedl.de/) / [ffmpeg-ffprobe-static](https://github.com/descriptinc/ffmpeg-ffprobe-static)，Windows 与 Linux 来自 [yt-dlp/FFmpeg-Builds](https://github.com/yt-dlp/FFmpeg-Builds)）、[quickjs-ng](https://github.com/quickjs-ng/quickjs)、[Tauri](https://v2.tauri.app/)。
