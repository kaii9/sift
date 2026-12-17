package sift

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestSecretStoreRoundTripAndPermissions(t *testing.T) {
	dir := t.TempDir()
	store := NewSecretStore(dir)
	fp := filepath.Join(dir, "cookies", "test.bin")
	plain := []byte("# Netscape\n.bilibili.com\tTRUE\t/\tFALSE\t0\tSESSDATA\tsecret123\n")
	if err := store.WriteFile(fp, plain); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	got, err := store.ReadFile(fp)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if string(got) != string(plain) {
		t.Fatalf("mismatch: got %q want %q", got, plain)
	}
	if runtime.GOOS != "windows" {
		st, err := os.Stat(filepath.Join(dir, ".master.key"))
		if err != nil {
			t.Fatalf("missing .master.key: %v", err)
		}
		if st.Mode().Perm() != 0o600 {
			t.Fatalf("expected 0600 perms, got %o", st.Mode().Perm())
		}
		prot, err := store.PanProtector()
		if err != nil || prot == nil {
			t.Fatalf("PanProtector: %v", err)
		}
		enc, err := prot.Protect([]byte("hello-pan"))
		if err != nil {
			t.Fatalf("Protect: %v", err)
		}
		dec, err := prot.Unprotect(enc)
		if err != nil || string(dec) != "hello-pan" {
			t.Fatalf("Unprotect failed: %q err=%v", dec, err)
		}
	}
}

func TestSettingsClamping(t *testing.T) {
	dir := t.TempDir()
	st := LoadSettings(dir)
	updated, err := st.Update(map[string]any{
		"theme":          "dark",
		"dark_oled":      true,
		"font_scale":     180, // clamped to 130
		"max_concurrent": 99,  // clamped to 10
	})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if updated.Theme != "dark" || !updated.DarkOLED || updated.FontScale != 130 || updated.MaxConcurrent != 10 {
		t.Fatalf("unexpected settings: %+v", updated)
	}
	reloaded := LoadSettings(dir).Get()
	if reloaded.FontScale != 130 || !reloaded.DarkOLED {
		t.Fatalf("settings not persisted: %+v", reloaded)
	}
}

func TestHistorySQLiteAndContentTypes(t *testing.T) {
	dir := t.TempDir()
	thumbs := NewThumbCache(dir)
	hist, err := OpenHistory(dir, thumbs)
	if err != nil {
		t.Fatalf("OpenHistory: %v", err)
	}
	defer hist.Close()

	id1, err := hist.AddRecord("BiliBili:BV1xx", "测试视频", "B站", "UP主", "https://www.bilibili.com/video/BV1xx",
		"1080P", "", 12345, "video", 0, "https://i0.hdslb.com/a.jpg", "video")
	if err != nil || id1 <= 0 {
		t.Fatalf("AddRecord video: id=%d err=%v", id1, err)
	}
	_, err = hist.AddRecord("pan:torrent:abc", "Ubuntu ISO", "BT 种子", "", "magnet:?xt=urn:btih:abc",
		"", "", 4096, "pan", 1, "", "torrent")
	if err != nil {
		t.Fatalf("AddRecord torrent: %v", err)
	}

	rows := hist.Recent("Ubuntu", 10, nil, "")
	if len(rows) != 1 || rows[0].ContentType != "torrent" {
		t.Fatalf("unexpected torrent row: %+v", rows)
	}
	hist.Rename(id1, "重命名后的视频", false)
	rows2 := hist.Recent("重命名", 10, nil, "video")
	if len(rows2) != 1 || rows2[0].Title != "重命名后的视频" || rows2[0].Thumb != "https://i0.hdslb.com/a.jpg" {
		t.Fatalf("unexpected renamed row: %+v", rows2)
	}
	hist.Delete(id1, false)
	if len(hist.Recent("重命名", 10, nil, "")) != 0 {
		t.Fatal("expected row deleted")
	}
}

func TestDetectLinksClassification(t *testing.T) {
	raw := "视频 https://www.bilibili.com/video/BV1GJ411x7h7 " +
		"网盘 https://pan.baidu.com/s/1abc 提取码: 8888 " +
		"频道 https://t.me/mychan/99 " +
		"磁力 magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567&tr=http://tracker.local/announce"
	got := DetectLinks(raw)
	if len(got.VideoURLs) != 1 || got.VideoURLs[0] != "https://www.bilibili.com/video/BV1GJ411x7h7" {
		t.Fatalf("bad videoUrls: %+v", got.VideoURLs)
	}
	if !got.HasPan || !got.HasTG || len(got.Magnets) != 1 || len(got.TGURLs) != 1 {
		t.Fatalf("bad detection: %+v", got)
	}
}

