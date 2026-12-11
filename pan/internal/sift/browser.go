package sift

import (
	"context"
	"encoding/base64"
	"encoding/json"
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
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
	"pandl/internal/fsutil"
)

type SiteDef struct {
	Key     string
	Name    string
	URL     string
	Domains []string
}

var builtinSites = []SiteDef{
	{"youtube.com", "YouTube", "https://accounts.google.com/ServiceLogin?service=youtube&continue=https%3A%2F%2Fwww.youtube.com%2F", []string{"youtube.com", "google.com"}},
	{"tiktok.com", "TikTok", "https://www.tiktok.com/login", []string{"tiktok.com"}},
	{"x.com", "X", "https://x.com/i/flow/login", []string{"x.com", "twitter.com"}},
	{"instagram.com", "Instagram", "https://www.instagram.com/accounts/login/", []string{"instagram.com"}},
	{"vimeo.com", "Vimeo", "https://vimeo.com/log_in", []string{"vimeo.com"}},
	{"facebook.com", "Facebook", "https://www.facebook.com/login", []string{"facebook.com"}},
	{"twitch.tv", "Twitch", "https://www.twitch.tv/login", []string{"twitch.tv"}},
	{"nicovideo.jp", "niconico", "https://account.nicovideo.jp/login", []string{"nicovideo.jp"}},
	{"weibo.com", "微博", "https://weibo.com/login.php", []string{"weibo.com", "weibo.cn", "sina.com.cn"}},
	{"xiaohongshu.com", "小红书", "https://www.xiaohongshu.com/explore", []string{"xiaohongshu.com"}},
	{"douyin.com", "抖音", "https://www.douyin.com/", []string{"douyin.com"}},
	{"kuaishou.com", "快手", "https://www.kuaishou.com/", []string{"kuaishou.com", "gifshow.com"}},
	{"reddit.com", "Reddit", "https://www.reddit.com/login/", []string{"reddit.com"}},
}

var commonSiteKeys = []string{
	"youtube.com", "x.com", "xiaohongshu.com", "douyin.com", "kuaishou.com",
	"weibo.com", "tiktok.com", "instagram.com", "reddit.com", "facebook.com", "twitch.tv", "vimeo.com",
}

type SiteLoginView struct {
	Key      string  `json:"key"`
	Name     string  `json:"name"`
	URL      string  `json:"url"`
	LoggedIn bool    `json:"loggedIn"`
	Count    int     `json:"count"`
	Saved    float64 `json:"saved"`
}

type siteMetaFile struct {
	Sites map[string]struct {
		Name    string   `json:"name,omitempty"`
		URL     string   `json:"url,omitempty"`
		Domains []string `json:"domains,omitempty"`
		Count   int      `json:"count"`
		Saved   float64  `json:"saved"`
	} `json:"sites"`
}

// FindBrowser detects a local Chromium-family browser (Chrome / Edge / Brave / Chromium).
func FindBrowser() (string, string) {
	if runtime.GOOS == "darwin" {
		home, _ := os.UserHomeDir()
		apps := []struct{ name, rel string }{
			{"Chrome", "Google Chrome.app/Contents/MacOS/Google Chrome"},
			{"Edge", "Microsoft Edge.app/Contents/MacOS/Microsoft Edge"},
			{"Brave", "Brave Browser.app/Contents/MacOS/Brave Browser"},
			{"Chromium", "Chromium.app/Contents/MacOS/Chromium"},
		}
		for _, base := range []string{"/Applications", filepath.Join(home, "Applications")} {
			for _, a := range apps {
				p := filepath.Join(base, a.rel)
				if info, err := os.Stat(p); err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
					return p, a.name
				}
			}
		}
		return "", ""
	}
	if runtime.GOOS == "windows" {
		roots := []string{os.Getenv("ProgramFiles(x86)"), os.Getenv("ProgramFiles"), os.Getenv("LOCALAPPDATA")}
		cands := []struct{ name, rel string }{
			{"Edge", `Microsoft\Edge\Application\msedge.exe`},
			{"Chrome", `Google\Chrome\Application\chrome.exe`},
		}
		for _, c := range cands {
			for _, r := range roots {
				if r == "" {
					continue
				}
				p := filepath.Join(r, c.rel)
				if _, err := os.Stat(p); err == nil {
					return p, c.name
				}
			}
		}
	}
	return "", ""
}

