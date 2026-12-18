package sift

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// buildFakeYtdlp compiles a tiny cross-platform Go executable behaving as a fake yt-dlp
// controlled by environment variables, so tests run identically on macOS, Linux, and Windows.
func buildFakeYtdlp(t *testing.T, logFile, mode string) string {
	t.Helper()
	dir := t.TempDir()
	src := filepath.Join(dir, "main.go")
	bin := filepath.Join(dir, "fake-ytdlp")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	code := `package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func main() {
	logPath := ` + fmt.Sprintf("%q", logFile) + `
	mode := ` + fmt.Sprintf("%q", mode) + `
	args := os.Args[1:]

	var rec struct {
		Args []string ` + "`json:\"args\"`" + `
	}
	rec.Args = args
	if b, err := json.Marshal(rec); err == nil {
		f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
		if err == nil {
			_, _ = f.Write(append(b, '\n'))
			_ = f.Close()
		}
	}

	hasLoadInfo := false
	infoFile := ""
	outDir := ""
	for i := 0; i < len(args); i++ {
		if args[i] == "--load-info-json" && i+1 < len(args) {
			hasLoadInfo = true
			infoFile = args[i+1]
		}
		if args[i] == "-o" && i+1 < len(args) && !strings.HasPrefix(args[i+1], "thumbnail:") {
			outDir = filepath.Dir(args[i+1])
		}
	}

	// Parse mode (--dump-single-json)
	for _, a := range args {
		if a == "--dump-single-json" {
			fmt.Println(` + "`" + `{"id":"demo123","title":"Demo Video","extractor":"Youtube","extractor_key":"Youtube","webpage_url":"https://example.com/watch?v=demo123","duration":30,"cookies":"SECRET=1","http_headers":{"Cookie":"SID=secret","User-Agent":"UA"},"formats":[{"format_id":"137","ext":"mp4","vcodec":"avc1.640028","acodec":"none","width":1920,"height":1080,"cookies":"FMT_SECRET=2","http_headers":{"cookie":"F=secret"}},{"format_id":"140","ext":"m4a","vcodec":"none","acodec":"mp4a.40.2","abr":128}]}` + "`" + `)
			return
		}
	}

	// Download mode
	if mode == "fail_info_json_403" && hasLoadInfo {
		fmt.Fprintln(os.Stderr, "ERROR: HTTP Error 403: Forbidden (expired cached url)")
		os.Exit(1)
	}
	if hasLoadInfo && infoFile != "" {
		raw, err := os.ReadFile(infoFile)
		if err != nil {
			fmt.Fprintf(os.Stderr, "ERROR: cannot read info json: %v\n", err)
			os.Exit(1)
		}
		low := strings.ToLower(string(raw))
		if strings.Contains(low, "secret") {
			fmt.Fprintln(os.Stderr, "ERROR: leaked plaintext cookie in info json")
			os.Exit(1)
		}
	}
	if outDir == "" {
		outDir = "."
	}
	outPath := filepath.Join(outDir, "Demo Video [1080P].mp4")
	if err := os.WriteFile(outPath, []byte("fake-mp4-payload"), 0o644); err != nil {
		fmt.Fprintf(os.Stderr, "ERROR: write output: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("SIFTPATH|%s\n", outPath)
}
`
	if err := os.WriteFile(src, []byte(code), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("go", "build", "-o", bin, src)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build fake-ytdlp: %v\n%s", err, string(out))
	}
	return bin
}

func readFakeYtdlpCalls(t *testing.T, logFile string) [][]string {
	t.Helper()
	raw, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatalf("read fake-ytdlp log: %v", err)
	}
	var calls [][]string
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var rec struct {
			Args []string `json:"args"`
		}
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("unmarshal log line %q: %v", line, err)
		}
		calls = append(calls, rec.Args)
	}
	return calls
}

// Item 1a: Cookie sanitization on cached yt-dlp info JSON.
func TestInfoJSONSanitizeStripsCookies(t *testing.T) {
	raw := []byte(`{
		"id": "abc",
		"title": "Video",
		"cookies": "SESSDATA=topsecret",
		"http_headers": {
			"User-Agent": "Mozilla/5.0",
			"Cookie": "SID=secret1",
			"set-cookie": "a=b"
		},
		"formats": [
			{
				"format_id": "137",
				"url": "https://cdn.example.com/v.mp4",
				"cookies": "FMT=secret2",
				"http_headers": {
					"cookie": "NESTED=secret3",
					"Referer": "https://example.com/"
				}
			}
		]
	}`)
	clean, ok := sanitizeInfoJSON(raw)
	if !ok {
		t.Fatal("expected sanitizeInfoJSON to succeed")
	}
	low := strings.ToLower(string(clean))
	for _, leaked := range []string{"sessdata", "topsecret", "secret1", "secret2", "secret3", `"cookie"`, `"cookies"`, `"set-cookie"`} {
		if strings.Contains(low, leaked) {
			t.Fatalf("sanitized info JSON leaked %q: %s", leaked, string(clean))
		}
	}
	var parsed map[string]any
	if err := json.Unmarshal(clean, &parsed); err != nil {
		t.Fatalf("re-parse sanitized JSON: %v", err)
	}
	if parsed["id"] != "abc" || parsed["title"] != "Video" {
		t.Fatalf("expected non-cookie fields preserved, got %+v", parsed)
	}
}

