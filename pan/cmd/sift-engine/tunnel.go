package main

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"pandl/internal/sift"
)

var reTryCloudflareURL = regexp.MustCompile(`https://[a-zA-Z0-9-]+\.trycloudflare\.com`)

const (
	cfTunnelReadyWait  = 20 * time.Second
	cfDownloadMaxBytes = 140 << 20 // 140 MiB safety ceiling
	cfDownloadTimeout  = 3 * time.Minute
	cfReleaseBaseURL   = "https://github.com/cloudflare/cloudflared/releases/latest/download/"
)

func cloudflaredExeName() string {
	if runtime.GOOS == "windows" {
		return "cloudflared.exe"
	}
	return "cloudflared"
}

func isExecutableFile(p string) bool {
	if p == "" {
		return false
	}
	st, err := os.Stat(p)
	if err != nil || st.IsDir() {
		return false
	}
	if runtime.GOOS == "windows" {
		return true
	}
	return st.Mode()&0o111 != 0
}

// findCloudflared locates cloudflared across Sift's managed bin dir, app Resources,
// PATH, and standard macOS/Windows install locations (Finder-launched .app bundles
// do not inherit Homebrew's PATH).
func findCloudflared(dataDir string) string {
	name := cloudflaredExeName()
	candidates := []string{}
	if dataDir != "" {
		candidates = append(candidates, filepath.Join(dataDir, "bin", name))
	}
	if exe, err := os.Executable(); err == nil {
		if resolved, err2 := filepath.EvalSymlinks(exe); err2 == nil {
			exe = resolved
		}
		exeDir := filepath.Dir(exe)
		candidates = append(candidates,
			filepath.Join(exeDir, name),
			filepath.Join(filepath.Dir(exeDir), "Resources", name),
		)
	}
	if p, err := exec.LookPath("cloudflared"); err == nil && p != "" {
		candidates = append(candidates, p)
	}
	switch runtime.GOOS {
	case "darwin":
		candidates = append(candidates,
			"/opt/homebrew/bin/cloudflared",
			"/usr/local/bin/cloudflared",
			"/opt/local/bin/cloudflared",
		)
	case "windows":
		if pf := os.Getenv("ProgramFiles"); pf != "" {
			candidates = append(candidates, filepath.Join(pf, "cloudflared", name))
		}
		if pf86 := os.Getenv("ProgramFiles(x86)"); pf86 != "" {
			candidates = append(candidates, filepath.Join(pf86, "cloudflared", name))
		}
		if localApp := os.Getenv("LOCALAPPDATA"); localApp != "" {
			candidates = append(candidates, filepath.Join(localApp, "Microsoft", "WinGet", "Links", name))
		}
	}
	for _, c := range candidates {
		if isExecutableFile(c) {
			return c
		}
	}
	return ""
}

func cloudflaredAssetSpec() (asset string, isTgz bool, err error) {
	switch runtime.GOOS {
	case "darwin":
		switch runtime.GOARCH {
		case "arm64":
			return "cloudflared-darwin-arm64.tgz", true, nil
		case "amd64":
			return "cloudflared-darwin-amd64.tgz", true, nil
		}
	case "windows":
		switch runtime.GOARCH {
		case "amd64":
			return "cloudflared-windows-amd64.exe", false, nil
		case "arm64":
			return "cloudflared-windows-arm64.exe", false, nil
		}
	case "linux":
		switch runtime.GOARCH {
		case "amd64":
			return "cloudflared-linux-amd64", false, nil
		case "arm64":
			return "cloudflared-linux-arm64", false, nil
		}
	}
	return "", false, fmt.Errorf("暂不支持自动下载 %s/%s 的 cloudflared，请手动安装", runtime.GOOS, runtime.GOARCH)
}

// installCloudflared downloads the official cloudflared binary into <dataDir>/bin/cloudflared[.exe].
func installCloudflared(ctx context.Context, dataDir, proxyURL string) (string, error) {
	if dataDir == "" {
		return "", errors.New("缺少数据目录")
	}
	asset, isTgz, err := cloudflaredAssetSpec()
	if err != nil {
		return "", err
	}
	dlCtx, cancel := context.WithTimeout(ctx, cfDownloadTimeout)
	defer cancel()

	transport := http.DefaultTransport.(*http.Transport).Clone()
	if norm := sift.NormalizeGoProxyURL(proxyURL); norm != "" {
		if pu, perr := url.Parse(norm); perr == nil {
			transport.Proxy = http.ProxyURL(pu)
		}
	}
	client := &http.Client{Transport: transport}

	req, err := http.NewRequestWithContext(dlCtx, http.MethodGet, cfReleaseBaseURL+asset, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "Sift/"+sift.AppVersion)
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("下载 cloudflared 失败：%w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("下载 cloudflared 失败（HTTP %d）", resp.StatusCode)
	}

	binDir := filepath.Join(dataDir, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		return "", err
	}
	dest := filepath.Join(binDir, cloudflaredExeName())
	tmp := dest + ".tmp"
	_ = os.Remove(tmp)

	limited := io.LimitReader(resp.Body, cfDownloadMaxBytes)
	if isTgz {
		if err := extractCloudflaredFromTgz(limited, tmp); err != nil {
			_ = os.Remove(tmp)
			return "", err
		}
	} else {
		f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
		if err != nil {
			return "", err
		}
		_, copyErr := io.Copy(f, limited)
		closeErr := f.Close()
		if copyErr != nil {
			_ = os.Remove(tmp)
			return "", copyErr
		}
		if closeErr != nil {
			_ = os.Remove(tmp)
			return "", closeErr
		}
	}
	if runtime.GOOS != "windows" {
		_ = os.Chmod(tmp, 0o755)
	}
	if err := os.Rename(tmp, dest); err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	if runtime.GOOS == "darwin" {
		_ = exec.Command("xattr", "-d", "com.apple.quarantine", dest).Run()
	}
	return dest, nil
}

