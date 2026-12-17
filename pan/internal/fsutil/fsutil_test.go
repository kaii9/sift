package fsutil

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestUniquePathSkipsExistingAndTaken(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.zip"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	taken := func(p string) bool { return p == filepath.Join(dir, "a (1).zip") }
	got, err := UniquePath(dir, "a.zip", taken)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(dir, "a (2).zip"); got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
}

// 保存位置查不了（这里用“目录其实是个文件”模拟；权限错误同理）：以前会一直换名字死循环，
// 而调用方拿着队列锁，整个队列都会卡住。现在应该立即返回错误。
func TestUniquePathReturnsErrorInsteadOfLooping(t *testing.T) {
	notDir := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(notDir, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := UniquePath(notDir, "a.zip", nil)
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("应该返回错误")
		}
	case <-timeAfter():
		t.Fatal("UniquePath 卡住了")
	}
}

func timeAfter() <-chan time.Time { return time.After(5 * time.Second) }

func TestBuildPackageDirName(t *testing.T) {
	got := BuildPackageDirName("B站", "视频", "深夜引爆！Amp: CLI/模型列表.mp4")
	want := "[B站-视频] 深夜引爆！Amp CLI 模型列表"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	if !LooksLikePackageDir(filepath.Join("/tmp/downloads", got)) {
		t.Fatalf("LooksLikePackageDir(%q) should be true", got)
	}
	if LooksLikePackageDir("/tmp/downloads/regular_folder") {
		t.Fatalf("regular folder should not match package dir")
	}
}

func TestSafeDeleteDownload(t *testing.T) {
	root := t.TempDir()
	pkg := filepath.Join(root, BuildPackageDirName("B站", "视频", "测试视频"))
	if err := os.MkdirAll(pkg, 0o755); err != nil {
		t.Fatal(err)
	}
	vid := filepath.Join(pkg, "test.mp4")
	sub := filepath.Join(pkg, "test.srt")
	_ = os.WriteFile(vid, []byte("v"), 0o644)
	_ = os.WriteFile(sub, []byte("s"), 0o644)

	deleted, err := SafeDeleteDownload(vid, pkg, root, true, os.RemoveAll)
	if err != nil || !deleted {
		t.Fatalf("whole package delete failed: deleted=%v err=%v", deleted, err)
	}
	if _, err := os.Stat(pkg); !os.IsNotExist(err) {
		t.Fatalf("expected package dir to be removed")
	}

	// Shared package folder (2 files): deleting 1 keeps the other; deleting 2nd removes empty package dir
	panPkg := filepath.Join(root, BuildPackageDirName("夸克网盘", "网盘", "资料合集"))
	subDir := filepath.Join(panPkg, "chapter1")
	_ = os.MkdirAll(subDir, 0o755)
	f1 := filepath.Join(subDir, "a.pdf")
	f2 := filepath.Join(subDir, "b.pdf")
	_ = os.WriteFile(f1, []byte("1"), 0o644)
	_ = os.WriteFile(f2, []byte("2"), 0o644)

	if _, err := SafeDeleteDownload(f1, panPkg, root, false, os.RemoveAll); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(f2); err != nil {
		t.Fatalf("sibling file f2 should remain intact")
	}
	if _, err := SafeDeleteDownload(f2, panPkg, root, false, os.RemoveAll); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(panPkg); !os.IsNotExist(err) {
		t.Fatalf("empty package dir should be cleaned after last file deleted")
	}

	// Safety guard: never delete download root itself
	if IsSafeDeletionTarget(root, root) {
		t.Fatalf("download root must never be a safe deletion target")
	}
}

