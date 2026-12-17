package sift

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

func ExeName(stem string) string {
	if runtime.GOOS == "windows" {
		return stem + ".exe"
	}
	return stem
}

func OSNameLabel() string {
	switch runtime.GOOS {
	case "darwin":
		return "macOS"
	case "windows":
		return "Windows"
	case "linux":
		return "Linux"
	default:
		return runtime.GOOS
	}
}

func FileManagerName() string {
	switch runtime.GOOS {
	case "darwin":
		return "访达"
	case "windows":
		return "资源管理器"
	default:
		return "文件管理器"
	}
}

func CryptoStoreLabel() string {
	if runtime.GOOS == "windows" {
		return "Windows DPAPI"
	}
	if runtime.GOOS == "darwin" {
		return "本机独立密钥 (AES-256-GCM · 0600)"
	}
	return "本地加密 (AES-256-GCM)"
}

func PlatformTag() string {
	if runtime.GOOS == "darwin" {
		return "darwin"
	}
	if runtime.GOOS == "windows" {
		return "win32"
	}
	return runtime.GOOS
}

func isExecutableFile(p string) bool {
	info, err := os.Stat(p)
	if err != nil || info.IsDir() {
		return false
	}
	return runtime.GOOS == "windows" || info.Mode()&0o111 != 0
}

func searchDirsForBinary(dirs []string, name string) string {
	seen := map[string]bool{}
	for _, d := range dirs {
		if d == "" {
			continue
		}
		abs, err := filepath.Abs(d)
		if err != nil || seen[abs] {
			continue
		}
		seen[abs] = true
		p := filepath.Join(abs, name)
		if isExecutableFile(p) {
			return p
		}
	}
	return ""
}

// FindBinaryEx searches for a CLI helper (yt-dlp, ffmpeg, ffprobe, qjs, deno, node)
// prioritizing app-bundled / repo-local directories BEFORE host PATH/Homebrew.
// It returns (resolvedPath, isBundled).
func FindBinaryEx(stem string) (string, bool) {
	name := ExeName(stem)
	subdirs := []string{stem}
	// ffprobe is co-located inside ffmpeg/ alongside ffmpeg so yt-dlp --ffmpeg-location sees both.
	if stem == "ffprobe" {
		subdirs = append(subdirs, "ffmpeg")
	}

	var bundledDirs []string
	var repoDirs []string

	if exe, err := os.Executable(); err == nil {
		if resolved, err2 := filepath.EvalSymlinks(exe); err2 == nil {
			exe = resolved
		}
		dir := filepath.Dir(exe)
		bundledDirs = append(bundledDirs, dir, filepath.Join(dir, "bin"))
		for _, sd := range subdirs {
			bundledDirs = append(bundledDirs, filepath.Join(dir, sd))
		}
		// Inside Sift.app/Contents/Resources or Contents/MacOS
		parent := filepath.Dir(dir)
		bundledDirs = append(bundledDirs,
			filepath.Join(parent, "Resources"),
			filepath.Join(parent, "Resources", "bin"),
			filepath.Join(parent, "bin"),
		)
		for _, sd := range subdirs {
			bundledDirs = append(bundledDirs, filepath.Join(parent, "Resources", sd))
		}
		// Dev repo root (e.g., pan/bin/sift-engine -> repo root)
		repo := filepath.Dir(parent)
		repoDirs = append(repoDirs,
			filepath.Join(repo, "pan", "bin"),
			filepath.Join(repo, "runtime"),
			filepath.Join(repo, ".venv", "bin"),
			filepath.Join(repo, ".venv", "Scripts"),
		)
		for _, sd := range subdirs {
			repoDirs = append(repoDirs,
				filepath.Join(repo, "pan", "bin", sd),
				filepath.Join(repo, sd),
			)
		}
	}

	if hit := searchDirsForBinary(bundledDirs, name); hit != "" {
		return hit, true
	}

	if cwd, err := os.Getwd(); err == nil {
		cur := cwd
		for depth := 0; depth < 4 && cur != "" && cur != filepath.Dir(cur); depth++ {
			repoDirs = append(repoDirs,
				filepath.Join(cur, "pan", "bin"),
				filepath.Join(cur, "bin"),
			)
			for _, sd := range subdirs {
				repoDirs = append(repoDirs,
					filepath.Join(cur, "pan", "bin", sd),
					filepath.Join(cur, "bin", sd),
					filepath.Join(cur, sd),
				)
			}
			cur = filepath.Dir(cur)
		}
		repoDirs = append(repoDirs,
			filepath.Join(cwd, ".venv", "bin"),
			filepath.Join(cwd, ".venv", "Scripts"),
		)
	}
	if hit := searchDirsForBinary(repoDirs, name); hit != "" {
		return hit, true
	}

	var sysDirs []string
	if runtime.GOOS == "darwin" {
		sysDirs = append(sysDirs, "/opt/homebrew/bin", "/usr/local/bin")
	}
	if hit := searchDirsForBinary(sysDirs, name); hit != "" {
		return hit, false
	}
	if hit, err := exec.LookPath(name); err == nil {
		return hit, false
	}
	return "", false
}

