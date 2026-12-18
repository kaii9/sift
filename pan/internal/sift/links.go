package sift

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	reURL        = regexp.MustCompile(`https?://[A-Za-z0-9\-._~:/?#\[\]@!$&'()*+,;=%]+`)
	reSchemeless = regexp.MustCompile(`(?i)(?:^|[^A-Za-z0-9./_@-])((?:www\.)?(?:bilibili\.com|b23\.tv|youtube\.com|youtu\.be|v\.douyin\.com|douyin\.com|iesdouyin\.com|v\.kuaishou\.com|kuaishou\.com|xiaohongshu\.com|xhslink\.com|x\.com|twitter\.com|tiktok\.com|vm\.tiktok\.com|vt\.tiktok\.com|instagram\.com|weibo\.com|m\.weibo\.cn|reddit\.com|redd\.it|vimeo\.com|twitch\.tv|facebook\.com|fb\.watch|pan\.baidu\.com|yun\.baidu\.com|pan\.quark\.cn|123pan\.com|123pan\.cn|123684\.com|123865\.com|mega\.nz|t\.me|telegram\.me)/[A-Za-z0-9\-._~:/?#\[\]@!$&'()*+,;=%]+)`)
	rePan        = regexp.MustCompile(`(?i)^(?:https?://(?:(?:pan|yun)\.baidu\.com/(?:s/|share/|wap/)|pan\.quark\.cn/s/|(?:www\.)?(?:123pan\.com|123pan\.cn|123684\.com|123865\.com|123912\.com|123592\.com)/s/|\d+\.share\.123pan\.cn/|mega\.(?:nz|co\.nz|io)/)|magnet:\?|https?://[^?#\s]+\.torrent(?:[?#]|$))`)
	rePanText    = regexp.MustCompile(`(?i)(?:pan|yun)\.baidu\.com/|pan\.quark\.cn/s/|123pan\.c(?:om|n)|123684\.com|123865\.com|123912\.com|123592\.com|mega\.(?:nz|co\.nz|io)/|magnet:\?|\.torrent\b`)
	reMagnet     = regexp.MustCompile(`(?i)magnet:\?[^\s"'<>，。；！？、（）【】《》「」]+`)
	reTGURL      = regexp.MustCompile(`(?i)^https?://(?:t\.me|telegram\.me|telegram\.dog)/`)
	reTGText     = regexp.MustCompile(`(?i)(?:^|[\s(（【「])(?:https?://)?(?:t\.me|telegram\.me|telegram\.dog)/[A-Za-z0-9_+/@-]+`)

	reSocialHost = regexp.MustCompile(`(?i)(?:^|\.)(?:bilibili\.com|b23\.tv|youtube\.com|youtu\.be|douyin\.com|iesdouyin\.com|kuaishou\.com|kuaishouapp\.com|gifshow\.com|chenzhongtech\.com|xiaohongshu\.com|rednote\.com|xhslink\.com|x\.com|twitter\.com|tiktok\.com|tiktokv\.com|instagram\.com|weibo\.com|weibo\.cn|reddit\.com|redd\.it|vimeo\.com|twitch\.tv|facebook\.com|fb\.watch)$`)

	directFileExts = map[string]bool{
		".zip": true, ".tar": true, ".gz": true, ".tgz": true, ".xz": true, ".bz2": true, ".7z": true, ".rar": true, ".zst": true,
		".dmg": true, ".pkg": true, ".exe": true, ".msi": true, ".iso": true, ".img": true, ".apk": true, ".ipa": true,
		".deb": true, ".rpm": true, ".appimage": true, ".bin": true, ".whl": true, ".jar": true, ".war": true,
		".pdf": true, ".epub": true, ".doc": true, ".docx": true, ".xls": true, ".xlsx": true, ".ppt": true, ".pptx": true,
		".csv": true, ".sql": true, ".sqlite": true, ".db": true, ".psd": true, ".ai": true, ".sketch": true, ".fig": true,
		".mp4": true, ".mkv": true, ".mov": true, ".avi": true, ".webm": true, ".flv": true, ".ts": true,
		".mp3": true, ".flac": true, ".wav": true, ".m4a": true, ".aac": true, ".ogg": true, ".opus": true,
		".png": true, ".jpg": true, ".jpeg": true, ".webp": true, ".gif": true, ".svg": true, ".heic": true, ".avif": true,
		".ttf": true, ".otf": true, ".woff2": true,
	}

	reSecretParam = regexp.MustCompile(`(?i)(sign|signature|sig|token|access_token|refresh_token|auth_key|auth_token|pwd|passwd|password|csrf|sessdata|bili_jct|sessionid|bduss|api_hash|yt_api_key|client_secret)=([^&;\s'"<>#]+)`)
	reHomeMac     = regexp.MustCompile(`/Users/[^/\s:*?"<>|]+`)
)

