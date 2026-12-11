package queue

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestFinalizedDownloadRecoversPendingArchive(t *testing.T) {
	downloadDir := t.TempDir()
	m, err := New(Options{
		DataDir: t.TempDir(), Defaults: defaultsFor(downloadDir),
		Archive: func(TaskView) error { return errors.New("archive temporarily unavailable") },
	})
	if err != nil {
		t.Fatal(err)
	}
	resolver := &removalTestResolver{
		folderResolver: folderResolver{files: map[string][]byte{"test.bin": {42}}},
		finalizing:     make(chan struct{}), release: make(chan struct{}),
	}
	defer m.Close()
	defer close(resolver.release)
	m.Register("folder", resolver)
	m.Start()
	added, err := m.Add(AddRequest{
		Provider: "folder", Source: json.RawMessage(`{}`), Name: "fixture",
		NameFixed: true, Size: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-resolver.finalizing:
	case <-time.After(5 * time.Second):
		t.Fatal("download never reached provider cleanup")
	}

	// Copy exactly what was durable before the first process finished cleanup.
	data, err := os.ReadFile(m.tasksPath())
	if err != nil {
		t.Fatal(err)
	}
	restartDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(restartDir, "tasks.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	var attempts int
	second, err := New(Options{
		DataDir: restartDir, Defaults: defaultsFor(downloadDir),
		Archive: func(task TaskView) error {
			attempts++
			if attempts == 1 {
				return errors.New("archive temporarily unavailable")
			}
			if task.ID != added.ID || len(task.OwnedFiles) != 1 || task.Status != StatusCompleted {
				t.Errorf("wrong completed snapshot: %+v", task)
				return errors.New("wrong completed snapshot")
			}
			if bytes, err := os.ReadFile(task.OwnedFiles[0]); err != nil || len(bytes) != 1 || bytes[0] != 42 {
				t.Errorf("archive did not receive finalized output: %v %v", bytes, err)
			}
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	restored, err := second.Get(added.ID)
	if err != nil || restored.Status != StatusCompleted {
		t.Fatalf("finalized download should not be requeued: %+v %v", restored, err)
	}
	second.Start()
	second.ClearCompleted()
	second.mu.Lock()
	second.retryArchivesLocked()
	second.retryArchivesLocked()
	gotAttempts, pending := attempts, len(second.pendingArchives)
	second.mu.Unlock()
	if gotAttempts != 2 || pending != 0 || len(second.List()) != 0 {
		t.Fatalf("archive retry did not outlive queue cleanup: attempts=%d pending=%d", gotAttempts, pending)
	}
}