// BrowserService manages independent Chrome/Edge CDP site login and web media sniffing.
type BrowserService struct {
	dataDir  string
	secrets  *SecretStore
	settings *SettingsStore
	emit     func(event string, data any)

	mu       sync.Mutex
	plainCmd *exec.Cmd
	seq      atomic.Int64
	sniffers map[string]*sniffSession
}

func NewBrowserService(dataDir string, secrets *SecretStore, settings *SettingsStore, emit func(string, any)) *BrowserService {
	return &BrowserService{
		dataDir:  dataDir,
		secrets:  secrets,
		settings: settings,
		emit:     emit,
		sniffers: map[string]*sniffSession{},
	}
}

func (b *BrowserService) profileDir() string {
	return filepath.Join(b.dataDir, "browser")
}

func (b *BrowserService) cookieDir() string {
	return filepath.Join(b.dataDir, "cookies")
}

func (b *BrowserService) sitePath(key string) string {
	return filepath.Join(b.cookieDir(), "site_"+key+".bin")
}

func (b *BrowserService) metaPath() string {
	return filepath.Join(b.cookieDir(), "sites.json")
}

func (b *BrowserService) loadMeta() siteMetaFile {
	m := siteMetaFile{Sites: map[string]struct {
		Name    string   `json:"name,omitempty"`
		URL     string   `json:"url,omitempty"`
		Domains []string `json:"domains,omitempty"`
		Count   int      `json:"count"`
		Saved   float64  `json:"saved"`
	}{}}
	if raw, err := os.ReadFile(b.metaPath()); err == nil {
		_ = json.Unmarshal(raw, &m)
		if m.Sites == nil {
			m.Sites = map[string]struct {
				Name    string   `json:"name,omitempty"`
				URL     string   `json:"url,omitempty"`
				Domains []string `json:"domains,omitempty"`
				Count   int      `json:"count"`
				Saved   float64  `json:"saved"`
			}{}
		}
	}
	return m
}

func (b *BrowserService) saveMeta(m siteMetaFile) {
	_ = fsutil.WriteJSON(b.metaPath(), m)
}

func mainDomain(host string) string {
	h := strings.Trim(strings.ToLower(host), ".")
	parts := strings.Split(h, ".")
	if len(parts) >= 3 {
		tail := parts[len(parts)-2] + "." + parts[len(parts)-1]
		switch tail {
		case "co.uk", "com.cn", "co.jp", "com.hk", "com.tw", "co.kr", "com.au":
			return strings.Join(parts[len(parts)-3:], ".")
		}
	}
	if len(parts) >= 2 {
		return strings.Join(parts[len(parts)-2:], ".")
	}
	return h
}

func (b *BrowserService) resolveSite(key, rawURL string) *SiteDef {
	if key != "" {
		for i := range builtinSites {
			if builtinSites[i].Key == key {
				s := builtinSites[i]
				return &s
			}
		}
		meta := b.loadMeta()
		if info, ok := meta.Sites[key]; ok {
			doms := info.Domains
			if len(doms) == 0 {
				doms = []string{key}
			}
			return &SiteDef{Key: key, Name: firstNonEmpty(info.Name, key), URL: firstNonEmpty(info.URL, "https://"+key+"/"), Domains: doms}
		}
	}
	txt := strings.TrimSpace(rawURL)
	if txt == "" {
		return nil
	}
	if !strings.HasPrefix(strings.ToLower(txt), "http://") && !strings.HasPrefix(strings.ToLower(txt), "https://") {
		txt = "https://" + txt
	}
	u, err := url.Parse(txt)
	if err != nil || !strings.Contains(u.Hostname(), ".") {
		return nil
	}
	host := strings.ToLower(u.Hostname())
	for i := range builtinSites {
		for _, d := range builtinSites[i].Domains {
			if host == d || strings.HasSuffix(host, "."+d) {
				s := builtinSites[i]
				return &s
			}
		}
	}
	dom := mainDomain(host)
	return &SiteDef{Key: dom, Name: dom, URL: txt, Domains: []string{dom}}
}

