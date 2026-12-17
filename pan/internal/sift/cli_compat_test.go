package sift

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestBuildQualityOptionsResolutionKnown(t *testing.T) {
	// 1. Explicit height formats -> ResolutionKnown=true
	infoKnown := &ytdlpInfo{
		ID:       "vid1",
		Duration: 10,
		Formats: []ytdlpFormat{
			{FormatID: "137", VCodec: "avc1.640028", ACodec: "none", Width: 1920, Height: 1080},
			{FormatID: "140", VCodec: "none", ACodec: "mp4a.40.2", ABR: 128},
		},
	}
	opts := buildQualityOptions(infoKnown, "compat", true)
	if len(opts) == 0 || opts[0].Res != 1080 || !opts[0].ResolutionKnown {
		t.Fatalf("expected known 1080p video option, got %+v", opts)
	}

	// 2. Unprobed fallback -> ResolutionKnown=false, Res=0 (never fake 1080)
	infoUnknown := &ytdlpInfo{
		ID:       "vid2",
		Duration: 12,
		Formats:  []ytdlpFormat{{FormatID: "0", Ext: "mp4"}},
	}
	fallbackOpts := buildQualityOptions(infoUnknown, "compat", true)
	if len(fallbackOpts) != 1 || fallbackOpts[0].Format != "bestvideo+bestaudio/best" || fallbackOpts[0].Res != 0 || fallbackOpts[0].ResolutionKnown {
		t.Fatalf("expected unknown-res fallback with Res=0, ResolutionKnown=false, got %+v", fallbackOpts)
	}
}

func TestReadOnlyParseSkipsHistoryAndMarksEventsIsolated(t *testing.T) {
	dataDir := t.TempDir()
	settings := LoadSettings(dataDir)
	secrets := NewSecretStore(dataDir)
	thumbs := NewThumbCache(dataDir)
	hist, err := OpenHistory(dataDir, thumbs)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = hist.Close() })

	var mu sync.Mutex
	var gotEv string
	var gotData map[string]any
	me := NewMediaEngine(dataDir, settings, secrets, hist, thumbs, nil, nil, nil, func(ev string, data any) {
		mu.Lock()
		defer mu.Unlock()
		if ev == "parseResult" {
			gotEv = ev
			gotData, _ = data.(map[string]any)
		}
	})
	t.Cleanup(me.Shutdown)

	vid := &ParsedVideo{
		VideoID:     "vid-ro-1",
		URL:         "https://example.com/v",
		WebpageURL:  "https://example.com/v",
		Title:       "ReadOnly Preview",
		Platform:    "网页",
		ContentType: "video",
		VKey:        "web:ro1",
		Options:     []QualityOption{{Index: 0, Tag: "最佳画质", Format: "bestvideo+bestaudio/best", Kind: "video"}},
	}
	me.publishParsedVideo("job-ro", vid.URL, vid, "", ParseOptions{ReadOnly: true})

	mu.Lock()
	evName, evData := gotEv, gotData
	mu.Unlock()

	if evName != "parseResult" || evData["readOnly"] != true || evData["isolated"] != true {
		t.Fatalf("expected isolated readOnly parseResult event, got ev=%q data=%+v", evName, evData)
	}
	if parses := hist.Parses("", 50, "", nil); len(parses) != 0 {
		t.Fatalf("readOnly parse must not write parses history, got %d rows", len(parses))
	}
	if _, err := me.AddDownload(DownloadRequest{VideoID: vid.VideoID, OptionIndex: 0}); err == nil {
		t.Fatalf("readOnly parsed videoId must not be registered for AddDownload")
	}
}

