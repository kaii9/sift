# 在 Linux 上部署 Sift

[返回项目首页](../README.md) · [下载发布包](https://github.com/kaii9/sift/releases/latest) · [运行检查](#检查与排错)

适用于没有桌面环境的 Linux 主机、NAS 和运行 64 位系统的树莓派。服务端负责下载和存储，浏览器负责提交任务、查看进度和预览文件。只想从手机操作现有电脑时，直接开启[桌面版手机访问](../README.md#用手机遥控)即可。

下文用普通用户运行单个实例。命令使用 Bash，下载和校验需要 `curl`、`tar`、`gzip`、`sha256sum` 和 `openssl`。所有路径都相对于这个运行用户的主目录。

| 用途 | 本文使用的路径 |
| --- | --- |
| 程序和 Web 界面 | `~/.local/opt/sift/current/`，指向解压后的版本目录 |
| Web 登录令牌 | `~/.config/sift/web.env` |
| 设置、账号和任务记录 | `~/.local/share/sift/`，由 `-data` 指定 |
| 下载的文件 | 默认 `~/Downloads/链接解析下载器/`，可换成 NAS 挂载目录 |

## 下载与校验

下面以 [v2.8.0](https://github.com/kaii9/sift/releases/tag/v2.8.0) 为例。脚本按处理器选择无头包，校验通过后才解压。要换版本，请使用发布页上的版本号，去掉开头的 `v`。升级已有服务时请先看[升级与回退](#升级与回退)。

```bash
(
  set -eu
  version=2.8.0
  case "$(uname -m)" in
    x86_64|amd64) arch=amd64 ;;
    aarch64|arm64) arch=arm64 ;;
    *) echo "请使用 x86_64 或 ARM64 Linux" >&2; exit 1 ;;
  esac

  name="Sift-$version-linux-$arch-headless"
  base="https://github.com/kaii9/sift/releases/download/v$version"
  mkdir -p "$HOME/.local/opt/sift"
  cd "$HOME/.local/opt/sift"
  curl -fL --retry 3 "$base/$name.tar.gz" -o "$name.tar.gz"
  curl -fL --retry 3 "$base/SHA256SUMS.txt" -o "SHA256SUMS-$version.txt"
  grep -F "  $name.tar.gz" "SHA256SUMS-$version.txt" | sha256sum -c -
  tar -xzf "$name.tar.gz"
  test -x "$name/start.sh" && test -f "$name/web/index.html" || exit 1
  ln -sfn "$name" current
)
```

手动安装时也可以在电脑上下载并校验，上传到服务器后解压到 `~/.local/opt/sift/`，将 `current` 指向包含 `start.sh` 的目录。保持 `web/`、`yt-dlp/`、`ffmpeg/`、`qjs` 和 `sift-engine` 的相对位置。

## 设置访问令牌和下载目录

先生成一个固定的随机令牌。下面的命令会保留已有的非空令牌文件。只在自己的终端查看令牌，复制等号右侧的值用于浏览器登录。

```bash
(
  set -eu
  umask 077
  mkdir -p "$HOME/.config/sift" "$HOME/.local/share/sift"
  file="$HOME/.config/sift/web.env"
  if [ ! -s "$file" ]; then
    token=$(openssl rand -hex 32)
    printf 'SIFT_WEB_TOKEN=%s\n' "$token" > "$file"
  fi
  chmod 600 "$file"
)
cat "$HOME/.config/sift/web.env"
```

如果没有设置 `SIFT_WEB_TOKEN`，引擎会生成并加密保存令牌。**启动日志只打印地址**。第一次使用无头版时，建议先按上面的步骤指定令牌，以便登录和重启后继续访问。

**可选，指定 NAS 下载盘。** 先挂载存储卷，确认运行用户可以在目标目录写入。停止 Sift 后编辑 `~/.local/share/sift/config.json`。新安装可使用下面的最小配置，已有配置请只修改 `download_dir` 字段，保留其余内容。路径请填写主机上的绝对路径。

```json
{
  "download_dir": "/mnt/nas/Sift"
}
```

`-data` 只指定程序数据目录。远程网页无法调出服务器的文件夹选择器，修改下载位置需要在主机上操作。更改目录不会自动搬迁以前的文件。

## 前台启动与首次登录

```bash
(
  set -eu
  . "$HOME/.config/sift/web.env"
  export SIFT_WEB_TOKEN
  cd "$HOME/.local/opt/sift/current"
  ./start.sh -http 127.0.0.1:8787 -data "$HOME/.local/share/sift"
)
```

保持这个终端打开。另开一个服务器终端，确认引擎和网页均已启动。

```bash
curl -fsS http://127.0.0.1:8787/api/auth/status
curl -fsS http://127.0.0.1:8787/ -o /dev/null
```

第一条命令应返回包含 `"ok":true` 和版本号的 JSON，未登录时 `"authenticated":false` 属于正常结果。第二条命令成功时没有输出。

- **主机上有浏览器**，打开 `http://127.0.0.1:8787`。
- **从另一台电脑访问**，将下方用户名和服务器地址换成自己的，在电脑终端执行。保持 SSH 会话运行，打开 `http://127.0.0.1:18787`。这个示例无需在公网开放 8787 端口。

```bash
ssh -N -L 18787:127.0.0.1:8787 用户名@服务器地址
```

- **从手机访问**，可让主机和手机加入同一 Tailscale 私网。把启动命令中的 `127.0.0.1:8787` 改为主机实际的 Tailscale IPv4 地址和端口，在手机上打开对应地址。若使用下方 systemd 服务，也要同步修改 `ExecStart`。保留令牌验证。

在登录页粘贴访问令牌，点击「安全连接」。先用一个有权限保存的小文件测试，确认任务出现在「下载」页，文件落在预期目录。桌面专用的浏览器登录窗口、机器人配置和远程访问设置无法从网页操作。

## 使用 systemd 保持运行

适用于支持 `systemd --user` 的主机。先在前台终端按 `Ctrl + C` 停止进程，避免端口或数据目录冲突。用运行 Sift 的同一用户创建 `~/.config/systemd/user/sift.service`。若目录不存在，先运行 `mkdir -p ~/.config/systemd/user`。

```ini
[Unit]
Description=Sift headless download service

[Service]
Type=simple
WorkingDirectory=%h/.local/opt/sift/current
EnvironmentFile=%h/.config/sift/web.env
ExecStart=%h/.local/opt/sift/current/start.sh -http 127.0.0.1:8787 -data %h/.local/share/sift
Restart=on-failure
RestartSec=5
UMask=0077

[Install]
WantedBy=default.target
```

```bash
systemctl --user daemon-reload
systemctl --user enable --now sift.service
systemctl --user status sift.service --no-pager
journalctl --user -u sift.service -n 30 --no-pager
```

若需在未登录时也随系统启动，在主机策略允许的情况下执行 `loginctl enable-linger "$USER"`。不支持 systemd 的 NAS 可以在自带的任务管理器中运行上面的前台启动命令，并确保下载盘已挂载、运行用户和主目录一致。

## 升级与回退

1. 用 `readlink ~/.local/opt/sift/current` 记下当前版本。运行 `systemctl --user stop sift.service`，前台模式则按 `Ctrl + C`。
2. 备份完整的 `~/.local/share/sift/` 和 `~/.config/sift/web.env`，包括隐藏文件。下载目录需要单独备份。
3. 修改[下载与校验](#下载与校验)中的 `version` 并重新运行。脚本会更新 `current`，保留旧的程序目录。
4. 运行 `systemctl --user start sift.service`，检查状态接口中的版本、队列和下载目录。若改过服务定义，先运行 `systemctl --user daemon-reload`。
5. 如需回退，停止服务，在 `~/.local/opt/sift/` 下用 `ln -sfn 旧目录名 current` 重新指向旧版。若数据格式发生变化，请先保留当前数据，再恢复同版本备份，最后启动服务。

## 检查与排错

| 现象 | 检查方法 |
| --- | --- |
| `Exec format error` | 用 `uname -m` 核对系统和压缩包架构，确认使用 64 位 Linux |
| `address already in use` 或数据目录被占用 | 检查前台与 systemd 是否同时启动。每个实例使用独立端口和数据目录 |
| 登录失败 | 只粘贴 `web.env` 中等号右侧的值，确认启动时已加载该文件。更换令牌后重启服务并重新登录 |
| 能访问接口，但页面空白 | 确认 `current/web/index.html` 存在，并从 `start.sh` 启动。仅复制引擎二进制会缺少前端 |
| 服务器上正常，电脑打不开 | 检查 SSH 会话是否仍在运行。示例中服务器端口为 `8787`，电脑端口为 `18787` |
| 文件未写入 NAS | 检查挂载、磁盘空间、运行用户写权限和 `config.json` 的 `download_dir`，确认服务使用同一 `-data` 目录 |
| 需要临时停用或取消自启 | 临时停用执行 `systemctl --user stop sift.service`。取消自启并停用执行 `systemctl --user disable --now sift.service` |