func TestThumbCacheLocalPNG(t *testing.T) {
	dir := t.TempDir()
	tc := NewThumbCache(dir)
	png1x1 := []byte{
		0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n',
		0, 0, 0, 13, 'I', 'H', 'D', 'R', 0, 0, 0, 1, 0, 0, 0, 1, 8, 2, 0, 0, 0, 0x90, 0x77, 0x53, 0xde,
		0, 0, 0, 12, 'I', 'D', 'A', 'T', 0x08, 0xd7, 0x63, 0x60, 0, 0, 0, 2, 0, 1, 0xe2, 0x21, 0xbc, 0x33,
		0, 0, 0, 0, 'I', 'E', 'N', 'D', 0xae, 0x42, 0x60, 0x82,
	}
	cover := filepath.Join(dir, "sample.png")
	if err := os.WriteFile(cover, png1x1, 0o644); err != nil {
		t.Fatal(err)
	}
	res := tc.Fetch(context.Background(), "", "", "", cover, "")
	if !strings.HasPrefix(res.DataURI, "data:image/png;base64,") {
		t.Fatalf("expected png data uri, got %q", res.DataURI)
	}
	// Second read hits disk cache even after original file removed
	_ = os.Remove(cover)
	if cached := tc.ReadCached(res.ThumbKey); cached != res.DataURI {
		t.Fatalf("disk cache miss")
	}
}

