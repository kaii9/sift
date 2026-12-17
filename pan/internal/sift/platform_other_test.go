//go:build !darwin && !windows

package sift

import (
	"os"
	"path/filepath"
	"testing"
)

func TestTrashFileLinuxFallbackRemovesFileAndDirectory(t *testing.T) {
	// Force PATH empty so `gio` is not found and os.RemoveAll fallback is exercised deterministically.
	t.Setenv("PATH", "")

	dir := t.TempDir()
	f := filepath.Join(dir, "sample.mp4")
	if err := os.WriteFile(f, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := TrashFile(f); err != nil {
		t.Fatalf("TrashFile(file) err: %v", err)
	}
	if _, err := os.Stat(f); !os.IsNotExist(err) {
		t.Fatal("expected file removed")
	}

	sub := filepath.Join(dir, "nested-dir")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "a.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := TrashFile(sub); err != nil {
		t.Fatalf("TrashFile(dir) err: %v", err)
	}
	if _, err := os.Stat(sub); !os.IsNotExist(err) {
		t.Fatal("expected directory removed")
	}

	// Non-existent path should be a no-op
	if err := TrashFile(filepath.Join(dir, "does-not-exist")); err != nil {
		t.Fatalf("TrashFile(missing) err: %v", err)
	}
}
