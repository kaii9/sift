//go:build windows

package sift

import (
	"os"
	"os/exec"
	"strings"
	"syscall"
)

func hideCmd(c *exec.Cmd) *exec.Cmd {
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return c
}

// HideCmd hides the console window for child processes on Windows.
func HideCmd(c *exec.Cmd) *exec.Cmd { return hideCmd(c) }

func OpenPath(p string) error {
	if p == "" {
		return nil
	}
	return hideCmd(exec.Command("cmd", "/C", "start", "", p)).Start()
}

func RevealInFolder(p string) error {
	if p == "" {
		return nil
	}
	return hideCmd(exec.Command("explorer", "/select,", p)).Start()
}

func OpenURL(u string) error {
	if u == "" {
		return nil
	}
	return hideCmd(exec.Command("rundll32", "url.dll,FileProtocolHandler", u)).Start()
}

func TrashFile(p string) error {
	if p == "" {
		return nil
	}
	return os.Remove(p)
}

func PlayDoneSound() {}

func detectOSProxy() string {
	out, err := hideCmd(exec.Command("reg", "query",
		`HKCU\Software\Microsoft\Windows\CurrentVersion\Internet Settings`, "/v", "ProxyEnable")).Output()
	if err != nil || !strings.Contains(string(out), "0x1") {
		return ""
	}
	out2, err := hideCmd(exec.Command("reg", "query",
		`HKCU\Software\Microsoft\Windows\CurrentVersion\Internet Settings`, "/v", "ProxyServer")).Output()
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(out2), "\n") {
		if strings.Contains(line, "ProxyServer") {
			fields := strings.Fields(line)
			if len(fields) >= 3 {
				val := fields[len(fields)-1]
				if !strings.Contains(val, "://") {
					return "http://" + val
				}
				return val
			}
		}
	}
	return ""
}