func TestParseOfficialRelease(t *testing.T) {
	// 1. Multi-platform + multi-arch release (macOS arm64/x86_64, Windows x64/arm64, Linux x86_64/arm64 + headless)
	payload := []byte(`{
		"html_url": "https://github.com/myuser/sift/releases/tag/v2.8.0",
		"published_at": "2026-12-10T00:00:00Z",
		"body": "### 新功能\n- 通用功能改进\n- [macOS] 单一 Go 引擎\n- [Windows] 托盘优化\n- [Linux] 支持 AppImage 与无头版",
		"assets": [
			{"name": "Sift-2.8.0-macos-arm64.dmg", "size": 48000000, "browser_download_url": "https://example.invalid/Sift-arm64.dmg", "digest": "sha256:abcd"},
			{"name": "Sift-2.8.0-macos-x86_64.dmg", "size": 49000000, "browser_download_url": "https://example.invalid/Sift-x86_64.dmg"},
			{"name": "Sift-2.8.0-windows-x64.zip", "size": 43000000, "browser_download_url": "https://example.invalid/Sift-win-x64.zip"},
			{"name": "Sift-2.8.0-windows-x64-setup.exe", "size": 44000000, "browser_download_url": "https://example.invalid/Sift-win-x64-setup.exe", "digest": "sha256:ef01"},
			{"name": "Sift-2.8.0-windows-arm64.zip", "size": 42000000, "browser_download_url": "https://example.invalid/Sift-win-arm64.zip"},
			{"name": "Sift-2.8.0-windows-arm64-setup.exe", "size": 43500000, "browser_download_url": "https://example.invalid/Sift-win-arm64-setup.exe"},
			{"name": "Sift-2.8.0-linux-x86_64.deb", "size": 45000000, "browser_download_url": "https://example.invalid/Sift-linux-x86_64.deb"},
			{"name": "Sift-2.8.0-linux-x86_64.AppImage", "size": 46000000, "browser_download_url": "https://example.invalid/Sift-linux-x86_64.AppImage"},
			{"name": "Sift-2.8.0-linux-amd64-headless.tar.gz", "size": 40000000, "browser_download_url": "https://example.invalid/Sift-linux-amd64-headless.tar.gz"},
			{"name": "Sift-2.8.0-linux-arm64.deb", "size": 45000000, "browser_download_url": "https://example.invalid/Sift-linux-arm64.deb"},
			{"name": "Sift-2.8.0-linux-arm64.AppImage", "size": 46000000, "browser_download_url": "https://example.invalid/Sift-linux-arm64.AppImage"},
			{"name": "Sift-2.8.0-linux-arm64-headless.tar.gz", "size": 40000000, "browser_download_url": "https://example.invalid/Sift-linux-arm64-headless.tar.gz"}
		]
	}`)

	macArm := ParseRelease(payload, "macos", "2.7.0", "arm64")
	if macArm == nil || macArm.Version != "2.8.0" || macArm.Name != "Sift-2.8.0-macos-arm64.dmg" {
		t.Fatalf("bad mac arm64 release: %+v", macArm)
	}
	if len(macArm.Sections) != 1 || len(macArm.Sections[0].Items) != 2 ||
		macArm.Sections[0].Items[0] != "通用功能改进" || macArm.Sections[0].Items[1] != "单一 Go 引擎" {
		t.Fatalf("bad mac sections: %+v", macArm.Sections)
	}
	macIntel := ParseRelease(payload, "macos", "2.7.0", "amd64")
	if macIntel == nil || macIntel.Name != "Sift-2.8.0-macos-x86_64.dmg" {
		t.Fatalf("bad mac x86_64 release: %+v", macIntel)
	}

	winX64 := ParseRelease(payload, "windows", "2.7.0", "amd64")
	if winX64 == nil || winX64.Name != "Sift-2.8.0-windows-x64-setup.exe" {
		t.Fatalf("bad win x64 release: %+v", winX64)
	}
	if len(winX64.Sections) != 1 || len(winX64.Sections[0].Items) != 2 || winX64.Sections[0].Items[1] != "托盘优化" {
		t.Fatalf("bad win sections: %+v", winX64.Sections)
	}
	winArm := ParseRelease(payload, "windows", "2.7.0", "arm64")
	if winArm == nil || winArm.Name != "Sift-2.8.0-windows-arm64-setup.exe" {
		t.Fatalf("bad win arm64 release: %+v", winArm)
	}

	linuxX64 := ParseRelease(payload, "linux", "2.7.0", "amd64")
	if linuxX64 == nil || linuxX64.Name != "Sift-2.8.0-linux-x86_64.AppImage" {
		t.Fatalf("bad linux x86_64 release: %+v", linuxX64)
	}
	if len(linuxX64.Sections) != 1 || len(linuxX64.Sections[0].Items) != 2 || linuxX64.Sections[0].Items[1] != "支持 AppImage 与无头版" {
		t.Fatalf("bad linux sections: %+v", linuxX64.Sections)
	}
	linuxArm := ParseRelease(payload, "linux", "2.7.0", "aarch64")
	if linuxArm == nil || linuxArm.Name != "Sift-2.8.0-linux-arm64.AppImage" {
		t.Fatalf("bad linux arm64 release: %+v", linuxArm)
	}

	// Same version returns nil
	if ParseRelease(payload, "macos", "2.8.0", "arm64") != nil {
		t.Fatal("expected nil for same version")
	}

	// 2. Backward compatibility with legacy un-arched Windows naming (Sift-2.8.0-windows-setup.exe)
	legacyWinPayload := []byte(`{
		"html_url": "https://github.com/myuser/sift/releases/tag/v2.8.0",
		"published_at": "2026-12-10T00:00:00Z",
		"body": "### 修复\n- 稳定性提升",
		"assets": [
			{"name": "Sift-2.8.0-windows.zip", "size": 43000000, "browser_download_url": "https://example.invalid/Sift.zip"},
			{"name": "Sift-2.8.0-windows-setup.exe", "size": 44000000, "browser_download_url": "https://example.invalid/Sift.exe"}
		]
	}`)
	legacyWin := ParseRelease(legacyWinPayload, "windows", "2.7.0", "amd64")
	if legacyWin == nil || legacyWin.Name != "Sift-2.8.0-windows-setup.exe" {
		t.Fatalf("legacy windows setup compatibility failed: %+v", legacyWin)
	}

	// 3. Cross-arch safety: Windows arm64 must NOT match x64-only asset; Linux arm64 must NOT match x86_64-only asset
	x64OnlyPayload := []byte(`{
		"html_url": "https://github.com/myuser/sift/releases/tag/v2.8.0",
		"assets": [
			{"name": "Sift-2.8.0-windows-x64-setup.exe", "size": 44000000, "browser_download_url": "https://example.invalid/x64.exe"},
			{"name": "Sift-2.8.0-linux-x86_64.AppImage", "size": 46000000, "browser_download_url": "https://example.invalid/x64.AppImage"}
		]
	}`)
	if got := ParseRelease(x64OnlyPayload, "windows", "2.7.0", "arm64"); got != nil {
		t.Fatalf("windows arm64 must not match windows-x64 asset, got %+v", got)
	}
	if got := ParseRelease(x64OnlyPayload, "linux", "2.7.0", "arm64"); got != nil {
		t.Fatalf("linux arm64 must not match linux-x86_64 asset, got %+v", got)
	}

	// 4. Linux fallback order: .deb when .AppImage absent, -headless.tar.gz when desktop absent
	linuxDebOnly := []byte(`{
		"assets": [
			{"name": "Sift-2.8.0-linux-amd64-headless.tar.gz", "size": 40000000, "browser_download_url": "https://example.invalid/hl.tar.gz"},
			{"name": "Sift-2.8.0-linux-x86_64.deb", "size": 45000000, "browser_download_url": "https://example.invalid/app.deb"}
		]
	}`)
	if got := ParseRelease(linuxDebOnly, "linux", "2.7.0", "x86_64"); got == nil || got.Name != "Sift-2.8.0-linux-x86_64.deb" {
		t.Fatalf("expected linux .deb fallback, got %+v", got)
	}
}