func extractCloudflaredFromTgz(r io.Reader, destPath string) error {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return fmt.Errorf("解压 cloudflared 失败：%w", err)
	}
	defer gz.Close()

	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("读取 cloudflared 压缩包失败：%w", err)
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		if filepath.Base(hdr.Name) != "cloudflared" {
			continue
		}
		f, err := os.OpenFile(destPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
		if err != nil {
			return err
		}
		_, copyErr := io.Copy(f, io.LimitReader(tr, cfDownloadMaxBytes))
		closeErr := f.Close()
		if copyErr != nil {
			return copyErr
		}
		return closeErr
	}
	return errors.New("压缩包中未找到 cloudflared 可执行文件")
}

// ---------------------------------------------------------------- Managed Quick Tunnel Process

type cfTunnel struct {
	readyWait time.Duration

	mu         sync.Mutex
	gen        uint64
	cmd        *exec.Cmd
	pipeW      *io.PipeWriter
	done       chan struct{}
	targetURL  string
	publicURL  string
	registered bool
	state      string // "", "starting", "running", "missing", "error"
	lastErr    string
}

func newCFTunnel() *cfTunnel {
	return &cfTunnel{readyWait: cfTunnelReadyWait}
}

func (t *cfTunnel) isActive() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.cmd != nil && (t.state == "starting" || t.state == "running")
}

func (t *cfTunnel) snapshot() (publicURL, state, errMsg string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.publicURL, t.state, t.lastErr
}