func (b *BrowserService) SiteLoginList() []SiteLoginView {
	meta := b.loadMeta()
	keys := append([]string{}, commonSiteKeys...)
	seen := map[string]bool{}
	for _, k := range keys {
		seen[k] = true
	}
	for k := range meta.Sites {
		if !seen[k] {
			if _, err := os.Stat(b.sitePath(k)); err == nil {
				keys = append(keys, k)
				seen[k] = true
			}
		}
	}
	out := make([]SiteLoginView, 0, len(keys))
	for _, k := range keys {
		s := b.resolveSite(k, "")
		if s == nil {
			continue
		}
		info, ok := meta.Sites[k]
		_, ferr := os.Stat(b.sitePath(k))
		logged := ok && ferr == nil
		out = append(out, SiteLoginView{
			Key:      s.Key,
			Name:     s.Name,
			URL:      s.URL,
			LoggedIn: logged,
			Count:    info.Count,
			Saved:    info.Saved,
		})
	}
	return out
}

func (b *BrowserService) SiteLoginOpen(key, rawURL string) (map[string]any, error) {
	exe, _ := FindBrowser()
	if exe == "" {
		return nil, errors.New("未找到 Chrome 或 Edge 浏览器")
	}
	site := b.resolveSite(key, rawURL)
	if site == nil {
		return nil, errors.New("请提供有效的网站或网址")
	}
	b.SiteLoginCancel()
	_ = os.MkdirAll(b.profileDir(), 0o755)
	cmd := exec.Command(exe,
		"--user-data-dir="+b.profileDir(),
		"--no-first-run",
		"--no-default-browser-check",
		"--disable-background-mode",
		site.URL,
	)
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	b.mu.Lock()
	b.plainCmd = cmd
	b.mu.Unlock()
	return map[string]any{"key": site.Key, "name": site.Name, "url": site.URL}, nil
}

func (b *BrowserService) SiteLoginCancel() {
	b.mu.Lock()
	cmd := b.plainCmd
	b.plainCmd = nil
	b.mu.Unlock()
	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Signal(os.Interrupt)
		done := make(chan struct{})
		go func() {
			_, _ = cmd.Process.Wait()
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			_ = cmd.Process.Kill()
		}
	}
}

func (b *BrowserService) SiteLoginFinish(ctx context.Context, key, rawURL string) (map[string]any, error) {
	site := b.resolveSite(key, rawURL)
	if site == nil {
		return nil, errors.New("未知网站")
	}
	b.SiteLoginCancel()
	time.Sleep(600 * time.Millisecond)

	allCookies, err := b.readBrowserCookiesHeadless(ctx)
	if err != nil {
		return nil, err
	}
	var matched []NetscapeCookie
	for _, c := range allCookies {
		dom := strings.ToLower(strings.TrimPrefix(c.Domain, "."))
		for _, want := range site.Domains {
			if dom == want || strings.HasSuffix(dom, "."+want) {
				matched = append(matched, c)
				break
			}
		}
	}
	if len(matched) == 0 {
		return nil, fmt.Errorf("未在内置浏览器中读到 %s 的登录信息，请确认已登录后重试", site.Name)
	}
	if err := b.secrets.WriteFile(b.sitePath(site.Key), []byte(DumpNetscapeCookies(matched))); err != nil {
		return nil, err
	}
	meta := b.loadMeta()
	meta.Sites[site.Key] = struct {
		Name    string   `json:"name,omitempty"`
		URL     string   `json:"url,omitempty"`
		Domains []string `json:"domains,omitempty"`
		Count   int      `json:"count"`
		Saved   float64  `json:"saved"`
	}{
		Name:    site.Name,
		URL:     site.URL,
		Domains: site.Domains,
		Count:   len(matched),
		Saved:   float64(time.Now().Unix()),
	}
	b.saveMeta(meta)
	return map[string]any{"key": site.Key, "name": site.Name, "count": len(matched), "sites": b.SiteLoginList()}, nil
}