func TestHistoryFacetsAndSubSources(t *testing.T) {
	dir := t.TempDir()
	hist, err := OpenHistory(dir, NewThumbCache(dir))
	if err != nil {
		t.Fatal(err)
	}
	defer hist.Close()

	_, _ = hist.AddRecordWithPackage("v:b1", "B站视频", "B站", "UP", "https://bilibili.com/video/BV1", "1080P", "/tmp/a.mp4", "/tmp/[B站-视频] B站视频", 100, "video", 0, "", "video")
	_, _ = hist.AddRecordWithPackage("v:yt1", "YT视频", "YouTube", "Ch", "https://youtu.be/abc", "4K", "/tmp/b.mp4", "/tmp/[YouTube-视频] YT视频", 200, "video", 0, "", "video")
	_, _ = hist.AddRecordWithPackage("p:qk1", "夸克资源", "夸克网盘", "", "https://pan.quark.cn/s/1", "", "/tmp/c.zip", "/tmp/[夸克网盘-网盘] 夸克资源", 300, "pan", 3, "", "pan")
	_, _ = hist.AddRecordWithPackage("p:bd1", "百度资源", "百度网盘", "", "https://pan.baidu.com/s/1", "", "/tmp/d.zip", "/tmp/[百度网盘-网盘] 百度资源", 400, "pan", 2, "", "pan")
	_, _ = hist.AddRecordWithPackage("p:mg1", "磁力资源", "BT 磁力", "", "magnet:?xt=urn:btih:123", "", "/tmp/e.iso", "/tmp/[BT-磁力] 磁力资源", 500, "pan", 1, "", "torrent")
	_, _ = hist.AddRecordWithPackage("p:tr1", "种子资源", "BT 种子", "", "/tmp/test.torrent", "", "/tmp/f.iso", "/tmp/[BT-种子] 种子资源", 600, "pan", 1, "", "torrent")
	_, _ = hist.AddRecordWithPackage("p:tg1", "频道视频", "Telegram 频道", "", "https://t.me/chan/1", "", "/tmp/g.mp4", "/tmp/[Telegram-频道] chan", 700, "pan", 1, "", "telegram")
	_, _ = hist.AddRecordWithPackage("p:tg2", "群组资料", "Telegram 群组", "", "https://t.me/c/99/1", "", "/tmp/h.mp4", "/tmp/[Telegram-群组] grp", 800, "pan", 1, "", "telegram")

	facets := hist.Facets(false)
	if facets.Total != 8 || facets.ByCategory["video"] != 2 || facets.ByCategory["cloud"] != 2 || facets.ByCategory["bttg"] != 4 {
		t.Fatalf("unexpected facets: %+v", facets)
	}
	if got := hist.RecentFiltered("", 50, nil, "video", "bilibili"); len(got) != 1 || got[0].Title != "B站视频" || got[0].PackageDir != "/tmp/[B站-视频] B站视频" {
		t.Fatalf("bilibili filter failed: %+v", got)
	}
	if got := hist.RecentFiltered("", 50, nil, "cloud", "quark"); len(got) != 1 || got[0].Title != "夸克资源" {
		t.Fatalf("quark filter failed: %+v", got)
	}
	if got := hist.RecentFiltered("", 50, nil, "bttg", "bt_magnet"); len(got) != 1 || got[0].Title != "磁力资源" {
		t.Fatalf("bt_magnet filter failed: %+v", got)
	}
	if got := hist.RecentFiltered("", 50, nil, "bttg", "bt_torrent"); len(got) != 1 || got[0].Title != "种子资源" {
		t.Fatalf("bt_torrent filter failed: %+v", got)
	}
	if got := hist.RecentFiltered("", 50, nil, "bttg", "tg_group"); len(got) != 1 || got[0].Title != "群组资料" {
		t.Fatalf("tg_group filter failed: %+v", got)
	}
	if got := hist.RecentFiltered("", 50, nil, "bttg", "tg_channel"); len(got) != 1 || got[0].Title != "频道视频" {
		t.Fatalf("tg_channel filter failed: %+v", got)
	}
}