// Item 1b: 3-minute TTL expiration, proxy mismatch invalidation, and Shutdown cleanup.
func TestInfoJSONCacheTTLProxyAndShutdown(t *testing.T) {
	me, _, _, _, _ := newSectionTestEngine(t)
	curTime := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	me.nowFn = func() time.Time { return curTime }

	sample := []byte(`{"id":"v1","title":"Cached","cookies":"SECRET"}`)
	me.storeInfoJSON("vid-1", "http://127.0.0.1:7890", sample)

	// Hit within 3 minutes with matching proxy
	curTime = curTime.Add(2*time.Minute + 59*time.Second)
	got, ok := me.getInfoJSON("vid-1", "http://127.0.0.1:7890")
	if !ok || len(got) == 0 {
		t.Fatal("expected cache hit before 3m TTL")
	}
	if strings.Contains(strings.ToLower(string(got)), "secret") {
		t.Fatalf("cached JSON must not contain cookies: %s", string(got))
	}

	// Miss when proxy changed
	if _, ok := me.getInfoJSON("vid-1", ""); ok {
		t.Fatal("expected cache miss when proxy changed")
	}

	// Miss once 3-minute TTL elapses
	curTime = curTime.Add(2 * time.Second)
	if _, ok := me.getInfoJSON("vid-1", "http://127.0.0.1:7890"); ok {
		t.Fatal("expected cache miss after 3m TTL")
	}

	// Shutdown clears cache
	me.storeInfoJSON("vid-2", "", sample)
	me.Shutdown()
	if _, ok := me.getInfoJSON("vid-2", ""); ok {
		t.Fatal("expected Shutdown to clear infoCache")
	}
}