type DetectedLinks struct {
	VideoURLs  []string `json:"videoUrls"`
	DirectURLs []string `json:"directUrls"`
	PanURLs    []string `json:"panUrls"`
	TGURLs     []string `json:"tgUrls"`
	Magnets    []string `json:"magnets"`
	HasPan     bool     `json:"hasPan"`
	HasTG      bool     `json:"hasTg"`
	HasDirect  bool     `json:"hasDirect"`
	TotalCount int      `json:"totalCount"`
}

// IsDirectFileURL identifies ordinary HTTP/HTTPS direct file download links (archives, installers,
// documents, raw media files, GitHub release assets, etc.) while excluding video/social sites.
func IsDirectFileURL(rawURL string) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	if reSocialHost.MatchString(host) {
		return false
	}
	lp := strings.ToLower(u.Path)
	if strings.Contains(lp, "/releases/download/") {
		return true
	}
	ext := strings.ToLower(path.Ext(lp))
	if directFileExts[ext] {
		return true
	}
	return false
}

// ProbeDirectHTTPFile sends a lightweight HEAD (with Range GET fallback) to detect whether
// an arbitrary extensionless HTTP URL serves a downloadable direct file (non-HTML / attachment).
func ProbeDirectHTTPFile(ctx context.Context, rawURL, proxy string) (ok bool, fileName string, size int64) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return false, "", 0
	}
	if reSocialHost.MatchString(strings.ToLower(u.Hostname())) {
		return false, "", 0
	}
	pctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	client := NewHTTPClient(proxy, 10*time.Second)

	req, err := http.NewRequestWithContext(pctx, http.MethodHead, rawURL, nil)
	if err != nil {
		return false, "", 0
	}
	req.Header.Set("User-Agent", desktopUA)
	resp, err := client.Do(req)
	if err != nil || resp.StatusCode == http.StatusMethodNotAllowed || resp.StatusCode == http.StatusForbidden {
		if resp != nil {
			_ = resp.Body.Close()
		}
		req2, err2 := http.NewRequestWithContext(pctx, http.MethodGet, rawURL, nil)
		if err2 != nil {
			return false, "", 0
		}
		req2.Header.Set("User-Agent", desktopUA)
		req2.Header.Set("Range", "bytes=0-0")
		resp, err = client.Do(req2)
		if err != nil {
			return false, "", 0
		}
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	_ = resp.Body.Close()
	if resp.StatusCode >= 400 {
		return false, "", 0
	}

	cd := resp.Header.Get("Content-Disposition")
	ct := strings.ToLower(strings.TrimSpace(strings.SplitN(resp.Header.Get("Content-Type"), ";", 2)[0]))
	isAttach := strings.Contains(strings.ToLower(cd), "attachment")
	if cd != "" {
		if _, params, perr := mime.ParseMediaType(cd); perr == nil && params["filename"] != "" {
			fileName = params["filename"]
		}
	}
	if fileName == "" {
		base := path.Base(resp.Request.URL.Path)
		if base != "" && base != "/" && base != "." {
			if un, uerr := url.PathUnescape(base); uerr == nil {
				fileName = un
			} else {
				fileName = base
			}
		}
	}
	isBinaryCT := ct != "" &&
		!strings.HasPrefix(ct, "text/html") &&
		!strings.HasPrefix(ct, "application/xhtml") &&
		!strings.HasPrefix(ct, "application/json") &&
		!strings.HasPrefix(ct, "text/plain") &&
		!strings.HasPrefix(ct, "application/xml") &&
		!strings.HasPrefix(ct, "text/xml") &&
		(strings.HasPrefix(ct, "application/") || strings.HasPrefix(ct, "video/") || strings.HasPrefix(ct, "audio/") || strings.HasPrefix(ct, "image/") || strings.HasPrefix(ct, "font/"))

	if !isAttach && !isBinaryCT {
		return false, "", 0
	}
	size = resp.ContentLength
	if size <= 1 {
		if m := reRangeTotal.FindStringSubmatch(resp.Header.Get("Content-Range")); len(m) == 2 {
			size, _ = strconv.ParseInt(m[1], 10, 64)
		}
	}
	return true, fileName, size
}

func trimTrailingURLPunct(u string) string {
	for len(u) > 0 {
		runes := []rune(u)
		last := runes[len(runes)-1]
		if !strings.ContainsRune(".,;:!?'\"])}>，。；！？、（）【】《》「」『』“”‘’…", last) {
			break
		}
		var open rune
		switch last {
		case ')':
			open = '('
		case ']':
			open = '['
		case '}':
			open = '{'
		}
		if open != 0 && strings.Count(u, string(open)) >= strings.Count(u, string(last)) {
			break
		}
		u = string(runes[:len(runes)-1])
	}
	return u
}