func TestFindBinaryBundledAndFFprobeCoLocation(t *testing.T) {
	// Verify repo-bundled ffmpeg/ffprobe/qjs are preferred over system/Homebrew binaries
	// when running from inside the repository tree.
	tmp := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(tmp); err == nil {
		tmp = resolved
	}
	ffDir := filepath.Join(tmp, "pan", "bin", "ffmpeg")
	if err := os.MkdirAll(ffDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{ExeName("ffmpeg"), ExeName("ffprobe")} {
		p := filepath.Join(ffDir, name)
		if err := os.WriteFile(p, []byte("#!/bin/sh\necho ok\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	qjsPath := filepath.Join(tmp, "pan", "bin", ExeName("qjs"))
	if err := os.WriteFile(qjsPath, []byte("#!/bin/sh\necho ok\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	origWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(origWD) })
	if err := os.Chdir(tmp); err != nil {
		t.Fatal(err)
	}

	hasPathPrefix := func(p, dir string) bool {
		if resolved, err := filepath.EvalSymlinks(p); err == nil {
			p = resolved
		}
		if runtime.GOOS == "windows" {
			return strings.HasPrefix(strings.ToLower(p), strings.ToLower(dir))
		}
		return strings.HasPrefix(p, dir)
	}

	ff, ffBundled := FindBinaryEx("ffmpeg")
	if !ffBundled || !hasPathPrefix(ff, tmp) {
		t.Fatalf("expected bundled ffmpeg in %s, got path=%q bundled=%v", tmp, ff, ffBundled)
	}
	fp, fpBundled := FindBinaryEx("ffprobe")
	if !fpBundled || !hasPathPrefix(fp, tmp) {
		t.Fatalf("expected bundled ffprobe co-located in ffmpeg/ under %s, got path=%q bundled=%v", tmp, fp, fpBundled)
	}
	rt := FindJSRuntime()
	if !rt.Bundled || rt.Engine != "quickjs" || !hasPathPrefix(rt.Path, tmp) {
		t.Fatalf("expected bundled quickjs runtime under %s, got %+v", tmp, rt)
	}
}

func TestBuildToolEnvAndProxyNormalization(t *testing.T) {
	if got := NormalizeGoProxyURL("socks5h://127.0.0.1:7890"); got != "socks5://127.0.0.1:7890" {
		t.Fatalf("unexpected normalized proxy: %q", got)
	}
	if got := NormalizeGoProxyURL("http://127.0.0.1:7890"); got != "http://127.0.0.1:7890" {
		t.Fatalf("unexpected http proxy: %q", got)
	}
	env := buildToolEnv("/opt/sift/ffmpeg", "http://127.0.0.1:7890")
	foundPath := false
	foundHTTP := false
	foundHTTPS := false
	foundCA := false
	for _, kv := range env {
		if len(kv) >= 5 && strings.EqualFold(kv[:5], "PATH=") && strings.HasPrefix(kv[5:], "/opt/sift/ffmpeg") {
			foundPath = true
		}
		if kv == "HTTP_PROXY=http://127.0.0.1:7890" {
			foundHTTP = true
		}
		if kv == "HTTPS_PROXY=http://127.0.0.1:7890" {
			foundHTTPS = true
		}
		if strings.HasPrefix(kv, "SSL_CERT_FILE=") && len(kv) > len("SSL_CERT_FILE=") {
			foundCA = true
		}
	}
	if !foundPath || !foundHTTP || !foundHTTPS {
		t.Fatalf("missing expected env vars: path=%v http=%v https=%v", foundPath, foundHTTP, foundHTTPS)
	}
	if runtime.GOOS == "darwin" && !foundCA {
		t.Fatalf("expected SSL_CERT_FILE to be populated on macOS for static ffmpeg")
	}
}

func TestParseYtdlpProgressAndPostprocess(t *testing.T) {
	p, ok := parseYtdlpProgressLine("SIFTPROG|131072|NA|518234112.45|434537.36|1192.4|downloading|NA|NA|avc1.64002a|none")
	if !ok {
		t.Fatal("expected valid progress line")
	}
	if p.Downloaded != 131072 || p.Total != 518234112 || !p.HasETA || p.StageLabel() != "下载视频轨" {
		t.Fatalf("unexpected parsed progress: %+v stage=%q", p, p.StageLabel())
	}

	pFrag, ok := parseYtdlpProgressLine("SIFTPROG|524288|NA|NA|1048576|NA|downloading|12|60|avc1|mp4a")
	if !ok || pFrag.FragIndex != 12 || pFrag.FragCount != 60 || pFrag.StageLabel() != "下载分片 12/60" {
		t.Fatalf("unexpected fragment progress: %+v stage=%q", pFrag, pFrag.StageLabel())
	}

	pp, st, ok := parseYtdlpPostprocessLine("SIFTPOST|Merger|started")
	if !ok || pp != "Merger" || st != "started" || postprocessorStageLabel(pp, st) != "正在合并音视频…" {
		t.Fatalf("unexpected postprocess: pp=%q st=%q", pp, st)
	}
}

func TestDynamicLimiterConcurrencyAndCancel(t *testing.T) {
	lim := NewDynamicLimiter(2)
	var active atomic.Int32
	var maxSeen atomic.Int32
	releaseFirst := make(chan struct{})
	started := make(chan struct{}, 4)

	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if !lim.Acquire(context.Background()) {
				return
			}
			cur := active.Add(1)
			for {
				prev := maxSeen.Load()
				if cur <= prev || maxSeen.CompareAndSwap(prev, cur) {
					break
				}
			}
			started <- struct{}{}
			<-releaseFirst
			active.Add(-1)
			lim.Release()
		}()
	}

	// Wait for initial 2 slots to fill
	for i := 0; i < 2; i++ {
		<-started
	}
	time.Sleep(40 * time.Millisecond)
	if got := maxSeen.Load(); got != 2 {
		t.Fatalf("expected max active=2 while limit=2, got %d", got)
	}

	// Context cancellation on a queued 5th waiter must unblock promptly without acquiring
	cctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	if lim.Acquire(cctx) {
		t.Fatal("expected canceled Acquire to return false")
	}

	// Raising limit dynamically from 2 -> 4 must immediately wake the 2 remaining queued tasks
	lim.SetLimit(4)
	for i := 0; i < 2; i++ {
		<-started
	}
	if got := maxSeen.Load(); got != 4 {
		t.Fatalf("expected max active=4 after SetLimit(4), got %d", got)
	}
	close(releaseFirst)
	wg.Wait()
	if lim.Active() != 0 {
		t.Fatalf("expected active=0 after all released, got %d", lim.Active())
	}
}

func TestBurnDanmakuVideoEndToEnd(t *testing.T) {
	ff := FindBinary("ffmpeg")
	if ff == "" {
		t.Skip("ffmpeg not found")
	}
	tmp := t.TempDir()
	// Include Chinese characters + spaces in the video path to verify libass temp-dir escaping safety
	srcVideo := filepath.Join(tmp, "测试视频 [1080P].mp4")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	mkCmd := exec.CommandContext(ctx, ff,
		"-y", "-hide_banner", "-loglevel", "error",
		"-f", "lavfi", "-i", "color=c=navy:s=640x360:d=1.5:r=30",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=1.5",
		"-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac", "-shortest",
		srcVideo,
	)
	if out, err := mkCmd.CombinedOutput(); err != nil {
		t.Fatalf("create sample mp4 failed: %v (%s)", err, string(out))
	}

	assPath := filepath.Join(tmp, "测试视频 [1080P].ass")
	assContent := `[Script Info]
ScriptType: v4.00+
PlayResX: 1920
PlayResY: 1080
ScaledBorderAndShadow: yes

[V4+ Styles]
Format: Name, Fontname, Fontsize, PrimaryColour, SecondaryColour, OutlineColour, BackColour, Bold, Italic, Underline, StrikeOut, ScaleX, ScaleY, Spacing, Angle, BorderStyle, Outline, Shadow, Alignment, MarginL, MarginR, MarginV, Encoding
Style: R2L,PingFang SC,44,&H33FFFFFF,&H00FFFFFF,&H66000000,&H00000000,1,0,0,0,100,100,0,0,1,1.6,0,8,0,0,0,1

[Events]
Format: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text
Dialogue: 0,0:00:00.00,0:00:01.50,R2L,,0,0,0,,{\move(1920,120,-200,120)}弹幕压制测试 2333
`
	if err := os.WriteFile(assPath, []byte(assContent), 0o644); err != nil {
		t.Fatal(err)
	}

	var progCalls atomic.Int32
	burned, err := BurnDanmakuVideo(ctx, srcVideo, assPath, BurnDanmakuOptions{
		FPS:          30,
		Allow4K60:    true,
		KeepOriginal: true,
	}, func(pct int) {
		progCalls.Add(1)
	})
	if err != nil {
		t.Fatalf("BurnDanmakuVideo failed: %v", err)
	}
	if !strings.HasSuffix(burned, " [弹幕版].mp4") {
		t.Fatalf("unexpected burned path: %q", burned)
	}
	st, err := os.Stat(burned)
	if err != nil || st.Size() < 1000 {
		t.Fatalf("burned file missing or too small: err=%v st=%v", err, st)
	}
	w, h, dur := ProbeVideoMedia(ctx, burned)
	if w != 640 || h != 360 || dur < 1.0 {
		t.Fatalf("unexpected probed burned video: %dx%d dur=%.2f", w, h, dur)
	}
}

func TestBatchExtractURLsAndLanguageSetting(t *testing.T) {
	raw := `
今日收藏清单：
1. 【B站教程】（https://www.bilibili.com/video/BV1GJ411x7h7），非常清晰！
2. 重复链接 https://www.bilibili.com/video/BV1GJ411x7h7
3. 无协议头短链：b23.tv/abc123 和 v.douyin.com/xyz789/ 以及 xhslink.com/o/note123。
4. Markdown 链接：[YouTube Demo](https://youtu.be/dQw4w9WgXcQ)
5. 网盘资源 pan.quark.cn/s/abcdef123456 提取码：8888
6. Telegram t.me/siftchannel/42
7. 直链文件：https://github.com/example/app/releases/download/v1.0/App-1.0.dmg。
8. 磁力：magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567
`
	det := DetectLinks(raw)
	if len(det.VideoURLs) != 5 {
		t.Fatalf("expected 5 deduplicated videoUrls (BV1, b23, douyin, xhs, youtu.be), got %d: %+v", len(det.VideoURLs), det.VideoURLs)
	}
	for _, u := range det.VideoURLs {
		if strings.HasSuffix(u, "）") || strings.HasSuffix(u, ")") || strings.HasSuffix(u, "。") {
			t.Fatalf("trailing punctuation not trimmed: %q", u)
		}
		if !strings.HasPrefix(u, "https://") {
			t.Fatalf("expected https scheme normalized on %q", u)
		}
	}
	if !det.HasPan || len(det.PanURLs) != 1 || det.PanURLs[0] != "https://pan.quark.cn/s/abcdef123456" {
		t.Fatalf("unexpected panUrls: %+v", det.PanURLs)
	}
	if !det.HasTG || len(det.TGURLs) != 1 || det.TGURLs[0] != "https://t.me/siftchannel/42" {
		t.Fatalf("unexpected tgUrls: %+v", det.TGURLs)
	}
	if !det.HasDirect || len(det.DirectURLs) != 1 || !strings.HasSuffix(det.DirectURLs[0], "App-1.0.dmg") {
		t.Fatalf("unexpected directUrls: %+v", det.DirectURLs)
	}
	if len(det.Magnets) != 1 {
		t.Fatalf("expected 1 magnet, got %+v", det.Magnets)
	}
	if det.TotalCount != 9 {
		t.Fatalf("expected totalCount=9, got %d (%+v)", det.TotalCount, det)
	}

	// Verify Settings.Language default, persistence, and normalization
	dir := t.TempDir()
	st := LoadSettings(dir)
	if st.Get().Language != "zh" {
		t.Fatalf("expected default language zh, got %q", st.Get().Language)
	}
	updated, err := st.Update(map[string]any{"language": "en"})
	if err != nil || updated.Language != "en" {
		t.Fatalf("failed to update language to en: %+v err=%v", updated, err)
	}
	if reloaded := LoadSettings(dir).Get().Language; reloaded != "en" {
		t.Fatalf("expected persisted language en, got %q", reloaded)
	}
	normalized, err := st.Update(map[string]any{"language": "fr"})
	if err != nil || normalized.Language != "zh" {
		t.Fatalf("expected unsupported language to normalize to zh, got %q err=%v", normalized.Language, err)
	}
}

func TestDetectLinksSplitsGluedURLs(t *testing.T) {
	glued := "https://www.youtube.com/watch?v=mDYqT0_9VR4https://www.xiaohongshu.com/explore/6b00feb7000000002a02f0a5?xsec_token=ABCUWWr0uzjfUQqeaUorphCro-hv0gi15zbKx8H2zR7FQ=&xsec_source=pc_feed"
	got := DetectLinks(glued)
	if len(got.VideoURLs) != 2 || got.TotalCount != 2 {
		t.Fatalf("expected 2 split video URLs, got %+v", got)
	}
	if got.VideoURLs[0] != "https://www.youtube.com/watch?v=mDYqT0_9VR4" {
		t.Fatalf("bad first URL: %q", got.VideoURLs[0])
	}
	if got.VideoURLs[1] != "https://www.xiaohongshu.com/explore/6b00feb7000000002a02f0a5?xsec_token=ABCUWWr0uzjfUQqeaUorphCro-hv0gi15zbKx8H2zR7FQ=&xsec_source=pc_feed" {
		t.Fatalf("bad second URL: %q", got.VideoURLs[1])
	}

	// Base64 '=' padding glued directly to next URL must also split cleanly
	gluedBase64 := "https://www.xiaohongshu.com/explore/6b00feb7?xsec_token=abcR7FQ=https://www.youtube.com/watch?v=mDYqT0_9VR4"
	got2 := DetectLinks(gluedBase64)
	if len(got2.VideoURLs) != 2 || got2.VideoURLs[1] != "https://www.youtube.com/watch?v=mDYqT0_9VR4" {
		t.Fatalf("base64-padded glued URLs failed to split: %+v", got2.VideoURLs)
	}

	// Legitimate redirect query parameter (?url=https://...) must stay intact as 1 URL
	redir := "https://share.example.com/open?url=https://www.youtube.com/watch?v=mDYqT0_9VR4"
	got3 := DetectLinks(redir)
	if len(got3.VideoURLs) != 1 || got3.VideoURLs[0] != redir {
		t.Fatalf("legitimate ?url= redirect should not be split: %+v", got3.VideoURLs)
	}
}

func TestDefaultDataDirCrossPlatform(t *testing.T) {
	noneExist := func(string) bool { return false }

	if got := defaultDataDirFor("darwin", "/Users/demo", "", "", "", noneExist); got != filepath.Join("/Users/demo", "Library", "Application Support", "VideoDownloader") {
		t.Fatalf("darwin defaultDataDir mismatch: %q", got)
	}
	if got := defaultDataDirFor("windows", "/Users/demo", "", "/AppData/Roaming", "", noneExist); got != filepath.Join("/AppData/Roaming", "VideoDownloader") {
		t.Fatalf("windows defaultDataDir mismatch: %q", got)
	}
	if got := defaultDataDirFor("linux", "/home/demo", "", "", "", noneExist); got != filepath.Join("/home/demo", ".local", "share", "VideoDownloader") {
		t.Fatalf("linux fresh XDG defaultDataDir mismatch: %q", got)
	}
	customXDG := filepath.Join(t.TempDir(), "xdg-data")
	if got := defaultDataDirFor("linux", "/home/demo", "", "", customXDG, noneExist); got != filepath.Join(customXDG, "VideoDownloader") {
		t.Fatalf("linux custom XDG_DATA_HOME mismatch: %q", got)
	}
	// Relative XDG_DATA_HOME must be ignored per XDG Base Directory spec
	if got := defaultDataDirFor("linux", "/home/demo", "", "", "relative/path", noneExist); got != filepath.Join("/home/demo", ".local", "share", "VideoDownloader") {
		t.Fatalf("linux relative XDG_DATA_HOME should fall back to ~/.local/share: %q", got)
	}
	// Preserve legacy ~/VideoDownloader when it already exists and XDG dir does not
	legacyExists := func(p string) bool { return p == filepath.Join("/home/demo", "VideoDownloader") }
	if got := defaultDataDirFor("linux", "/home/demo", "", "", "", legacyExists); got != filepath.Join("/home/demo", "VideoDownloader") {
		t.Fatalf("linux legacy fallback mismatch: %q", got)
	}
	// VIDEODL_DATA_DIR override wins on every platform
	if got := defaultDataDirFor("linux", "/home/demo", "/custom/root", "", customXDG, legacyExists); got != filepath.Join("/custom/root", "VideoDownloader") {
		t.Fatalf("VIDEODL_DATA_DIR override mismatch: %q", got)
	}
}