// Item 1c: End-to-end --load-info-json fast-start, expired/403 fallback to URL, and revived bypass.
func TestYtdlpInfoJSONFastStartFallbackAndRevived(t *testing.T) {
	t.Setenv("HTTP_PROXY", "")
	t.Setenv("HTTPS_PROXY", "")
	t.Setenv("ALL_PROXY", "")
	t.Setenv("http_proxy", "")
	t.Setenv("https_proxy", "")
	t.Setenv("all_proxy", "")

	// 1. Fresh parse -> download within 3 minutes uses --load-info-json (without URL)
	log1 := filepath.Join(t.TempDir(), "calls1.jsonl")
	fake1 := buildFakeYtdlp(t, log1, "ok")
	me1, _, _, _, _ := newSectionTestEngine(t)
	me1.ytdlpFinder = func() string { return fake1 }

	var parsedVid *ParsedVideo
	parsedCh := make(chan *ParsedVideo, 1)
	me1.emit = func(ev string, data any) {
		if ev == "parseResult" {
			if m, ok := data.(map[string]any); ok {
				if v, ok := m["video"].(*ParsedVideo); ok {
					parsedCh <- v
				}
			}
		}
	}
	me1.SubmitParse([]string{"https://example.com/watch?v=demo123"}, false, nil)
	select {
	case parsedVid = <-parsedCh:
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for parseResult")
	}

	task1, err := me1.AddDownload(DownloadRequest{VideoID: parsedVid.VideoID, OptionIndex: 0})
	if err != nil {
		t.Fatalf("AddDownload: %v", err)
	}
	res1 := waitForMediaTaskTerminal(t, me1, task1.ID, 15*time.Second)
	if res1.Status != "done" {
		t.Fatalf("expected done via --load-info-json, got %+v", res1)
	}
	calls1 := readFakeYtdlpCalls(t, log1)
	if len(calls1) != 2 {
		t.Fatalf("expected 2 yt-dlp invocations (1 parse + 1 fast download), got %d: %+v", len(calls1), calls1)
	}
	dlArgs1 := calls1[1]
	if !slices.Contains(dlArgs1, "--load-info-json") {
		t.Fatalf("expected --load-info-json in fast download args, got %v", dlArgs1)
	}
	if slices.Contains(dlArgs1, "https://example.com/watch?v=demo123") {
		t.Fatalf("must not pass raw URL alongside --load-info-json: %v", dlArgs1)
	}

	// Verify temp info json file was cleaned up immediately
	infoIdx := slices.Index(dlArgs1, "--load-info-json")
	if infoIdx >= 0 && infoIdx+1 < len(dlArgs1) {
		if _, err := os.Stat(dlArgs1[infoIdx+1]); !os.IsNotExist(err) {
			t.Fatalf("expected temp info json %s to be deleted after download, err=%v", dlArgs1[infoIdx+1], err)
		}
	}

	// 2. When --load-info-json fails with 403, automatically falls back to raw URL and succeeds
	log2 := filepath.Join(t.TempDir(), "calls2.jsonl")
	fake2 := buildFakeYtdlp(t, log2, "fail_info_json_403")
	me2, _, _, _, _ := newSectionTestEngine(t)
	me2.ytdlpFinder = func() string { return fake2 }
	parsedCh2 := make(chan *ParsedVideo, 1)
	me2.emit = func(ev string, data any) {
		if ev == "parseResult" {
			if m, ok := data.(map[string]any); ok {
				if v, ok := m["video"].(*ParsedVideo); ok {
					parsedCh2 <- v
				}
			}
		}
	}
	me2.SubmitParse([]string{"https://example.com/watch?v=demo123"}, false, nil)
	var parsedVid2 *ParsedVideo
	select {
	case parsedVid2 = <-parsedCh2:
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for parseResult 2")
	}
	task2, err := me2.AddDownload(DownloadRequest{VideoID: parsedVid2.VideoID, OptionIndex: 0})
	if err != nil {
		t.Fatalf("AddDownload 2: %v", err)
	}
	res2 := waitForMediaTaskTerminal(t, me2, task2.ID, 15*time.Second)
	if res2.Status != "done" {
		t.Fatalf("expected seamless fallback to succeed, got %+v", res2)
	}
	calls2 := readFakeYtdlpCalls(t, log2)
	if len(calls2) != 3 {
		t.Fatalf("expected 3 yt-dlp calls (parse + failed info-json + fallback URL), got %d: %+v", len(calls2), calls2)
	}
	if !slices.Contains(calls2[1], "--load-info-json") {
		t.Fatalf("second call should try --load-info-json, got %v", calls2[1])
	}
	if slices.Contains(calls2[2], "--load-info-json") || !slices.Contains(calls2[2], "https://example.com/watch?v=demo123") {
		t.Fatalf("third call should fall back to raw URL without --load-info-json, got %v", calls2[2])
	}

	// 3. Revived task MUST bypass infoCache and use original URL directly
	log3 := filepath.Join(t.TempDir(), "calls3.jsonl")
	fake3 := buildFakeYtdlp(t, log3, "ok")
	me3, _, dlDir3, _, _ := newSectionTestEngine(t)
	me3.ytdlpFinder = func() string { return fake3 }
	me3.storeInfoJSON("vid-rev", "", []byte(`{"id":"demo123","title":"Rev"}`))
	pkgDir := filepath.Join(dlDir3, "revived-pkg")
	if err := os.MkdirAll(pkgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	revTask := &MediaTask{
		ID: "vid-99", NumericID: 99, Engine: "media", Title: "Rev", Platform: "YouTube",
		URL: "https://example.com/watch?v=demo123", Kind: "video", Status: "queued",
		OutDir: pkgDir, PackageDir: pkgDir, videoID: "vid-rev", revived: true,
		option: QualityOption{Format: "137+140", Kind: "video", Tag: "1080P"},
	}
	me3.mu.Lock()
	me3.tasks[99] = revTask
	me3.taskOrder = []int64{99}
	me3.startTaskLocked(revTask)
	me3.mu.Unlock()
	res3 := waitForMediaTaskTerminal(t, me3, "vid-99", 15*time.Second)
	if res3.Status != "done" {
		t.Fatalf("expected revived task done, got %+v", res3)
	}
	calls3 := readFakeYtdlpCalls(t, log3)
	if len(calls3) != 1 || slices.Contains(calls3[0], "--load-info-json") || !slices.Contains(calls3[0], "https://example.com/watch?v=demo123") {
		t.Fatalf("revived task must skip --load-info-json and pass URL, got %+v", calls3)
	}
}

// Item 2a: yt-dlp robust acceleration flags and --limit-rate wiring.
func TestBuildYtdlpDownloadArgsPerfAndLimit(t *testing.T) {
	baseTask := &MediaTask{
		URL:        "https://www.youtube.com/watch?v=abc",
		PackageDir: "/tmp/pkg",
		option:     QualityOption{Format: "137+140", Kind: "video", Tag: "1080P"},
	}
	s := DefaultSettings()
	s.FragmentThreads = 6
	s.SpeedLimitKBPS = 5120

	// Regular download: includes --http-chunk-size 10M, --retries 5, --fragment-retries 5, --limit-rate 5120K
	regularArgs := buildYtdlpDownloadArgs(baseTask, s, "/tmp/pkg/out.%(ext)s", "", "", "", JSRuntimeInfo{}, "")
	assertFlagPair := func(args []string, flag, want string) {
		t.Helper()
		idx := slices.Index(args, flag)
		if idx < 0 || idx+1 >= len(args) || args[idx+1] != want {
			t.Fatalf("expected %s %s in %v", flag, want, args)
		}
	}
	assertFlagPair(regularArgs, "--http-chunk-size", "10M")
	assertFlagPair(regularArgs, "--retries", "5")
	assertFlagPair(regularArgs, "--fragment-retries", "5")
	assertFlagPair(regularArgs, "--limit-rate", "5120K")
	if regularArgs[len(regularArgs)-1] != baseTask.URL {
		t.Fatalf("expected URL at end, got %v", regularArgs)
	}

	// Section clip + unlimited speed + cached info-json: omits --http-chunk-size and --limit-rate, uses --load-info-json
	clipTask := *baseTask
	clipTask.Section = []float64{10, 30}
	s.SpeedLimitKBPS = 0
	clipArgs := buildYtdlpDownloadArgs(&clipTask, s, "/tmp/pkg/out.%(ext)s", "", "", "", JSRuntimeInfo{}, "/tmp/sift-info.json")
	if slices.Contains(clipArgs, "--http-chunk-size") {
		t.Fatalf("section clip must not pass --http-chunk-size: %v", clipArgs)
	}
	if slices.Contains(clipArgs, "--limit-rate") {
		t.Fatalf("unlimited speed must not pass --limit-rate: %v", clipArgs)
	}
	assertFlagPair(clipArgs, "--retries", "5")
	assertFlagPair(clipArgs, "--fragment-retries", "5")
	assertFlagPair(clipArgs, "--load-info-json", "/tmp/sift-info.json")
	if slices.Contains(clipArgs, baseTask.URL) {
		t.Fatalf("must not pass URL when --load-info-json is used: %v", clipArgs)
	}
}

// Item 2b: Native stream multi-connection Range download (>8MB), non-Range fallback, small-file fallback, pause/resume & cleanup.
func TestNativeStreamMultiConnFallbackResumeAndCleanup(t *testing.T) {
	t.Setenv("HTTP_PROXY", "")
	t.Setenv("HTTPS_PROXY", "")
	t.Setenv("ALL_PROXY", "")
	t.Setenv("http_proxy", "")
	t.Setenv("https_proxy", "")
	t.Setenv("all_proxy", "")

	// Build deterministic 9 MiB (> 8 MiB threshold) payload
	const bigSize = 9 << 20
	bigPayload := make([]byte, bigSize)
	for i := range bigPayload {
		bigPayload[i] = byte((i*31 + 17) & 0xff)
	}
	wantBigSum := sha256.Sum256(bigPayload)

	smallPayload := bytes.Repeat([]byte("SIFT-SMALL-STREAM-"), 16*1024) // ~288 KiB
	wantSmallSum := sha256.Sum256(smallPayload)

	var rangeHits atomic.Int32
	var noRangeHits atomic.Int32
	var smallRangeHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/big-range.mp4":
			if r.Header.Get("Range") != "" && r.Header.Get("Range") != "bytes=0-0" {
				rangeHits.Add(1)
			}
			w.Header().Set("Content-Type", "video/mp4")
			http.ServeContent(w, r, "big-range.mp4", time.Unix(1700000000, 0), bytes.NewReader(bigPayload))
		case "/big-norange.mp4":
			noRangeHits.Add(1)
			w.Header().Set("Content-Type", "video/mp4")
			w.Header().Set("Accept-Ranges", "none")
			w.Header().Set("Content-Length", fmt.Sprintf("%d", len(bigPayload)))
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(bigPayload)
		case "/small-range.mp4":
			if r.Header.Get("Range") != "" && r.Header.Get("Range") != "bytes=0-0" {
				smallRangeHits.Add(1)
			}
			w.Header().Set("Content-Type", "video/mp4")
			http.ServeContent(w, r, "small-range.mp4", time.Unix(1700000000, 0), bytes.NewReader(smallPayload))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	// Subtest 1: >8 MiB Range-capable stream upgrades to multi-connection engine.Download
	t.Run("LargeRangeMultiConn", func(t *testing.T) {
		rangeHits.Store(0)
		me, _, _, _, _ := newSectionTestEngine(t)
		if _, err := me.settings.Update(map[string]any{"connections": 4}); err != nil {
			t.Fatal(err)
		}
		vid := me.buildParsedVideoFromNative(srv.URL+"/post", &NativeExtractResult{
			VKey: "native:big-range", Platform: "小红书",
			Post:    PostMeta{Title: "Big Range Video", Platform: "小红书"},
			Streams: []DirectStream{{FormatID: "hd", Tag: "1080P", Kind: "video", Ext: "mp4", URL: srv.URL + "/big-range.mp4"}},
		}, nil)
		me.mu.Lock()
		me.videos[vid.VideoID] = vid
		me.mu.Unlock()

		task, err := me.AddDownload(DownloadRequest{VideoID: vid.VideoID, OptionIndex: 0})
		if err != nil {
			t.Fatal(err)
		}
		done := waitForMediaTaskTerminal(t, me, task.ID, 30*time.Second)
		if done.Status != "done" {
			t.Fatalf("expected done, got %+v", done)
		}
		if rangeHits.Load() < 2 {
			t.Fatalf("expected multi-connection Range requests (>=2), got %d", rangeHits.Load())
		}
		got, err := os.ReadFile(done.Filepath)
		if err != nil {
			t.Fatal(err)
		}
		gotSum := sha256.Sum256(got)
		if gotSum != wantBigSum {
			t.Fatalf("SHA-256 mismatch: got %s want %s", hex.EncodeToString(gotSum[:]), hex.EncodeToString(wantBigSum[:]))
		}
		// Ensure no .part or .state.json leftovers exist
		entries, err := os.ReadDir(done.PackageDir)
		if err != nil {
			t.Fatal(err)
		}
		for _, ent := range entries {
			if strings.HasSuffix(ent.Name(), ".part") || strings.HasSuffix(ent.Name(), ".state.json") {
				t.Fatalf("leftover temp file after multi-conn download: %s", ent.Name())
			}
		}
		// Remove with deleteFile=true cleans file and package dir
		if deleted, err := me.RemoveTask(done.ID, true, true, nil); err != nil || !deleted {
			t.Fatalf("RemoveTask(deleteFile=true): deleted=%v err=%v", deleted, err)
		}
		if _, err := os.Stat(done.PackageDir); !os.IsNotExist(err) {
			t.Fatalf("expected empty package dir removed after RemoveTask, err=%v", err)
		}
	})

	// Subtest 2: >8 MiB stream with Accept-Ranges: none falls back cleanly to streamToFile
	t.Run("LargeNoRangeFallback", func(t *testing.T) {
		noRangeHits.Store(0)
		me, _, _, _, _ := newSectionTestEngine(t)
		vid := me.buildParsedVideoFromNative(srv.URL+"/post2", &NativeExtractResult{
			VKey: "native:big-norange", Platform: "抖音",
			Post:    PostMeta{Title: "Big NoRange Video", Platform: "抖音"},
			Streams: []DirectStream{{FormatID: "hd", Tag: "1080P", Kind: "video", Ext: "mp4", URL: srv.URL + "/big-norange.mp4"}},
		}, nil)
		me.mu.Lock()
		me.videos[vid.VideoID] = vid
		me.mu.Unlock()

		task, err := me.AddDownload(DownloadRequest{VideoID: vid.VideoID, OptionIndex: 0})
		if err != nil {
			t.Fatal(err)
		}
		done := waitForMediaTaskTerminal(t, me, task.ID, 30*time.Second)
		if done.Status != "done" {
			t.Fatalf("expected done via fallback, got %+v", done)
		}
		got, err := os.ReadFile(done.Filepath)
		if err != nil {
			t.Fatal(err)
		}
		if sha256.Sum256(got) != wantBigSum {
			t.Fatal("SHA-256 mismatch on no-range fallback")
		}
	})

	// Subtest 3: Small (<8 MiB) file stays on single-connection streamToFile
	t.Run("SmallFileSingleConn", func(t *testing.T) {
		smallRangeHits.Store(0)
		me, _, _, _, _ := newSectionTestEngine(t)
		vid := me.buildParsedVideoFromNative(srv.URL+"/post3", &NativeExtractResult{
			VKey: "native:small-range", Platform: "快手",
			Post:    PostMeta{Title: "Small Range Video", Platform: "快手"},
			Streams: []DirectStream{{FormatID: "hd", Tag: "720P", Kind: "video", Ext: "mp4", URL: srv.URL + "/small-range.mp4"}},
		}, nil)
		me.mu.Lock()
		me.videos[vid.VideoID] = vid
		me.mu.Unlock()

		task, err := me.AddDownload(DownloadRequest{VideoID: vid.VideoID, OptionIndex: 0})
		if err != nil {
			t.Fatal(err)
		}
		done := waitForMediaTaskTerminal(t, me, task.ID, 15*time.Second)
		if done.Status != "done" {
			t.Fatalf("expected done, got %+v", done)
		}
		if smallRangeHits.Load() != 0 {
			t.Fatalf("small file (<8 MiB) should not split into multi-conn ranges, got %d range hits", smallRangeHits.Load())
		}
		got, err := os.ReadFile(done.Filepath)
		if err != nil {
			t.Fatal(err)
		}
		if sha256.Sum256(got) != wantSmallSum {
			t.Fatal("SHA-256 mismatch on small file")
		}
	})

	// Subtest 4: Multi-connection pause & resume restores state and produces exact bytes
	t.Run("MultiConnPauseResume", func(t *testing.T) {
		var allowFinish atomic.Bool
		chunkSent := make(chan struct{}, 1)
		throttledSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Range") == "bytes=0-0" {
				http.ServeContent(w, r, "big.mp4", time.Unix(1700000000, 0), bytes.NewReader(bigPayload))
				return
			}
			// Serve partial chunk then pause if not yet allowed to finish
			if !allowFinish.Load() {
				var start, end int64
				if _, err := fmt.Sscanf(r.Header.Get("Range"), "bytes=%d-%d", &start, &end); err == nil && start < int64(len(bigPayload)) {
					if end >= int64(len(bigPayload)) {
						end = int64(len(bigPayload)) - 1
					}
					w.Header().Set("Accept-Ranges", "bytes")
					w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(bigPayload)))
					w.Header().Set("Content-Length", fmt.Sprintf("%d", end-start+1))
					w.WriteHeader(http.StatusPartialContent)
					first := min(int64(64*1024), end-start+1)
					_, _ = w.Write(bigPayload[start : start+first])
					if fl, ok := w.(http.Flusher); ok {
						fl.Flush()
					}
					select {
					case chunkSent <- struct{}{}:
					default:
					}
					<-r.Context().Done()
					return
				}
			}
			http.ServeContent(w, r, "big.mp4", time.Unix(1700000000, 0), bytes.NewReader(bigPayload))
		}))
		defer throttledSrv.Close()

		me, _, _, _, _ := newSectionTestEngine(t)
		if _, err := me.settings.Update(map[string]any{"connections": 4}); err != nil {
			t.Fatal(err)
		}
		vid := me.buildParsedVideoFromNative(throttledSrv.URL+"/post", &NativeExtractResult{
			VKey: "native:pause-resume", Platform: "X",
			Post:    PostMeta{Title: "Pause Resume Video", Platform: "X"},
			Streams: []DirectStream{{FormatID: "hd", Tag: "1080P", Kind: "video", Ext: "mp4", URL: throttledSrv.URL + "/big.mp4"}},
		}, nil)
		me.mu.Lock()
		me.videos[vid.VideoID] = vid
		me.mu.Unlock()

		task, err := me.AddDownload(DownloadRequest{VideoID: vid.VideoID, OptionIndex: 0})
		if err != nil {
			t.Fatal(err)
		}
		select {
		case <-chunkSent:
		case <-time.After(10 * time.Second):
			t.Fatal("timed out waiting for multi-conn stream chunk")
		}
		if _, err := me.PauseTask(task.ID); err != nil {
			t.Fatalf("PauseTask: %v", err)
		}
		// Wait for paused state & checkpoint file
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			me.mu.RLock()
			cur := me.tasks[task.NumericID]
			st, active := cur.Status, cur.doneCh != nil
			me.mu.RUnlock()
			if st == "paused" && !active {
				break
			}
			time.Sleep(25 * time.Millisecond)
		}
		entries, err := os.ReadDir(task.PackageDir)
		if err != nil {
			t.Fatal(err)
		}
		hasState := false
		for _, ent := range entries {
			if strings.HasSuffix(ent.Name(), ".state.json") {
				hasState = true
			}
		}
		if !hasState {
			t.Fatalf("expected multi-conn .state.json checkpoint after pause, entries=%v", entries)
		}

		// Resume and finish cleanly
		allowFinish.Store(true)
		if _, err := me.ResumeTask(task.ID); err != nil {
			t.Fatalf("ResumeTask: %v", err)
		}
		resumed := waitForMediaTaskTerminal(t, me, task.ID, 30*time.Second)
		if resumed.Status != "done" {
			t.Fatalf("expected done after resume, got %+v", resumed)
		}
		got, err := os.ReadFile(resumed.Filepath)
		if err != nil {
			t.Fatal(err)
		}
		if sha256.Sum256(got) != wantBigSum {
			t.Fatal("SHA-256 mismatch after multi-conn pause/resume")
		}
	})
}

