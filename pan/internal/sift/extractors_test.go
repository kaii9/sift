package sift

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDirectFileDetectionAndSocialSeparation(t *testing.T) {
	raw := strings.Join([]string{
		"https://github.com/org/repo/releases/download/v1.0.0/App-arm64.dmg",
		"https://cdn.example.com/files/archive.tar.gz?token=abc",
		"https://www.xiaohongshu.com/explore/65f1234567890abcdef12345",
		"https://v.douyin.com/iY8AbCdE/",
		"https://v.kuaishou.com/abc123",
		"https://x.com/user/status/1899999999999999999",
		"https://www.reddit.com/r/golang/comments/abc123/test_post/",
		"https://pan.quark.cn/s/abcdef1234",
		"https://t.me/mychannel/42",
		"magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567",
	}, "\n")

	got := DetectLinks(raw)
	if len(got.DirectURLs) != 2 || !got.HasDirect {
		t.Fatalf("expected 2 direct URLs, got %+v", got.DirectURLs)
	}
	if len(got.VideoURLs) != 5 {
		t.Fatalf("expected 5 video/social URLs, got %+v", got.VideoURLs)
	}
	if !got.HasPan || !got.HasTG || len(got.Magnets) != 1 {
		t.Fatalf("missing pan/tg/magnet: %+v", got)
	}
}

func TestProbeDirectHTTPFile(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/get":
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Header().Set("Content-Disposition", `attachment; filename="bundle.zip"`)
			w.Header().Set("Content-Length", "4096")
			w.WriteHeader(http.StatusOK)
		case "/page":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte("<html><title>Hello</title></html>"))
		}
	}))
	defer srv.Close()

	// Disable proxy env for loopback httptest
	t.Setenv("HTTP_PROXY", "")
	t.Setenv("HTTPS_PROXY", "")
	t.Setenv("http_proxy", "")
	t.Setenv("https_proxy", "")

	ok, name, sz := ProbeDirectHTTPFile(context.Background(), srv.URL+"/get?id=1", "")
	if !ok || name != "bundle.zip" || sz != 4096 {
		t.Fatalf("expected direct file bundle.zip/4096, got ok=%v name=%q sz=%d", ok, name, sz)
	}
	ok2, _, _ := ProbeDirectHTTPFile(context.Background(), srv.URL+"/page", "")
	if ok2 {
		t.Fatalf("HTML page should not be classified as direct file")
	}
}

func TestExtractJSObjectAndSanitize(t *testing.T) {
	page := `<html><script>window.__INITIAL_STATE__={"note":{"noteDetailMap":{"abc":{"note":{"title":"测试","extra":undefined,"desc":"正文内容"}}}}};</script></html>`
	raw, ok := extractJSObject(page, "window.__INITIAL_STATE__")
	if !ok {
		t.Fatal("failed to extract JS object")
	}
	clean := sanitizeJSJSON(raw)
	if !strings.Contains(string(clean), `"extra":null`) {
		t.Fatalf("expected undefined -> null, got %s", clean)
	}
}

func TestGalleryOptionsAndMarkdownExport(t *testing.T) {
	res := &NativeExtractResult{
		VKey:     "XiaoHongShu:65f1234567890abcdef12345",
		Platform: "小红书",
		Post: PostMeta{
			Title:        "京都雪夜胶片摄影",
			Description:  "第一段正文\n\n第二段正文 #京都",
			Author:       "山岚行摄",
			AuthorHandle: "shanlan",
			Platform:     "小红书",
			WebpageURL:   "https://www.xiaohongshu.com/explore/65f1234567890abcdef12345",
			Timestamp:    1733800000,
			Likes:        1280,
			Comments:     42,
			Tags:         []string{"京都", "胶片"},
			QuotedAuthor: "引用作者",
			QuotedText:   "这是一段引用内容",
		},
		Images: []GalleryImage{
			{URL: "https://example.invalid/1.jpg", Ext: "jpg", Width: 2000, Height: 3000, LiveURL: "https://example.invalid/1.mp4", LiveExt: "mp4"},
			{URL: "https://example.invalid/2.jpg", Ext: "jpg", Width: 2000, Height: 3000},
		},
		IsGallery: true,
	}

	opts := buildGalleryOptions(res)
	if len(opts) < 3 || opts[0].Format != "gallery+md+shot+live" || opts[0].Tag != "Markdown+截图" {
		t.Fatalf("unexpected default gallery options: %+v", opts)
	}

	md := RenderPostMarkdown(res.Post, []exportedImage{
		{Index: 1, RelPath: "assets/01.jpg", LiveRel: "assets/01.mp4"},
		{Index: 2, RelPath: "assets/02.jpg"},
	}, "screenshot.png", "", "")

	for _, want := range []string{
		`platform: "小红书"`,
		`screenshot: "screenshot.png"`,
		"# 京都雪夜胶片摄影",
		"第一段正文",
		"![图 1](assets/01.jpg)",
		"[01.mp4](assets/01.mp4)",
		"![原网页截图](screenshot.png)",
	} {
		if !strings.Contains(md, want) {
			t.Fatalf("Markdown missing %q:\n%s", want, md)
		}
	}
}

