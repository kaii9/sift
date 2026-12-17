param(
    [ValidateSet("", "x64", "arm64")]
    [string]$Arch = "",
    [switch]$PackageSmoke
)

$ErrorActionPreference = "Stop"
Set-Location (Split-Path -Parent $PSScriptRoot)

$hostArchRaw = [System.Runtime.InteropServices.RuntimeInformation]::OSArchitecture.ToString().ToLowerInvariant()
$hostArch = if ($hostArchRaw -eq "arm64") { "arm64" } else { "x64" }
if ([string]::IsNullOrWhiteSpace($Arch)) {
    $Arch = $hostArch
}

$verLine = Select-String -Path "pan\internal\sift\settings.go" -Pattern 'AppVersion\s*=\s*"([^"]+)"' | Select-Object -First 1
$ver = if ($verLine) { $verLine.Matches[0].Groups[1].Value } else { "2.7.0" }

if ($Arch -eq "arm64") {
    $goArch = "arm64"
    $rustTarget = "aarch64-pc-windows-msvc"
    $ffAsset = "ffmpeg-master-latest-winarm64-gpl.zip"
    $ytdlpAssets = @("yt-dlp_win_arm64.zip", "yt-dlp_win.zip")
    $qjsAssets = @("qjs-windows-aarch64.exe", "qjs-windows-x86_64.exe")
} else {
    $goArch = "amd64"
    $rustTarget = "x86_64-pc-windows-msvc"
    $ffAsset = "ffmpeg-master-latest-win64-gpl.zip"
    $ytdlpAssets = @("yt-dlp_win.zip")
    $qjsAssets = @("qjs-windows-x86_64.exe")
}

Write-Host "=== 1/4 编译统一 Go 1.25 引擎 (windows/$goArch) 并准备内置 yt-dlp / FFmpeg / QuickJS ==="
New-Item -ItemType Directory -Force -Path pan\bin, pan\bin\ffmpeg | Out-Null

# 若本机切换目标架构，清理旧架构缓存的内置工具避免混用
$archMarker = "pan\bin\.win-arch"
$prevArch = if (Test-Path $archMarker) { (Get-Content -Raw $archMarker).Trim() } else { "" }
if ($prevArch -ne $Arch) {
    Remove-Item -Recurse -Force -ErrorAction SilentlyContinue "pan\bin\yt-dlp", "pan\bin\ffmpeg\ffmpeg.exe", "pan\bin\ffmpeg\ffprobe.exe", "pan\bin\qjs.exe"
}

Push-Location pan
$env:GOOS = "windows"
$env:GOARCH = $goArch
$env:CGO_ENABLED = "0"
go build -tags nowebtorrent,purego_utp -trimpath -ldflags="-s -w" -o bin\sift-engine.exe .\cmd\sift-engine
if ($LASTEXITCODE -ne 0) { throw "Go 引擎编译失败" }
Pop-Location

if (-not (Test-Path "pan\bin\yt-dlp\yt-dlp.exe")) {
    $downloadedYt = $false
    foreach ($asset in $ytdlpAssets) {
        $uri = "https://github.com/yt-dlp/yt-dlp/releases/latest/download/$asset"
        $tmpZip = Join-Path $env:TEMP $asset
        try {
            Write-Host "正在下载官方独立版 $asset..."
            Invoke-WebRequest -Uri $uri -OutFile $tmpZip
            if (Test-Path "pan\bin\yt-dlp") { Remove-Item -Recurse -Force "pan\bin\yt-dlp" }
            Expand-Archive -Path $tmpZip -DestinationPath "pan\bin\yt-dlp" -Force
            Remove-Item -Force $tmpZip
            # 若压缩包内文件名带架构后缀（如 yt-dlp_arm64.exe），规范化为 yt-dlp.exe
            if (-not (Test-Path "pan\bin\yt-dlp\yt-dlp.exe")) {
                $altExe = Get-ChildItem -Path "pan\bin\yt-dlp" -Filter "yt-dlp*.exe" | Select-Object -First 1
                if ($altExe) {
                    Rename-Item -Path $altExe.FullName -NewName "yt-dlp.exe" -Force
                }
            }
            if ($Arch -eq "arm64" -and $asset -eq "yt-dlp_win.zip") {
                Write-Host "说明：未获取到原生 win-arm64 yt-dlp，已使用 yt-dlp_win.zip（Windows 11 ARM64 可通过 Prism 无缝运行）"
            }
            $downloadedYt = Test-Path "pan\bin\yt-dlp\yt-dlp.exe"
            if ($downloadedYt) { break }
        } catch {
            Write-Warning "下载 $asset 失败：$($_.Exception.Message)"
            Remove-Item -Force -ErrorAction SilentlyContinue $tmpZip
        }
    }
    if (-not $downloadedYt) { throw "无法下载并准备好 yt-dlp.exe" }
}

