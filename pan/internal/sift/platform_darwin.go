//go:build darwin

package sift

import (
	"os"
	"os/exec"
	"strings"
)

func HideCmd(c *exec.Cmd) *exec.Cmd { return c }

func OpenPath(p string) error {
	if p == "" {
		return nil
	}
	return exec.Command("open", p).Start()
}

func RevealInFolder(p string) error {
	if p == "" {
		return nil
	}
	if info, err := os.Stat(p); err == nil && info.IsDir() {
		return exec.Command("open", p).Start()
	}
	return exec.Command("open", "-R", p).Start()
}

func OpenURL(u string) error {
	if u == "" {
		return nil
	}
	return exec.Command("open", u).Start()
}

func TrashFile(p string) error {
	if _, err := os.Stat("/usr/bin/trash"); err == nil {
		output, err := exec.Command("/usr/bin/trash", "-s", p).CombinedOutput()
		if err != nil {
			return trashCommandError(output, err)
		}
		return nil
	}
	const script = `ObjC.import("Foundation");
function run(argv) {
	const url = $.NSURL.fileURLWithPath(argv[0]);
	const error = Ref();
	if (!$.NSFileManager.defaultManager.trashItemAtURLResultingItemURLError(url, null, error)) {
		throw Error(ObjC.unwrap(error[0].localizedDescription));
	}
}`
	output, err := exec.Command("/usr/bin/osascript", "-l", "JavaScript", "-e", script, p).CombinedOutput()
	if err != nil {
		return trashCommandError(output, err)
	}
	return nil
}

func PlayDoneSound() {
	const sound = "/System/Library/Sounds/Glass.aiff"
	if _, err := os.Stat(sound); err == nil {
		_ = exec.Command("afplay", sound).Start()
	}
}

func detectOSProxy() string {
	out, err := exec.Command("scutil", "--proxy").Output()
	if err != nil {
		return ""
	}
	kv := map[string]string{}
	for _, line := range strings.Split(string(out), "\n") {
		parts := strings.SplitN(line, ":", 2)
		if len(parts) == 2 {
			kv[strings.TrimSpace(parts[0])] = strings.TrimSpace(parts[1])
		}
	}
	// Prefer HTTP/HTTPS proxy over SOCKS5 when both are enabled (typical for Clash/Surge/Mihomo):
	// HTTP proxies work natively with both yt-dlp and bundled ffmpeg (which cannot use SOCKS5).
	if kv["HTTPSEnable"] == "1" && kv["HTTPSProxy"] != "" && kv["HTTPSPort"] != "" {
		return "http://" + kv["HTTPSProxy"] + ":" + kv["HTTPSPort"]
	}
	if kv["HTTPEnable"] == "1" && kv["HTTPProxy"] != "" && kv["HTTPPort"] != "" {
		return "http://" + kv["HTTPProxy"] + ":" + kv["HTTPPort"]
	}
	if kv["SOCKSEnable"] == "1" && kv["SOCKSProxy"] != "" && kv["SOCKSPort"] != "" {
		return "socks5h://" + kv["SOCKSProxy"] + ":" + kv["SOCKSPort"]
	}
	return ""
}