func TestGalleryDownloadEndToEndAndScreenshot(t *testing.T) {
	png1x1 := []byte{
		0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n',
		0, 0, 0, 13, 'I', 'H', 'D', 'R', 0, 0, 0, 1, 0, 0, 0, 1, 8, 2, 0, 0, 0, 0x90, 0x77, 0x53, 0xde,
		0, 0, 0, 12, 'I', 'D', 'A', 'T', 0x08, 0xd7, 0x63, 0x60, 0, 0, 0, 2, 0, 1, 0xe2, 0x21, 0xbc, 0x33,
		0, 0, 0, 0, 'I', 'E', 'N', 'D', 0xae, 0x42, 0x60, 0x82,
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/post":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(`<!doctype html><html><body style="font-family:sans-serif;padding:40px"><h1>测试图文帖子</h1><p>正文内容</p></body></html>`))
		case "/img1.png", "/img2.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(png1x1)
		}
	}))
	defer srv.Close()

	t.Setenv("HTTP_PROXY", "")
	t.Setenv("HTTPS_PROXY", "")
	t.Setenv("http_proxy", "")
	t.Setenv("https_proxy", "")

	dataDir := t.TempDir()
	dlDir := filepath.Join(dataDir, "downloads")
	settings := LoadSettings(dataDir)
	_, _ = settings.Update(map[string]any{"download_dir": dlDir, "notify_sound": false})
	secrets := NewSecretStore(dataDir)
	thumbs := NewThumbCache(dataDir)
	hist, err := OpenHistory(dataDir, thumbs)
	if err != nil {
		t.Fatal(err)
	}
	defer hist.Close()

	doneCh := make(chan string, 1)
	emit := func(ev string, data any) {
		if ev == "taskDone" {
			doneCh <- "done"
		}
	}
	browser := NewBrowserService(dataDir, secrets, settings, emit)
	defer browser.Shutdown()
	me := NewMediaEngine(dataDir, settings, secrets, hist, thumbs, nil, browser, nil, emit)
	defer me.Shutdown()

	native := &NativeExtractResult{
		VKey:     "XiaoHongShu:test01",
		Platform: "小红书",
		Post: PostMeta{
			Title:       "测试图文笔记",
			Description: "这是完整正文内容",
			Author:      "测试作者",
			Platform:    "小红书",
			WebpageURL:  srv.URL + "/post",
		},
		Thumbnail: srv.URL + "/img1.png",
		Images: []GalleryImage{
			{URL: srv.URL + "/img1.png", Ext: "png"},
			{URL: srv.URL + "/img2.png", Ext: "png"},
		},
		IsGallery: true,
	}
	vid := me.buildParsedVideoFromNative(srv.URL+"/post", native, nil)
	me.mu.Lock()
	me.videos[vid.VideoID] = vid
	me.mu.Unlock()

	task, err := me.AddDownload(DownloadRequest{VideoID: vid.VideoID, OptionIndex: 0})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-doneCh:
	case <-time.After(30 * time.Second):
		t.Fatal("gallery download timed out")
	}

	wantPkg := filepath.Join(dlDir, "[小红书-图文] 测试图文笔记")
	mdPath := filepath.Join(wantPkg, "测试图文笔记.md")
	mdBytes, err := os.ReadFile(mdPath)
	if err != nil {
		t.Fatalf("missing exported Markdown %s: %v", mdPath, err)
	}
	if !strings.Contains(string(mdBytes), "![图 1](assets/01.png)") || !strings.Contains(string(mdBytes), "这是完整正文内容") {
		t.Fatalf("unexpected markdown content:\n%s", string(mdBytes))
	}
	if _, err := os.Stat(filepath.Join(wantPkg, "assets", "01.png")); err != nil {
		t.Fatalf("missing image 01.png: %v", err)
	}
	if _, err := os.Stat(filepath.Join(wantPkg, "assets", "02.png")); err != nil {
		t.Fatalf("missing image 02.png: %v", err)
	}
	if exe, _ := FindBrowser(); exe != "" {
		shotBytes, err := os.ReadFile(filepath.Join(wantPkg, "screenshot.png"))
		if err != nil {
			t.Fatalf("expected screenshot.png when Chrome is installed: %v", err)
		}
		if !bytes.HasPrefix(shotBytes, []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}) {
			t.Fatalf("screenshot.png is not a valid PNG")
		}
	}
	rows := hist.RecentFiltered("", 10, nil, "video", "xiaohongshu")
	if len(rows) != 1 || rows[0].ContentType != "gallery" || rows[0].PackageDir != wantPkg || rows[0].Filepath != mdPath {
		t.Fatalf("unexpected history record: %+v (task=%+v)", rows, task)
	}
}