// FindBinary returns the path of a CLI helper, prioritizing bundled copies inside Sift.app.
func FindBinary(stem string) string {
	p, _ := FindBinaryEx(stem)
	return p
}

// JSRuntimeInfo describes a JavaScript runtime used by yt-dlp (e.g. for YouTube EJS).
type JSRuntimeInfo struct {
	Engine  string // deno | quickjs | node
	Path    string
	Flag    string // value for yt-dlp --js-runtimes
	Label   string // display label for UI
	Bundled bool
}

// FindJSRuntime selects a JS runtime for yt-dlp, preferring bundled binaries first so
// Sift.app operates identically regardless of host Node/Deno installations.
func FindJSRuntime() JSRuntimeInfo {
	type cand struct {
		stem   string
		engine string
		label  string
	}
	candidates := []cand{
		{stem: "deno", engine: "deno", label: "Deno"},
		{stem: "qjs", engine: "quickjs", label: "QuickJS"},
		{stem: "node", engine: "node", label: "Node.js"},
	}
	var fallback JSRuntimeInfo
	for _, c := range candidates {
		p, bundled := FindBinaryEx(c.stem)
		if p == "" {
			continue
		}
		info := JSRuntimeInfo{
			Engine:  c.engine,
			Path:    p,
			Flag:    c.engine + ":" + p,
			Label:   c.label,
			Bundled: bundled,
		}
		if bundled {
			info.Label = c.label + "（内置）"
			return info
		}
		if fallback.Path == "" {
			fallback = info
		}
	}
	return fallback
}

// DetectFFmpegVersion extracts the concise FFmpeg version string (e.g. "9.1").
func DetectFFmpegVersion(ctx context.Context, ffPath string) string {
	if ffPath == "" {
		return ""
	}
	c, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	out, err := exec.CommandContext(c, ffPath, "-version").Output()
	if err != nil {
		return ""
	}
	line := strings.TrimSpace(strings.SplitN(string(out), "\n", 2)[0])
	// Typical line: "ffmpeg version 9.1-https://www.martin-riedl.de Copyright ..."
	fields := strings.Fields(line)
	if len(fields) >= 3 && strings.EqualFold(fields[0], "ffmpeg") && strings.EqualFold(fields[1], "version") {
		ver := fields[2]
		if idx := strings.IndexAny(ver, "-+"); idx > 0 {
			ver = ver[:idx]
		}
		return ver
	}
	return ""
}