func TestRemoveOwnedFilesKeepsLegacyDirectoryAndSharedFiles(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "package")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	own, shared, note := filepath.Join(dir, "1080.mp4"), filepath.Join(dir, "cover.jpg"), filepath.Join(dir, "note.txt")
	for _, path := range []string{own, shared, note} {
		if err := os.WriteFile(path, []byte("test"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if deleted, err := RemoveOwnedFiles(dir, dir, root, nil, nil, os.Remove); len(deleted) != 0 || err != nil {
		t.Fatalf("旧目录记录被视为文件：%v %v", deleted, err)
	}
	deleted, err := RemoveOwnedFiles(own, dir, root, []string{own, shared}, []DownloadReference{{Files: []string{shared}}}, os.Remove)
	if len(deleted) != 1 || err != nil {
		t.Fatalf("删除自有文件：%v %v", deleted, err)
	}
	if _, err := os.Stat(own); !os.IsNotExist(err) {
		t.Fatalf("自有文件仍存在：%v", err)
	}
	for _, path := range []string{shared, note} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("应保留 %s：%v", path, err)
		}
	}
}

func TestRemoveOwnedFilesRetriesOnlyRemainingPaths(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "package")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	first, second := filepath.Join(dir, "first"), filepath.Join(dir, "second")
	for _, path := range []string{first, second} {
		if err := os.WriteFile(path, []byte("fixture"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	owned := []string{first, second}
	deleted, err := RemoveOwnedFiles(first, dir, root, owned, nil, func(path string) error {
		if path == second {
			return os.ErrPermission
		}
		return os.Remove(path)
	})
	if len(deleted) != 1 || !errors.Is(err, os.ErrPermission) {
		t.Fatalf("部分删除：%v %v", deleted, err)
	}
	remaining := RemainingOwnedFiles(first, owned, deleted)
	if err := os.WriteFile(first, []byte("user replacement"), 0o600); err != nil {
		t.Fatal(err)
	}
	deleted, err = RemoveOwnedFiles(first, dir, root, remaining, nil, os.Remove)
	if len(deleted) != 1 || deleted[0] != second || err != nil {
		t.Fatalf("重试范围：%v %v", deleted, err)
	}
	if content, err := os.ReadFile(first); err != nil || string(content) != "user replacement" {
		t.Fatalf("用户后来放入的同名文件应保留：%s %v", content, err)
	}
}

func TestRemoveOwnedFilesCleansOSMetadataEmptyPackageDir(t *testing.T) {
	root := t.TempDir()
	pkg := filepath.Join(root, BuildPackageDirName("小红书", "视频", "聪明的仙草"))
	if err := os.MkdirAll(pkg, 0o755); err != nil {
		t.Fatal(err)
	}
	vid := filepath.Join(pkg, "聪明的仙草.mp4")
	dsStore := filepath.Join(pkg, ".DS_Store")
	appleDouble := filepath.Join(pkg, "._聪明的仙草.mp4")
	thumbsDB := filepath.Join(pkg, "Thumbs.db")
	for _, p := range []string{vid, dsStore, appleDouble, thumbsDB} {
		if err := os.WriteFile(p, []byte("junk"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	deleted, err := RemoveOwnedFiles(vid, pkg, root, []string{vid}, nil, os.Remove)
	if err != nil || len(deleted) != 1 {
		t.Fatalf("RemoveOwnedFiles failed: deleted=%v err=%v", deleted, err)
	}
	if _, err := os.Stat(pkg); !os.IsNotExist(err) {
		t.Fatalf("package dir containing only OS junk should have been removed, stat err=%v", err)
	}

	// Real user file placed inside package dir must still protect the directory
	pkgUser := filepath.Join(root, BuildPackageDirName("小红书", "视频", "含笔记"))
	if err := os.MkdirAll(pkgUser, 0o755); err != nil {
		t.Fatal(err)
	}
	vid2 := filepath.Join(pkgUser, "video.mp4")
	userNote := filepath.Join(pkgUser, "my-notes.txt")
	_ = os.WriteFile(vid2, []byte("v"), 0o644)
	_ = os.WriteFile(filepath.Join(pkgUser, ".DS_Store"), []byte("ds"), 0o644)
	_ = os.WriteFile(userNote, []byte("keep me"), 0o644)

	if _, err := RemoveOwnedFiles(vid2, pkgUser, root, []string{vid2}, nil, os.Remove); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(userNote); err != nil {
		t.Fatalf("user file must be preserved: %v", err)
	}
	if _, err := os.Stat(pkgUser); err != nil {
		t.Fatalf("package dir with user file must remain: %v", err)
	}
}
