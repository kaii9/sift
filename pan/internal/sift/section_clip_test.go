package sift

import (
	"bytes"
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

type workshopFixture struct {
	dir        string
	mp4Path    string
	mp4KF4Path string
	vttPath    string
	htmlPath   string
	server     *httptest.Server
	ffmpegBin  string
	ffprobeBin string
	ytdlpBin   string
}

func newWorkshopFixture(t *testing.T, withKF4 bool) *workshopFixture {
	t.Helper()
	ff := FindBinary("ffmpeg")
	fp := FindBinary("ffprobe")
	if ff == "" || fp == "" {
		t.Skip("ffmpeg/ffprobe not available")
	}

	// Ensure loopback httptest bypasses any host HTTP_PROXY env var
	t.Setenv("HTTP_PROXY", "")
	t.Setenv("HTTPS_PROXY", "")
	t.Setenv("ALL_PROXY", "")
	t.Setenv("http_proxy", "")
	t.Setenv("https_proxy", "")
	t.Setenv("all_proxy", "")

	siteDir := t.TempDir()
	mp4Path := filepath.Join(siteDir, "Workshop.mp4")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, ff,
		"-v", "error", "-y",
		"-f", "lavfi", "-i", "testsrc2=size=640x360:rate=25:duration=12",
		"-f", "lavfi", "-i", "sine=frequency=880:duration=12",
		"-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p",
		"-c:a", "aac", "-movflags", "+faststart",
		mp4Path,
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("generate Workshop.mp4: %v (%s)", err, string(out))
	}

	var kf4Path string
	if withKF4 {
		// Keyframes strictly at 0s, 4s, 8s so a fast (stream-copy) cut of [6, 10]
		// snaps back to the 4s keyframe instead of 6s.
		kf4Path = filepath.Join(siteDir, "Workshop_kf4.mp4")
		cmdKF := exec.CommandContext(ctx, ff,
			"-v", "error", "-y",
			"-f", "lavfi", "-i", "testsrc2=size=640x360:rate=25:duration=12",
			"-f", "lavfi", "-i", "sine=frequency=880:duration=12",
			"-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p",
			"-g", "100", "-keyint_min", "100", "-sc_threshold", "0",
			"-c:a", "aac", "-movflags", "+faststart",
			kf4Path,
		)
		if out, err := cmdKF.CombinedOutput(); err != nil {
			t.Fatalf("generate Workshop_kf4.mp4: %v (%s)", err, string(out))
		}
	}

	vttContent := "WEBVTT\n\n" +
		"00:00:01.000 --> 00:00:06.000\n" +
		"Camera exposure\n\n" +
		"00:00:06.000 --> 00:00:11.000\n" +
		"Shutter priority\n"
	vttPath := filepath.Join(siteDir, "Workshop.vtt")
	if err := os.WriteFile(vttPath, []byte(vttContent), 0o644); err != nil {
		t.Fatal(err)
	}

	htmlContent := `<!doctype html><title>Sift Workshop</title>
<video controls>
  <source src="/Workshop.mp4" type="video/mp4">
  <track kind="subtitles" srclang="en" src="/Workshop.vtt" label="English">
</video>
`
	htmlPath := filepath.Join(siteDir, "lesson.html")
	if err := os.WriteFile(htmlPath, []byte(htmlContent), 0o644); err != nil {
		t.Fatal(err)
	}

	if withKF4 {
		htmlKF := `<!doctype html><title>Sift Workshop KF4</title>
<video controls>
  <source src="/Workshop_kf4.mp4" type="video/mp4">
  <track kind="subtitles" srclang="en" src="/Workshop.vtt" label="English">
</video>
`
		if err := os.WriteFile(filepath.Join(siteDir, "lesson_kf4.html"), []byte(htmlKF), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	srv := httptest.NewServer(http.FileServer(http.Dir(siteDir)))
	t.Cleanup(srv.Close)

	return &workshopFixture{
		dir:        siteDir,
		mp4Path:    mp4Path,
		mp4KF4Path: kf4Path,
		vttPath:    vttPath,
		htmlPath:   htmlPath,
		server:     srv,
		ffmpegBin:  ff,
		ffprobeBin: fp,
		ytdlpBin:   FindBinary("yt-dlp"),
	}
}

type probedMedia struct {
	Duration  float64
	HasVideo  bool
	HasAudio  bool
	VideoDur  float64
	AudioDur  float64
	StartTime float64
}

func probeMediaFile(t *testing.T, ffprobeBin, path string) probedMedia {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, ffprobeBin,
		"-v", "error",
		"-show_entries", "format=duration,start_time:stream=codec_type,start_time,duration",
		"-of", "json",
		path,
	).Output()
	if err != nil {
		t.Fatalf("ffprobe %s failed: %v", path, err)
	}
	var parsed struct {
		Format struct {
			Duration  string `json:"duration"`
			StartTime string `json:"start_time"`
		} `json:"format"`
		Streams []struct {
			CodecType string `json:"codec_type"`
			Duration  string `json:"duration"`
			StartTime string `json:"start_time"`
		} `json:"streams"`
	}
	if err := json.Unmarshal(out, &parsed); err != nil {
		t.Fatalf("parse ffprobe json: %v (%s)", err, string(out))
	}
	var res probedMedia
	if v, ok := parseProgFloat(parsed.Format.Duration); ok {
		res.Duration = v
	}
	if v, ok := parseProgFloat(parsed.Format.StartTime); ok {
		res.StartTime = v
	}
	for _, s := range parsed.Streams {
		switch s.CodecType {
		case "video":
			res.HasVideo = true
			if v, ok := parseProgFloat(s.Duration); ok {
				res.VideoDur = v
			}
		case "audio":
			res.HasAudio = true
			if v, ok := parseProgFloat(s.Duration); ok {
				res.AudioDur = v
			}
		}
	}
	return res
}

func extractRawRGBFrame(t *testing.T, ffmpegBin, path string, sec float64) []byte {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, ffmpegBin,
		"-v", "error",
		"-ss", formatFFmpegSeconds(sec),
		"-i", path,
		"-frames:v", "1",
		"-f", "rawvideo",
		"-pix_fmt", "rgb24",
		"-",
	)
	out, err := cmd.Output()
	if err != nil || len(out) == 0 {
		t.Fatalf("extract frame at %.2fs from %s failed: err=%v len=%d", sec, path, err, len(out))
	}
	return out
}