var (
	reGluedScheme     = regexp.MustCompile(`(?i)(https?://|magnet:\?)`)
	redirectParamKeys = map[string]bool{
		"url": true, "u": true, "next": true, "redirect": true, "redirect_uri": true,
		"redirect_url": true, "target": true, "return": true, "return_url": true,
		"continue": true, "goto": true, "link": true, "src": true, "ref": true, "callback": true,
		"tr": true, "ws": true, "as": true, "xs": true,
	}
)

// splitGluedLinks inserts whitespace before back-to-back pasted URLs such as
// "https://youtube.com/...https://xiaohongshu.com/..." while preserving legitimate
// query redirect parameters like "?url=https://...".
func splitGluedLinks(text string) string {
	locs := reGluedScheme.FindAllStringIndex(text, -1)
	if len(locs) <= 1 {
		return text
	}
	var b strings.Builder
	b.Grow(len(text) + len(locs))
	last := 0
	for _, loc := range locs {
		pos := loc[0]
		if pos > 0 && !isURLSeparatorByte(text[pos-1]) && !isRedirectParamValueStart(text, pos) {
			b.WriteString(text[last:pos])
			b.WriteByte(' ')
			last = pos
		}
	}
	b.WriteString(text[last:])
	return b.String()
}

func isURLSeparatorByte(c byte) bool {
	switch c {
	case ' ', '\t', '\n', '\r', '"', '\'', '<', '>', '(', '[', '{', ',', ';':
		return true
	default:
		return false
	}
}

func isRedirectParamValueStart(text string, pos int) bool {
	if pos <= 1 || text[pos-1] != '=' {
		return false
	}
	// Walk backward to find the query parameter key right before '='.
	// If there is another '=' before '?'/'&', this '=' is base64 padding (e.g. token=abc=https://...), NOT a key!
	keyStart := pos - 1
	for keyStart > 0 {
		ch := text[keyStart-1]
		if ch == '?' || ch == '&' {
			key := strings.ToLower(text[keyStart : pos-1])
			return redirectParamKeys[key]
		}
		if ch == '=' || ch == '/' || isURLSeparatorByte(ch) {
			return false
		}
		keyStart--
	}
	return false
}

func ExtractURLs(text string) []string {
	text = splitGluedLinks(text)
	seen := map[string]bool{}
	out := make([]string, 0, 8)
	add := func(raw string) {
		u := trimTrailingURLPunct(strings.TrimSpace(raw))
		if len(u) > 10 && !seen[u] {
			seen[u] = true
			out = append(out, u)
		}
	}
	for _, u := range reURL.FindAllString(text, -1) {
		add(u)
	}
	// Also pick up scheme-less well-known site URLs in pasted text / link lists
	noSchemeText := reURL.ReplaceAllString(text, " ")
	for _, m := range reSchemeless.FindAllStringSubmatch(noSchemeText, -1) {
		if len(m) >= 2 {
			add("https://" + m[1])
		}
	}
	return out
}

func DetectLinks(text string) DetectedLinks {
	text = splitGluedLinks(text)
	rawMagnets := reMagnet.FindAllString(text, -1)
	seenMag := map[string]bool{}
	magnets := []string{}
	for _, m := range rawMagnets {
		m = strings.TrimRight(m, ".,;:!?)]}>")
		if m != "" && !seenMag[m] {
			seenMag[m] = true
			magnets = append(magnets, m)
		}
	}
	cleaned := reMagnet.ReplaceAllString(text, " ")
	allURLs := ExtractURLs(cleaned)
	videoURLs := []string{}
	directURLs := []string{}
	panURLs := []string{}
	tgURLs := []string{}
	for _, u := range allURLs {
		switch {
		case rePan.MatchString(u):
			panURLs = append(panURLs, u)
		case reTGURL.MatchString(u):
			tgURLs = append(tgURLs, u)
		case IsDirectFileURL(u):
			directURLs = append(directURLs, u)
		default:
			videoURLs = append(videoURLs, u)
		}
	}
	return DetectedLinks{
		VideoURLs:  videoURLs,
		DirectURLs: directURLs,
		PanURLs:    panURLs,
		TGURLs:     tgURLs,
		Magnets:    magnets,
		HasPan:     rePanText.MatchString(text) || len(panURLs) > 0 || len(magnets) > 0,
		HasTG:      reTGText.MatchString(text) || len(tgURLs) > 0,
		HasDirect:  len(directURLs) > 0,
		TotalCount: len(videoURLs) + len(directURLs) + len(panURLs) + len(tgURLs) + len(magnets),
	}
}