// findCACertFile locates a usable CA bundle for statically-linked OpenSSL binaries
// such as bundled ffmpeg (whose compile-time prefix does not exist on end-user machines).
func findCACertFile() string {
	for _, k := range []string{"SSL_CERT_FILE", "REQUESTS_CA_BUNDLE", "CURL_CA_BUNDLE"} {
		if v := strings.TrimSpace(os.Getenv(k)); v != "" {
			if st, err := os.Stat(v); err == nil && !st.IsDir() {
				return v
			}
		}
	}
	candidates := []string{
		"/etc/ssl/cert.pem",
		"/etc/ssl/certs/ca-certificates.crt",
		"/etc/pki/tls/certs/ca-bundle.crt",
	}
	if ytdlp := FindBinary("yt-dlp"); ytdlp != "" {
		candidates = append(candidates, filepath.Join(filepath.Dir(ytdlp), "_internal", "certifi", "cacert.pem"))
	}
	for _, p := range candidates {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	return ""
}

// buildToolEnv prepares subprocess environment variables for yt-dlp and child ffmpeg:
//   - prepends bundled ffmpeg dir to PATH
//   - ensures SSL_CERT_FILE is set so statically-linked OpenSSL inside bundled ffmpeg verifies HTTPS cleanly
//   - forwards HTTP(S) proxy env vars so ffmpeg HLS/m3u8/section requests follow the exact same proxy as yt-dlp
func buildToolEnv(ffDir, proxyURL string) []string {
	env := os.Environ()
	keyMatch := func(kv, prefix string) bool {
		if runtime.GOOS == "windows" {
			return len(kv) >= len(prefix) && strings.EqualFold(kv[:len(prefix)], prefix)
		}
		return strings.HasPrefix(kv, prefix)
	}
	setOrReplace := func(key, val string) {
		prefix := key + "="
		for i, kv := range env {
			if keyMatch(kv, prefix) {
				env[i] = prefix + val
				return
			}
		}
		env = append(env, prefix+val)
	}
	hasKey := func(key string) bool {
		prefix := key + "="
		for _, kv := range env {
			if len(kv) >= len(prefix) && strings.EqualFold(kv[:len(prefix)], prefix) {
				return strings.TrimSpace(kv[len(prefix):]) != ""
			}
		}
		return false
	}

	if ffDir != "" {
		sep := string(os.PathListSeparator)
		updated := false
		for i, kv := range env {
			if len(kv) >= 5 && strings.EqualFold(kv[:5], "PATH=") {
				env[i] = kv[:5] + ffDir + sep + kv[5:]
				updated = true
				break
			}
		}
		if !updated {
			env = append(env, "PATH="+ffDir)
		}
	}

	if !hasKey("SSL_CERT_FILE") {
		if ca := findCACertFile(); ca != "" {
			setOrReplace("SSL_CERT_FILE", ca)
		}
	}

	p := strings.TrimSpace(proxyURL)
	if p != "" {
		lower := strings.ToLower(p)
		if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
			setOrReplace("HTTP_PROXY", p)
			setOrReplace("HTTPS_PROXY", p)
			if runtime.GOOS != "windows" {
				setOrReplace("http_proxy", p)
				setOrReplace("https_proxy", p)
			}
		} else if strings.HasPrefix(lower, "socks") {
			setOrReplace("ALL_PROXY", p)
			if runtime.GOOS != "windows" {
				setOrReplace("all_proxy", p)
			}
		}
	}
	return env
}

// NormalizeGoProxyURL adapts proxy URLs like socks5h:// to Go's http.ProxyURL compatible socks5://.
func NormalizeGoProxyURL(raw string) string {
	p := strings.TrimSpace(raw)
	lower := strings.ToLower(p)
	if strings.HasPrefix(lower, "socks5h://") {
		return "socks5://" + p[len("socks5h://"):]
	}
	return p
}

// SystemProxy reads the OS proxy setting when no custom proxy is configured.
func SystemProxy() string {
	for _, k := range []string{"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy", "ALL_PROXY", "all_proxy"} {
		if v := strings.TrimSpace(os.Getenv(k)); v != "" {
			return v
		}
	}
	return detectOSProxy()
}
