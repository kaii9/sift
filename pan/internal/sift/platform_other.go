//go:build !darwin && !windows

package sift

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func HideCmd(c *exec.Cmd) *exec.Cmd { return c }
func OpenPath(p string) error       { return exec.Command("xdg-open", p).Start() }
func RevealInFolder(p string) error { return exec.Command("xdg-open", filepath.Dir(p)).Start() }
func OpenURL(u string) error        { return exec.Command("xdg-open", u).Start() }

// TrashFile moves a file or directory to the Freedesktop Trash via `gio trash`
// when available, and falls back to removing the file/directory directly on
// minimal or headless Linux systems.
func TrashFile(p string) error {
	if strings.TrimSpace(p) == "" {
		return nil
	}
	if _, err := os.Lstat(p); os.IsNotExist(err) {
		return nil
	}
	if gio, err := exec.LookPath("gio"); err == nil {
		if err := exec.Command(gio, "trash", p).Run(); err == nil {
			return nil
		}
	}
	return os.RemoveAll(p)
}

func PlayDoneSound()        {}
func detectOSProxy() string { return "" }