func TestAddDownloadClientRequestIDIdempotencyAndPersistence(t *testing.T) {
	dataDir := t.TempDir()
	outDir := filepath.Join(dataDir, "out")
	settings := LoadSettings(dataDir)
	if _, err := settings.Update(map[string]any{"download_dir": outDir, "notify_sound": false}); err != nil {
		t.Fatal(err)
	}
	secrets := NewSecretStore(dataDir)
	thumbs := NewThumbCache(dataDir)
	hist, err := OpenHistory(dataDir, thumbs)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = hist.Close() })

	me := NewMediaEngine(dataDir, settings, secrets, hist, thumbs, nil, nil, nil, func(string, any) {})
	// Keep tasks paused/non-running by cancelling baseCtx? No, closing prevents AddDownload.
	// Instead use a gallery with 0 images or cancel immediately after AddDownload, OR use a valid native video pointing nowhere?
	// Even better: acquire all concurrency slots on limiter so tasks stay cleanly queued while testing deduplication!
	for i := 0; i < settings.Get().MaxConcurrent; i++ {
		if !me.limiter.Acquire(me.baseCtx) {
			t.Fatal("failed to hold limiter slot")
		}
	}
	t.Cleanup(func() {
		me.Shutdown()
	})

	vid := &ParsedVideo{
		VideoID:  "vid-idem-1",
		URL:      "https://example.com/video",
		Title:    "Idempotent Clip",
		Platform: "网页",
		VKey:     "web:idem1",
		Options: []QualityOption{
			{Index: 0, Label: "720P", Tag: "720P", Format: "f-720", Kind: "video", Res: 720, ResolutionKnown: true},
		},
	}
	me.mu.Lock()
	me.videos[vid.VideoID] = vid
	me.mu.Unlock()

	// Reject oversized clientRequestId
	if _, err := me.AddDownload(DownloadRequest{
		VideoID:         vid.VideoID,
		OptionIndex:     0,
		ClientRequestID: strings.Repeat("x", 129),
	}); err == nil {
		t.Fatal("expected error for >128 char clientRequestId")
	}

	// Concurrent burst of 6 identical requests must produce exactly 1 task and 1 package directory.
	const workers = 6
	results := make([]*MediaTask, workers)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			results[idx], errs[idx] = me.AddDownload(DownloadRequest{
				VideoID:         vid.VideoID,
				OptionIndex:     0,
				OutDir:          outDir,
				ClientRequestID: "req-unique-001",
			})
		}(i)
	}
	wg.Wait()

	var firstID string
	for i := 0; i < workers; i++ {
		if errs[i] != nil {
			t.Fatalf("worker %d AddDownload failed: %v", i, errs[i])
		}
		if results[i] == nil || results[i].ClientRequestID != "req-unique-001" {
			t.Fatalf("worker %d unexpected task: %+v", i, results[i])
		}
		if firstID == "" {
			firstID = results[i].ID
		} else if results[i].ID != firstID {
			t.Fatalf("duplicate task created: got %s and %s", firstID, results[i].ID)
		}
	}

	if tasks := me.ListTasks(); len(tasks) != 1 {
		t.Fatalf("expected exactly 1 task in queue, got %d", len(tasks))
	}
	entries, err := os.ReadDir(outDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("expected exactly 1 package directory in %s, got %d (%v)", outDir, len(entries), entries)
	}

	// Shut down first engine and reload into a fresh MediaEngine -> same ClientRequestID still deduplicates even without re-parsing!
	me.Shutdown()

	me2 := NewMediaEngine(dataDir, settings, secrets, hist, thumbs, nil, nil, nil, func(string, any) {})
	t.Cleanup(me2.Shutdown)
	if err := me2.LoadSavedTasks(); err != nil {
		t.Fatalf("LoadSavedTasks: %v", err)
	}
	replayed, err := me2.AddDownload(DownloadRequest{
		VideoID:         "nonexistent-after-restart",
		OptionIndex:     0,
		ClientRequestID: "req-unique-001",
	})
	if err != nil {
		t.Fatalf("replayed AddDownload after restart failed: %v", err)
	}
	if replayed.ID != firstID || replayed.ClientRequestID != "req-unique-001" {
		t.Fatalf("expected persisted task %s, got %+v", firstID, replayed)
	}
}
