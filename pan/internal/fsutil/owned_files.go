package fsutil

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// DownloadReference protects files belonging to another task. ActiveDir protects
// output paths that a running task may still create.
type DownloadReference struct {
	Files     []string
	ActiveDir string
}

func downloadPathKey(p string) string {
	p, _ = filepath.Abs(p)
	if resolved, err := filepath.EvalSymlinks(p); err == nil {
		p = resolved
	}
	if runtime.GOOS == "windows" {
		p = strings.ToLower(p)
	}
	return p
}

// RemoveOwnedFiles only passes ordinary files to the platform remover. A
// directory in an older record's primary path conveys no file ownership.
func RemoveOwnedFiles(primary, packageDir, downloadRoot string, owned []string, refs []DownloadReference, remove func(string) error) ([]string, error) {
	if owned == nil && primary != "" {
		owned = []string{primary}
	}
	protected := make(map[string]bool)
	var activeDirs []string
	for _, ref := range refs {
		for _, path := range ref.Files {
			if path != "" {
				key := downloadPathKey(path)
				protected[key] = true
				if fi, err := os.Stat(path); err == nil && fi.IsDir() {
					activeDirs = append(activeDirs, key)
				}
			}
		}
		if ref.ActiveDir != "" {
			activeDirs = append(activeDirs, downloadPathKey(ref.ActiveDir))
		}
	}

	var deleted []string
	var errs []error
	var emptied []string
	seen := make(map[string]bool)
	for _, path := range owned {
		if !filepath.IsAbs(path) || !IsSafeDeletionTarget(path, downloadRoot) {
			errs = append(errs, fmt.Errorf("无法确认下载文件路径：%s", path))
			continue
		}
		info, err := os.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if !info.Mode().IsRegular() {
			continue
		}
		key := downloadPathKey(path)
		if seen[key] || protected[key] {
			continue
		}
		seen[key] = true
		if packageDir != "" && (!isWithinDir(path, packageDir) || !isWithinDir(key, downloadPathKey(packageDir))) {
			errs = append(errs, fmt.Errorf("下载文件不在归档目录内：%s", path))
			continue
		}
		inUse := false
		for _, dir := range activeDirs {
			if isWithinDir(key, dir) {
				inUse = true
				break
			}
		}
		if inUse {
			continue
		}
		if err := remove(path); err != nil {
			errs = append(errs, fmt.Errorf("删除 %s：%w", path, err))
			continue
		}
		deleted = append(deleted, path)
		emptied = append(emptied, filepath.Dir(path))
	}

	// Clean up emptied directories up to packageDir. Ignore macOS/Windows Explorer
	// metadata junk (.DS_Store, Thumbs.db, desktop.ini, AppleDouble ._*) so
	// browsing a folder in Finder never leaves behind an empty package folder,
	// while still preserving any directory containing real user files.
	if packageDir != "" && len(emptied) == 0 {
		pkgKey := downloadPathKey(packageDir)
		inUse := false
		for _, dir := range activeDirs {
			if samePath(pkgKey, dir) || isWithinDir(pkgKey, dir) || isWithinDir(dir, pkgKey) {
				inUse = true
				break
			}
		}
		if !inUse {
			emptied = append(emptied, packageDir)
		}
	}
	for _, dir := range emptied {
		for packageDir != "" && IsSafeDeletionTarget(dir, downloadRoot) &&
			(samePath(dir, packageDir) || isWithinDir(dir, packageDir)) {
			if info, err := os.Lstat(dir); err != nil || !info.IsDir() {
				break
			}
			if !removeDirIfEmptyOrOSJunk(dir) {
				break
			}
			dir = filepath.Dir(dir)
		}
	}
	return deleted, errors.Join(errs...)
}

func isOSMetadataJunkFile(name string) bool {
	if strings.HasPrefix(name, "._") {
		return true
	}
	switch strings.ToLower(name) {
	case ".ds_store", "thumbs.db", "desktop.ini":
		return true
	default:
		return false
	}
}

func removeDirIfEmptyOrOSJunk(dir string) bool {
	if err := os.Remove(dir); err == nil {
		return true
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, ent := range entries {
		if ent.IsDir() || !isOSMetadataJunkFile(ent.Name()) {
			return false
		}
		info, lerr := ent.Info()
		if lerr != nil || !info.Mode().IsRegular() {
			return false
		}
	}
	for _, ent := range entries {
		_ = os.Remove(filepath.Join(dir, ent.Name()))
	}
	return os.Remove(dir) == nil
}

// RemainingOwnedFiles discards successful removals while keeping explicit
// ownership even when the list becomes empty.
func RemainingOwnedFiles(primary string, owned, deleted []string) []string {
	if owned == nil && primary != "" {
		owned = []string{primary}
	}
	removed := make(map[string]bool, len(deleted))
	for _, file := range deleted {
		removed[file] = true
	}
	remaining := make([]string, 0, len(owned))
	for _, file := range owned {
		if !removed[file] {
			remaining = append(remaining, file)
		}
	}
	return remaining
}
