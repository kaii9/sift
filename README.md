<p align="center">
  <img src="desktop/public/sift-icon.png" width="76" height="76" alt="Sift">
</p>

<h1 align="center">Sift · 析流</h1>

<p align="center">
  把视频、图文、网盘分享和文件直链放进同一个下载队列。<br>
  在电脑上整理素材，也可以用手机把任务发给家里的电脑或 NAS。
</p>

<p align="center">
  <a href="https://github.com/kaii9/sift/releases/latest"><strong>下载最新版</strong></a> ·
  <a href="#安装桌面版">选择安装包</a> ·
  <a href="#第一次下载">使用指南</a> ·
  <a href="#用手机遥控">手机访问</a> ·
  <a href="docs/headless.md">NAS 部署</a> ·
  <a href="#从源码构建">源码构建</a>
</p>

https://github.com/user-attachments/assets/9b6254db-7f63-4d9d-be8b-6a5055ad6739

**45 秒中英双语演示，含配乐与音效** · Chinese and English demo with music and sound effects

[下载原片 / Download MP4（1080p，9.86 MB）](https://github.com/kaii9/sift/raw/refs/heads/main/docs/media/sift.mp4) · [仓库内文件](docs/media/sift.mp4)

演示中的任务和速度为模拟数据，实际可用的画质、字幕和速度取决于内容来源、账号权限与网络条件。片中的 AI 操作需要另行配置命令行工具和 AI 客户端。

## 安装桌面版

打开 [GitHub Releases](https://github.com/kaii9/sift/releases/latest)，展开 **Assets**，按系统和处理器选择。发布包已包含下载引擎、yt-dlp、FFmpeg、FFprobe 和 QuickJS，日常使用无需安装开发环境。

| 系统 | 选择的文件名结尾 | 安装方式 |
| --- | --- | --- |
| macOS · Apple 芯片 | `macos-arm64.dmg` | 打开磁盘映像，把 `Sift.app` 拖到「应用程序」 |
| macOS · Intel | `macos-x86_64.dmg` | 同上 |
| Windows · Intel / AMD | `windows-x64-setup.exe` 或 `windows-x64.zip` | 运行安装程序，或完整解压便携包后打开 `Sift.exe` |
| Windows · ARM | `windows-arm64-setup.exe` 或 `windows-arm64.zip` | 同上 |
| Linux 桌面 | `linux-x86_64` 或 `linux-arm64`，选 `.deb` 或 `.AppImage` | Debian / Ubuntu 可安装 deb，AppImage 添加执行权限后运行 |
| Linux 服务器 / NAS / 树莓派 | `linux-amd64-headless.tar.gz` 或 `linux-arm64-headless.tar.gz` | 按 [无头部署指南](docs/headless.md) 启动，用浏览器访问 |

<details>
<summary>如何确认架构、校验文件和完成首次启动</summary>

- **macOS** 在「关于本机」查看芯片。**Windows** 在「设置 → 系统 → 系统信息」查看系统类型。**Linux** 运行 `uname -m`，`x86_64` 对应桌面版 `x86_64` 和无头版 `amd64`，`aarch64` 对应 `arm64`。
- 从同一版本下载 `SHA256SUMS.txt`。在下载目录执行下方对应命令，将结果与清单中**同名文件**的 SHA-256 逐位比对。如果不一致，请重新下载。
- macOS 和 Windows 可能提示开发者未经验证。请先确认发布来源、文件校验值与系统提示。便携版请保留解压后的完整目录，单独移动 `Sift.exe` 会丢失引擎和工具。

```bash
# macOS
shasum -a 256 Sift-*.dmg
# Linux，在只存放所选安装包与清单的目录中运行
sha256sum --check --ignore-missing SHA256SUMS.txt
```

```powershell
# Windows PowerShell
Get-ChildItem -File -Path .\Sift-*.exe, .\Sift-*.zip | Get-FileHash -Algorithm SHA256
```

Linux 桌面版按下载的文件类型选择一组命令，当前目录只保留一个对应安装包。

```bash
# Debian / Ubuntu
sudo apt install ./Sift-*-linux-*.deb

# AppImage
chmod +x Sift-*-linux-*.AppImage
./Sift-*-linux-*.AppImage
```

</details>

## 第一次下载

1. **选好位置。** 打开右上角「偏好设置 → 下载与媒体」，确认「默认保存目录」。首次使用默认为用户主目录下的 `Downloads/链接解析下载器`。
2. **粘贴链接。** 在「解析」页的空输入框粘贴一条视频页面链接，默认会自动解析。如果关闭了自动解析，按 `Enter` 开始。多条链接可用 `Shift + Enter` 换行，也可以直接粘贴一段分享文案批量解析。
3. **选择内容。** 视频在结果卡片上选清晰度，按需开启「字幕」或「弹幕」，点击「下载」。网盘分享先展开文件树，勾选需要的文件。如果提示登录，从「账号中心」连接对应平台后重新解析。
4. **查看结果。** 在「下载 → 未完成」查看进度、暂停或重试。完成后切到「已下载」打开文件所在目录，也可以在「资料库」按标题、来源或字幕台词找回内容。

**无需登录即可试用。** 复制下面这条链接，粘贴到「解析」页，就能用 Sift 保存上面的演示视频。文件直链会直接进入下载队列，跳过画质选择。

```text
https://raw.githubusercontent.com/kaii9/sift/main/docs/media/sift.mp4
```

### 常用操作

| 想做什么 | 怎么操作 |
| --- | --- |
| 只保存带字幕的 30 秒 | 在「解析」页开启「字幕」，点击视频卡片的剪刀，输入 `0:30` 和 `1:00`，选择「开始截取下载」。有可用字幕时，片段字幕会按新起点校时 |
| 精确控制剪辑起点 | 勾选「帧级精确剪裁」会重新编码。取消勾选可无损直切，起点可能移到附近的关键帧 |
| 从文档批量下载 | 点击「导入文本」或拖入 `.txt`、`.md`、`.csv`、`.urls`、`.list`，解析后勾选条目，点击「下载所选」 |
| 归档图文 | 粘贴图文帖链接，保存图片和 Markdown 正文。网页长截图还需要可用的浏览器环境 |
| 切换剪辑或追番设置 | 在「偏好设置 → 下载与媒体 → 一键场景预设」选择「剪辑素材模式」或「B站追番弹幕模式」。后者会额外保留无弹幕原片 |
| 控制带宽 | 在「下载与媒体」设置同时下载数和全局下载限速。网盘、直链和原生视频流可即时调整，yt-dlp 在新任务中应用限速 |
| 边浏览边下载 | 切换到小窗模式并开启窗口置顶，复制链接后即可查看解析结果和下载进度 |
| 将文件同步到 Google Drive | 从「账号中心」连接自己的 Google Drive，再在「下载与媒体」中开启「下载完成后自动上传至 Google Drive」 |
| 清理历史 | 选「删除记录」可保留本地文件。选择「删除文件」还会移除本地文件 |

### 支持的来源

- **视频与图文** · B 站、YouTube、小红书、抖音、快手、微博、X、Instagram、TikTok、Reddit 等。根据来源可选择音轨、抓取字幕、保存封面或导出评论。
- **网盘与文件** · 百度网盘、夸克网盘、123 云盘、MEGA、HTTP(S) 直链和 GitHub Release 附件。支持的来源可分段下载和断点续传。
- **BT 与 Telegram** · 粘贴 `magnet:`、拖入 `.torrent` 后选择文件，或在「账号中心」登录 Telegram，保存自己有权访问的频道和群组媒体。

## 用手机遥控

1. 保持电脑上的 Sift 运行。打开「偏好设置 → 网络与手机访问」，在「手机远程网页访问」选择连接方式，开启开关。
2. **在家里**，手机和电脑连到同一可信 Wi-Fi，选择「家庭局域网」。**在外面**，两台设备加入同一个 Tailscale 私网，选择「Tailscale 私有内网」。只在本机使用时选择「仅本机」。
3. 用手机扫描配对二维码，或打开界面显示的地址并输入访问令牌。浏览器支持时，可把页面添加到主屏幕。
4. 在手机上粘贴链接、选择画质并提交。**文件保存在运行 Sift 的电脑上**，手机可以查看队列和预览支持的媒体。

配对二维码、链接和令牌都能授予访问权限，请勿公开分享。需要撤销配对时点击「重置令牌」。Cloudflare 临时隧道会创建公网入口，用完后关闭。

<details>
<summary>通过飞书或 Telegram 机器人发送链接</summary>

在桌面端「偏好设置 → 机器人遥控」选择平台，面板内有对应的配置指引。

- **飞书 / Lark** 创建带机器人能力的自建应用，配置长连接、接收消息和卡片交互事件，发布后填写 App ID 和 App Secret。
- **Telegram** 向 `@BotFather` 发送 `/newbot` 创建机器人，将 Bot Token 填入配置。此处用于遥控下载，与「账号中心」里的 Telegram 媒体登录分开配置。

保存并开启机器人，给它发送 `/whoami`，核对自己的用户 ID 后加入白名单，再发送链接测试。机器人设置只能在桌面端修改。

</details>

## 在 NAS 或服务器上运行

Linux 无头版把引擎和 Web 界面放在同一台主机上。下载对应的 `headless.tar.gz` 并校验后，在只包含这一份压缩包的目录里运行以下 Bash 命令。示例用 OpenSSL 生成临时令牌，适合首次试用。

```bash
tar -xzf Sift-*-linux-*-headless.tar.gz &&
cd Sift-*-linux-*-headless &&
token=$(openssl rand -hex 32) &&
printf '本次访问令牌 %s\n' "$token" &&
SIFT_WEB_TOKEN="$token" ./start.sh -http 127.0.0.1:8787 -data "$HOME/.local/share/sift"
```

在主机浏览器打开 `http://127.0.0.1:8787`，粘贴上面打印的令牌。远程使用时，在自己的电脑上运行 `ssh -N -L 18787:127.0.0.1:8787 用户名@服务器地址`，保持连接并打开 `http://127.0.0.1:18787`。按 `Ctrl + C` 可停止前台进程。

**[完整部署指南](docs/headless.md)** 包含自动选择架构、校验发布包、固定令牌、指定下载盘、systemd 用户服务、升级回退和连接排查。

## 常见问题

**为什么解析不到高画质或字幕？**

先在原站确认资源可用，再通过「账号中心」登录有相应权限的账号并重新解析。平台未提供字幕时，开启「字幕」也不会自动生成字幕。

**手机打不开页面怎么办？**

检查主机是否休眠、访问开关是否开启，以及手机能否连到所选网络。手机上的 `127.0.0.1` 指向手机自身，请使用桌面端显示的地址。使用 Tailscale 时先确认两端都已连接。

**升级时要备份什么？**

退出 Sift，分别备份下载目录和完整数据目录。后者包含设置、任务、历史记录和本机凭据，请妥善保管。无头版指定了 `-data` 时以该目录为准。

| 桌面系统 | 默认数据目录 |
| --- | --- |
| macOS | `~/Library/Application Support/VideoDownloader` |
| Windows | `%APPDATA%\VideoDownloader` |
| Linux | `$XDG_DATA_HOME/VideoDownloader` 或 `~/.local/share/VideoDownloader`，旧安装可能沿用 `~/VideoDownloader` |

**如何反馈问题？**

在 [Issues](https://github.com/kaii9/sift/issues) 提供系统、处理器、Sift 版本、复现步骤和错误信息。请先遮盖 Cookie、令牌、二维码、私人链接和账号信息。

## 从源码构建

[桌面端与 Web 界面](desktop/) 使用 Tauri 2、React 19 和 TypeScript。[Go 引擎](pan/cmd/sift-engine/) 负责解析、任务队列、SQLite 资料库和远程访问。安装 Go 1.25+、Node.js 22 和 npm。构建桌面版还需要 Rust stable 和系统构建工具。第一次打包会联网获取依赖和内置工具。

```bash
git clone https://github.com/kaii9/sift.git
cd sift
```

在目标系统的仓库根目录运行对应命令。安装包输出到 `dist/installer/`。

| 目标 | 命令 | 说明 |
| --- | --- | --- |
| macOS 开发 | `./scripts/run_mac.sh` | 需要 Xcode 命令行工具，启动 Tauri 热重载 |
| macOS 打包 | `./scripts/build_mac.sh` | 默认使用本机架构，可选 `--arch arm64` 或 `--arch x86_64` |
| Windows 打包 | `.\scripts\build_win.ps1 -Arch x64` | 使用 PowerShell 和 MSVC C++ 构建工具，ARM 设备可选 `-Arch arm64` |
| Linux 桌面及无头版 | `./scripts/build_linux.sh --mode all --arch x86_64` | ARM 设备可选 `--arch arm64`。GTK 和 WebKitGTK 等依赖见 [Linux 构建步骤](.github/workflows/release.yml) |
| Linux 仅无头版 | `./scripts/build_linux.sh --mode headless --arch amd64` | 也支持 `arm64`，无需 Rust、GTK 或 WebKitGTK |

<details>
<summary>引擎实现、本地检查与发布</summary>

解析成功后，引擎短时缓存脱敏的 yt-dlp 信息，3 分钟内开始下载可复用结果。若链接失效则回退到原地址重新解析。支持 HTTP Range 的较大原生视频流可分段传输，图文归档和视频后处理也能并行执行。模块说明见 [Go 引擎文档](pan/README.md)。

在仓库根目录执行以下检查。

```bash
(cd pan && go test -tags nowebtorrent,purego_utp ./...)
(cd desktop && npm ci && npm run build)
(cd desktop/src-tauri && cargo check)
```

- [持续集成](.github/workflows/ci.yml) 在 macOS、Windows 和 Linux 检查代码和构建。[发布流程](.github/workflows/release.yml) 由 `v*` 标签或手动操作触发，生成各平台产物与 `SHA256SUMS.txt`。
- [更新检查](pan/internal/sift/update.go) 默认使用 `kaii9/sift`。自行分发时可通过 `SIFT_UPDATE_REPO=owner/repo` 指定仓库。
- Telegram 用户可以在账号中心填写自己的 API ID 和 API Hash。内置配置见 [Telegram 构建说明](pan/internal/provider/telegram/builtin/README.md)。

</details>

## 开源协议与致谢

Sift 采用 [GNU GPL v3.0](LICENSE)。请只下载和保存你有权使用的内容。

感谢 [yt-dlp](https://github.com/yt-dlp/yt-dlp)、[FFmpeg](https://ffmpeg.org/)、[QuickJS-NG](https://github.com/quickjs-ng/quickjs) 和 [Tauri](https://v2.tauri.app/)。FFmpeg 构建来源包括 [Martin Riedl](https://ffmpeg.martin-riedl.de/)、[ffmpeg-ffprobe-static](https://github.com/descriptinc/ffmpeg-ffprobe-static) 和 [FFmpeg-Builds](https://github.com/yt-dlp/FFmpeg-Builds)。