func Redact(text string) string {
	if text == "" {
		return text
	}
	if strings.Contains(text, "=") {
		text = reSecretParam.ReplaceAllString(text, "$1=***")
	}
	if strings.Contains(text, "/Users/") {
		text = reHomeMac.ReplaceAllString(text, "~")
	}
	return text
}

var (
	extraCAOnce sync.Once
	extraCAPool *x509.CertPool
)

func loadEnvCertPool() *x509.CertPool {
	extraCAOnce.Do(func() {
		caFile := firstNonEmpty(os.Getenv("SSL_CERT_FILE"), os.Getenv("REQUESTS_CA_BUNDLE"), os.Getenv("CURL_CA_BUNDLE"))
		if caFile == "" {
			return
		}
		pemBytes, err := os.ReadFile(caFile)
		if err != nil || len(pemBytes) == 0 {
			return
		}
		pool, err := x509.SystemCertPool()
		if err != nil || pool == nil {
			pool = x509.NewCertPool()
		}
		if pool.AppendCertsFromPEM(pemBytes) {
			extraCAPool = pool
		}
	})
	return extraCAPool
}

var (
	httpTransportMu sync.RWMutex
	httpTransports  = map[string]*http.Transport{}
	dlTransportMu   sync.RWMutex
	dlTransports    = map[string]*http.Transport{}
)

const maxCachedTransports = 32

func resolveEffectiveProxyKey(proxyStr string) string {
	return NormalizeGoProxyURL(firstNonEmpty(proxyStr, SystemProxy()))
}

func sharedHTTPTransport(proxyKey string) *http.Transport {
	httpTransportMu.RLock()
	if tr, ok := httpTransports[proxyKey]; ok {
		httpTransportMu.RUnlock()
		return tr
	}
	httpTransportMu.RUnlock()

	httpTransportMu.Lock()
	defer httpTransportMu.Unlock()
	if tr, ok := httpTransports[proxyKey]; ok {
		return tr
	}
	if len(httpTransports) >= maxCachedTransports {
		for _, old := range httpTransports {
			old.CloseIdleConnections()
		}
		httpTransports = map[string]*http.Transport{}
	}
	tr := &http.Transport{
		DialContext: (&net.Dialer{
			Timeout:   15 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          128,
		MaxIdleConnsPerHost:   32,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   15 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}
	if proxyKey != "" {
		if u, err := url.Parse(proxyKey); err == nil {
			tr.Proxy = http.ProxyURL(u)
		}
	}
	if pool := loadEnvCertPool(); pool != nil {
		tr.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: pool}
	}
	httpTransports[proxyKey] = tr
	return tr
}

func sharedDownloadTransport(proxyKey string) *http.Transport {
	dlTransportMu.RLock()
	if tr, ok := dlTransports[proxyKey]; ok {
		dlTransportMu.RUnlock()
		return tr
	}
	dlTransportMu.RUnlock()

	dlTransportMu.Lock()
	defer dlTransportMu.Unlock()
	if tr, ok := dlTransports[proxyKey]; ok {
		return tr
	}
	if len(dlTransports) >= maxCachedTransports {
		for _, old := range dlTransports {
			old.CloseIdleConnections()
		}
		dlTransports = map[string]*http.Transport{}
	}
	// Multi-connection Range download transport: HTTP/1.1 with compression disabled
	// so parallel workers open distinct TCP connections and byte offsets match exactly.
	tr := &http.Transport{
		DialContext: (&net.Dialer{
			Timeout:   15 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		TLSHandshakeTimeout:   15 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
		MaxIdleConns:          128,
		MaxIdleConnsPerHost:   64,
		IdleConnTimeout:       90 * time.Second,
		DisableCompression:    true,
		ForceAttemptHTTP2:     false,
		TLSNextProto:          map[string]func(string, *tls.Conn) http.RoundTripper{},
		ReadBufferSize:        256 * 1024,
		WriteBufferSize:       32 * 1024,
	}
	if proxyKey != "" {
		if u, err := url.Parse(proxyKey); err == nil {
			tr.Proxy = http.ProxyURL(u)
		}
	}
	if pool := loadEnvCertPool(); pool != nil {
		tr.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: pool}
	}
	dlTransports[proxyKey] = tr
	return tr
}

// NewHTTPClient creates a lightweight HTTP client sharing a pooled Transport per normalized proxy.
func NewHTTPClient(proxyStr string, timeout time.Duration) *http.Client {
	tr := sharedHTTPTransport(resolveEffectiveProxyKey(proxyStr))
	return &http.Client{Transport: tr, Timeout: timeout}
}

// NewDownloadHTTPClient creates a streaming/Range-optimized HTTP client sharing a pooled Transport per proxy.
func NewDownloadHTTPClient(proxyStr string) *http.Client {
	tr := sharedDownloadTransport(resolveEffectiveProxyKey(proxyStr))
	return &http.Client{Transport: tr}
}