func frameMeanAbsDiff(a, b []byte) float64 {
	n := min(len(a), len(b))
	if n == 0 {
		return 255
	}
	var sum float64
	for i := 0; i < n; i++ {
		d := int(a[i]) - int(b[i])
		if d < 0 {
			d = -d
		}
		sum += float64(d)
	}
	return sum / float64(n)
}

func formatFFmpegSeconds(sec float64) string {
	return time.Duration(math.Round(sec * float64(time.Second))).String()
}

func waitForMediaTaskTerminal(t *testing.T, me *MediaEngine, taskID string, timeout time.Duration) MediaTask {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		for _, task := range me.ListTasks() {
			if task.ID == taskID {
				switch task.Status {
				case "done", "failed", "canceled", "exists":
					return *task
				}
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for task %s to finish; tasks=%+v", taskID, me.ListTasks())
	return MediaTask{}
}

func newSectionTestEngine(t *testing.T) (me *MediaEngine, hist *History, dlDir string, events *[]string, mu *sync.Mutex) {
	t.Helper()
	dataDir := t.TempDir()
	dlDir = filepath.Join(dataDir, "downloads")
	settings := LoadSettings(dataDir)
	if _, err := settings.Update(map[string]any{"download_dir": dlDir, "notify_sound": false, "save_subs": false}); err != nil {
		t.Fatal(err)
	}
	secrets := NewSecretStore(dataDir)
	thumbs := NewThumbCache(dataDir)
	var err error
	hist, err = OpenHistory(dataDir, thumbs)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = hist.Close() })

	evList := []string{}
	evMu := &sync.Mutex{}
	emit := func(ev string, _ any) {
		evMu.Lock()
		evList = append(evList, ev)
		evMu.Unlock()
	}
	me = NewMediaEngine(dataDir, settings, secrets, hist, thumbs, nil, nil, nil, emit)
	t.Cleanup(me.Shutdown)
	return me, hist, dlDir, &evList, evMu
}