// ensureRunning starts a Quick Tunnel pointing to targetURL (http://127.0.0.1:<port>)
// if not already running against the same targetURL, or forces a fresh random domain when forceRestart is true.
func (t *cfTunnel) ensureRunning(binPath, targetURL, proxyURL string, forceRestart bool, onChange func()) {
	if binPath == "" {
		t.stop()
		t.mu.Lock()
		t.state = "missing"
		t.lastErr = "未检测到 cloudflared，可点击下方按钮自动下载或通过 Homebrew / WinGet 安装"
		t.mu.Unlock()
		return
	}

	t.mu.Lock()
	if !forceRestart && t.cmd != nil && t.targetURL == targetURL && (t.state == "starting" || t.state == "running") {
		t.mu.Unlock()
		return
	}
	t.mu.Unlock()

	t.stop()

	args := []string{"tunnel", "--no-autoupdate", "--edge-ip-version", "4", "--url", targetURL}
	normProxy := sift.NormalizeGoProxyURL(proxyURL)

	cmd := sift.HideCmd(exec.Command(binPath, args...))
	cmd.WaitDelay = 500 * time.Millisecond
	env := filteredNoProxyEnv(os.Environ(), normProxy)
	cmd.Env = env

	pr, pw := io.Pipe()
	cmd.Stdout = pw
	cmd.Stderr = pw

	if err := cmd.Start(); err != nil {
		_ = pw.Close()
		_ = pr.Close()
		t.mu.Lock()
		t.state = "error"
		t.lastErr = "启动 cloudflared 失败：" + err.Error()
		t.mu.Unlock()
		return
	}

	readyCh := make(chan struct{})
	doneCh := make(chan struct{})
	var readyOnce sync.Once
	signalReady := func() { readyOnce.Do(func() { close(readyCh) }) }

	t.mu.Lock()
	t.gen++
	gen := t.gen
	t.cmd = cmd
	t.pipeW = pw
	t.done = doneCh
	t.targetURL = targetURL
	t.publicURL = ""
	t.registered = false
	t.state = "starting"
	t.lastErr = ""
	waitDur := t.readyWait
	if waitDur <= 0 {
		waitDur = cfTunnelReadyWait
	}
	t.mu.Unlock()

	// Goroutine 1: scan cloudflared output for the random URL AND wait for actual edge registration
	// ("Registered tunnel connection") before reporting "running" so callers never hit Error 1033.
	var lastDiagMu sync.Mutex
	lastDiag := ""
	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		defer pr.Close()
		sc := bufio.NewScanner(pr)
		sc.Buffer(make([]byte, 4096), 256*1024)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if line == "" {
				continue
			}
			if m := reTryCloudflareURL.FindString(line); m != "" {
				changed := false
				t.mu.Lock()
				if t.gen == gen && t.publicURL != m {
					t.publicURL = m
					t.lastErr = ""
					if t.registered {
						t.state = "running"
					}
					changed = true
				}
				ready := t.gen == gen && t.registered && t.publicURL != ""
				t.mu.Unlock()
				if ready {
					signalReady()
				}
				if changed && onChange != nil {
					go onChange()
				}
				continue
			}
			low := strings.ToLower(line)
			if strings.Contains(low, "registered tunnel connection") {
				changed := false
				t.mu.Lock()
				if t.gen == gen && !t.registered {
					t.registered = true
					if t.publicURL != "" {
						t.state = "running"
						t.lastErr = ""
						changed = true
					}
				}
				ready := t.gen == gen && t.registered && t.publicURL != ""
				t.mu.Unlock()
				if ready {
					signalReady()
				}
				if changed && onChange != nil {
					go onChange()
				}
				continue
			}
			if strings.Contains(low, "429") || strings.Contains(low, "tunnelstore") ||
				strings.Contains(low, "err") || strings.Contains(low, "fail") || strings.Contains(low, "unable") {
				lastDiagMu.Lock()
				lastDiag = line
				lastDiagMu.Unlock()
			}
		}
	}()

	// Goroutine 2: wait for process exit and clean up state if it died unexpectedly.
	go func() {
		waitErr := cmd.Wait()
		_ = pw.Close()
		<-readDone

		notify := false
		t.mu.Lock()
		if t.gen == gen {
			t.cmd = nil
			t.pipeW = nil
			if t.state != "" {
				t.publicURL = ""
				t.registered = false
				t.state = "error"
				lastDiagMu.Lock()
				diag := lastDiag
				lastDiagMu.Unlock()
				t.lastErr = formatTunnelExitError(diag, waitErr)
				notify = true
			}
		}
		t.mu.Unlock()
		signalReady()
		close(doneCh)
		if notify && onChange != nil {
			go onChange()
		}
	}()

	// Wait briefly so normal starts (~2–4s) immediately return the ready random URL to the UI.
	select {
	case <-readyCh:
	case <-time.After(waitDur):
	}
}

func (t *cfTunnel) stop() {
	t.mu.Lock()
	cmd := t.cmd
	pw := t.pipeW
	done := t.done
	t.gen++
	t.cmd = nil
	t.pipeW = nil
	t.done = nil
	t.targetURL = ""
	t.publicURL = ""
	t.registered = false
	t.state = ""
	t.lastErr = ""
	t.mu.Unlock()

	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
	if pw != nil {
		_ = pw.Close()
	}
	if done != nil {
		select {
		case <-done:
		case <-time.After(2 * time.Second):
		}
	}
}

// filteredNoProxyEnv ensures local origin (127.0.0.1/localhost) always bypasses any HTTP proxy,
// while optionally exposing Sift's configured proxy for Cloudflare edge connections.
func filteredNoProxyEnv(base []string, normProxy string) []string {
	out := make([]string, 0, len(base)+6)
	for _, kv := range base {
		k, _, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		switch strings.ToUpper(k) {
		case "NO_PROXY":
			continue
		case "HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY":
			if normProxy != "" {
				continue
			}
		}
		out = append(out, kv)
	}
	out = append(out,
		"NO_PROXY=127.0.0.1,localhost,::1",
		"no_proxy=127.0.0.1,localhost,::1",
	)
	if normProxy != "" {
		out = append(out,
			"HTTP_PROXY="+normProxy,
			"HTTPS_PROXY="+normProxy,
			"http_proxy="+normProxy,
			"https_proxy="+normProxy,
		)
	}
	return out
}

func formatTunnelExitError(diag string, waitErr error) string {
	low := strings.ToLower(diag)
	if strings.Contains(low, "429") || strings.Contains(low, "tunnelstore") {
		return "Cloudflare 临时域名接口触发频控（HTTP 429），请稍等 1 分钟后再点「重试连接」（若使用代理可切换节点后重试）"
	}
	if strings.Contains(low, "tls handshake") || strings.Contains(low, "failed to dial") || strings.Contains(low, "unable to establish") {
		return "无法连接 Cloudflare 边缘节点（7844 端口受限或代理节点不稳定），请切换网络/代理节点后重试"
	}
	if diag != "" {
		return "Cloudflare 隧道已退出：" + diag
	}
	if waitErr != nil {
		return "Cloudflare 隧道已退出：" + waitErr.Error()
	}
	return "Cloudflare 隧道意外退出"
}