if (-not ((Test-Path "pan\bin\ffmpeg\ffmpeg.exe") -and (Test-Path "pan\bin\ffmpeg\ffprobe.exe"))) {
    if ($Arch -eq "x64" -and (Test-Path "ffmpeg\ffmpeg.exe") -and (Test-Path "ffmpeg\ffprobe.exe")) {
        Copy-Item "ffmpeg\ffmpeg.exe", "ffmpeg\ffprobe.exe" "pan\bin\ffmpeg\" -Force
    } else {
        Write-Host "正在下载静态编译版 Windows ($Arch) FFmpeg + FFprobe ($ffAsset)..."
        $tmpFF = Join-Path $env:TEMP "sift-$ffAsset"
        $tmpFFDir = Join-Path $env:TEMP "sift-ffmpeg-$Arch"
        Invoke-WebRequest -Uri "https://github.com/yt-dlp/FFmpeg-Builds/releases/download/latest/$ffAsset" -OutFile $tmpFF
        if (Test-Path $tmpFFDir) { Remove-Item -Recurse -Force $tmpFFDir }
        Expand-Archive -Path $tmpFF -DestinationPath $tmpFFDir -Force
        $ffBin = Get-ChildItem -Path $tmpFFDir -Recurse -Filter "ffmpeg.exe" | Select-Object -First 1
        $fpBin = Get-ChildItem -Path $tmpFFDir -Recurse -Filter "ffprobe.exe" | Select-Object -First 1
        if (-not $ffBin -or -not $fpBin) { throw "未在压缩包中找到 ffmpeg.exe / ffprobe.exe" }
        Copy-Item $ffBin.FullName "pan\bin\ffmpeg\ffmpeg.exe" -Force
        Copy-Item $fpBin.FullName "pan\bin\ffmpeg\ffprobe.exe" -Force
        Remove-Item -Recurse -Force $tmpFFDir, $tmpFF
    }
}

if (-not (Test-Path "pan\bin\qjs.exe")) {
    $downloadedQjs = $false
    foreach ($asset in $qjsAssets) {
        $uri = "https://github.com/quickjs-ng/quickjs/releases/latest/download/$asset"
        try {
            Write-Host "正在下载轻量静态 JS 运行时 $asset..."
            Invoke-WebRequest -Uri $uri -OutFile "pan\bin\qjs.exe"
            if ($Arch -eq "arm64" -and $asset -eq "qjs-windows-x86_64.exe") {
                Write-Host "说明：quickjs-ng 尚未发布 win-arm64 原生二进制，已回退至 qjs-windows-x86_64.exe（Windows 11 Prism 兼容运行）"
            }
            $downloadedQjs = $true
            break
        } catch {
            Write-Warning "下载 $asset 失败：$($_.Exception.Message)"
        }
    }
    if (-not $downloadedQjs) { throw "无法下载 QuickJS 运行时 qjs.exe" }
}
Set-Content -Path $archMarker -Value $Arch -NoNewline

Write-Host "=== 2/4 编译 React/TS 前端与 Tauri 2 Windows 宿主（$Arch / $rustTarget）==="
Push-Location desktop
npm ci
if ($LASTEXITCODE -ne 0) { throw "前端依赖安装失败" }
npm run build
if ($LASTEXITCODE -ne 0) { throw "前端生产构建失败" }
$tauriArgs = @("tauri", "build", "--bundles", "nsis", "--config", "src-tauri/tauri.nsis.conf.json")
$isCross = ($Arch -ne $hostArch)
if ($isCross) {
    rustup target add $rustTarget
    $tauriArgs += @("--target", $rustTarget)
}
if ($PackageSmoke) { $tauriArgs += @("--features", "package-smoke") }
npx @tauriArgs
if ($LASTEXITCODE -ne 0) { throw "NSIS 构建失败" }
Pop-Location

$targetReleaseDir = if ($isCross) {
    "desktop\src-tauri\target\$rustTarget\release"
} else {
    "desktop\src-tauri\target\release"
}

Write-Host "=== 3/4 组装便携目录 dist\Sift-win ==="
$outDir = "dist\Sift-win"
if (Test-Path $outDir) { Remove-Item -Recurse -Force $outDir }
New-Item -ItemType Directory -Force -Path $outDir, "$outDir\ffmpeg" | Out-Null
Copy-Item "$targetReleaseDir\sift.exe" "$outDir\Sift.exe"
Copy-Item "pan\bin\sift-engine.exe" "$outDir\sift-engine.exe"
Copy-Item -Recurse "pan\bin\yt-dlp" "$outDir\yt-dlp"
Copy-Item "pan\bin\ffmpeg\ffmpeg.exe", "pan\bin\ffmpeg\ffprobe.exe" "$outDir\ffmpeg\"
Copy-Item "pan\bin\qjs.exe" "$outDir\qjs.exe"
Copy-Item -Recurse "desktop\dist" "$outDir\web"

Write-Host "=== 4/4 输出规范命名安装包与便携压缩包 ==="
New-Item -ItemType Directory -Force -Path "dist\installer" | Out-Null
$nsisSetup = Get-ChildItem -Path "$targetReleaseDir\bundle\nsis" -Filter "*-setup.exe" | Select-Object -First 1
if (-not $nsisSetup) { throw "未在 $targetReleaseDir\bundle\nsis 找到 NSIS 安装包" }

$stdSetup = "dist\installer\Sift-$ver-windows-$Arch-setup.exe"
$stdZip = "dist\installer\Sift-$ver-windows-$Arch.zip"
Copy-Item -Path $nsisSetup.FullName -Destination $stdSetup -Force
if (Test-Path $stdZip) { Remove-Item -Force $stdZip }
Compress-Archive -Path "$outDir\*" -DestinationPath $stdZip -CompressionLevel Optimal

Write-Host ""
Write-Host "Windows ($Arch) 构建完成（纯 Go 1.25 单引擎 · 内置 yt-dlp + FFmpeg + QuickJS · 完全脱离本机环境）："
Write-Host "  Portable Dir: $outDir"
Write-Host "  Installer   : $stdSetup"
Write-Host "  Portable Zip: $stdZip"