// Item 3a: Gallery 6-worker image download + concurrent webpage screenshot + cancellation safety.
func TestGalleryConcurrentScreenshotAndCancelSafety(t *testing.T) {
	t.Setenv("HTTP_PROXY", "")
	t.Setenv("HTTPS_PROXY", "")
	t.Setenv("ALL_PROXY", "")
	t.Setenv("http_proxy", "")
	t.Setenv("https_proxy", "")
	t.Setenv("all_proxy", "")

	// Subtest 1: Images (6x 150ms) and screenshot (300ms) run concurrently -> wall time < 550ms (vs ~1200ms serial)
	t.Run("ConcurrentImagesAndScreenshot", func(t *testing.T) {
		var inFlight atomic.Int32
		var maxInFlight atomic.Int32
		imgSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			cur := inFlight.Add(1)
			for {
				prev := maxInFlight.Load()
				if cur <= prev || maxInFlight.CompareAndSwap(prev, cur) {
					break
				}
			}
			defer inFlight.Add(-1)
			time.Sleep(150 * time.Millisecond)
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write([]byte("fake-jpg-bytes"))
		}))
		defer imgSrv.Close()

		me, _, _, _, _ := newSectionTestEngine(t)
		var shotStarted atomic.Bool
		me.screenshotFn = func(ctx context.Context, targetURL, destPath string, cookies []NetscapeCookie) error {
			shotStarted.Store(true)
			select {
			case <-time.After(300 * time.Millisecond):
				return os.WriteFile(destPath, []byte("fake-png-screenshot"), 0o644)
			case <-ctx.Done():
				return ctx.Err()
			}
		}

		imgs := make([]GalleryImage, 6)
		for i := range imgs {
			imgs[i] = GalleryImage{URL: fmt.Sprintf("%s/img-%d.jpg", imgSrv.URL, i), Ext: "jpg"}
		}
		vid := me.buildParsedVideoFromNative(imgSrv.URL+"/post", &NativeExtractResult{
			VKey: "native:gal-conc", Platform: "小红书", IsGallery: true,
			Post:   PostMeta{Title: "Concurrent Gallery", Platform: "小红书", WebpageURL: imgSrv.URL + "/post"},
			Images: imgs,
		}, nil)
		me.mu.Lock()
		me.videos[vid.VideoID] = vid
		me.mu.Unlock()

		start := time.Now()
		task, err := me.AddDownload(DownloadRequest{VideoID: vid.VideoID, OptionIndex: 0})
		if err != nil {
			t.Fatal(err)
		}
		done := waitForMediaTaskTerminal(t, me, task.ID, 15*time.Second)
		elapsed := time.Since(start)
		if done.Status != "done" {
			t.Fatalf("expected done, got %+v", done)
		}
		if !shotStarted.Load() {
			t.Fatal("expected screenshotFn to execute")
		}
		if maxInFlight.Load() < 5 {
			t.Fatalf("expected gallery concurrency >4 (up to 6), maxInFlight=%d", maxInFlight.Load())
		}
		// Serial would be at least 2*150ms (4-concurrency batches) + 300ms screenshot = 600ms+.
		// Concurrent 6 workers + parallel screenshot finishes in ~300-450ms.
		if elapsed > 700*time.Millisecond {
			t.Fatalf("expected concurrent gallery + screenshot to overlap (<700ms), took %v", elapsed)
		}
		mdBytes, err := os.ReadFile(done.Filepath)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(mdBytes), "screenshot.png") {
			t.Fatalf("expected Markdown to link screenshot.png: %s", string(mdBytes))
		}
	})

	// Subtest 2: Canceling gallery task promptly cancels in-flight screenshot goroutine
	t.Run("CancelStopsScreenshotPromptly", func(t *testing.T) {
		release := make(chan struct{})
		defer close(release)
		imgStarted := make(chan struct{}, 1)
		shotCanceled := make(chan struct{}, 1)

		imgSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			select {
			case imgStarted <- struct{}{}:
			default:
			}
			select {
			case <-r.Context().Done():
			case <-release:
			}
		}))
		defer imgSrv.Close()

		me, _, _, _, _ := newSectionTestEngine(t)
		me.screenshotFn = func(ctx context.Context, _, _ string, _ []NetscapeCookie) error {
			<-ctx.Done()
			select {
			case shotCanceled <- struct{}{}:
			default:
			}
			return ctx.Err()
		}

		vid := me.buildParsedVideoFromNative(imgSrv.URL+"/post", &NativeExtractResult{
			VKey: "native:gal-cancel", Platform: "小红书", IsGallery: true,
			Post:   PostMeta{Title: "Cancel Gallery", Platform: "小红书", WebpageURL: imgSrv.URL + "/post"},
			Images: []GalleryImage{{URL: imgSrv.URL + "/slow.jpg", Ext: "jpg"}},
		}, nil)
		me.mu.Lock()
		me.videos[vid.VideoID] = vid
		me.mu.Unlock()

		task, err := me.AddDownload(DownloadRequest{VideoID: vid.VideoID, OptionIndex: 0})
		if err != nil {
			t.Fatal(err)
		}
		select {
		case <-imgStarted:
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for gallery image start")
		}
		if _, err := me.CancelTask(task.ID); err != nil {
			t.Fatal(err)
		}
		select {
		case <-shotCanceled:
		case <-time.After(5 * time.Second):
			t.Fatal("screenshot goroutine was not canceled promptly")
		}
		res := waitForMediaTaskTerminal(t, me, task.ID, 5*time.Second)
		if res.Status != "canceled" {
			t.Fatalf("expected canceled, got %+v", res)
		}
	})

	// Subtest 3: All images failing cancels hanging screenshot immediately
	t.Run("AllImagesFailCancelsScreenshot", func(t *testing.T) {
		failSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusNotFound)
		}))
		defer failSrv.Close()

		shotCanceled := make(chan struct{}, 1)
		me, _, _, _, _ := newSectionTestEngine(t)
		me.screenshotFn = func(ctx context.Context, _, _ string, _ []NetscapeCookie) error {
			<-ctx.Done()
			select {
			case shotCanceled <- struct{}{}:
			default:
			}
			return ctx.Err()
		}

		vid := me.buildParsedVideoFromNative(failSrv.URL+"/post", &NativeExtractResult{
			VKey: "native:gal-fail", Platform: "小红书", IsGallery: true,
			Post:   PostMeta{Title: "Fail Gallery", Platform: "小红书", WebpageURL: failSrv.URL + "/post"},
			Images: []GalleryImage{{URL: failSrv.URL + "/404.jpg", Ext: "jpg"}},
		}, nil)
		me.mu.Lock()
		me.videos[vid.VideoID] = vid
		me.mu.Unlock()

		task, err := me.AddDownload(DownloadRequest{VideoID: vid.VideoID, OptionIndex: 0})
		if err != nil {
			t.Fatal(err)
		}
		res := waitForMediaTaskTerminal(t, me, task.ID, 5*time.Second)
		if res.Status != "failed" {
			t.Fatalf("expected failed, got %+v", res)
		}
		select {
		case <-shotCanceled:
		case <-time.After(2 * time.Second):
			t.Fatal("expected hanging screenshot canceled when all images fail")
		}
	})
}