func (b *BrowserService) SiteLoginLogout(key string) []SiteLoginView {
	b.secrets.Remove(b.sitePath(key))
	meta := b.loadMeta()
	delete(meta.Sites, key)
	b.saveMeta(meta)
	return b.SiteLoginList()
}

func (b *BrowserService) readBrowserCookiesHeadless(ctx context.Context) ([]NetscapeCookie, error) {
	exe, _ := FindBrowser()
	if exe == "" {
		return nil, errors.New("未找到 Chrome 或 Edge 浏览器")
	}
	portFile := filepath.Join(b.profileDir(), "DevToolsActivePort")
	_ = os.Remove(portFile)
	cmd := exec.CommandContext(ctx, exe,
		"--user-data-dir="+b.profileDir(),
		"--remote-debugging-port=0",
		"--remote-debugging-address=127.0.0.1",
		"--headless=new",
		"--disable-gpu",
		"--mute-audio",
		"--no-first-run",
		"--no-default-browser-check",
		"about:blank",
	)
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	defer func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
			_, _ = cmd.Process.Wait()
		}
		_ = os.Remove(portFile)
	}()

	wsURL, err := waitDevToolsWS(ctx, portFile, 15*time.Second)
	if err != nil {
		return nil, err
	}
	dialer := websocket.Dialer{HandshakeTimeout: 8 * time.Second, Proxy: nil}
	conn, _, err := dialer.DialContext(ctx, wsURL, nil)
	if err != nil {
		return nil, err
	}
	defer conn.Close()

	_ = conn.WriteJSON(map[string]any{"id": 1, "method": "Storage.getCookies", "params": map[string]any{}})
	_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	for {
		var msg struct {
			ID     int `json:"id"`
			Result struct {
				Cookies []struct {
					Name     string  `json:"name"`
					Value    string  `json:"value"`
					Domain   string  `json:"domain"`
					Path     string  `json:"path"`
					Expires  float64 `json:"expires"`
					Secure   bool    `json:"secure"`
					HTTPOnly bool    `json:"httpOnly"`
				} `json:"cookies"`
			} `json:"result"`
		}
		if err := conn.ReadJSON(&msg); err != nil {
			return nil, err
		}
		if msg.ID == 1 {
			out := make([]NetscapeCookie, 0, len(msg.Result.Cookies))
			for _, c := range msg.Result.Cookies {
				exp := int64(0)
				if c.Expires > 0 {
					exp = int64(c.Expires)
				}
				out = append(out, NetscapeCookie{
					Domain: c.Domain, Path: c.Path, Secure: c.Secure, Expires: exp,
					Name: c.Name, Value: c.Value, HTTPOnly: c.HTTPOnly,
				})
			}
			_ = conn.WriteJSON(map[string]any{"id": 2, "method": "Browser.close", "params": map[string]any{}})
			return out, nil
		}
	}
}

