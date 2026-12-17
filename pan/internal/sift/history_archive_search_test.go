package sift

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"pandl/internal/fsutil"
	"pandl/internal/queue"
)

func TestDirectVideoClassificationAndCrossSourceDuplicates(t *testing.T) {
	fx := newWorkshopFixture(t, false)
	origBytes, err := os.ReadFile(fx.mp4Path)
	if err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	dlRoot := filepath.Join(dir, "downloads")
	if err := os.MkdirAll(dlRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	h, err := OpenHistory(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	// 1. Webpage download: Workshop.mp4 + English SRT attachment
	webPkg := filepath.Join(dlRoot, "[网页-视频] Sift Workshop")
	if err := os.MkdirAll(webPkg, 0o755); err != nil {
		t.Fatal(err)
	}
	webMP4 := filepath.Join(webPkg, "Sift Workshop.mp4")
	webSRT := filepath.Join(webPkg, "Sift Workshop.en.srt")
	if err := os.WriteFile(webMP4, origBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(webSRT, []byte("1\n00:00:01,000 --> 00:00:06,000\nCamera exposure\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	webID, err := h.AddRecordWithPackage(
		"web:workshop", "Sift Workshop", "网页", "", fx.server.URL+"/lesson.html",
		"默认", webMP4, webPkg, int64(len(origBytes)), "video", 0, "", "video", webMP4, webSRT,
	)
	if err != nil {
		t.Fatal(err)
	}

	// 2. Direct HTTP download of byte-identical Workshop.mp4
	directPkg := filepath.Join(dlRoot, "[直链-直链] Workshop.mp4")
	if err := os.MkdirAll(directPkg, 0o755); err != nil {
		t.Fatal(err)
	}
	directMP4 := filepath.Join(directPkg, "Workshop.mp4")
	if err := os.WriteFile(directMP4, origBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := h.RecordPanCompletion(queue.TaskView{
		ID: "direct-1", Provider: "direct", Name: "Workshop.mp4",
		Status: queue.StatusCompleted, FilePath: directMP4, PackageDir: directPkg,
		OwnedFiles: []string{directMP4}, Size: int64(len(origBytes)),
	}); err != nil {
		t.Fatal(err)
	}

	// 3. Legacy direct-link MP4 record saved under older schema (kind='pan', content_type='pan', content_sha256='')
	legacyPkg := filepath.Join(dlRoot, "[直链-旧版] Legacy.mp4")
	if err := os.MkdirAll(legacyPkg, 0o755); err != nil {
		t.Fatal(err)
	}
	legacyMP4 := filepath.Join(legacyPkg, "Legacy.mp4")
	if err := os.WriteFile(legacyMP4, origBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := h.db.Exec(
		`INSERT INTO downloads (vkey, title, platform, filepath, package_dir, size, ts, kind, count, content_type, owned_files, content_sha256)
		 VALUES ('pan:direct:legacy', 'Legacy.mp4', '直链', ?, ?, ?, ?, 'pan', 1, 'pan', '[]', '')`,
		legacyMP4, legacyPkg, int64(len(origBytes)), float64(time.Now().Unix())-10,
	); err != nil {
		t.Fatal(err)
	}

	// 4. Same-title different-content file (MUST NOT be flagged as duplicate!)
	diffPkg := filepath.Join(dlRoot, "[网页-视频] Sift Workshop (2)")
	if err := os.MkdirAll(diffPkg, 0o755); err != nil {
		t.Fatal(err)
	}
	diffMP4 := filepath.Join(diffPkg, "Sift Workshop.mp4")
	if err := os.WriteFile(diffMP4, []byte("different-content-same-title"), 0o644); err != nil {
		t.Fatal(err)
	}
	diffID, err := h.AddRecordWithPackage(
		"web:workshop-diff", "Sift Workshop", "网页", "", "http://example.test/other.html",
		"720P", diffMP4, diffPkg, 28, "video", 0, "", "video", diffMP4,
	)
	if err != nil {
		t.Fatal(err)
	}

	// 5. Clipped [6, 10] version of Workshop.mp4 (different bytes -> MUST NOT be flagged as duplicate!)
	clipPkg := filepath.Join(dlRoot, "[网页-视频片段] Sift Workshop")
	if err := os.MkdirAll(clipPkg, 0o755); err != nil {
		t.Fatal(err)
	}
	clipMP4 := filepath.Join(clipPkg, "Sift Workshop [片段 00-06-00-10].mp4")
	if rawErr, err := trimNativeStreamFile(context.Background(), fx.ffmpegBin, fx.mp4Path, clipMP4, "mp4", false, 6, 4, true); err != nil {
		t.Fatalf("trim clip: %v (%s)", err, rawErr)
	}
	clipInfo, err := os.Stat(clipMP4)
	if err != nil {
		t.Fatal(err)
	}
	clipID, err := h.AddRecordWithPackage(
		"web:workshop-clip", "Sift Workshop", "网页", "", fx.server.URL+"/lesson.html",
		"默认 [片段 00-06-00-10]", clipMP4, clipPkg, clipInfo.Size(), "video", 0, "", "video", clipMP4,
	)
	if err != nil {
		t.Fatal(err)
	}

	// 6. Direct non-media archive (.zip) stays in cloud category with source "直链"
	zipPkg := filepath.Join(dlRoot, "[直链-直链] archive.zip")
	if err := os.MkdirAll(zipPkg, 0o755); err != nil {
		t.Fatal(err)
	}
	zipPath := filepath.Join(zipPkg, "archive.zip")
	if err := os.WriteFile(zipPath, []byte("PK-zip-bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := h.RecordPanCompletion(queue.TaskView{
		ID: "direct-zip", Provider: "direct", Name: "archive.zip",
		Status: queue.StatusCompleted, FilePath: zipPath, PackageDir: zipPkg,
		OwnedFiles: []string{zipPath}, Size: 12,
	}); err != nil {
		t.Fatal(err)
	}

	// --- Verify Classification & Facets ---
	facets := h.Facets(false)
	if facets.Total != 6 || facets.ByCategory["video"] != 5 || facets.ByCategory["cloud"] != 1 {
		t.Fatalf("unexpected facets: %+v", facets)
	}
	if facets.ByContentType["video"] != 5 || facets.ByContentType["pan"] != 1 {
		t.Fatalf("unexpected contentType facets: %+v", facets.ByContentType)
	}
	foundVideoDirect := false
	foundCloudDirect := false
	for _, s := range facets.Sources {
		if s.Category == "video" && s.Key == "direct" && s.Label == "直链" && s.Count == 2 {
			foundVideoDirect = true
		}
		if s.Category == "cloud" && s.Key == "direct" && s.Label == "直链" && s.Count == 1 {
			foundCloudDirect = true
		}
	}
	if !foundVideoDirect || !foundCloudDirect {
		t.Fatalf("expected direct source facet in both video (count=2) and cloud (count=1), got %+v", facets.Sources)
	}

	// Direct MP4s are discoverable under video category AND keep sourceLabel == "直链"
	directVideos := h.RecentFilteredWithContentType("", 50, nil, "video", "direct", "video")
	if len(directVideos) != 2 {
		t.Fatalf("expected 2 direct videos (new + legacy), got %d: %+v", len(directVideos), directVideos)
	}
	for _, r := range directVideos {
		if r.ContentType != "video" || r.Category != "video" || r.SourceKey != "direct" || r.SourceLabel != "直链" {
			t.Fatalf("unexpected direct video classification: %+v", r)
		}
	}

	// Cloud direct filter returns ONLY archive.zip
	cloudDirect := h.RecentFiltered("", 50, nil, "cloud", "direct")
	if len(cloudDirect) != 1 || cloudDirect[0].Title != "archive.zip" {
		t.Fatalf("expected only archive.zip in cloud/direct, got %+v", cloudDirect)
	}

	// --- Verify Cross-Source SHA-256 Duplicate Detection ---
	allVideos := h.RecentFiltered("", 50, nil, "video", "all")
	byID := map[int64]HistoryRow{}
	var directNewID int64
	for _, r := range allVideos {
		byID[r.ID] = r
		if r.Filepath == directMP4 {
			directNewID = r.ID
		}
	}
	if directNewID == 0 {
		t.Fatal("directMP4 row missing from video category")
	}

	// Webpage MP4 and Direct MP4 (and Legacy MP4) share the exact SHA-256 -> each lists the other 2 as duplicates
	webRow := byID[webID]
	if len(webRow.Duplicates) != 2 {
		t.Fatalf("expected webpage MP4 to detect 2 byte-identical peers, got %+v", webRow.Duplicates)
	}
	sawDirectPeer := false
	for _, dup := range webRow.Duplicates {
		if dup.ID == directNewID && dup.SourceLabel == "直链" {
			sawDirectPeer = true
		}
	}
	if !sawDirectPeer {
		t.Fatalf("webpage row duplicates did not reference direct peer %d: %+v", directNewID, webRow.Duplicates)
	}
	dirRow := byID[directNewID]
	if len(dirRow.Duplicates) != 2 {
		t.Fatalf("expected direct MP4 to detect 2 byte-identical peers, got %+v", dirRow.Duplicates)
	}

	// Same-title different-bytes AND trimmed clip MUST NOT be flagged as duplicates
	if len(byID[diffID].Duplicates) != 0 {
		t.Fatalf("same-title different-content file falsely flagged as duplicate: %+v", byID[diffID].Duplicates)
	}
	if len(byID[clipID].Duplicates) != 0 {
		t.Fatalf("trimmed clip falsely flagged as duplicate: %+v", byID[clipID].Duplicates)
	}

	// Both files and webpage's SRT attachment are preserved untouched (no auto-delete/merge)
	for _, p := range []string{webMP4, webSRT, directMP4} {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("expected preserved file %s: %v", p, err)
		}
	}

	// --- Verify Safe Deletion (separate copies AND shared filepath reference) ---
	// (a) Deleting direct record + its file must NOT harm webpage MP4 or webpage SRT
	if _, err := h.DeleteDownloadFiles(directNewID, dlRoot, func(string) []fsutil.DownloadReference { return nil }); err != nil {
		t.Fatalf("DeleteDownloadFiles(direct): %v", err)
	}
	if err := h.Delete(directNewID, false); err != nil {
		t.Fatalf("Delete(direct): %v", err)
	}
	if _, err := os.Stat(webMP4); err != nil {
		t.Fatalf("deleting direct copy broke webpage MP4: %v", err)
	}
	if _, err := os.Stat(webSRT); err != nil {
		t.Fatalf("deleting direct copy broke webpage SRT: %v", err)
	}

	// (b) If two records ever share the exact same filepath on disk, deleting one
	// must NOT remove the shared file on disk while the sibling still references it.
	sharedID, err := h.AddRecordWithPackage(
		"web:shared-ref", "Shared Ref Copy", "网页", "", "http://example.test/shared",
		"默认", webMP4, webPkg, int64(len(origBytes)), "video", 0, "", "video", webMP4,
	)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.DeleteDownloadFiles(sharedID, dlRoot, func(string) []fsutil.DownloadReference { return nil }); err != nil {
		t.Fatalf("DeleteDownloadFiles(shared): %v", err)
	}
	if err := h.Delete(sharedID, false); err != nil {
		t.Fatalf("Delete(shared): %v", err)
	}
	if _, err := os.Stat(webMP4); err != nil {
		t.Fatalf("deleting one shared-reference record removed the surviving record's file: %v", err)
	}
}

func TestSubtitleFullTextSearchEndToEndAndLifecycle(t *testing.T) {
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

	parseCh := make(chan *ParsedVideo, 4)
	emit := func(ev string, data any) {
		if ev == "parseResult" {
			if m, ok := data.(map[string]any); ok {
				if v, ok := m["video"].(*ParsedVideo); ok {
					parseCh <- v
				}
			}
		}
	}
	me := NewMediaEngine(dataDir, settings, secrets, hist, thumbs, nil, nil, nil, emit)
	defer me.Shutdown()

	parseLesson := func() *ParsedVideo {
		t.Helper()
		me.SubmitParse([]string{fx.server.URL + "/lesson.html"}, false, nil)
		select {
		case v := <-parseCh:
			return v
		case <-time.After(30 * time.Second):
			t.Fatal("timed out parsing lesson.html")
			return nil
		}
	}

	saveSubs := true

	// 1. Download FULL lesson.html with subtitles
	v1 := parseLesson()
	tFull, err := me.AddDownload(DownloadRequest{VideoID: v1.VideoID, OptionIndex: 0, SaveSubs: &saveSubs})
	if err != nil {
		t.Fatal(err)
	}
	doneFull := waitForMediaTaskTerminal(t, me, tFull.ID, 45*time.Second)
	if doneFull.Status != "done" || doneFull.HistoryID <= 0 {
		t.Fatalf("full download failed: %+v", doneFull)
	}

	// 2. Download CLIPPED [6, 10] lesson.html with subtitles
	v2 := parseLesson()
	tClip, err := me.AddDownload(DownloadRequest{VideoID: v2.VideoID, OptionIndex: 0, Section: []float64{6, 10}, Precise: true, SaveSubs: &saveSubs})
	if err != nil {
		t.Fatal(err)
	}
	doneClip := waitForMediaTaskTerminal(t, me, tClip.ID, 45*time.Second)
	if doneClip.Status != "done" || doneClip.HistoryID <= 0 {
		t.Fatalf("clip download failed: %+v", doneClip)
	}

	// 3. Search "Camera exposure" -> hits ONLY full video at t=1s, NOT the [6, 10] clip!
	camRows := hist.RecentFiltered("Camera exposure", 50, nil, "all", "all")
	if len(camRows) != 1 || camRows[0].ID != doneFull.HistoryID {
		t.Fatalf("expected 'Camera exposure' to match only full video %d, got %+v", doneFull.HistoryID, camRows)
	}
	if len(camRows[0].SubtitleMatches) != 1 ||
		camRows[0].SubtitleMatches[0].Text != "Camera exposure" ||
		camRows[0].SubtitleMatches[0].StartSec != 1 ||
		camRows[0].SubtitleMatches[0].Timecode != "00:01" {
		t.Fatalf("unexpected Camera exposure subtitle match: %+v", camRows[0].SubtitleMatches)
	}

	// Case-insensitive search works too
	if ci := hist.RecentFiltered("camera EXPOSURE", 50, nil, "all", "all"); len(ci) != 1 || ci[0].ID != doneFull.HistoryID {
		t.Fatalf("case-insensitive subtitle search failed: %+v", ci)
	}

	// 4. Search "Shutter priority" -> hits BOTH full video at t=6s AND clip at t=0s!
	shutterRows := hist.RecentFiltered("Shutter priority", 50, nil, "all", "all")
	if len(shutterRows) != 2 {
		t.Fatalf("expected 'Shutter priority' to match both full and clip, got %d: %+v", len(shutterRows), shutterRows)
	}
	matchByID := map[int64][]SubtitleMatch{}
	for _, r := range shutterRows {
		matchByID[r.ID] = r.SubtitleMatches
	}
	if ms := matchByID[doneFull.HistoryID]; len(ms) != 1 || ms[0].StartSec != 6 || ms[0].Timecode != "00:06" || ms[0].Text != "Shutter priority" {
		t.Fatalf("unexpected full-video Shutter priority match: %+v", ms)
	}
	if ms := matchByID[doneClip.HistoryID]; len(ms) != 1 || ms[0].StartSec != 0 || ms[0].Timecode != "00:00" || ms[0].Text != "Shutter priority" {
		t.Fatalf("unexpected clip Shutter priority match: %+v", ms)
	}

	// 5. Existing title & platform search preserved
	if byTitle := hist.RecentFiltered("Sift Workshop", 50, nil, "all", "all"); len(byTitle) != 2 {
		t.Fatalf("title search broken: got %d", len(byTitle))
	}
	if byPlatform := hist.RecentFiltered(doneFull.Platform, 50, nil, "video", "all"); len(byPlatform) != 2 {
		t.Fatalf("platform search broken for %q: got %d", doneFull.Platform, len(byPlatform))
	}

	// 6. Backfill of pre-existing Chinese subtitle (row inserted without pre-existing index)
	zhPkg := filepath.Join(dlDir, "[B站-视频] 摄影基础课")
	if err := os.MkdirAll(zhPkg, 0o755); err != nil {
		t.Fatal(err)
	}
	zhMP4 := filepath.Join(zhPkg, "摄影基础课.mp4")
	zhSRT := filepath.Join(zhPkg, "摄影基础课.zh-Hans.srt")
	if err := os.WriteFile(zhMP4, []byte("zh-video"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(zhSRT, []byte("1\n00:00:03,000 --> 00:00:08,000\n使用快门优先锁定运动瞬间\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := hist.db.Exec(
		`INSERT INTO downloads (vkey, title, platform, filepath, package_dir, size, ts, kind, count, content_type, owned_files)
		 VALUES ('bili:legacy-zh', '摄影基础课', 'B站', ?, ?, 8, ?, 'video', 0, 'video', '[]')`,
		zhMP4, zhPkg, float64(time.Now().Unix()),
	)
	if err != nil {
		t.Fatal(err)
	}
	zhID, _ := res.LastInsertId()

	zhHits := hist.RecentFiltered("快门优先", 50, nil, "video", "bilibili")
	if len(zhHits) != 1 || zhHits[0].ID != zhID || len(zhHits[0].SubtitleMatches) != 1 ||
		zhHits[0].SubtitleMatches[0].StartSec != 3 || zhHits[0].SubtitleMatches[0].Lang != "zh-Hans" {
		t.Fatalf("Chinese subtitle backfill search failed: %+v", zhHits)
	}

	// 7. Index update when SRT is modified on disk (change content + advance mtime)
	updatedSRT := "1\n00:00:09,000 --> 00:00:12,000\n改用光圈优先控制景深\n"
	if err := os.WriteFile(zhSRT, []byte(updatedSRT), 0o644); err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(2 * time.Second)
	_ = os.Chtimes(zhSRT, future, future)

	if oldHits := hist.RecentFiltered("快门优先", 50, nil, "all", "all"); len(oldHits) != 0 {
		t.Fatalf("stale phrase should no longer match after SRT update, got %+v", oldHits)
	}
	newHits := hist.RecentFiltered("光圈优先", 50, nil, "all", "all")
	if len(newHits) != 1 || newHits[0].ID != zhID || newHits[0].SubtitleMatches[0].StartSec != 9 {
		t.Fatalf("updated SRT phrase did not re-index: %+v", newHits)
	}

	// 8. File moved/deleted outside Sift: subtitle search purges stale match, title search still preserves record
	movedSRT := filepath.Join(t.TempDir(), "moved.srt")
	if err := os.Rename(zhSRT, movedSRT); err != nil {
		t.Fatal(err)
	}
	if movedHits := hist.RecentFiltered("光圈优先", 50, nil, "all", "all"); len(movedHits) != 0 {
		t.Fatalf("moved subtitle should not produce ghost match, got %+v", movedHits)
	}
	if titleStill := hist.RecentFiltered("摄影基础课", 50, nil, "all", "all"); len(titleStill) != 1 || titleStill[0].ID != zhID {
		t.Fatalf("record should still be searchable by title after subtitle moved: %+v", titleStill)
	}

	// 9. Record deletion purges subtitle_cues and subtitle_files rows
	if err := hist.Delete(doneFull.HistoryID, false); err != nil {
		t.Fatal(err)
	}
	if afterDel := hist.RecentFiltered("Camera exposure", 50, nil, "all", "all"); len(afterDel) != 0 {
		t.Fatalf("deleted record still matched subtitle search: %+v", afterDel)
	}
	var cueCount, fileCount int
	_ = hist.db.QueryRow(`SELECT COUNT(*) FROM subtitle_cues WHERE history_id=?`, doneFull.HistoryID).Scan(&cueCount)
	_ = hist.db.QueryRow(`SELECT COUNT(*) FROM subtitle_files WHERE history_id=?`, doneFull.HistoryID).Scan(&fileCount)
	if cueCount != 0 || fileCount != 0 {
		t.Fatalf("expected 0 orphaned subtitle rows after Delete, got cues=%d files=%d", cueCount, fileCount)
	}
}

func TestSubtitleSearchSupportsASSAndLRC(t *testing.T) {
	dir := t.TempDir()
	h, err := OpenHistory(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	// 1. ASS subtitle / Bilibili danmaku with override tags
	assPkg := filepath.Join(dir, "[B站-视频] 摄影弹幕")
	if err := os.MkdirAll(assPkg, 0o755); err != nil {
		t.Fatal(err)
	}
	assVideo := filepath.Join(assPkg, "摄影弹幕.mp4")
	assFile := filepath.Join(assPkg, "摄影弹幕.ass")
	if err := os.WriteFile(assVideo, []byte("ass-video"), 0o644); err != nil {
		t.Fatal(err)
	}
	assBody := "[Script Info]\nScriptType: v4.00+\n\n[Events]\n" +
		"Format: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text\n" +
		"Dialogue: 0,0:00:12.50,0:00:18.00,R2L,,0,0,0,,{\\move(1920,120,-200,120)}这里讲得太清楚了\n"
	if err := os.WriteFile(assFile, []byte(assBody), 0o644); err != nil {
		t.Fatal(err)
	}
	assID, err := h.AddRecordWithPackage("bili:ass", "摄影弹幕", "B站", "", "https://bilibili.com/video/BV1", "1080P", assVideo, assPkg, 9, "video", 0, "", "video", assVideo, assFile)
	if err != nil {
		t.Fatal(err)
	}

	// 2. LRC timed lyrics with multiple timestamps per line
	lrcPkg := filepath.Join(dir, "[音乐-音频] 晴天")
	if err := os.MkdirAll(lrcPkg, 0o755); err != nil {
		t.Fatal(err)
	}
	lrcAudio := filepath.Join(lrcPkg, "晴天.mp3")
	lrcFile := filepath.Join(lrcPkg, "晴天.lrc")
	if err := os.WriteFile(lrcAudio, []byte("lrc-audio"), 0o644); err != nil {
		t.Fatal(err)
	}
	lrcBody := "[ti:晴天]\n[00:08.50][01:02.00]刮风这天我试过握着你手\n[00:15.00]但偏偏雨渐渐\n"
	if err := os.WriteFile(lrcFile, []byte(lrcBody), 0o644); err != nil {
		t.Fatal(err)
	}
	lrcID, err := h.AddRecordWithPackage("audio:lrc", "晴天", "网页", "", "https://example.test/song", "MP3", lrcAudio, lrcPkg, 9, "video", 0, "", "audio", lrcAudio, lrcFile)
	if err != nil {
		t.Fatal(err)
	}

	assHits := h.RecentFiltered("讲得太清楚了", 20, nil, "all", "all")
	if len(assHits) != 1 || assHits[0].ID != assID || len(assHits[0].SubtitleMatches) != 1 ||
		assHits[0].SubtitleMatches[0].StartSec != 12 || assHits[0].SubtitleMatches[0].Text != "这里讲得太清楚了" {
		t.Fatalf("ASS search failed: %+v", assHits)
	}

	lrcHits := h.RecentFiltered("握着你手", 20, nil, "all", "all")
	if len(lrcHits) != 1 || lrcHits[0].ID != lrcID || len(lrcHits[0].SubtitleMatches) != 2 ||
		lrcHits[0].SubtitleMatches[0].StartSec != 8 || lrcHits[0].SubtitleMatches[1].StartSec != 62 {
		t.Fatalf("LRC multi-timestamp search failed: %+v", lrcHits)
	}
}

func TestLegacySHA256BackfillSkipsUniqueSizedFiles(t *testing.T) {
	dir := t.TempDir()
	h, err := OpenHistory(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()

	uniqueFile := filepath.Join(dir, "unique-huge.mp4")
	dupA := filepath.Join(dir, "dup-a.mp4")
	dupB := filepath.Join(dir, "dup-b.mp4")
	if err := os.WriteFile(uniqueFile, []byte("unique-bytes-1234567890"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dupA, []byte("identical-payload"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dupB, []byte("identical-payload"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Insert all 3 as legacy rows with empty content_sha256
	for _, tc := range []struct {
		vkey, title, fp string
		sz              int
	}{
		{"legacy:unique", "Unique Movie", uniqueFile, len("unique-bytes-1234567890")},
		{"legacy:a", "Dup A", dupA, len("identical-payload")},
		{"legacy:b", "Dup B", dupB, len("identical-payload")},
	} {
		if _, err := h.db.Exec(
			`INSERT INTO downloads (vkey, title, platform, filepath, package_dir, size, ts, kind, count, content_type, owned_files, content_sha256)
			 VALUES (?, ?, '直链', ?, ?, ?, ?, 'pan', 1, 'video', '[]', '')`,
			tc.vkey, tc.title, tc.fp, dir, tc.sz, float64(time.Now().Unix()),
		); err != nil {
			t.Fatal(err)
		}
	}

	rows := h.RecentFiltered("", 50, nil, "video", "all")
	if len(rows) != 3 {
		t.Fatalf("expected 3 rows, got %d", len(rows))
	}
	byTitle := map[string]HistoryRow{}
	for _, r := range rows {
		byTitle[r.Title] = r
	}
	if byTitle["Unique Movie"].ContentHash != "" {
		t.Fatalf("unique-sized legacy file should NOT be hashed on backfill, got %q", byTitle["Unique Movie"].ContentHash)
	}
	if byTitle["Dup A"].ContentHash == "" || len(byTitle["Dup A"].Duplicates) != 1 || byTitle["Dup A"].Duplicates[0].Title != "Dup B" {
		t.Fatalf("same-size legacy duplicate A not backfilled: %+v", byTitle["Dup A"])
	}
	if byTitle["Dup B"].ContentHash == "" || len(byTitle["Dup B"].Duplicates) != 1 || byTitle["Dup B"].Duplicates[0].Title != "Dup A" {
		t.Fatalf("same-size legacy duplicate B not backfilled: %+v", byTitle["Dup B"])
	}
}
