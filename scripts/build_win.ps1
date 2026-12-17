param([switch]$PackageSmoke)

$ErrorActionPreference = "Stop"
Set-Location (Split-Path -Parent $PSScriptRoot)

Write-Host "=== 1/3 编译统一 Go 1.25 引擎 (sift-engine.exe) 并准备内置 yt-dlp / FFmpeg / QuickJS ==="
New-Item -ItemType Directory -Force -Path pan\bin, pan\bin\ffmpeg | Out-Null
Push-Location pan
$env:CGO_ENABLED = "0"
go build -tags nowebtorrent,purego_utp -trimpath -ldflags="-s -w" -o bin\sift-engine.exe .\cmd\sift-engine
if ($LASTEXITCODE -ne 0) { throw "Go 引擎编译失败" }
Pop-Location

if (-not (Test-Path "pan\bin\yt-dlp\yt-dlp.exe")) {
    Write-Host "正在下载官方独立版 yt-dlp_win.zip..."
    $tmpZip = Join-Path $env:TEMP "yt-dlp_win.zip"
    Invoke-WebRequest -Uri "https://github.com/yt-dlp/yt-dlp/releases/latest/download/yt-dlp_win.zip" -OutFile $tmpZip
    if (Test-Path "pan\bin\yt-dlp") { Remove-Item -Recurse -Force "pan\bin\yt-dlp" }
    Expand-Archive -Path $tmpZip -DestinationPath "pan\bin\yt-dlp" -Force
    Remove-Item -Force $tmpZip
}

if (-not ((Test-Path "pan\bin\ffmpeg\ffmpeg.exe") -and (Test-Path "pan\bin\ffmpeg\ffprobe.exe"))) {
    if ((Test-Path "ffmpeg\ffmpeg.exe") -and (Test-Path "ffmpeg\ffprobe.exe")) {
        Copy-Item "ffmpeg\ffmpeg.exe", "ffmpeg\ffprobe.exe" "pan\bin\ffmpeg\" -Force
    } else {
        Write-Host "正在下载静态编译版 Windows FFmpeg + FFprobe..."
        $tmpFF = Join-Path $env:TEMP "sift-ffmpeg-win64.zip"
        $tmpFFDir = Join-Path $env:TEMP "sift-ffmpeg-win64"
        Invoke-WebRequest -Uri "https://github.com/yt-dlp/FFmpeg-Builds/releases/download/latest/ffmpeg-master-latest-win64-gpl.zip" -OutFile $tmpFF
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
    Write-Host "正在下载轻量静态 JS 运行时 qjs-windows-x86_64.exe..."
    Invoke-WebRequest -Uri "https://github.com/quickjs-ng/quickjs/releases/latest/download/qjs-windows-x86_64.exe" -OutFile "pan\bin\qjs.exe"
}

Write-Host "=== 2/3 编译 React/TS 前端与 Tauri 2 Windows 宿主 ==="
Push-Location desktop
npm ci
if ($LASTEXITCODE -ne 0) { throw "前端依赖安装失败" }
npm run build
if ($LASTEXITCODE -ne 0) { throw "前端生产构建失败" }
$tauriArgs = @("tauri", "build", "--bundles", "nsis", "--config", "src-tauri/tauri.nsis.conf.json")
if ($PackageSmoke) { $tauriArgs += @("--features", "package-smoke") }
npx @tauriArgs
if ($LASTEXITCODE -ne 0) { throw "NSIS 构建失败" }
Pop-Location

Write-Host "=== 3/3 组装便携目录 dist\Sift-win ==="
$outDir = "dist\Sift-win"
if (Test-Path $outDir) { Remove-Item -Recurse -Force $outDir }
New-Item -ItemType Directory -Force -Path $outDir, "$outDir\ffmpeg" | Out-Null
Copy-Item "desktop\src-tauri\target\release\sift.exe" "$outDir\Sift.exe"
Copy-Item "pan\bin\sift-engine.exe" "$outDir\sift-engine.exe"
Copy-Item -Recurse "pan\bin\yt-dlp" "$outDir\yt-dlp"
Copy-Item "pan\bin\ffmpeg\ffmpeg.exe", "pan\bin\ffmpeg\ffprobe.exe" "$outDir\ffmpeg\"
Copy-Item "pan\bin\qjs.exe" "$outDir\qjs.exe"
Copy-Item -Recurse "desktop\dist" "$outDir\web"
Write-Host "Windows 构建完成（纯 Go 1.25 单引擎 · 内置 yt-dlp + FFmpeg + QuickJS · 完全脱离本机环境）：$outDir"
