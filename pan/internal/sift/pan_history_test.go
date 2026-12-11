package sift

import (
	"path/filepath"
	"testing"

	"pandl/internal/queue"
)

func TestPanHistoryCompletionCanBeReplayedAfterDeletion(t *testing.T) {
	dir := t.TempDir()
	h, err := OpenHistory(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	file := filepath.Join(dir, "bt", "fixture.mp4")
	task := queue.TaskView{
		ID: "queue-id", Name: "fixture", Provider: "torrent", SourceKind: "bt_magnet",
		Status: queue.StatusCompleted, FilePath: filepath.Dir(file), PackageDir: filepath.Dir(file),
		OwnedFiles: []string{file}, Size: 123, FinishedAt: 1700000000000,
	}
	if err := h.RecordPanCompletion(task); err != nil {
		t.Fatal(err)
	}
	if err := h.RecordPanCompletion(task); err != nil {
		t.Fatal(err)
	}
	rows := h.RecentFiltered("", 10, nil, "bttg", "bt_magnet")
	if len(rows) != 1 || rows[0].Filepath != task.FilePath || rows[0].Size != task.Size || rows[0].TS != 1700000000 {
		t.Fatalf("wrong completion history: %+v", rows)
	}
	refs, err := h.DownloadReferences(0, "")
	if err != nil || len(refs) != 1 || len(refs[0].Files) != 2 || refs[0].Files[0] != file {
		t.Fatalf("wrong output ownership: %+v %v", refs, err)
	}
	if err := h.Delete(rows[0].ID, false); err != nil {
		t.Fatal(err)
	}
	if err := h.RecordPanCompletion(task); err != nil {
		t.Fatal(err)
	}
	if h.Counts()["downloads"] != 0 {
		t.Fatal("replayed completion restored a deleted record")
	}
}

func TestPanHistoryRetriesAfterTransactionFailure(t *testing.T) {
	h, err := OpenHistory(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	task := queue.TaskView{
		ID: "queue-id", Name: "fixture", Provider: "direct",
		Status: queue.StatusCompleted, FilePath: "fixture.zip", Size: 1,
	}
	if _, err := h.db.Exec(`CREATE TRIGGER archive_failure BEFORE INSERT ON downloads
		BEGIN SELECT RAISE(ABORT, 'blocked'); END`); err != nil {
		t.Fatal(err)
	}
	if err := h.RecordPanCompletion(task); err == nil {
		t.Fatal("expected SQLite failure")
	}
	if _, err := h.db.Exec("DROP TRIGGER archive_failure"); err != nil {
		t.Fatal(err)
	}
	if err := h.RecordPanCompletion(task); err != nil {
		t.Fatal(err)
	}
	if h.Counts()["downloads"] != 1 {
		t.Fatal("a failed transaction recorded the idempotency key prematurely")
	}
}