func TestNativeStreamSectionTrimPrecise(t *testing.T) {
	fx := newWorkshopFixture(t, false)
	me, _, _, _, _ := newSectionTestEngine(t)

	native := &NativeExtractResult{
		VKey:     "native:workshop-precise",
		Platform: "原生测试",
		Duration: 12,
		Post: PostMeta{
			Title:      "Workshop Native Precise",
			Platform:   "原生测试",
			WebpageURL: fx.server.URL + "/lesson.html",
		},
		Streams: []DirectStream{
			{
				FormatID: "hd",
				Tag:      "360P",
				Kind:     "video",
				Ext:      "mp4",
				Width:    640,
				Height:   360,
				URL:      fx.server.URL + "/Workshop.mp4",
			},
		},
	}
	vid := me.buildParsedVideoFromNative(fx.server.URL+"/lesson.html", native, nil)
	me.mu.Lock()
	me.videos[vid.VideoID] = vid
	me.mu.Unlock()

	task, err := me.AddDownload(DownloadRequest{
		VideoID:     vid.VideoID,
		OptionIndex: 0,
		Section:     []float64{6, 10},
		Precise:     true,
	})
	if err != nil {
		t.Fatalf("AddDownload: %v", err)
	}

	finished := waitForMediaTaskTerminal(t, me, task.ID, 30*time.Second)
	if finished.Status != "done" {
		t.Fatalf("expected done, got status=%q err=%q", finished.Status, finished.Error)
	}
	if finished.Filepath == "" {
		t.Fatal("missing output filepath")
	}

	// Verify output is NOT byte-identical to full 12s source
	origBytes, err := os.ReadFile(fx.mp4Path)
	if err != nil {
		t.Fatal(err)
	}
	gotBytes, err := os.ReadFile(finished.Filepath)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(origBytes, gotBytes) {
		t.Fatalf("native stream section cut delivered full source file unchanged (%d bytes)", len(gotBytes))
	}

	// Independent ffprobe verification: duration 4.0 +/- 0.1s, both video and audio tracks
	pm := probeMediaFile(t, fx.ffprobeBin, finished.Filepath)
	if math.Abs(pm.Duration-4.0) > 0.1 {
		t.Fatalf("expected ~4.0s clip, got %.3fs (video=%.3fs audio=%.3fs)", pm.Duration, pm.VideoDur, pm.AudioDur)
	}
	if !pm.HasVideo || !pm.HasAudio {
		t.Fatalf("expected both video and audio streams, got %+v", pm)
	}

	// Visual content verification: t=0.5s matches source t=6.5s (NOT t=0.5s); t=3.5s matches source t=9.5s (NOT t=3.5s)
	clipStart := extractRawRGBFrame(t, fx.ffmpegBin, finished.Filepath, 0.5)
	srcAt65 := extractRawRGBFrame(t, fx.ffmpegBin, fx.mp4Path, 6.5)
	srcAt05 := extractRawRGBFrame(t, fx.ffmpegBin, fx.mp4Path, 0.5)
	diffStartMatch := frameMeanAbsDiff(clipStart, srcAt65)
	diffStartWrong := frameMeanAbsDiff(clipStart, srcAt05)
	if diffStartMatch > 10.0 || diffStartMatch >= diffStartWrong {
		t.Fatalf("start frame mismatch: diff(clip@0.5, src@6.5)=%.2f, diff(clip@0.5, src@0.5)=%.2f", diffStartMatch, diffStartWrong)
	}

	clipEnd := extractRawRGBFrame(t, fx.ffmpegBin, finished.Filepath, 3.5)
	srcAt95 := extractRawRGBFrame(t, fx.ffmpegBin, fx.mp4Path, 9.5)
	srcAt35 := extractRawRGBFrame(t, fx.ffmpegBin, fx.mp4Path, 3.5)
	diffEndMatch := frameMeanAbsDiff(clipEnd, srcAt95)
	diffEndWrong := frameMeanAbsDiff(clipEnd, srcAt35)
	if diffEndMatch > 10.0 || diffEndMatch >= diffEndWrong {
		t.Fatalf("end frame mismatch: diff(clip@3.5, src@9.5)=%.2f, diff(clip@3.5, src@3.5)=%.2f", diffEndMatch, diffEndWrong)
	}

	t.Logf("Verified precise native clip: duration=%.3fs, startDiff=%.2f (vs wrong %.2f), endDiff=%.2f (vs wrong %.2f)",
		pm.Duration, diffStartMatch, diffStartWrong, diffEndMatch, diffEndWrong)

	// Verify no temporary staging files remain in package directory
	entries, err := os.ReadDir(finished.PackageDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, ent := range entries {
		if filepath.Ext(ent.Name()) == ".part" || bytes.HasPrefix([]byte(ent.Name()), []byte(".sift-clip-")) {
			t.Fatalf("unexpected temp file left behind: %s", ent.Name())
		}
	}
}

func TestNativeStreamSectionTrimFailureDoesNotDeliverFullFile(t *testing.T) {
	fx := newWorkshopFixture(t, false)

	// 1. Invalid sections rejected upfront by AddDownload
	me1, _, _, _, _ := newSectionTestEngine(t)
	vid := me1.buildParsedVideoFromNative(fx.server.URL+"/lesson.html", &NativeExtractResult{
		VKey: "native:invalid-sec", Platform: "原生测试", Duration: 12,
		Post:    PostMeta{Title: "Invalid Section", Platform: "原生测试"},
		Streams: []DirectStream{{FormatID: "hd", Tag: "360P", Kind: "video", Ext: "mp4", URL: fx.server.URL + "/Workshop.mp4"}},
	}, nil)
	me1.mu.Lock()
	me1.videos[vid.VideoID] = vid
	me1.mu.Unlock()
	for _, bad := range [][]float64{{10, 6}, {-1, 4}, {12, 16}, {6}} {
		if _, err := me1.AddDownload(DownloadRequest{VideoID: vid.VideoID, OptionIndex: 0, Section: bad, Precise: true}); err == nil {
			t.Fatalf("expected invalid section %v to fail AddDownload", bad)
		}
	}

	// 2. Missing FFmpeg fails explicitly without delivering full file or emitting taskDone
	me2, hist2, _, evs2, mu2 := newSectionTestEngine(t)
	me2.ffmpegFinder = func() string { return "" }
	vid2 := me2.buildParsedVideoFromNative(fx.server.URL+"/lesson.html", &NativeExtractResult{
		VKey: "native:no-ffmpeg", Platform: "原生测试", Duration: 12,
		Post:    PostMeta{Title: "No FFmpeg", Platform: "原生测试"},
		Streams: []DirectStream{{FormatID: "hd", Tag: "360P", Kind: "video", Ext: "mp4", URL: fx.server.URL + "/Workshop.mp4"}},
	}, nil)
	me2.mu.Lock()
	me2.videos[vid2.VideoID] = vid2
	me2.mu.Unlock()

	task2, err := me2.AddDownload(DownloadRequest{VideoID: vid2.VideoID, OptionIndex: 0, Section: []float64{6, 10}, Precise: true})
	if err != nil {
		t.Fatalf("AddDownload: %v", err)
	}
	res2 := waitForMediaTaskTerminal(t, me2, task2.ID, 10*time.Second)
	if res2.Status != "failed" || res2.Filepath != "" {
		t.Fatalf("expected failed without filepath when ffmpeg missing, got %+v", res2)
	}
	mu2.Lock()
	for _, ev := range *evs2 {
		if ev == "taskDone" {
			t.Fatal("must not emit taskDone when ffmpeg is missing")
		}
	}
	mu2.Unlock()
	if hist2.Counts()["downloads"] != 0 {
		t.Fatalf("must not record failed clip in history, got %d", hist2.Counts()["downloads"])
	}

	// 3. Failing FFmpeg binary fails cleanly and does not deliver full source
	badFF := filepath.Join(t.TempDir(), "fake-ffmpeg-fail")
	if err := os.WriteFile(badFF, []byte("#!/bin/sh\necho 'simulated encoder error' >&2\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	me3, hist3, _, evs3, mu3 := newSectionTestEngine(t)
	me3.ffmpegFinder = func() string { return badFF }
	vid3 := me3.buildParsedVideoFromNative(fx.server.URL+"/lesson.html", &NativeExtractResult{
		VKey: "native:bad-ffmpeg", Platform: "原生测试", Duration: 12,
		Post:    PostMeta{Title: "Bad FFmpeg", Platform: "原生测试"},
		Streams: []DirectStream{{FormatID: "hd", Tag: "360P", Kind: "video", Ext: "mp4", URL: fx.server.URL + "/Workshop.mp4"}},
	}, nil)
	me3.mu.Lock()
	me3.videos[vid3.VideoID] = vid3
	me3.mu.Unlock()

	task3, err := me3.AddDownload(DownloadRequest{VideoID: vid3.VideoID, OptionIndex: 0, Section: []float64{6, 10}, Precise: true})
	if err != nil {
		t.Fatalf("AddDownload: %v", err)
	}
	res3 := waitForMediaTaskTerminal(t, me3, task3.ID, 15*time.Second)
	if res3.Status != "failed" || res3.Filepath != "" {
		t.Fatalf("expected failed without filepath on ffmpeg error, got %+v", res3)
	}
	mu3.Lock()
	for _, ev := range *evs3 {
		if ev == "taskDone" {
			t.Fatal("must not emit taskDone on ffmpeg error")
		}
	}
	mu3.Unlock()
	if hist3.Counts()["downloads"] != 0 {
		t.Fatalf("must not record failed ffmpeg task in history, got %d", hist3.Counts()["downloads"])
	}
	if entries, err := os.ReadDir(res3.PackageDir); err == nil {
		for _, ent := range entries {
			if filepath.Ext(ent.Name()) == ".mp4" {
				t.Fatalf("must not create final .mp4 on trim failure, found %s", ent.Name())
			}
		}
	}

	// 4. Unknown metadata duration (0) where section start exceeds actual source duration (12s)
	me4, hist4, _, evs4, mu4 := newSectionTestEngine(t)
	vid4 := me4.buildParsedVideoFromNative(fx.server.URL+"/lesson.html", &NativeExtractResult{
		VKey: "native:oob-sec", Platform: "原生测试", Duration: 0,
		Post:    PostMeta{Title: "Out Of Bounds", Platform: "原生测试"},
		Streams: []DirectStream{{FormatID: "hd", Tag: "360P", Kind: "video", Ext: "mp4", URL: fx.server.URL + "/Workshop.mp4"}},
	}, nil)
	me4.mu.Lock()
	me4.videos[vid4.VideoID] = vid4
	me4.mu.Unlock()

	task4, err := me4.AddDownload(DownloadRequest{VideoID: vid4.VideoID, OptionIndex: 0, Section: []float64{15, 20}, Precise: true})
	if err != nil {
		t.Fatalf("AddDownload: %v", err)
	}
	res4 := waitForMediaTaskTerminal(t, me4, task4.ID, 15*time.Second)
	if res4.Status != "failed" || res4.Filepath != "" {
		t.Fatalf("expected failed when section exceeds actual duration, got %+v", res4)
	}
	mu4.Lock()
	for _, ev := range *evs4 {
		if ev == "taskDone" {
			t.Fatal("must not emit taskDone for out-of-bounds section")
		}
	}
	mu4.Unlock()
	if hist4.Counts()["downloads"] != 0 {
		t.Fatalf("must not record out-of-bounds section in history")
	}
}

func TestNativeStreamSectionRegressions(t *testing.T) {
	fx := newWorkshopFixture(t, true)
	origBytes, err := os.ReadFile(fx.mp4Path)
	if err != nil {
		t.Fatal(err)
	}

	// 1. Full native video (no section) remains exact byte-for-byte 12.000s copy
	meFull, _, _, _, _ := newSectionTestEngine(t)
	vidFull := meFull.buildParsedVideoFromNative(fx.server.URL+"/lesson.html", &NativeExtractResult{
		VKey: "native:full", Platform: "原生测试", Duration: 12,
		Post:    PostMeta{Title: "Workshop Full", Platform: "原生测试"},
		Streams: []DirectStream{{FormatID: "hd", Tag: "360P", Kind: "video", Ext: "mp4", URL: fx.server.URL + "/Workshop.mp4"}},
	}, nil)
	meFull.mu.Lock()
	meFull.videos[vidFull.VideoID] = vidFull
	meFull.mu.Unlock()
	tFull, err := meFull.AddDownload(DownloadRequest{VideoID: vidFull.VideoID, OptionIndex: 0})
	if err != nil {
		t.Fatal(err)
	}
	resFull := waitForMediaTaskTerminal(t, meFull, tFull.ID, 20*time.Second)
	if resFull.Status != "done" {
		t.Fatalf("full download failed: %+v", resFull)
	}
	gotFull, err := os.ReadFile(resFull.Filepath)
	if err != nil || !bytes.Equal(origBytes, gotFull) {
		t.Fatalf("full native stream should match source bytes exactly (err=%v len=%d vs %d)", err, len(gotFull), len(origBytes))
	}

	// 2. Fast cut (Precise: false) on kf4 stream outputs trimmed clip (< 12s) with both tracks
	meFast, _, _, _, _ := newSectionTestEngine(t)
	vidFast := meFast.buildParsedVideoFromNative(fx.server.URL+"/lesson_kf4.html", &NativeExtractResult{
		VKey: "native:fast", Platform: "原生测试", Duration: 12,
		Post:    PostMeta{Title: "Workshop Fast", Platform: "原生测试"},
		Streams: []DirectStream{{FormatID: "hd", Tag: "360P", Kind: "video", Ext: "mp4", URL: fx.server.URL + "/Workshop_kf4.mp4"}},
	}, nil)
	meFast.mu.Lock()
	meFast.videos[vidFast.VideoID] = vidFast
	meFast.mu.Unlock()
	tFast, err := meFast.AddDownload(DownloadRequest{VideoID: vidFast.VideoID, OptionIndex: 0, Section: []float64{6, 10}, Precise: false})
	if err != nil {
		t.Fatal(err)
	}
	resFast := waitForMediaTaskTerminal(t, meFast, tFast.ID, 20*time.Second)
	if resFast.Status != "done" {
		t.Fatalf("fast cut failed: %+v", resFast)
	}
	pmFast := probeMediaFile(t, fx.ffprobeBin, resFast.Filepath)
	if !pmFast.HasVideo || !pmFast.HasAudio || pmFast.Duration >= 11.0 || pmFast.Duration < 3.5 {
		t.Fatalf("unexpected fast cut probe: %+v", pmFast)
	}

	// 3. Cancellation during slow native stream download prevents done / final output
	startedSlow := make(chan struct{}, 1)
	releaseSlow := make(chan struct{})
	slowSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "video/mp4")
		w.Header().Set("Content-Length", "1048576")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(bytes.Repeat([]byte("A"), 4096))
		if fl, ok := w.(http.Flusher); ok {
			fl.Flush()
		}
		select {
		case startedSlow <- struct{}{}:
		default:
		}
		select {
		case <-r.Context().Done():
		case <-releaseSlow:
		}
	}))
	defer close(releaseSlow)
	defer slowSrv.Close()

	meCancel, histCancel, _, evsCancel, muCancel := newSectionTestEngine(t)
	vidCancel := meCancel.buildParsedVideoFromNative(slowSrv.URL+"/video", &NativeExtractResult{
		VKey: "native:cancel", Platform: "原生测试", Duration: 12,
		Post:    PostMeta{Title: "Cancel Clip", Platform: "原生测试"},
		Streams: []DirectStream{{FormatID: "hd", Tag: "360P", Kind: "video", Ext: "mp4", URL: slowSrv.URL + "/slow.mp4"}},
	}, nil)
	meCancel.mu.Lock()
	meCancel.videos[vidCancel.VideoID] = vidCancel
	meCancel.mu.Unlock()
	tCancel, err := meCancel.AddDownload(DownloadRequest{VideoID: vidCancel.VideoID, OptionIndex: 0, Section: []float64{6, 10}, Precise: true})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-startedSlow:
	case <-time.After(5 * time.Second):
		t.Fatal("slow stream did not start")
	}
	if _, err := meCancel.CancelTask(tCancel.ID); err != nil {
		t.Fatal(err)
	}
	resCancel := waitForMediaTaskTerminal(t, meCancel, tCancel.ID, 10*time.Second)
	if resCancel.Status != "canceled" {
		t.Fatalf("expected canceled, got %+v", resCancel)
	}
	muCancel.Lock()
	for _, ev := range *evsCancel {
		if ev == "taskDone" {
			t.Fatal("canceled task must not emit taskDone")
		}
	}
	muCancel.Unlock()
	if histCancel.Counts()["downloads"] != 0 {
		t.Fatal("canceled task must not be archived")
	}

	// 4. Restart recovery safety:
	// (a) Untrimmed .src.part on disk with nil nativeOutput must NOT be accepted as final output;
	//     instead restart resumes and produces the trimmed 4s clip.
	recDir := t.TempDir()
	recPkg := filepath.Join(recDir, "pkg-untrimmed")
	if err := os.MkdirAll(recPkg, 0o755); err != nil {
		t.Fatal(err)
	}
	destName := "Recovery Clip [360P [片段 00-06-00-10]].mp4"
	destPath := filepath.Join(recPkg, destName)
	// Place full untrimmed 12s source at .src.part (simulating crash right before ffmpeg trim)
	if err := os.WriteFile(destPath+".src.part", origBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	recSettings, recSecrets := LoadSettings(recDir), NewSecretStore(recDir)
	recHist, err := OpenHistory(recDir, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer recHist.Close()

	// Ensure nativeOutput pointing at nonexistent dest returns finalizedIn == false even if .src.part exists
	stSrc, err := os.Stat(destPath + ".src.part")
	if err != nil {
		t.Fatal(err)
	}
	bogusOut := &nativeMediaOutput{Path: destPath, Size: stSrc.Size(), ModTime: stSrc.ModTime()}
	if bogusOut.finalizedIn(recPkg) {
		t.Fatal("untrimmed .src.part must never satisfy finalizedIn")
	}

	// Now simulate recovery when task has a completed trimmed clip at dest + leftover .src.part
	trimmedTmp := filepath.Join(recPkg, "pre-trimmed.mp4")
	if rawErr, err := trimNativeStreamFile(context.Background(), fx.ffmpegBin, fx.mp4Path, trimmedTmp, "mp4", false, 6, 4, true); err != nil {
		t.Fatalf("pre-trim helper: %v (%s)", err, rawErr)
	}
	if err := os.Rename(trimmedTmp, destPath); err != nil {
		t.Fatal(err)
	}
	stTrim, err := os.Stat(destPath)
	if err != nil {
		t.Fatal(err)
	}
	goodOut := &nativeMediaOutput{Path: destPath, Size: stTrim.Size(), ModTime: stTrim.ModTime()}

	first := NewMediaEngine(recDir, recSettings, recSecrets, recHist, nil, nil, nil, nil, func(string, any) {})
	first.tasks[1] = &MediaTask{
		ID: "vid-1", NumericID: 1, Status: "running", Kind: "video", Title: "Recovery Clip",
		OutDir: recPkg, PackageDir: recPkg, Section: []float64{6, 10}, precise: true,
		option: QualityOption{Format: "native-stream:0", Kind: "video"}, nativeOutput: goodOut,
	}
	first.taskOrder = []int64{1}
	if err := first.saveTasksLocked(); err != nil {
		t.Fatal(err)
	}
	first.Shutdown()

	second := NewMediaEngine(recDir, recSettings, recSecrets, recHist, nil, nil, nil, nil, func(string, any) {})
	defer second.Shutdown()
	if err := second.LoadSavedTasks(); err != nil {
		t.Fatal(err)
	}
	second.StartSavedTasks()
	recDone := waitForMediaTaskTerminal(t, second, "vid-1", 10*time.Second)
	if recDone.Status != "done" || recDone.Filepath != destPath {
		t.Fatalf("unexpected recovered clip task: %+v", recDone)
	}
	pmRec := probeMediaFile(t, fx.ffprobeBin, recDone.Filepath)
	if math.Abs(pmRec.Duration-4.0) > 0.1 {
		t.Fatalf("recovered output should be 4.0s clip, got %.3fs", pmRec.Duration)
	}
	if _, err := os.Stat(destPath + ".src.part"); !os.IsNotExist(err) {
		t.Fatalf("recovery should remove leftover .src.part, err=%v", err)
	}
}
