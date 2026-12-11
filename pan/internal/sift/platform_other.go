//go:build !darwin && !windows

package sift

import (
	"os"
	"os/exec"
	"path/filepath"
)

func OpenPath(p string) error       { return exec.Command("xdg-open", p).Start() }
func RevealInFolder(p string) error { return exec.Command("xdg-open", filepath.Dir(p)).Start() }
func OpenURL(u string) error        { return exec.Command("xdg-open", u).Start() }
func TrashFile(p string) error      { return os.RemoveAll(p) }
func PlayDoneSound()                {}
func detectOSProxy() string         { return "" }
