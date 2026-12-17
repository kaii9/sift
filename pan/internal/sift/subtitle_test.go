package sift

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestYtdlpClipSubtitlesAlignedToSection(t *testing.T) {
	fx := newWorkshopFixture(t, false)
	if fx.ytdlpBin == "" {
		t.Skip("yt-dlp not available")
	}

	dataDir := t.TempDir()
	dlDir := filepath.Join(dataDir, "downloads")
	settings := LoadSettings(dataDir)
	if _, err := settings.Update(map[string]any{
		"download_dir": dlDir,
		"notify_sound": false,
		"save_subs":    true,
		"sub_langs":    "all",
	}); err != nil {
		t.Fatal(err)
	}
	secrets := NewSecretStore(dataDir)
	thumbs := NewThumbCache(dataDir)
	hist, err := OpenHistory(dataDir, thumbs)
	if err != nil {
		t.Fatal(err)
	}
	defer hist.Close()

	parseCh := make(chan *ParsedVideo, 2)
	parseErrCh := make(chan string, 2)
	emit := func(ev string, data any) {
		m, _ := data.(map[string]any)
		switch ev {
		case "parseResult":
			if v, ok := m["video"].(*ParsedVideo); ok {
				parseCh <- v
			}
		case "parseError":
			if msg, ok := m["message"].(string); ok {
				parseErrCh <- msg
			}
		}
	}

	me := NewMediaEngine(dataDir, settings, secrets, hist, thumbs, nil, nil, nil, emit)
	defer me.Shutdown()

	me.SubmitParse([]string{fx.server.URL + "/lesson.html"}, false, nil)
	var parsed *ParsedVideo
	select {
	case parsed = <-parseCh:
	case msg := <-parseErrCh:
		t.Fatalf("parse lesson.html failed: %s", msg)
	case <-time.After(30 * time.Second):
		t.Fatal("timed out waiting for parseResult")
	}

	saveSubs := true
	task, err := me.AddDownload(DownloadRequest{
		VideoID:     parsed.VideoID,
		OptionIndex: 0,
		Section:     []float64{6, 10},
		Precise:     true,
		SaveSubs:    &saveSubs,
	})
	if err != nil {
		t.Fatalf("AddDownload: %v", err)
	}

	finished := waitForMediaTaskTerminal(t, me, task.ID, 45*time.Second)
	if finished.Status != "done" || finished.Filepath == "" {
		t.Fatalf("expected done, got %+v", finished)
	}

	pm := probeMediaFile(t, fx.ffprobeBin, finished.Filepath)
	if math.Abs(pm.Duration-4.0) > 0.15 {
		t.Fatalf("expected ~4.0s clip, got %.3fs", pm.Duration)
	}

	// Find English SRT alongside the finished MP4
	var srtPath string
	entries, err := os.ReadDir(finished.PackageDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, ent := range entries {
		if strings.HasSuffix(strings.ToLower(ent.Name()), ".srt") {
			srtPath = filepath.Join(finished.PackageDir, ent.Name())
			break
		}
	}
	if srtPath == "" {
		t.Fatalf("expected .srt file in %s, entries=%v", finished.PackageDir, entries)
	}

	gotBytes, err := os.ReadFile(srtPath)
	if err != nil {
		t.Fatal(err)
	}
	got := strings.TrimSpace(strings.ReplaceAll(string(gotBytes), "\r\n", "\n"))
	want := "1\n00:00:00,000 --> 00:00:04,000\nShutter priority"
	if got != want {
		t.Fatalf("SRT mismatch for [6, 10] clip:\n--- GOT ---\n%s\n--- WANT ---\n%s", got, want)
	}
}

func TestClipSubtitleCuesEdgeCases(t *testing.T) {
	rawSRT := "\ufeff" +
		"1\r\n00:00:01,000 --> 00:00:06,000\r\nTouches start boundary\r\n\r\n" +
		"2\r\n00:00:04,500 --> 00:00:07,500\r\nCrosses start\r\nLine two\r\n\r\n" +
		"3\r\n00:00:07,000 --> 00:00:07,000\r\nZero duration\r\n\r\n" +
		"4\r\n00:00:08,500 --> 00:00:12,000\r\n跨越终点中文\r\n\r\n" +
		"5\r\n00:00:10,000 --> 00:00:14,000\r\nTouches end boundary\r\n\r\n" +
		"6\r\n00:00:02,000 --> 00:00:15,000\r\nSpans entire clip\r\n"

	cues, err := ParseSRT(rawSRT)
	if err != nil {
		t.Fatalf("ParseSRT: %v", err)
	}
	clipped := ClipSubtitleCues(cues, 6, 10)
	if len(clipped) != 3 {
		t.Fatalf("expected 3 overlapping cues, got %d: %+v", len(clipped), clipped)
	}
	wantSRT := strings.Join([]string{
		"1",
		"00:00:00,000 --> 00:00:01,500",
		"Crosses start",
		"Line two",
		"",
		"2",
		"00:00:02,500 --> 00:00:04,000",
		"跨越终点中文",
		"",
		"3",
		"00:00:00,000 --> 00:00:04,000",
		"Spans entire clip",
	}, "\n")
	if got := strings.TrimSpace(FormatSRT(clipped)); got != wantSRT {
		t.Fatalf("edge-case SRT mismatch:\n--- GOT ---\n%s\n--- WANT ---\n%s", got, wantSRT)
	}

	// Fast-cut keyframe shift: requested [6, 10] but container snapped start to 4.0s (actual duration 6.0s)
	actStart, actEnd := resolveClipWindowFromDuration(6, 10, 6.0, false)
	if math.Abs(actStart-4.0) > 0.01 || math.Abs(actEnd-10.0) > 0.01 {
		t.Fatalf("expected keyframe-shifted window [4, 10], got [%.2f, %.2f]", actStart, actEnd)
	}
	workshopCues, err := ParseVTT("WEBVTT\n\n00:00:01.000 --> 00:00:06.000\nCamera exposure\n\n00:00:06.000 --> 00:00:11.000\nShutter priority\n")
	if err != nil {
		t.Fatal(err)
	}
	shifted := ClipSubtitleCues(workshopCues, actStart, actEnd)
	wantShifted := "1\n00:00:00,000 --> 00:00:02,000\nCamera exposure\n\n2\n00:00:02,000 --> 00:00:06,000\nShutter priority"
	if got := strings.TrimSpace(FormatSRT(shifted)); got != wantShifted {
		t.Fatalf("keyframe-shifted SRT mismatch:\n--- GOT ---\n%s\n--- WANT ---\n%s", got, wantShifted)
	}

	// Corrupt SRT file must return error and delete misaligned file
	tmpDir := t.TempDir()
	badSRT := filepath.Join(tmpDir, "broken.en.srt")
	if err := os.WriteFile(badSRT, []byte("this is not a subtitle file at all"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ClipSubtitleFileInPlace(badSRT, 6, 10); err == nil {
		t.Fatal("expected error for corrupt SRT")
	}
	if _, err := os.Stat(badSRT); !os.IsNotExist(err) {
		t.Fatal("corrupt/misaligned SRT must be removed after clip failure")
	}

	// Valid SRT with 0 cues in clip window must remove empty file without error
	emptyInClip := filepath.Join(tmpDir, "early.en.srt")
	if err := os.WriteFile(emptyInClip, []byte("1\n00:00:05,000 --> 00:00:09,000\nLater line\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	kept, err := ClipSubtitleFileInPlace(emptyInClip, 0, 2)
	if err != nil || kept != 0 {
		t.Fatalf("expected kept=0 err=nil, got kept=%d err=%v", kept, err)
	}
	if _, err := os.Stat(emptyInClip); !os.IsNotExist(err) {
		t.Fatal("subtitle with 0 overlapping cues must be removed")
	}
}

func TestYtdlpSubtitlesMultiLangNoSubsAndFullVideo(t *testing.T) {
	fx := newWorkshopFixture(t, true)
	if fx.ytdlpBin == "" {
		t.Skip("yt-dlp not available")
	}

	// Add Chinese subtitle track + multi-language page + subtitle-less page to fixture server
	zhVTT := "WEBVTT\n\n00:00:01.000 --> 00:00:06.000\n相机曝光控制\n\n00:00:06.000 --> 00:00:11.000\n快门优先模式\n"
	if err := os.WriteFile(filepath.Join(fx.dir, "Workshop.zh.vtt"), []byte(zhVTT), 0o644); err != nil {
		t.Fatal(err)
	}
	multiHTML := `<!doctype html><title>Multi Lang Workshop</title>
<video controls>
  <source src="/Workshop.mp4" type="video/mp4">
  <track kind="subtitles" srclang="en" src="/Workshop.vtt" label="English">
  <track kind="subtitles" srclang="zh-Hans" src="/Workshop.zh.vtt" label="Chinese">
</video>
`
	if err := os.WriteFile(filepath.Join(fx.dir, "multi.html"), []byte(multiHTML), 0o644); err != nil {
		t.Fatal(err)
	}
	noSubHTML := `<!doctype html><title>No Subs Workshop</title>
<video controls>
  <source src="/Workshop.mp4" type="video/mp4">
</video>
`
	if err := os.WriteFile(filepath.Join(fx.dir, "nosubs.html"), []byte(noSubHTML), 0o644); err != nil {
		t.Fatal(err)
	}

	dataDir := t.TempDir()
	dlDir := filepath.Join(dataDir, "downloads")
	settings := LoadSettings(dataDir)
	if _, err := settings.Update(map[string]any{
		"download_dir": dlDir,
		"notify_sound": false,
		"save_subs":    true,
		"sub_langs":    "all",
	}); err != nil {
		t.Fatal(err)
	}
	secrets := NewSecretStore(dataDir)
	thumbs := NewThumbCache(dataDir)
	hist, err := OpenHistory(dataDir, thumbs)
	if err != nil {
		t.Fatal(err)
	}
	defer hist.Close()

	parseCh := make(chan *ParsedVideo, 4)
	var warnLogs []string
	emit := func(ev string, data any) {
		m, _ := data.(map[string]any)
		switch ev {
		case "parseResult":
			if v, ok := m["video"].(*ParsedVideo); ok {
				parseCh <- v
			}
		case "log":
			if lvl, _ := m["level"].(string); lvl == "warn" {
				if msg, _ := m["message"].(string); msg != "" {
					warnLogs = append(warnLogs, msg)
				}
			}
		}
	}
	me := NewMediaEngine(dataDir, settings, secrets, hist, thumbs, nil, nil, nil, emit)
	defer me.Shutdown()

	parseURL := func(u string) *ParsedVideo {
		t.Helper()
		me.SubmitParse([]string{u}, false, nil)
		select {
		case v := <-parseCh:
			return v
		case <-time.After(30 * time.Second):
			t.Fatalf("timed out parsing %s", u)
			return nil
		}
	}

	saveSubs := true

	// 1. Multi-language clip [6, 10] clips BOTH en and zh-Hans SRT files
	vMulti := parseURL(fx.server.URL + "/multi.html")
	tMulti, err := me.AddDownload(DownloadRequest{VideoID: vMulti.VideoID, OptionIndex: 0, Section: []float64{6, 10}, Precise: true, SaveSubs: &saveSubs})
	if err != nil {
		t.Fatal(err)
	}
	doneMulti := waitForMediaTaskTerminal(t, me, tMulti.ID, 45*time.Second)
	if doneMulti.Status != "done" {
		t.Fatalf("multi-lang clip failed: %+v", doneMulti)
	}
	srtFiles := listFilesByExt(t, doneMulti.PackageDir, ".srt")
	if len(srtFiles) != 2 {
		t.Fatalf("expected 2 clipped SRT files (en + zh-Hans), got %v", srtFiles)
	}
	for _, fp := range srtFiles {
		txt := strings.TrimSpace(strings.ReplaceAll(string(mustReadFile(t, fp)), "\r\n", "\n"))
		if !strings.Contains(txt, "00:00:00,000 --> 00:00:04,000") || strings.Contains(txt, "Camera exposure") || strings.Contains(txt, "相机曝光控制") {
			t.Fatalf("unclipped or misaligned multi-lang SRT %s:\n%s", fp, txt)
		}
	}

	// 2. Video with NO subtitles completes cleanly with zero subtitle failure warnings
	vNoSub := parseURL(fx.server.URL + "/nosubs.html")
	tNoSub, err := me.AddDownload(DownloadRequest{VideoID: vNoSub.VideoID, OptionIndex: 0, Section: []float64{6, 10}, Precise: true, SaveSubs: &saveSubs})
	if err != nil {
		t.Fatal(err)
	}
	doneNoSub := waitForMediaTaskTerminal(t, me, tNoSub.ID, 45*time.Second)
	if doneNoSub.Status != "done" || doneNoSub.Filepath == "" {
		t.Fatalf("no-subs clip failed: %+v", doneNoSub)
	}
	if srts := listFilesByExt(t, doneNoSub.PackageDir, ".srt"); len(srts) != 0 {
		t.Fatalf("expected no SRT files for subtitle-less video, got %v", srts)
	}
	if len(warnLogs) != 0 {
		t.Fatalf("missing subtitles should not emit failure warn logs, got %v", warnLogs)
	}

	// 3. Full video download keeps untouched full-video SRT timeline
	vFull := parseURL(fx.server.URL + "/lesson.html")
	tFull, err := me.AddDownload(DownloadRequest{VideoID: vFull.VideoID, OptionIndex: 0, SaveSubs: &saveSubs})
	if err != nil {
		t.Fatal(err)
	}
	doneFull := waitForMediaTaskTerminal(t, me, tFull.ID, 45*time.Second)
	if doneFull.Status != "done" {
		t.Fatalf("full video failed: %+v", doneFull)
	}
	fullSRTs := listFilesByExt(t, doneFull.PackageDir, ".srt")
	if len(fullSRTs) != 1 {
		t.Fatalf("expected 1 full SRT, got %v", fullSRTs)
	}
	fullText := strings.ReplaceAll(string(mustReadFile(t, fullSRTs[0])), "\r\n", "\n")
	if !strings.Contains(fullText, "00:00:01,000 --> 00:00:06,000\nCamera exposure") ||
		!strings.Contains(fullText, "00:00:06,000 --> 00:00:11,000\nShutter priority") {
		t.Fatalf("full video SRT was unexpectedly modified:\n%s", fullText)
	}

	// 4. Fast cut on kf4 video keeps subtitles aligned with actual playable output timeline
	vFast := parseURL(fx.server.URL + "/lesson_kf4.html")
	tFast, err := me.AddDownload(DownloadRequest{VideoID: vFast.VideoID, OptionIndex: 0, Section: []float64{6, 10}, Precise: false, SaveSubs: &saveSubs})
	if err != nil {
		t.Fatal(err)
	}
	doneFast := waitForMediaTaskTerminal(t, me, tFast.ID, 45*time.Second)
	if doneFast.Status != "done" {
		t.Fatalf("fast clip failed: %+v", doneFast)
	}
	fastSRTs := listFilesByExt(t, doneFast.PackageDir, ".srt")
	if len(fastSRTs) != 1 {
		t.Fatalf("expected 1 fast-cut SRT, got %v", fastSRTs)
	}
	fastText := strings.TrimSpace(strings.ReplaceAll(string(mustReadFile(t, fastSRTs[0])), "\r\n", "\n"))
	if fastText != "1\n00:00:00,000 --> 00:00:04,000\nShutter priority" {
		t.Fatalf("fast-cut SRT mismatch:\n%s", fastText)
	}
}

func listFilesByExt(t *testing.T, dir, ext string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir(%s): %v", dir, err)
	}
	var out []string
	for _, ent := range entries {
		if !ent.IsDir() && strings.EqualFold(filepath.Ext(ent.Name()), ext) {
			out = append(out, filepath.Join(dir, ent.Name()))
		}
	}
	return out
}

func mustReadFile(t *testing.T, p string) []byte {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestBuildSubtitleLangSelectors(t *testing.T) {
	manual, auto := buildSubtitleLangSelectors("zh_orig", "ja")
	for _, s := range []string{manual, auto} {
		if strings.Contains(s, "zh.*") {
			t.Fatalf("selector must not use zh.* wildcard (causes YouTube 429 flood): %s", s)
		}
		if !strings.Contains(s, "-live_chat") || !strings.Contains(s, "-danmaku") {
			t.Fatalf("selector should exclude live_chat and danmaku: %s", s)
		}
		for _, want := range []string{"zh-TW", "zh-Hans", "ai-zh", "en", "ai-en", "ja"} {
			if !strings.Contains(s, want) {
				t.Fatalf("selector %q missing expected lang %q", s, want)
			}
		}
	}

	allManual, allAuto := buildSubtitleLangSelectors("all", "ko")
	if !strings.HasPrefix(allManual, "all,") {
		t.Fatalf("expected all manual selector, got %q", allManual)
	}
	if strings.Contains(allAuto, "all,") || allAuto == "all" {
		t.Fatalf("auto-caption fallback must never request all languages: %q", allAuto)
	}
	if !strings.Contains(allAuto, "ko") {
		t.Fatalf("expected origLang ko in auto selector: %q", allAuto)
	}

	zhManual, zhAuto := buildSubtitleLangSelectors("zh", "en")
	if strings.Contains(zhManual, ",en") || strings.Contains(zhAuto, ",en") {
		t.Fatalf("zh-only selector should not include en: manual=%q auto=%q", zhManual, zhAuto)
	}
}

func TestBilibiliSaveSubtitlesSRT(t *testing.T) {
	var sawWbiSign bool
	var mux http.ServeMux
	var srv *httptest.Server

	mux.HandleFunc("/x/web-interface/view", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code": 0,
			"data": map[string]any{"cid": 123456},
		})
	})
	mux.HandleFunc("/x/web-interface/nav", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code": 0,
			"data": map[string]any{
				"wbi_img": map[string]any{
					"img_url": "https://i0.hdslb.com/bfs/wbi/7cd084941338484aae1ad9425b84077c.png",
					"sub_url": "https://i0.hdslb.com/bfs/wbi/4932caff0ff746eab6f01bf08b70ac45.png",
				},
			},
		})
	})
	mux.HandleFunc("/x/player/wbi/v2", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("w_rid") != "" && r.URL.Query().Get("wts") != "" {
			sawWbiSign = true
		}
		if !strings.Contains(r.Header.Get("Cookie"), "SESSDATA=valid_sess") {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"data": map[string]any{
					"need_login_subtitle": true,
					"subtitle":            map[string]any{"subtitles": []any{}},
				},
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code": 0,
			"data": map[string]any{
				"need_login_subtitle": false,
				"subtitle": map[string]any{
					"subtitles": []map[string]any{
						{"lan": "ai-zh", "lan_doc": "中文（自动生成）", "subtitle_url": srv.URL + "/sub/ai-zh.json"},
						{"lan": "en-US", "lan_doc": "英语", "subtitle_url": srv.URL + "/sub/en-US.json"},
						{"lan": "ja", "lan_doc": "日语", "subtitle_url": srv.URL + "/sub/ja.json"},
					},
				},
			},
		})
	})
	mux.HandleFunc("/sub/ai-zh.json", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"body": []map[string]any{
				{"from": 1.25, "to": 3.5, "content": "大家好，欢迎观看"},
				{"from": 4.0, "to": 6.75, "content": "这是一条测试字幕"},
			},
		})
	})
	mux.HandleFunc("/sub/en-US.json", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"body": []map[string]any{
				{"from": 1.25, "to": 3.5, "content": "Hello everyone"},
			},
		})
	})
	mux.HandleFunc("/sub/ja.json", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"body": []map[string]any{
				{"from": 1.0, "to": 2.0, "content": "こんにちは"},
			},
		})
	})

	srv = httptest.NewServer(&mux)
	defer srv.Close()

	dataDir := t.TempDir()
	bili := NewBilibiliService(dataDir, NewSecretStore(dataDir), LoadSettings(dataDir))
	bili.apiBaseURL = srv.URL

	videoPath := filepath.Join(t.TempDir(), "bili_demo.mp4")

	// 1. Anonymous caller -> needsLogin = true
	savedAnon, needsLogin, err := bili.SaveSubtitlesSRT(context.Background(), "https://www.bilibili.com/video/BV1LR336sEFX/", 0, videoPath, "zh_orig", "")
	if err != nil {
		t.Fatalf("anonymous SaveSubtitlesSRT err: %v", err)
	}
	if !needsLogin || len(savedAnon) != 0 {
		t.Fatalf("expected needsLogin=true and 0 saved, got needsLogin=%v saved=%v", needsLogin, savedAnon)
	}
	if !sawWbiSign {
		t.Fatal("expected WBI signature params w_rid & wts on /x/player/wbi/v2")
	}

	// 2. Logged-in caller -> saves ai-zh and en-US (zh_orig) as valid .srt files
	authCookies := []NetscapeCookie{{Domain: ".bilibili.com", Path: "/", Name: "SESSDATA", Value: "valid_sess"}}
	savedAuthed, needsLogin2, err := bili.SaveSubtitlesSRT(context.Background(), "https://www.bilibili.com/video/BV1LR336sEFX/", 0, videoPath, "zh_orig", "", authCookies...)
	if err != nil {
		t.Fatalf("authed SaveSubtitlesSRT err: %v", err)
	}
	if needsLogin2 || len(savedAuthed) != 2 {
		t.Fatalf("expected 2 SRT files and needsLogin=false, got needsLogin=%v saved=%v", needsLogin2, savedAuthed)
	}
	zhSRT := strings.TrimSpace(string(mustReadFile(t, strings.TrimSuffix(videoPath, ".mp4")+".ai-zh.srt")))
	wantZH := "1\n00:00:01,250 --> 00:00:03,500\n大家好，欢迎观看\n\n2\n00:00:04,000 --> 00:00:06,750\n这是一条测试字幕"
	if zhSRT != wantZH {
		t.Fatalf("ai-zh SRT mismatch:\n--- GOT ---\n%s\n--- WANT ---\n%s", zhSRT, wantZH)
	}
	enSRT := strings.TrimSpace(string(mustReadFile(t, strings.TrimSuffix(videoPath, ".mp4")+".en-US.srt")))
	if !strings.Contains(enSRT, "Hello everyone") {
		t.Fatalf("en-US SRT missing expected line:\n%s", enSRT)
	}
	if _, statErr := os.Stat(strings.TrimSuffix(videoPath, ".mp4") + ".ja.srt"); !os.IsNotExist(statErr) {
		t.Fatal("zh_orig mode should not download unrelated ja track when zh/en tracks exist")
	}
}