func waitDevToolsWS(ctx context.Context, portFile string, timeout time.Duration) (string, error) {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		default:
		}
		if raw, err := os.ReadFile(portFile); err == nil {
			lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
			if len(lines) >= 2 {
				if port, perr := strconv.Atoi(strings.TrimSpace(lines[0])); perr == nil && port > 0 {
					return fmt.Sprintf("ws://127.0.0.1:%d%s", port, strings.TrimSpace(lines[1])), nil
				}
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	return "", errors.New("内置浏览器调试端口启动超时")
}

// ---------------------------------------------------------------- Page Media Sniffer

type SniffResource struct {
	ResourceID string            `json:"resourceId"`
	Key        string            `json:"key"`
	Kind       string            `json:"kind"`
	URL        string            `json:"url"`
	Label      string            `json:"label"`
	Describe   string            `json:"describe"`
	PageTitle  string            `json:"pageTitle"`
	Mime       string            `json:"mime"`
	Size       int64             `json:"size"`
	Duration   float64           `json:"duration"`
	Heights    []int             `json:"heights"`
	Codec      string            `json:"codec"`
	Live       bool              `json:"live"`
	Protected  bool              `json:"protected"`
	Small      bool              `json:"small"`
	Headers    map[string]string `json:"-"`
}

type sniffSession struct {
	id        string
	url       string
	cancel    context.CancelFunc
	mu        sync.Mutex
	resources map[string]*SniffResource
	byKey     map[string]string
	cookies   []NetscapeCookie
}

var (
	reHTMLMedia = regexp.MustCompile(`(?i)https?://[^\s"'<>\\]+?\.(?:m3u8|mpd|mp4|flv|webm)(?:\?[^\s"'<>\\]*)?`)
	reHTMLTitle = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
)

func (b *BrowserService) SniffStart(rawURL, mode string) (map[string]any, error) {
	u := strings.TrimSpace(rawURL)
	if u == "" {
		return nil, errors.New("缺少嗅探网址")
	}
	if mode == "" {
		mode = "auto"
	}
	ctx, cancel := context.WithCancel(context.Background())
	sid := fmt.Sprintf("sniff-%d", b.seq.Add(1))
	sess := &sniffSession{
		id:        sid,
		url:       u,
		cancel:    cancel,
		resources: map[string]*SniffResource{},
		byKey:     map[string]string{},
	}
	b.mu.Lock()
	b.sniffers[sid] = sess
	b.mu.Unlock()

	go b.runSniff(ctx, sess, mode)
	return map[string]any{"sniffId": sid, "url": u}, nil
}

func (b *BrowserService) SniffStop(sniffID string) bool {
	b.mu.Lock()
	sess := b.sniffers[sniffID]
	b.mu.Unlock()
	if sess == nil {
		return false
	}
	sess.cancel()
	return true
}

func (b *BrowserService) SniffResourceExtra(sniffID, resourceID string) (string, *ParseExtra, error) {
	b.mu.Lock()
	sess := b.sniffers[sniffID]
	b.mu.Unlock()
	if sess == nil {
		return "", nil, errors.New("嗅探会话已失效")
	}
	sess.mu.Lock()
	res := sess.resources[resourceID]
	cookies := append([]NetscapeCookie{}, sess.cookies...)
	sess.mu.Unlock()
	if res == nil {
		return "", nil, errors.New("嗅探资源不存在")
	}
	headers := map[string]string{"Referer": sess.url, "User-Agent": browserUA}
	for k, v := range res.Headers {
		headers[k] = v
	}
	return res.URL, &ParseExtra{
		Headers: headers,
		Cookies: cookies,
		Title:   res.PageTitle,
		Page:    sess.url,
	}, nil
}

func (b *BrowserService) pushSniff(sess *sniffSession, stage string, done bool, errMsg string) {
	sess.mu.Lock()
	list := make([]*SniffResource, 0, len(sess.resources))
	for _, r := range sess.resources {
		cp := *r
		list = append(list, &cp)
	}
	sess.mu.Unlock()
	sort.Slice(list, func(i, j int) bool { return list[i].ResourceID < list[j].ResourceID })
	b.emit("sniffUpdate", map[string]any{
		"sniffId":   sess.id,
		"url":       sess.url,
		"stage":     stage,
		"resources": list,
		"done":      done,
		"error":     errMsg,
	})
}

func (b *BrowserService) addSniffURL(sess *sniffSession, mediaURL, pageTitle, mime string, headers map[string]string) bool {
	low := strings.ToLower(mediaURL)
	kind := "video"
	switch {
	case strings.Contains(low, ".m3u8") || strings.Contains(mime, "mpegurl"):
		kind = "hls"
	case strings.Contains(low, ".mpd") || strings.Contains(mime, "dash+xml"):
		kind = "dash"
	case strings.Contains(low, ".mp4") || strings.Contains(mime, "video/mp4"):
		kind = "mp4"
	case strings.Contains(low, ".webm") || strings.Contains(mime, "video/webm"):
		kind = "webm"
	case strings.Contains(low, ".flv"):
		kind = "flv"
	default:
		return false
	}
	sess.mu.Lock()
	defer sess.mu.Unlock()
	if _, exists := sess.byKey[mediaURL]; exists {
		return false
	}
	rid := fmt.Sprintf("res-%d", b.seq.Add(1))
	label := strings.ToUpper(kind) + " 视频流"
	if pageTitle != "" {
		label = pageTitle + " (" + strings.ToUpper(kind) + ")"
	}
	sess.byKey[mediaURL] = rid
	sess.resources[rid] = &SniffResource{
		ResourceID: rid,
		Key:        mediaURL,
		Kind:       kind,
		URL:        mediaURL,
		Label:      label,
		Describe:   strings.ToUpper(kind),
		PageTitle:  pageTitle,
		Mime:       mime,
		Heights:    []int{},
		Headers:    headers,
	}
	return true
}

func (b *BrowserService) runSniff(ctx context.Context, sess *sniffSession, mode string) {
	if mode == "auto" || mode == "static" {
		b.pushSniff(sess, "static", false, "")
		client := NewHTTPClient(b.settings.Get().Proxy, 18*time.Second)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, sess.url, nil)
		if err == nil {
			req.Header.Set("User-Agent", browserUA)
			if resp, rerr := client.Do(req); rerr == nil {
				raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
				_ = resp.Body.Close()
				html := strings.ReplaceAll(string(raw), `\/`, `/`)
				title := ""
				if m := reHTMLTitle.FindStringSubmatch(html); len(m) == 2 {
					title = strings.TrimSpace(m[1])
				}
				found := 0
				for _, hit := range reHTMLMedia.FindAllString(html, 50) {
					if b.addSniffURL(sess, hit, title, "", map[string]string{"Referer": sess.url}) {
						found++
					}
				}
				if found > 0 || mode == "static" {
					b.pushSniff(sess, "done", true, "")
					return
				}
			}
		}
	}

	exe, _ := FindBrowser()
	if exe == "" {
		b.pushSniff(sess, "done", true, "静态嗅探未发现媒体，且本机未检测到 Chrome/Edge 进行动态嗅探")
		return
	}

	headless := mode != "browser"
	stage := "dynamic"
	if !headless {
		stage = "browser"
	}
	b.pushSniff(sess, stage, false, "")

	portFile := filepath.Join(b.profileDir(), "DevToolsActivePort")
	_ = os.Remove(portFile)
	args := []string{
		"--user-data-dir=" + b.profileDir(),
		"--remote-debugging-port=0",
		"--remote-debugging-address=127.0.0.1",
		"--no-first-run",
		"--no-default-browser-check",
		"--disable-background-mode",
	}
	if headless {
		args = append(args, "--headless=new", "--disable-gpu", "--mute-audio")
	}
	args = append(args, sess.url)
	cmd := exec.CommandContext(ctx, exe, args...)
	if err := cmd.Start(); err != nil {
		b.pushSniff(sess, "error", true, err.Error())
		return
	}
	defer func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
			_, _ = cmd.Process.Wait()
		}
		_ = os.Remove(portFile)
	}()

	wsURL, err := waitDevToolsWS(ctx, portFile, 15*time.Second)
	if err != nil {
		b.pushSniff(sess, "error", true, err.Error())
		return
	}
	dialer := websocket.Dialer{HandshakeTimeout: 8 * time.Second, Proxy: nil}
	conn, _, err := dialer.DialContext(ctx, wsURL, nil)
	if err != nil {
		b.pushSniff(sess, "error", true, err.Error())
		return
	}
	defer conn.Close()

	_ = conn.WriteJSON(map[string]any{"id": 1, "method": "Target.setDiscoverTargets", "params": map[string]any{"discover": true}})
	_ = conn.WriteJSON(map[string]any{"id": 2, "method": "Target.setAutoAttach", "params": map[string]any{
		"autoAttach": true, "waitForDebuggerOnStart": false, "flatten": true,
	}})

	maxWait := 25 * time.Second
	if !headless {
		maxWait = 5 * time.Minute
	}
	timer := time.NewTimer(maxWait)
	defer timer.Stop()

	msgCh := make(chan map[string]any, 64)
	go func() {
		defer close(msgCh)
		for {
			var m map[string]any
			if err := conn.ReadJSON(&m); err != nil {
				return
			}
			msgCh <- m
		}
	}()

	nextCmdID := 10
	for {
		select {
		case <-ctx.Done():
			b.pushSniff(sess, "done", true, "")
			return
		case <-timer.C:
			b.pushSniff(sess, "done", true, "")
			return
		case m, ok := <-msgCh:
			if !ok {
				b.pushSniff(sess, "done", true, "")
				return
			}
			method, _ := m["method"].(string)
			params, _ := m["params"].(map[string]any)
			if method == "Target.attachedToTarget" {
				if sid, _ := params["sessionId"].(string); sid != "" {
					nextCmdID++
					_ = conn.WriteJSON(map[string]any{"id": nextCmdID, "sessionId": sid, "method": "Network.enable"})
				}
			} else if method == "Network.responseReceived" {
				respObj, _ := params["response"].(map[string]any)
				rURL, _ := respObj["url"].(string)
				rMime, _ := respObj["mimeType"].(string)
				if b.addSniffURL(sess, rURL, "", rMime, map[string]string{"Referer": sess.url}) {
					b.pushSniff(sess, stage, false, "")
				}
			}
		}
	}
}