// Item 3b: Video post-processing runs subtitle fetch & Bilibili danmaku XML export concurrently
// and scanSubtitleFiles excludes concurrent <stem>.ass danmaku file.
func TestVideoPostProcessConcurrentSubsAndDanmaku(t *testing.T) {
	t.Setenv("HTTP_PROXY", "")
	t.Setenv("HTTPS_PROXY", "")
	t.Setenv("ALL_PROXY", "")

	// 1. scanSubtitleFiles skips exact <stem>.ass (danmaku) while matching <stem>.zh-CN.srt
	dir := t.TempDir()
	for _, name := range []string{"Demo.mp4", "Demo.ass", "Demo.zh-CN.srt", "Demo.en.vtt"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	found := scanSubtitleFiles(dir, "Demo.")
	if len(found) != 2 {
		t.Fatalf("expected 2 subtitle files excluding Demo.ass, got %v", found)
	}
	for _, fp := range found {
		if filepath.Base(fp) == "Demo.ass" {
			t.Fatalf("scanSubtitleFiles must not include danmaku file Demo.ass: %v", found)
		}
	}

	// 2. Concurrent overlap verification with barrier (only unblocks if both run simultaneously!)
	logFile := filepath.Join(t.TempDir(), "bili-calls.jsonl")
	fakeYtdlp := buildFakeYtdlp(t, logFile, "ok")
	me, _, _, _, _ := newSectionTestEngine(t)
	me.ytdlpFinder = func() string { return fakeYtdlp }
	if _, err := me.settings.Update(map[string]any{
		"save_subs":    true,
		"save_danmaku": true,
		"burn_danmaku": false,
	}); err != nil {
		t.Fatal(err)
	}

	subsEntered := make(chan struct{})
	dmEntered := make(chan struct{})
	var bothOverlapped atomic.Bool

	me.subtitleFn = func(ctx context.Context, task *MediaTask, s Settings, finalPath, ytdlp, ffDir, ckFile, effProxy string, rt JSRuntimeInfo) subtitleDownloadResult {
		close(subsEntered)
		select {
		case <-dmEntered:
			bothOverlapped.Store(true)
		case <-time.After(3 * time.Second):
		}
		subPath := strings.TrimSuffix(finalPath, filepath.Ext(finalPath)) + ".zh-CN.srt"
		_ = os.WriteFile(subPath, []byte("1\n00:00:00,000 --> 00:00:02,000\nhello\n"), 0o644)
		return subtitleDownloadResult{Saved: []string{subPath}}
	}
	me.danmakuFn = func(ctx context.Context, pageURL string, cid int64, videoPath, proxyStr string) (string, error) {
		close(dmEntered)
		select {
		case <-subsEntered:
			bothOverlapped.Store(true)
		case <-time.After(3 * time.Second):
		}
		assPath := strings.TrimSuffix(videoPath, filepath.Ext(videoPath)) + ".ass"
		if err := os.WriteFile(assPath, []byte("[Script Info]\n"), 0o644); err != nil {
			return "", err
		}
		return assPath, nil
	}

	vid := &ParsedVideo{
		VideoID: "vid-bili-post", URL: "https://www.bilibili.com/video/BV1test", WebpageURL: "https://www.bilibili.com/video/BV1test",
		Title: "Bili Parallel Post", Platform: "B站", ContentType: "video", VKey: "BiliBili:BV1test",
		HasSubs: true, HasDanmaku: true,
		Options: []QualityOption{{Index: 0, Tag: "1080P", Format: "137+140", Kind: "video"}},
	}
	me.mu.Lock()
	me.videos[vid.VideoID] = vid
	me.mu.Unlock()

	saveTrue := true
	task, err := me.AddDownload(DownloadRequest{
		VideoID: vid.VideoID, OptionIndex: 0,
		SaveSubs: &saveTrue, SaveDanmaku: &saveTrue,
	})
	if err != nil {
		t.Fatal(err)
	}
	done := waitForMediaTaskTerminal(t, me, task.ID, 15*time.Second)
	if done.Status != "done" {
		t.Fatalf("expected done, got %+v", done)
	}
	if !bothOverlapped.Load() {
		t.Fatal("expected subtitle fetch and danmaku XML export to execute concurrently")
	}
	if done.SubtitleStatus != "saved" {
		t.Fatalf("expected subtitleStatus=saved, got %q", done.SubtitleStatus)
	}
	hasSRT, hasASS := false, false
	for _, ex := range done.Extras {
		if strings.HasSuffix(ex, ".srt") {
			hasSRT = true
		}
		if strings.HasSuffix(ex, ".ass") {
			hasASS = true
		}
	}
	if !hasSRT || !hasASS {
		t.Fatalf("expected both .srt and .ass in Extras, got %v", done.Extras)
	}
}

// Item 4: Shared *http.Transport pooling per normalized proxy.
func TestSharedHTTPTransportReuseByProxy(t *testing.T) {
	t.Setenv("HTTP_PROXY", "")
	t.Setenv("HTTPS_PROXY", "")
	t.Setenv("ALL_PROXY", "")
	t.Setenv("http_proxy", "")
	t.Setenv("https_proxy", "")
	t.Setenv("all_proxy", "")

	c1 := NewHTTPClient("http://127.0.0.1:7890", 10*time.Second)
	c2 := NewHTTPClient("  http://127.0.0.1:7890 ", 30*time.Second)
	if c1.Transport != c2.Transport {
		t.Fatal("expected identical proxy strings (with different timeouts) to share the same *http.Transport")
	}
	if c1.Timeout != 10*time.Second || c2.Timeout != 30*time.Second {
		t.Fatalf("expected distinct client timeouts, got %v and %v", c1.Timeout, c2.Timeout)
	}

	s1 := NewHTTPClient("socks5h://127.0.0.1:1080", 15*time.Second)
	s2 := NewHTTPClient("socks5://127.0.0.1:1080", 5*time.Second)
	if s1.Transport != s2.Transport {
		t.Fatal("expected socks5h:// and socks5:// to normalize to the same shared *http.Transport")
	}
	if s1.Transport == c1.Transport {
		t.Fatal("expected different proxies to use distinct *http.Transport instances")
	}

	tr, ok := c1.Transport.(*http.Transport)
	if !ok || !tr.ForceAttemptHTTP2 || tr.MaxIdleConns < 64 || tr.MaxIdleConnsPerHost < 16 {
		t.Fatalf("unexpected general transport tuning: %+v", tr)
	}

	d1 := NewDownloadHTTPClient("http://127.0.0.1:7890")
	d2 := NewDownloadHTTPClient("http://127.0.0.1:7890")
	if d1.Transport != d2.Transport {
		t.Fatal("expected NewDownloadHTTPClient to share download transport per proxy")
	}
	dtr, ok := d1.Transport.(*http.Transport)
	if !ok || !dtr.DisableCompression || dtr.ForceAttemptHTTP2 {
		t.Fatalf("expected download transport to disable compression and HTTP/2, got %+v", dtr)
	}
}

// Item 5: Global speed_limit_kbps persistence, normalization, hot update, and actual throttling.
func TestSpeedLimitSettingsPersistenceAndThrottle(t *testing.T) {
	t.Setenv("HTTP_PROXY", "")
	t.Setenv("HTTPS_PROXY", "")
	t.Setenv("ALL_PROXY", "")
	t.Setenv("http_proxy", "")
	t.Setenv("https_proxy", "")
	t.Setenv("all_proxy", "")

	// 1. Settings normalization & persistence
	dir := t.TempDir()
	st := LoadSettings(dir)
	if st.Get().SpeedLimitKBPS != 0 {
		t.Fatalf("expected default speed_limit_kbps=0, got %d", st.Get().SpeedLimitKBPS)
	}
	updated, err := st.Update(map[string]any{"speed_limit_kbps": -50})
	if err != nil || updated.SpeedLimitKBPS != 0 {
		t.Fatalf("expected negative clamped to 0, got %d err=%v", updated.SpeedLimitKBPS, err)
	}
	updated, err = st.Update(map[string]any{"speed_limit_kbps": 99999999})
	if err != nil || updated.SpeedLimitKBPS != 1048576 {
		t.Fatalf("expected huge value clamped to 1048576, got %d err=%v", updated.SpeedLimitKBPS, err)
	}
	updated, err = st.Update(map[string]any{"speed_limit_kbps": 2048})
	if err != nil || updated.SpeedLimitKBPS != 2048 {
		t.Fatalf("expected 2048, got %d err=%v", updated.SpeedLimitKBPS, err)
	}
	reloaded := LoadSettings(dir)
	if reloaded.Get().SpeedLimitKBPS != 2048 {
		t.Fatalf("expected reloaded speed_limit_kbps=2048, got %d", reloaded.Get().SpeedLimitKBPS)
	}

	// 2. Live MediaEngine throttling enforcement on native stream (512 KiB at 256 KiB/s >= ~1.5s)
	payload := bytes.Repeat([]byte("R"), 512*1024)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "video/mp4")
		w.Header().Set("Accept-Ranges", "none")
		w.Header().Set("Content-Length", fmt.Sprintf("%d", len(payload)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(payload)
	}))
	defer srv.Close()

	me, _, _, _, _ := newSectionTestEngine(t)
	me.SetSpeedLimitKBPS(256)
	if got := me.SpeedLimitBytesPerSec(); got != 256*1024 {
		t.Fatalf("expected 262144 B/s, got %d", got)
	}

	vid := me.buildParsedVideoFromNative(srv.URL+"/v", &NativeExtractResult{
		VKey: "native:throttled", Platform: "微博",
		Post:    PostMeta{Title: "Throttled Stream", Platform: "微博"},
		Streams: []DirectStream{{FormatID: "hd", Tag: "720P", Kind: "video", Ext: "mp4", URL: srv.URL + "/v.mp4"}},
	}, nil)
	me.mu.Lock()
	me.videos[vid.VideoID] = vid
	me.mu.Unlock()

	t0 := time.Now()
	task, err := me.AddDownload(DownloadRequest{VideoID: vid.VideoID, OptionIndex: 0})
	if err != nil {
		t.Fatal(err)
	}
	done := waitForMediaTaskTerminal(t, me, task.ID, 15*time.Second)
	elapsed := time.Since(t0)
	if done.Status != "done" {
		t.Fatalf("expected throttled download done, got %+v", done)
	}
	// Burst is max(64 KiB, rate/4) = 64 KiB; remaining 448 KiB at 256 KiB/s takes ~1.75s.
	// Allow generous scheduling margin (>= 1.0s) so CI never flakes while still proving real throttling.
	if elapsed < 1000*time.Millisecond {
		t.Fatalf("expected 512 KiB at 256 KiB/s to be throttled (>=1.0s), finished too fast in %v", elapsed)
	}

	// Resetting to 0 disables throttling immediately
	me.SetSpeedLimitKBPS(0)
	if me.SpeedLimitBytesPerSec() != 0 {
		t.Fatalf("expected 0 after unlimiting, got %d", me.SpeedLimitBytesPerSec())
	}

	// Verify canceled context exits WaitN cleanly
	me.SetSpeedLimitKBPS(1)
	cctx, ccancel := context.WithCancel(context.Background())
	ccancel()
	if err := me.rateLimiter.WaitN(cctx, 256*1024); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled from throttled WaitN, got %v", err)
	}
}
