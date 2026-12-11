package sift

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestMediaQueuePersistsPauseAndOutputChoices(t *testing.T) {
	dir := t.TempDir()
	settings := LoadSettings(dir)
	if _, err := settings.Update(map[string]any{"max_concurrent": 1, "filename_template": "title"}); err != nil {
		t.Fatal(err)
	}
	secrets := NewSecretStore(dir)
	emit := func(string, any) {}
	first := NewMediaEngine(dir, settings, secrets, nil, nil, nil, nil, nil, emit)
	defer first.Shutdown()
	if !first.limiter.Acquire(context.Background()) {
		t.Fatal("could not reserve the download slot")
	}
	defer first.limiter.Release()
	const source = "https://example.test/video?token=fixture-secret"
	first.videos["fixture"] = &ParsedVideo{
		Title: "Fixture", URL: source, VKey: "fixture:1",
		Options:      []QualityOption{{Format: "137+140", Kind: "video", Res: 1080}},
		ExtraCookies: []NetscapeCookie{{Name: "fixture", Value: "fixture-cookie"}},
	}
	task, err := first.AddDownload(DownloadRequest{VideoID: "fixture", OutDir: dir, Section: []float64{4, 10}, Precise: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := first.PauseTask(task.ID); err != nil {
		t.Fatal(err)
	}
	first.Shutdown()

	raw, err := os.ReadFile(first.taskStorePath())
	if err != nil || bytes.Contains(raw, []byte("fixture-secret")) {
		t.Fatalf("queue file is not encrypted: %v", err)
	}
	decoded, err := secrets.ReadFile(first.taskStorePath())
	if err != nil || bytes.Contains(decoded, []byte("fixture-cookie")) {
		t.Fatalf("transient cookies were persisted: %v", err)
	}

	second := NewMediaEngine(dir, settings, secrets, nil, nil, nil, nil, nil, emit)
	defer second.Shutdown()
	if err := second.LoadSavedTasks(); err != nil {
		t.Fatal(err)
	}
	second.StartSavedTasks()
	list := second.ListTasks()
	if len(list) != 1 {
		t.Fatalf("expected one recovered task: %+v", list)
	}
	recovered := list[0]
	if recovered.ID != task.ID || recovered.Status != "paused" || recovered.OutDir != task.OutDir ||
		recovered.URL != source || recovered.option.Format != "137+140" ||
		recovered.outputSettings.FilenameTemplate != "title" || !recovered.precise ||
		len(recovered.Section) != 2 || recovered.Section[0] != 4 || recovered.Section[1] != 10 ||
		recovered.doneCh != nil || second.seq.Load() < task.NumericID {
		t.Fatalf("unexpected recovered task: %+v", recovered)
	}
}

func TestMediaQueueRestartsOnlyActiveTasks(t *testing.T) {
	dir := t.TempDir()
	secrets := NewSecretStore(dir)
	settings := LoadSettings(dir)
	emit := func(string, any) {}
	first := NewMediaEngine(dir, settings, secrets, nil, nil, nil, nil, nil, emit)
	defer first.Shutdown()
	first.mu.Lock()
	first.tasks[1] = &MediaTask{ID: "vid-1", NumericID: 1, Status: "merging", OutDir: dir, PackageDir: dir, Speed: 15}
	first.tasks[2] = &MediaTask{ID: "vid-2", NumericID: 2, Status: "running", OutDir: dir, PackageDir: dir, stopReason: "cancel"}
	first.tasks[3] = &MediaTask{ID: "vid-3", NumericID: 3, Status: "failed", OutDir: dir, PackageDir: dir, Error: "failed"}
	first.taskOrder = []int64{3, 2, 1}
	err := first.saveTasksLocked()
	first.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}

	second := NewMediaEngine(dir, settings, secrets, nil, nil, nil, nil, nil, emit)
	defer second.Shutdown()
	if err := second.LoadSavedTasks(); err != nil {
		t.Fatal(err)
	}
	list := second.ListTasks()
	if len(list) != 3 || list[0].Status != "failed" || list[1].Status != "canceled" ||
		list[2].Status != "queued" || list[2].Speed != 0 || second.seq.Load() != 3 {
		t.Fatalf("unexpected restored state: %+v", list)
	}
}

func TestRefreshNativeSourcePreservesStreamSelection(t *testing.T) {
	wanted := DirectStream{FormatID: "hd", Tag: "1080p", Width: 1920, Height: 1080, Ext: "mp4", URL: "https://example.test/old-link"}
	newStream := wanted
	newStream.URL = "https://example.test/refreshed-link"
	m := &MediaEngine{}
	task := &MediaTask{vkey: "native:1", option: QualityOption{Format: "native-stream:0"}, streamChoice: streamChoice(wanted)}
	meta := &NativeExtractResult{
		VKey: "native:1", Streams: []DirectStream{{FormatID: "sd"}, newStream},
		Post: PostMeta{WebpageURL: "https://example.test/post"},
	}
	if err := m.applyRefreshedSource(task, meta); err != nil {
		t.Fatal(err)
	}
	if task.option.Format != "native-stream:1" || task.nativeStreams[1].URL != newStream.URL {
		t.Fatalf("did not keep the original quality: %+v", task)
	}
	meta.VKey = "native:other"
	if err := m.applyRefreshedSource(task, meta); err == nil {
		t.Fatal("a different media item must not be resumed")
	}
	meta.VKey, meta.Streams = "native:1", []DirectStream{{FormatID: "sd"}}
	if err := m.applyRefreshedSource(task, meta); err == nil {
		t.Fatal("unavailable quality must not silently change")
	}
}

func TestMediaQueueAddDoesNotStartWhenSaveFails(t *testing.T) {
	dir := t.TempDir()
	m := NewMediaEngine(dir, LoadSettings(dir), NewSecretStore(dir), nil, nil, nil, nil, nil, func(string, any) {})
	defer m.Shutdown()
	m.videos["fixture"] = &ParsedVideo{Title: "Fixture", Options: []QualityOption{{Format: "best", Kind: "video"}}}
	if err := os.Mkdir(m.taskStorePath(), 0o700); err != nil {
		t.Fatal(err)
	}
	downloads := filepath.Join(dir, "downloads")
	if _, err := m.AddDownload(DownloadRequest{VideoID: "fixture", OutDir: downloads}); err == nil {
		t.Fatal("adding a task without a durable queue should fail")
	}
	if len(m.ListTasks()) != 0 {
		t.Fatal("failed task leaked into queue")
	}
	files, err := os.ReadDir(downloads)
	if err != nil || len(files) != 0 {
		t.Fatalf("failed task left a package directory: %v %v", files, err)
	}
}

func TestMediaQueueRecoversNativeOutputAfterRename(t *testing.T) {
	dir := t.TempDir()
	settings, secrets := LoadSettings(dir), NewSecretStore(dir)
	hist, err := OpenHistory(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer hist.Close()
	path := filepath.Join(dir, "fixture.mp4")
	const content = "fixture"
	if err := os.WriteFile(path+".part", []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path + ".part")
	if err != nil {
		t.Fatal(err)
	}
	output := &nativeMediaOutput{Path: path, Size: info.Size(), ModTime: info.ModTime()}
	if output.finalizedIn(dir) {
		t.Fatal("the partial file has not been finalized")
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	if output.finalizedIn(dir) {
		t.Fatal("a same-name file must not be treated as the task output")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path+".part", path); err != nil {
		t.Fatal(err)
	}

	emit := func(string, any) {}
	first := NewMediaEngine(dir, settings, secrets, hist, nil, nil, nil, nil, emit)
	defer first.Shutdown()
	first.tasks[1] = &MediaTask{
		ID: "vid-1", NumericID: 1, Status: "running", Kind: "video", OutDir: dir, PackageDir: dir,
		option: QualityOption{Format: "native-stream:0"}, nativeOutput: output,
	}
	first.taskOrder = []int64{1}
	if err := first.saveTasksLocked(); err != nil {
		t.Fatal(err)
	}
	second := NewMediaEngine(dir, settings, secrets, hist, nil, nil, nil, nil, emit)
	defer second.Shutdown()
	if err := second.LoadSavedTasks(); err != nil {
		t.Fatal(err)
	}
	second.StartSavedTasks()
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); {
		task := second.ListTasks()[0]
		if task.Status == "done" && task.HistoryID > 0 {
			if task.Filepath != path || task.Downloaded != int64(len(content)) {
				t.Fatalf("wrong final output: %+v", task)
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("task did not finish using the previous output: %+v", second.ListTasks()[0])
}

func TestNativeMediaRejectsMismatchedResumeRange(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Range"); got != "bytes=3-" {
			t.Errorf("range = %q, want bytes=3-", got)
		}
		w.Header().Set("Content-Range", "bytes 2-4/5")
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write([]byte("cde"))
	}))
	defer server.Close()
	partial := filepath.Join(t.TempDir(), "fixture.part")
	if err := os.WriteFile(partial, []byte("abc"), 0o600); err != nil {
		t.Fatal(err)
	}
	m := &MediaEngine{}
	if err := m.streamToFile(t.Context(), server.Client(), server.URL, partial, nil, nil, &MediaTask{}); err == nil {
		t.Fatal("unexpected success for a mismatched resume range")
	}
	if got, err := os.ReadFile(partial); err != nil || string(got) != "abc" {
		t.Fatalf("partial file changed: %q %v", got, err)
	}
}