func (b *BrowserService) Shutdown() {
	b.SiteLoginCancel()
	b.mu.Lock()
	for _, s := range b.sniffers {
		s.cancel()
	}
	b.mu.Unlock()
}

// CapturePageScreenshot uses headless Chrome/Edge via CDP to capture a crisp PNG screenshot of targetURL,
// automatically injecting matching saved cookies so authenticated posts render properly.
func (b *BrowserService) CapturePageScreenshot(ctx context.Context, targetURL, destPath string, cookies []NetscapeCookie) error {
	exe, _ := FindBrowser()
	if exe == "" {
		return errors.New("未找到 Chrome 或 Edge 浏览器")
	}
	if strings.TrimSpace(targetURL) == "" {
		return errors.New("网页地址为空")
	}
	shotCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()

	tmpProfile, err := os.MkdirTemp("", "sift-shot-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmpProfile)

	portFile := filepath.Join(tmpProfile, "DevToolsActivePort")
	args := []string{
		"--user-data-dir=" + tmpProfile,
		"--remote-debugging-port=0",
		"--remote-debugging-address=127.0.0.1",
		"--headless=new",
		"--disable-gpu",
		"--mute-audio",
		"--hide-scrollbars",
		"--window-size=1280,900",
		"--no-first-run",
		"--no-default-browser-check",
		"--disable-blink-features=AutomationControlled",
	}
	if b.settings != nil {
		if effProxy := NormalizeGoProxyURL(firstNonEmpty(b.settings.Get().Proxy, SystemProxy())); effProxy != "" {
			args = append(args, "--proxy-server="+effProxy)
		}
	}
	args = append(args, "about:blank")

	cmd := exec.CommandContext(shotCtx, exe, args...)
	if err := cmd.Start(); err != nil {
		return err
	}
	defer func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
			_, _ = cmd.Process.Wait()
		}
	}()

	wsURL, err := waitDevToolsWS(shotCtx, portFile, 12*time.Second)
	if err != nil {
		return err
	}

	// Read page target WebSocket URL from /json/list on the exact same port
	pageWS := wsURL
	if rawPort, rerr := os.ReadFile(portFile); rerr == nil {
		lines := strings.Split(strings.TrimSpace(string(rawPort)), "\n")
		if len(lines) >= 1 && strings.TrimSpace(lines[0]) != "" {
			listURL := "http://127.0.0.1:" + strings.TrimSpace(lines[0]) + "/json/list"
			noProxyClient := &http.Client{
				Timeout:   5 * time.Second,
				Transport: &http.Transport{Proxy: nil},
			}
			if resp, gerr := noProxyClient.Get(listURL); gerr == nil {
				var targets []struct {
					Type                 string `json:"type"`
					WebSocketDebuggerURL string `json:"webSocketDebuggerUrl"`
				}
				if json.NewDecoder(resp.Body).Decode(&targets) == nil {
					for _, t := range targets {
						if t.Type == "page" && t.WebSocketDebuggerURL != "" {
							pageWS = t.WebSocketDebuggerURL
							break
						}
					}
				}
				_ = resp.Body.Close()
			}
		}
	}

	dialer := websocket.Dialer{HandshakeTimeout: 8 * time.Second, Proxy: nil}
	conn, _, err := dialer.DialContext(shotCtx, pageWS, nil)
	if err != nil {
		return err
	}
	defer conn.Close()

	seq := 0
	callCDP := func(method string, params map[string]any) (map[string]any, error) {
		seq++
		id := seq
		if params == nil {
			params = map[string]any{}
		}
		if err := conn.WriteJSON(map[string]any{"id": id, "method": method, "params": params}); err != nil {
			return nil, err
		}
		deadline := time.Now().Add(15 * time.Second)
		if dl, ok := shotCtx.Deadline(); ok && dl.Before(deadline) {
			deadline = dl
		}
		_ = conn.SetReadDeadline(deadline)
		for {
			var msg map[string]any
			if err := conn.ReadJSON(&msg); err != nil {
				return nil, err
			}
			if mid, ok := msg["id"].(float64); ok && int(mid) == id {
				if errObj, hasErr := msg["error"].(map[string]any); hasErr {
					return nil, fmt.Errorf("CDP %s: %v", method, errObj["message"])
				}
				res, _ := msg["result"].(map[string]any)
				return res, nil
			}
		}
	}

	_, _ = callCDP("Page.enable", nil)
	_, _ = callCDP("Network.enable", nil)
	_, _ = callCDP("Emulation.setDeviceMetricsOverride", map[string]any{
		"width": 1280, "height": 900, "deviceScaleFactor": 2, "mobile": false,
	})
	_, _ = callCDP("Network.setUserAgentOverride", map[string]any{
		"userAgent": browserUA,
	})

	// Inject relevant site cookies before navigation
	if u, perr := url.Parse(targetURL); perr == nil && len(cookies) > 0 {
		host := strings.ToLower(u.Hostname())
		cdpCookies := make([]map[string]any, 0, len(cookies))
		for _, c := range cookies {
			dom := strings.ToLower(strings.TrimPrefix(c.Domain, "."))
			if dom == "" || c.Name == "" {
				continue
			}
			if host == dom || strings.HasSuffix(host, "."+dom) || strings.Contains(host, dom) {
				ck := map[string]any{
					"name":   c.Name,
					"value":  c.Value,
					"domain": c.Domain,
					"path":   firstNonEmpty(c.Path, "/"),
					"secure": c.Secure,
				}
				if c.Expires > 0 {
					ck["expires"] = float64(c.Expires)
				}
				cdpCookies = append(cdpCookies, ck)
			}
		}
		if len(cdpCookies) > 0 {
			_, _ = callCDP("Network.setCookies", map[string]any{"cookies": cdpCookies})
		}
	}

	if _, err := callCDP("Page.navigate", map[string]any{"url": targetURL}); err != nil {
		return err
	}

	// Wait briefly for SPA hydration / images to settle
	select {
	case <-shotCtx.Done():
		return shotCtx.Err()
	case <-time.After(2800 * time.Millisecond):
	}

	// Measure page height (capped at 4800px so screenshot stays sharp and compact)
	clipHeight := 900.0
	if res, err := callCDP("Runtime.evaluate", map[string]any{
		"expression":    `Math.min(4800, Math.max(900, document.documentElement.scrollHeight || document.body.scrollHeight || 900))`,
		"returnByValue": true,
	}); err == nil {
		if inner, ok := res["result"].(map[string]any); ok {
			if hv, ok := inner["value"].(float64); ok && hv >= 400 {
				clipHeight = hv
			}
		}
	}

	shotRes, err := callCDP("Page.captureScreenshot", map[string]any{
		"format":                "png",
		"captureBeyondViewport": true,
		"clip": map[string]any{
			"x": 0, "y": 0, "width": 1280, "height": clipHeight, "scale": 1,
		},
	})
	if err != nil {
		return err
	}
	b64, _ := shotRes["data"].(string)
	if b64 == "" {
		return errors.New("截图数据为空")
	}
	pngBytes, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(destPath, pngBytes)
}
