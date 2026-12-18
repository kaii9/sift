package sift

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"pandl/internal/engine"
	"pandl/internal/fsutil"
)

type QualityOption struct {
	Index           int    `json:"index"`
	Label           string `json:"label"`
	Tag             string `json:"tag"`
	Format          string `json:"format"`
	Kind            string `json:"kind"` // video | audio | gallery
	Res             int    `json:"res"`
	ResolutionKnown bool   `json:"resolutionKnown"`
	Size            int64  `json:"size"`
	SizeText        string `json:"sizeText"`
	Convert         string `json:"convert"`
	AudioCodec      string `json:"audioCodec,omitempty"`
	AudioLanguage   string `json:"audioLanguage,omitempty"`
}

type CollectionBrief struct {
	CollectionID string `json:"collectionId,omitempty"`
	Title        string `json:"title"`
	Kind         string `json:"kind"`
	Summary      string `json:"summary"`
	Count        int    `json:"count"`
	Lazy         bool   `json:"lazy"`
}

type ParsedVideo struct {
	VideoID          string            `json:"videoId"`
	URL              string            `json:"url"`
	WebpageURL       string            `json:"webpageUrl"`
	Title            string            `json:"title"`
	Platform         string            `json:"platform"`
	Duration         float64           `json:"duration"`
	Uploader         string            `json:"uploader"`
	Thumbnail        string            `json:"thumbnail"`
	ThumbKey         string            `json:"thumbKey"`
	ThumbData        string            `json:"thumbData"`
	ContentType      string            `json:"contentType"`
	Locked           string            `json:"locked"`
	IsGallery        bool              `json:"isGallery"`
	GallerySummary   string            `json:"gallerySummary"`
	GalleryCount     int               `json:"galleryCount"`
	HasDanmaku       bool              `json:"hasDanmaku"`
	HasSubs          bool              `json:"hasSubs"`
	SubCount         int               `json:"subCount"`
	CommentSupported bool              `json:"commentSupported"`
	Options          []QualityOption   `json:"options"`
	Collection       *CollectionBrief  `json:"collection"`
	Downloaded       []HistoryLookup   `json:"downloaded"`
	VKey             string            `json:"-"`
	ExtraHeaders     map[string]string `json:"-"`
	ExtraCookies     []NetscapeCookie  `json:"-"`
	BiliCID          int64             `json:"-"`
	OrigLang         string            `json:"-"`
	Sniffed          bool              `json:"-"`
	PostMeta         PostMeta          `json:"-"`
	GalleryImages    []GalleryImage    `json:"-"`
	NativeStreams    []DirectStream    `json:"-"`
	NativeBGM        *DirectStream     `json:"-"`
}

type CollectionEntry struct {
	Index     int     `json:"index"`
	ID        string  `json:"id"`
	Title     string  `json:"title"`
	URL       string  `json:"url"`
	Duration  float64 `json:"duration"`
	Uploader  string  `json:"uploader"`
	Thumbnail string  `json:"thumbnail"`
	Selected  bool    `json:"selected"`
}

type CollectionSource struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Count int    `json:"count"`
}

type ParsedCollection struct {
	CollectionID string             `json:"collectionId"`
	Title        string             `json:"title"`
	Platform     string             `json:"platform"`
	Kind         string             `json:"kind"`
	Summary      string             `json:"summary"`
	Lazy         bool               `json:"lazy"`
	ActiveSource string             `json:"activeSource"`
	Sources      []CollectionSource `json:"sources"`
	Entries      []CollectionEntry  `json:"entries"`
	// Internal metadata for switching Bilibili sources or lazy loading
	BiliMID     string       `json:"-"`
	BiliSources []biliSource `json:"-"`
	LazyURL     string       `json:"-"`
}

type MediaTask struct {
	ID              string    `json:"id"`
	NumericID       int64     `json:"numericId"`
	Engine          string    `json:"engine"`
	Title           string    `json:"title"`
	Platform        string    `json:"platform"`
	Uploader        string    `json:"uploader"`
	URL             string    `json:"url"`
	Thumbnail       string    `json:"thumbnail"`
	ThumbKey        string    `json:"thumbKey"`
	ThumbData       string    `json:"thumbData"`
	Quality         string    `json:"quality"`
	OptionLabel     string    `json:"optionLabel"`
	Kind            string    `json:"kind"`
	Status          string    `json:"status"`
	StatusText      string    `json:"statusText"`
	Stage           string    `json:"stage"`
	Progress        float64   `json:"progress"`
	Speed           float64   `json:"speed"`
	ETA             *float64  `json:"eta"`
	Downloaded      int64     `json:"downloaded"`
	Total           int64     `json:"total"`
	Filepath        string    `json:"filepath"`
	OutDir          string    `json:"outDir"`
	PackageDir      string    `json:"packageDir,omitempty"`
	HistoryID       int64     `json:"historyId,omitempty"`
	FileExists      bool      `json:"fileExists"`
	Error           string    `json:"error"`
	NeedsLogin      bool      `json:"needsLogin"`
	SaveCover       bool      `json:"saveCover"`
	SaveSubs        bool      `json:"saveSubs"`
	SaveDanmaku     bool      `json:"saveDanmaku"`
	Section         []float64 `json:"section"`
	Extras          []string  `json:"extras"`
	OwnedFiles      []string  `json:"ownedFiles,omitempty"`
	Rev             int64     `json:"rev"`
	BurnedPath      string    `json:"burnedPath"`
	ClientRequestID string    `json:"clientRequestId,omitempty"`
	SubtitleStatus  string    `json:"subtitleStatus,omitempty"`
	Warnings        []string  `json:"warnings,omitempty"`

	// Internal execution fields
	videoID        string
	vkey           string
	option         QualityOption
	precise        bool
	overwrite      bool
	cloudUpload    bool
	outputSettings mediaOutputSettings
	streamChoice   mediaStreamChoice
	nativeOutput   *nativeMediaOutput
	refreshNative  bool
	sniffed        bool
	revived        bool
	extraHeaders   map[string]string
	extraCookies   []NetscapeCookie
	biliCID        int64
	origLang       string
	postMeta       PostMeta
	galleryImages  []GalleryImage
	nativeStreams  []DirectStream
	nativeBGM      *DirectStream
	cancelFn       context.CancelFunc
	doneCh         chan struct{}
	removing       bool
	removedOutputs []string
	stopReason     string // "pause" | "cancel"
	lastEmit       time.Time
}

var statusTextMap = map[string]string{
	"queued":   "等待中",
	"running":  "下载中",
	"merging":  "处理中",
	"paused":   "已暂停",
	"done":     "已完成",
	"exists":   "已存在",
	"failed":   "失败",
	"canceled": "已取消",
}

var platformNameMap = map[string]string{
	"Youtube": "YouTube", "YoutubeTab": "YouTube", "BiliBili": "B站", "BilibiliBangumi": "B站番剧",
	"BiliBiliPlayer": "B站", "BilibiliSpaceVideo": "B站", "Twitter": "X", "TwitterBroadcast": "X",
	"TikTok": "TikTok", "Douyin": "抖音", "Kuaishou": "快手", "XiaoHongShu": "小红书",
	"Instagram": "Instagram", "Weibo": "微博", "WeiboVideo": "微博", "Vimeo": "Vimeo",
	"Facebook": "Facebook", "Reddit": "Reddit", "Twitch": "Twitch", "Generic": "网页",
}

const (
	infoCacheTTL        = 3 * time.Minute
	infoCacheMaxEntries = 64
	infoCacheMaxBytes   = 16 << 20
)

type cachedInfoJSON struct {
	raw       []byte
	proxy     string
	createdAt time.Time
}

// MediaEngine orchestrates yt-dlp parsing, quality selection, concurrent video downloads, and collections.
type MediaEngine struct {
	dataDir  string
	settings *SettingsStore
	secrets  *SecretStore
	hist     *History
	thumbs   *ThumbCache
	bili     *BilibiliService
	browser  *BrowserService
	gdrive   *GDriveService
	emit     func(event string, data any)

	mu          sync.RWMutex
	seq         atomic.Int64
	videos      map[string]*ParsedVideo
	infoCache   map[string]cachedInfoJSON
	collections map[string]*ParsedCollection
	tasks       map[int64]*MediaTask
	taskOrder   []int64
	closing     bool
	workers     sync.WaitGroup

	baseCtx      context.Context
	stopBase     context.CancelFunc
	limiter      *DynamicLimiter
	rateLimiter  *engine.RateLimiter
	parseSem     chan struct{}
	ytdlpVer     string
	ffmpegVer    string
	ffmpegFinder func() string
	ytdlpFinder  func() string
	nowFn        func() time.Time
	screenshotFn func(ctx context.Context, targetURL, destPath string, cookies []NetscapeCookie) error
	subtitleFn   func(ctx context.Context, t *MediaTask, s Settings, finalPath, ytdlp, ffDir, ckFile, effProxy string, rt JSRuntimeInfo) subtitleDownloadResult
	danmakuFn    func(ctx context.Context, pageURL string, cid int64, videoPath, proxyStr string) (string, error)
}

func (m *MediaEngine) findFFmpeg() string {
	if m.ffmpegFinder != nil {
		return m.ffmpegFinder()
	}
	return FindBinary("ffmpeg")
}

func (m *MediaEngine) findYtdlp() string {
	if m.ytdlpFinder != nil {
		return m.ytdlpFinder()
	}
	return FindBinary("yt-dlp")
}

func (m *MediaEngine) now() time.Time {
	if m.nowFn != nil {
		return m.nowFn()
	}
	return time.Now()
}

func NewMediaEngine(
	dataDir string,
	settings *SettingsStore,
	secrets *SecretStore,
	hist *History,
	thumbs *ThumbCache,
	bili *BilibiliService,
	browser *BrowserService,
	gdrive *GDriveService,
	emit func(event string, data any),
) *MediaEngine {
	ctx, cancel := context.WithCancel(context.Background())
	initLimit := 3
	initSpeedKBPS := 0
	if settings != nil {
		cur := settings.Get()
		initLimit = cur.MaxConcurrent
		initSpeedKBPS = cur.SpeedLimitKBPS
	}
	me := &MediaEngine{
		dataDir:     dataDir,
		settings:    settings,
		secrets:     secrets,
		hist:        hist,
		thumbs:      thumbs,
		bili:        bili,
		browser:     browser,
		gdrive:      gdrive,
		emit:        emit,
		videos:      map[string]*ParsedVideo{},
		infoCache:   map[string]cachedInfoJSON{},
		collections: map[string]*ParsedCollection{},
		tasks:       map[int64]*MediaTask{},
		baseCtx:     ctx,
		stopBase:    cancel,
		limiter:     NewDynamicLimiter(initLimit),
		rateLimiter: engine.NewRateLimiter(int64(max(0, initSpeedKBPS)) * 1024),
		parseSem:    make(chan struct{}, 4),
	}
	go me.detectYtdlpVersion()
	go me.detectFFmpegVersion()
	return me
}

func (m *MediaEngine) SetMaxConcurrent(n int) {
	if m.limiter != nil {
		m.limiter.SetLimit(n)
	}
}

func (m *MediaEngine) SetSpeedLimitKBPS(kbps int) {
	if kbps < 0 {
		kbps = 0
	}
	if m.rateLimiter != nil {
		m.rateLimiter.SetRate(int64(kbps) * 1024)
	}
}

func (m *MediaEngine) SpeedLimitBytesPerSec() int64 {
	if m.rateLimiter == nil {
		return 0
	}
	return m.rateLimiter.Rate()
}

func (m *MediaEngine) Shutdown() {
	m.mu.Lock()
	m.closing = true
	m.infoCache = nil
	stopBase := m.stopBase
	m.mu.Unlock()
	if stopBase != nil {
		stopBase()
	}
	m.workers.Wait()
}

// sanitizeInfoJSON strips any plaintext cookies or Cookie headers from raw yt-dlp info JSON
// so cached metadata never persists sensitive session credentials in memory or temp files.
func sanitizeInfoJSON(raw []byte) ([]byte, bool) {
	if len(raw) == 0 || len(raw) > infoCacheMaxBytes {
		return nil, false
	}
	var root any
	if err := json.Unmarshal(raw, &root); err != nil {
		return nil, false
	}
	if _, ok := root.(map[string]any); !ok {
		return nil, false
	}
	stripCookiesFromJSONValue(root)
	clean, err := json.Marshal(root)
	if err != nil || len(clean) == 0 || len(clean) > infoCacheMaxBytes {
		return nil, false
	}
	return clean, true
}

func stripCookiesFromJSONValue(v any) {
	switch node := v.(type) {
	case map[string]any:
		for k, val := range node {
			kl := strings.ToLower(strings.TrimSpace(k))
			if kl == "cookie" || kl == "cookies" || kl == "set-cookie" {
				delete(node, k)
				continue
			}
			stripCookiesFromJSONValue(val)
		}
	case []any:
		for _, elem := range node {
			stripCookiesFromJSONValue(elem)
		}
	}
}

func (m *MediaEngine) pruneInfoCacheLocked(now time.Time) {
	for id, entry := range m.infoCache {
		if now.Sub(entry.createdAt) >= infoCacheTTL {
			delete(m.infoCache, id)
		}
	}
}

func (m *MediaEngine) storeInfoJSON(videoID, effProxy string, raw []byte) {
	if videoID == "" {
		return
	}
	clean, ok := sanitizeInfoJSON(raw)
	if !ok {
		return
	}
	now := m.now()
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closing {
		return
	}
	if m.infoCache == nil {
		m.infoCache = map[string]cachedInfoJSON{}
	}
	m.pruneInfoCacheLocked(now)
	if len(m.infoCache) >= infoCacheMaxEntries {
		var oldestID string
		var oldestTime time.Time
		for id, entry := range m.infoCache {
			if oldestID == "" || entry.createdAt.Before(oldestTime) {
				oldestID = id
				oldestTime = entry.createdAt
			}
		}
		if oldestID != "" {
			delete(m.infoCache, oldestID)
		}
	}
	m.infoCache[videoID] = cachedInfoJSON{
		raw:       clean,
		proxy:     effProxy,
		createdAt: now,
	}
}

func (m *MediaEngine) getInfoJSON(videoID, effProxy string) ([]byte, bool) {
	if videoID == "" {
		return nil, false
	}
	now := m.now()
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.infoCache) == 0 {
		return nil, false
	}
	m.pruneInfoCacheLocked(now)
	entry, ok := m.infoCache[videoID]
	if !ok || now.Sub(entry.createdAt) >= infoCacheTTL {
		delete(m.infoCache, videoID)
		return nil, false
	}
	if entry.proxy != effProxy || len(entry.raw) == 0 {
		return nil, false
	}
	return entry.raw, true
}

func (m *MediaEngine) invalidateInfoJSON(videoID string) {
	if videoID == "" {
		return
	}
	m.mu.Lock()
	delete(m.infoCache, videoID)
	m.mu.Unlock()
}

func writeInfoJSONTemp(raw []byte) (string, func(), error) {
	f, err := os.CreateTemp("", "sift-info-*.json")
	if err != nil {
		return "", func() {}, err
	}
	path := f.Name()
	_ = f.Chmod(0o600)
	if _, err := f.Write(raw); err != nil {
		_ = f.Close()
		_ = os.Remove(path)
		return "", func() {}, err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(path)
		return "", func() {}, err
	}
	return path, func() { _ = os.Remove(path) }, nil
}

func (m *MediaEngine) detectYtdlpVersion() {
	bin := FindBinary("yt-dlp")
	if bin == "" {
		return
	}
	ctx, cancel := context.WithTimeout(m.baseCtx, 25*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, bin, "--version").Output()
	if err == nil {
		m.mu.Lock()
		m.ytdlpVer = strings.TrimSpace(string(out))
		m.mu.Unlock()
	}
}

func (m *MediaEngine) detectFFmpegVersion() {
	ff := FindBinary("ffmpeg")
	if ff == "" {
		return
	}
	if v := DetectFFmpegVersion(m.baseCtx, ff); v != "" {
		m.mu.Lock()
		m.ffmpegVer = v
		m.mu.Unlock()
	}
}

func (m *MediaEngine) FFmpegVersion() string {
	m.mu.RLock()
	v := m.ffmpegVer
	m.mu.RUnlock()
	if v != "" {
		return v
	}
	m.detectFFmpegVersion()
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.ffmpegVer
}

func (m *MediaEngine) FFmpegVersionCached() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.ffmpegVer
}

func (m *MediaEngine) YtdlpVersion() string {
	m.mu.RLock()
	v := m.ytdlpVer
	m.mu.RUnlock()
	if v != "" {
		return v
	}
	m.detectYtdlpVersion()
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.ytdlpVer
}

type ParseExtra struct {
	Headers map[string]string `json:"headers,omitempty"`
	Cookies []NetscapeCookie  `json:"cookies,omitempty"`
	Title   string            `json:"title,omitempty"`
	Page    string            `json:"page,omitempty"`
}

// ParseOptions configures parse execution, including side-effect-free preview and event isolation.
type ParseOptions struct {
	Probe         bool
	Extra         *ParseExtra
	ReadOnly      bool
	IsolateEvents bool
}

func parseEventPayload(jobID, rawURL string, opts ParseOptions, fields map[string]any) map[string]any {
	out := make(map[string]any, len(fields)+4)
	out["jobId"] = jobID
	out["url"] = rawURL
	if opts.ReadOnly {
		out["readOnly"] = true
	}
	if opts.IsolateEvents || opts.ReadOnly {
		out["isolated"] = true
	}
	for k, v := range fields {
		out[k] = v
	}
	return out
}

func (m *MediaEngine) SubmitParse(urls []string, probe bool, extra *ParseExtra) (string, []string) {
	return m.SubmitParseWithOptions(urls, ParseOptions{
		Probe: probe,
		Extra: extra,
	})
}

func (m *MediaEngine) SubmitParseWithOptions(urls []string, opts ParseOptions) (string, []string) {
	jobID := fmt.Sprintf("job-%d", m.seq.Add(1))
	clean := make([]string, 0, len(urls))
	for _, u := range urls {
		u = strings.TrimSpace(u)
		if u != "" {
			clean = append(clean, u)
		}
	}
	for _, target := range clean {
		u := target
		go func() {
			select {
			case m.parseSem <- struct{}{}:
				defer func() { <-m.parseSem }()
			case <-m.baseCtx.Done():
				return
			}
			m.parseOne(jobID, u, opts)
		}()
	}
	return jobID, clean
}

func (m *MediaEngine) parseOne(jobID, rawURL string, opts ParseOptions) {
	extra := opts.Extra
	s := m.settings.Get()

	// 1. Check native Bilibili UP / Favorites / Series list first
	if extra == nil && m.bili != nil && m.bili.IsListURL(rawURL) {
		m.emit("parseStatus", parseEventPayload(jobID, rawURL, opts, map[string]any{"text": "正在读取 B站 列表…"}))
		col, err := m.bili.FetchListCollection(m.baseCtx, rawURL, s.Proxy)
		if err != nil {
			m.emit("parseError", parseEventPayload(jobID, rawURL, opts, map[string]any{
				"message": "读取 B站 列表失败：" + err.Error(), "raw": err.Error(),
				"needsLogin": strings.Contains(err.Error(), "登录"), "looksOutdated": false, "sniffable": false,
			}))
			return
		}
		colID := fmt.Sprintf("col-%d", m.seq.Add(1))
		col.CollectionID = colID
		if !opts.ReadOnly {
			m.mu.Lock()
			m.collections[colID] = col
			m.mu.Unlock()
		}
		m.emit("parseCollection", parseEventPayload(jobID, rawURL, opts, map[string]any{"collection": col}))
		return
	}

	// 2. Native pure-Go pre-extractors (Douyin, Kuaishou, XiaoHongShu, TikTok Photo Mode)
	var extraCookies []NetscapeCookie
	if extra != nil {
		extraCookies = extra.Cookies
	}
	allCookies := LoadAllCookies(m.secrets, m.dataDir, extraCookies)
	var preNativeErr error
	if extra == nil {
		nctx, ncancel := context.WithTimeout(m.baseCtx, 35*time.Second)
		nres, nerr := TryNativeExtractBeforeYtdlp(nctx, rawURL, s.Proxy, allCookies)
		ncancel()
		if nerr == nil && nres != nil {
			v := m.buildParsedVideoFromNative(rawURL, nres, extra)
			m.publishParsedVideo(jobID, rawURL, v, s.Proxy, opts)
			return
		}
		if nerr != nil {
			preNativeErr = nerr
			// Kuaishou is not supported by yt-dlp at all: report clear error immediately
			if reKuaishouURL.MatchString(rawURL) {
				m.emit("parseError", parseEventPayload(jobID, rawURL, opts, map[string]any{
					"message": nerr.Error(), "raw": Redact(nerr.Error()),
					"needsLogin":    strings.Contains(nerr.Error(), "登录") || strings.Contains(nerr.Error(), "验证"),
					"looksOutdated": false, "sniffable": true,
				}))
				return
			}
		}
	}

	ytdlp := m.findYtdlp()
	if ytdlp == "" {
		// Still attempt post-yt-dlp native fallback for social posts
		if extra == nil {
			fctx, fcancel := context.WithTimeout(m.baseCtx, 25*time.Second)
			fres, ferr := TryNativeExtractFallback(fctx, rawURL, s.Proxy, allCookies)
			fcancel()
			if ferr == nil && fres != nil {
				v := m.buildParsedVideoFromNative(rawURL, fres, extra)
				m.publishParsedVideo(jobID, rawURL, v, s.Proxy, opts)
				return
			}
		}
		m.emit("parseError", parseEventPayload(jobID, rawURL, opts, map[string]any{
			"message": "未找到 yt-dlp 解析工具（请确认打包完整或已安装 yt-dlp）",
			"raw":     "yt-dlp not found", "needsLogin": false, "looksOutdated": false, "sniffable": false,
		}))
		return
	}

	ckFile, cleanupCk := WriteMergedCookieTemp(m.secrets, m.dataDir, extraCookies)
	defer cleanupCk()

	args := []string{
		"--dump-single-json",
		"--flat-playlist",
		"--no-warnings",
		"--ignore-no-formats-error",
		"--socket-timeout", "20",
	}
	effProxy := firstNonEmpty(s.Proxy, SystemProxy())
	if effProxy != "" {
		args = append(args, "--proxy", effProxy)
	}
	if ckFile != "" {
		args = append(args, "--cookies", ckFile)
	} else if s.CookieMode == "file" && s.CookieFile != "" {
		args = append(args, "--cookies", s.CookieFile)
	} else if s.CookieMode == "browser" && s.CookieBrowser != "" {
		args = append(args, "--cookies-from-browser", s.CookieBrowser)
	}
	ffDir := ""
	if ff := FindBinary("ffmpeg"); ff != "" {
		ffDir = filepath.Dir(ff)
		args = append(args, "--ffmpeg-location", ffDir)
	}
	if rt := FindJSRuntime(); rt.Flag != "" {
		args = append(args, "--no-js-runtimes", "--js-runtimes", rt.Flag)
	}
	if extra != nil {
		for k, v := range extra.Headers {
			if k != "" && v != "" && !strings.EqualFold(k, "cookie") {
				args = append(args, "--add-header", k+":"+v)
			}
		}
	}
	args = append(args, rawURL)

	ctx, cancel := context.WithTimeout(m.baseCtx, 75*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, ytdlp, args...)
	cmd.Env = buildToolEnv(ffDir, effProxy)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	trimmedOut := bytes.TrimSpace(stdout.Bytes())
	handleFallbackOrError := func(rawErr string) {
		if extra == nil {
			fctx, fcancel := context.WithTimeout(m.baseCtx, 25*time.Second)
			fres, ferr := TryNativeExtractFallback(fctx, rawURL, s.Proxy, allCookies)
			fcancel()
			if ferr == nil && fres != nil {
				v := m.buildParsedVideoFromNative(rawURL, fres, extra)
				m.publishParsedVideo(jobID, rawURL, v, s.Proxy, opts)
				return
			}
			// Check whether an extensionless HTTP link actually serves a direct downloadable file
			if okDirect, fname, fsize := ProbeDirectHTTPFile(m.baseCtx, rawURL, s.Proxy); okDirect {
				m.emit("directFileDetected", parseEventPayload(jobID, rawURL, opts, map[string]any{
					"fileName": fname,
					"size":     fsize,
				}))
				return
			}
		}
		if preNativeErr != nil {
			m.emit("parseError", parseEventPayload(jobID, rawURL, opts, map[string]any{
				"message": preNativeErr.Error(), "raw": Redact(preNativeErr.Error()),
				"needsLogin":    strings.Contains(preNativeErr.Error(), "登录") || strings.Contains(preNativeErr.Error(), "cookie"),
				"looksOutdated": false, "sniffable": true,
			}))
			return
		}
		msg, needsLogin, looksOutdated, sniffable := classifyYtdlpError(rawErr, rawURL, extra != nil)
		m.emit("parseError", parseEventPayload(jobID, rawURL, opts, map[string]any{
			"message": msg, "raw": Redact(rawErr),
			"needsLogin": needsLogin, "looksOutdated": looksOutdated, "sniffable": sniffable,
		}))
	}

	if err != nil && (len(trimmedOut) == 0 || bytes.Equal(trimmedOut, []byte("null"))) {
		rawErr := strings.TrimSpace(stderr.String())
		if rawErr == "" {
			rawErr = err.Error()
		}
		handleFallbackOrError(rawErr)
		return
	}

	var info ytdlpInfo
	if jerr := json.Unmarshal(trimmedOut, &info); jerr != nil {
		handleFallbackOrError("解析输出格式异常：" + jerr.Error())
		return
	}
	if info.ID == "" && info.Title == "" && len(info.Formats) == 0 && len(info.Entries) == 0 {
		rawErr := strings.TrimSpace(stderr.String())
		if rawErr == "" && err != nil {
			rawErr = err.Error()
		}
		if rawErr == "" {
			rawErr = "未提取到有效媒体信息"
		}
		handleFallbackOrError(rawErr)
		return
	}

	// Playlist / Multi-entry result
	if info.Type == "playlist" && len(info.Entries) > 0 {
		var refs []CollectionEntry
		for idx, e := range info.Entries {
			eu := firstNonEmpty(e.WebpageURL, e.URL)
			if eu == "" {
				continue
			}
			refs = append(refs, CollectionEntry{
				Index:     idx,
				ID:        firstNonEmpty(e.ID, strconv.Itoa(idx)),
				Title:     firstNonEmpty(e.Title, eu),
				URL:       eu,
				Duration:  e.Duration,
				Uploader:  firstNonEmpty(e.Uploader, e.Channel),
				Thumbnail: e.Thumbnail,
			})
		}
		if len(refs) == 0 {
			m.emit("parseError", parseEventPayload(jobID, rawURL, opts, map[string]any{
				"message": "播放列表为空", "raw": "",
				"needsLogin": false, "looksOutdated": false, "sniffable": false,
			}))
			return
		}
		colID := fmt.Sprintf("col-%d", m.seq.Add(1))
		plat := mapPlatformName(info.ExtractorKey, info.Extractor)
		col := &ParsedCollection{
			CollectionID: colID,
			Title:        firstNonEmpty(info.Title, "播放列表"),
			Platform:     plat,
			Kind:         "播放列表",
			Summary:      fmt.Sprintf("共 %d 项", len(refs)),
			Entries:      refs,
		}
		if !opts.ReadOnly {
			m.mu.Lock()
			m.collections[colID] = col
			m.mu.Unlock()
		}
		m.emit("parseCollection", parseEventPayload(jobID, rawURL, opts, map[string]any{"collection": col}))
		return
	}

	video := m.buildParsedVideo(rawURL, &info, s, extra)
	if !opts.ReadOnly {
		m.storeInfoJSON(video.VideoID, effProxy, trimmedOut)
	}
	m.publishParsedVideo(jobID, rawURL, video, s.Proxy, opts)
}

func (m *MediaEngine) publishParsedVideo(jobID, rawURL string, video *ParsedVideo, proxy string, opts ParseOptions) {
	if !opts.ReadOnly {
		m.mu.Lock()
		m.videos[video.VideoID] = video
		m.mu.Unlock()

		optTag := ""
		if len(video.Options) > 0 {
			optTag = video.Options[0].Tag
		}
		_, _ = m.hist.AddParse(
			"video", video.VKey, video.Title, video.Platform, video.Uploader, video.WebpageURL,
			optTag, video.GalleryCount, 0, video.Thumbnail, video.ContentType,
		)
	}

	m.emit("parseResult", parseEventPayload(jobID, rawURL, opts, map[string]any{"video": video}))

	// Async background thumbnail fetch & cache push (skipped for read-only previews)
	if !opts.ReadOnly && video.Thumbnail != "" && video.ThumbData == "" {
		go func(v *ParsedVideo, p string) {
			res := m.thumbs.Fetch(m.baseCtx, v.Thumbnail, v.WebpageURL, v.ThumbKey, "", p)
			if res.DataURI != "" {
				m.mu.Lock()
				v.ThumbData = res.DataURI
				m.mu.Unlock()
				m.emit("thumbReady", map[string]any{
					"thumbKey": res.ThumbKey,
					"url":      res.ThumbURL,
					"dataUri":  res.DataURI,
				})
			}
		}(video, proxy)
	}
}

func (m *MediaEngine) buildParsedVideoFromNative(rawURL string, res *NativeExtractResult, extra *ParseExtra) *ParsedVideo {
	vidID := fmt.Sprintf("vid-%d", m.seq.Add(1))
	pageURL := firstNonEmpty(res.Post.WebpageURL, rawURL)
	title := firstNonEmpty(res.Post.Title, rawURL)
	thumb := res.Thumbnail
	tKey := ThumbKey(firstNonEmpty(thumb, pageURL))
	tData := m.thumbs.ReadCached(tKey)

	var opts []QualityOption
	ctype := "video"
	summary := ""
	if res.IsGallery {
		ctype = "gallery"
		opts = buildGalleryOptions(res)
		summary = gallerySummaryText(res.Images)
	} else {
		opts = buildNativeVideoOptions(res)
	}
	var extraCookies []NetscapeCookie
	if extra != nil {
		extraCookies = extra.Cookies
	}
	return &ParsedVideo{
		VideoID:          vidID,
		URL:              rawURL,
		WebpageURL:       pageURL,
		Title:            title,
		Platform:         res.Platform,
		Duration:         res.Duration,
		Uploader:         res.Post.Author,
		Thumbnail:        thumb,
		ThumbKey:         tKey,
		ThumbData:        tData,
		ContentType:      ctype,
		IsGallery:        res.IsGallery,
		GallerySummary:   summary,
		GalleryCount:     len(res.Images),
		CommentSupported: IsCommentSupported(pageURL),
		Options:          opts,
		Downloaded:       m.hist.Lookup(res.VKey),
		VKey:             res.VKey,
		ExtraHeaders:     res.ExtraHeaders,
		ExtraCookies:     extraCookies,
		PostMeta:         res.Post,
		GalleryImages:    res.Images,
		NativeStreams:    res.Streams,
		NativeBGM:        res.BGM,
	}
}

type ytdlpFormat struct {
	FormatID      string  `json:"format_id"`
	Ext           string  `json:"ext"`
	VCodec        string  `json:"vcodec"`
	ACodec        string  `json:"acodec"`
	Language      string  `json:"language"`
	AudioChannels int     `json:"audio_channels"`
	Width         int     `json:"width"`
	Height        int     `json:"height"`
	FPS           float64 `json:"fps"`
	TBR           float64 `json:"tbr"`
	VBR           float64 `json:"vbr"`
	ABR           float64 `json:"abr"`
	Filesize      int64   `json:"filesize"`
	FilesizeAp    int64   `json:"filesize_approx"`
	DynamicRng    string  `json:"dynamic_range"`
	FormatNote    string  `json:"format_note"`
}

type ytdlpInfo struct {
	Type              string                 `json:"_type"`
	ID                string                 `json:"id"`
	Title             string                 `json:"title"`
	Extractor         string                 `json:"extractor"`
	ExtractorKey      string                 `json:"extractor_key"`
	WebpageURL        string                 `json:"webpage_url"`
	URL               string                 `json:"url"`
	Duration          float64                `json:"duration"`
	Uploader          string                 `json:"uploader"`
	Channel           string                 `json:"channel"`
	Thumbnail         string                 `json:"thumbnail"`
	Thumbnails        []struct{ URL string } `json:"thumbnails"`
	Formats           []ytdlpFormat          `json:"formats"`
	Subtitles         map[string]any         `json:"subtitles"`
	AutomaticCaptions map[string]any         `json:"automatic_captions"`
	Language          string                 `json:"language"`
	Entries           []ytdlpInfo            `json:"entries"`
	CID               int64                  `json:"cid"`
}

func mapPlatformName(key, ext string) string {
	if v, ok := platformNameMap[key]; ok {
		return v
	}
	if v, ok := platformNameMap[ext]; ok {
		return v
	}
	return firstNonEmpty(key, ext, "网页")
}

func (m *MediaEngine) buildParsedVideo(rawURL string, info *ytdlpInfo, s Settings, extra *ParseExtra) *ParsedVideo {
	vidID := fmt.Sprintf("vid-%d", m.seq.Add(1))
	pageURL := firstNonEmpty(info.WebpageURL, rawURL)
	title := firstNonEmpty(info.Title, info.ID, rawURL)
	if extra != nil && extra.Title != "" {
		title = extra.Title
	}
	if extra != nil && extra.Page != "" {
		pageURL = extra.Page
	}
	thumb := info.Thumbnail
	if thumb == "" {
		for i := len(info.Thumbnails) - 1; i >= 0; i-- {
			if info.Thumbnails[i].URL != "" {
				thumb = info.Thumbnails[i].URL
				break
			}
		}
	}
	if strings.HasPrefix(thumb, "//") {
		thumb = "https:" + thumb
	}
	plat := mapPlatformName(info.ExtractorKey, info.Extractor)
	vkey := fmt.Sprintf("%s:%s", firstNonEmpty(info.ExtractorKey, info.Extractor, "web"), firstNonEmpty(info.ID, pageURL))
	tKey := ThumbKey(firstNonEmpty(thumb, pageURL))
	tData := m.thumbs.ReadCached(tKey)

	subCount := 0
	for k := range info.Subtitles {
		kl := strings.ToLower(strings.TrimSpace(k))
		if kl == "danmaku" || kl == "live_chat" {
			continue
		}
		subCount++
	}
	if subCount == 0 && len(info.AutomaticCaptions) > 0 {
		for k := range info.AutomaticCaptions {
			if strings.HasPrefix(k, "zh") || strings.HasPrefix(k, "en") || strings.HasPrefix(k, "ai-") {
				subCount++
			}
		}
	}
	hasDanmaku := plat == "B站" || plat == "B站番剧"
	opts := buildQualityOptions(info, s.CodecPreference, s.ShowHDR)
	var extraHeaders map[string]string
	var extraCookies []NetscapeCookie
	if extra != nil {
		extraHeaders = extra.Headers
		extraCookies = extra.Cookies
	}

	return &ParsedVideo{
		VideoID:          vidID,
		URL:              rawURL,
		WebpageURL:       pageURL,
		Title:            title,
		Platform:         plat,
		Duration:         info.Duration,
		Uploader:         firstNonEmpty(info.Uploader, info.Channel),
		Thumbnail:        thumb,
		ThumbKey:         tKey,
		ThumbData:        tData,
		ContentType:      "video",
		HasDanmaku:       hasDanmaku,
		HasSubs:          subCount > 0,
		SubCount:         subCount,
		CommentSupported: IsCommentSupported(pageURL),
		Options:          opts,
		Downloaded:       m.hist.Lookup(vkey),
		VKey:             vkey,
		ExtraHeaders:     extraHeaders,
		ExtraCookies:     extraCookies,
		BiliCID:          info.CID,
		OrigLang:         strings.TrimSpace(info.Language),
		Sniffed:          extra != nil,
	}
}

func formatSizeBytes(f ytdlpFormat, dur float64) int64 {
	if f.Filesize > 0 {
		return f.Filesize
	}
	if f.FilesizeAp > 0 {
		return f.FilesizeAp
	}
	br := f.TBR
	if br <= 0 {
		br = f.VBR + f.ABR
	}
	if br > 0 && dur > 0 {
		return int64(br * 1000 / 8 * dur)
	}
	return 0
}

func fmtBytes(n int64) string {
	if n <= 0 {
		return ""
	}
	units := []string{"B", "KB", "MB", "GB", "TB"}
	v := float64(n)
	i := 0
	for v >= 1024 && i < len(units)-1 {
		v /= 1024
		i++
	}
	if i == 0 {
		return fmt.Sprintf("%.0f B", v)
	}
	if v < 100 {
		return fmt.Sprintf("%.1f %s", v, units[i])
	}
	return fmt.Sprintf("%.0f %s", v, units[i])
}

func codecFamily(vc string) string {
	c := strings.ToLower(vc)
	switch {
	case strings.HasPrefix(c, "avc"), strings.Contains(c, "h264"):
		return "H.264"
	case strings.HasPrefix(c, "hev"), strings.HasPrefix(c, "hvc"), strings.Contains(c, "265"):
		return "HEVC"
	case strings.HasPrefix(c, "av01"), strings.Contains(c, "av1"):
		return "AV1"
	case strings.HasPrefix(c, "vp9"), strings.HasPrefix(c, "vp09"):
		return "VP9"
	default:
		return ""
	}
}

func resLabel(h int) string {
	switch {
	case h >= 4300:
		return "8K"
	case h >= 2100:
		return "4K"
	case h >= 1400:
		return "2K"
	case h >= 1000:
		return "1080P"
	case h >= 700:
		return "720P"
	case h >= 460:
		return "480P"
	case h > 0:
		return fmt.Sprintf("%dP", h)
	default:
		return "默认画质"
	}
}

func audioCodecName(codec string) string {
	switch c := strings.ToLower(codec); {
	case strings.HasPrefix(c, "mp4a.40."), c == "aac":
		return "AAC"
	case c == "opus":
		return "Opus"
	default:
		return strings.ToUpper(codec)
	}
}

// Keep the original best track first for video merging and MP3 extraction.
// For each language, codec and channel count, offer the highest bitrate.
func audioTracks(formats []ytdlpFormat) []ytdlpFormat {
	var tracks []ytdlpFormat
	for _, f := range formats {
		if f.FormatID != "" && (f.VCodec == "" || f.VCodec == "none") && f.ACodec != "" && f.ACodec != "none" {
			tracks = append(tracks, f)
		}
	}
	sort.SliceStable(tracks, func(i, j int) bool {
		if tracks[i].ABR == tracks[j].ABR {
			return tracks[i].TBR > tracks[j].TBR
		}
		return tracks[i].ABR > tracks[j].ABR
	})
	type key struct {
		language, codec string
		channels        int
	}
	seen := map[key]bool{}
	unique := tracks[:0]
	for _, f := range tracks {
		k := key{f.Language, audioCodecName(f.ACodec), f.AudioChannels}
		if !seen[k] {
			unique = append(unique, f)
			seen[k] = true
		}
	}
	return unique
}

func buildQualityOptions(info *ytdlpInfo, codecPref string, showHDR bool) []QualityOption {
	tracks := audioTracks(info.Formats)
	var bestAudio *ytdlpFormat
	if len(tracks) > 0 {
		bestAudio = &tracks[0]
	}
	audioSize := int64(0)
	if bestAudio != nil {
		audioSize = formatSizeBytes(*bestAudio, info.Duration)
	}

	type bucketKey struct {
		res int
		hdr bool
	}
	bestByBucket := map[bucketKey]ytdlpFormat{}

	codecScore := func(f ytdlpFormat) float64 {
		fam := codecFamily(f.VCodec)
		score := f.TBR
		if score <= 0 {
			score = f.VBR
		}
		switch codecPref {
		case "compat":
			if fam == "H.264" {
				score += 1e6
			} else if fam == "HEVC" {
				score += 5e5
			}
		case "quality":
			if fam == "AV1" {
				score += 1e6
			} else if fam == "VP9" || fam == "HEVC" {
				score += 5e5
			}
		}
		if f.FPS >= 50 {
			score += 2e4
		}
		return score
	}

	for _, f := range info.Formats {
		if f.VCodec == "none" && f.Height == 0 {
			continue
		}
		shortSide := f.Height
		if f.Width > 0 && f.Height > 0 && f.Width < f.Height {
			shortSide = f.Width
		}
		if shortSide <= 0 {
			continue
		}
		isHDR := f.DynamicRng != "" && strings.ToUpper(f.DynamicRng) != "SDR"
		if isHDR && !showHDR {
			continue
		}
		// Normalize bucket resolution
		bRes := shortSide
		switch {
		case shortSide >= 4200:
			bRes = 4320
		case shortSide >= 2000:
			bRes = 2160
		case shortSide >= 1380:
			bRes = 1440
		case shortSide >= 1000:
			bRes = 1080
		case shortSide >= 680:
			bRes = 720
		case shortSide >= 460:
			bRes = 480
		case shortSide >= 340:
			bRes = 360
		}
		bk := bucketKey{res: bRes, hdr: isHDR}
		if prev, exists := bestByBucket[bk]; !exists || codecScore(f) > codecScore(prev) {
			bestByBucket[bk] = f
		}
	}

	type kv struct {
		k bucketKey
		f ytdlpFormat
	}
	var buckets []kv
	for k, f := range bestByBucket {
		buckets = append(buckets, kv{k, f})
	}
	sort.Slice(buckets, func(i, j int) bool {
		if buckets[i].k.res != buckets[j].k.res {
			return buckets[i].k.res > buckets[j].k.res
		}
		return buckets[i].k.hdr && !buckets[j].k.hdr
	})

	var opts []QualityOption
	for _, b := range buckets {
		f := b.f
		fmtSpec := f.FormatID
		totalSz := formatSizeBytes(f, info.Duration)
		if (f.ACodec == "" || f.ACodec == "none") && bestAudio != nil {
			fmtSpec = f.FormatID + "+" + bestAudio.FormatID
			totalSz += audioSize
		}
		tag := resLabel(b.k.res)
		if f.FPS >= 55 {
			tag += fmt.Sprintf("%.0f", math.Round(f.FPS))
		}
		if b.k.hdr {
			tag += " HDR"
		}
		parts := []string{tag}
		if fam := codecFamily(f.VCodec); fam != "" {
			parts = append(parts, fam)
		}
		szTxt := fmtBytes(totalSz)
		if szTxt != "" {
			parts = append(parts, szTxt)
		}
		opts = append(opts, QualityOption{
			Index:           len(opts),
			Label:           strings.Join(parts, " · "),
			Tag:             tag,
			Format:          fmtSpec,
			Kind:            "video",
			Res:             b.k.res,
			ResolutionKnown: b.k.res > 0,
			Size:            totalSz,
			SizeText:        szTxt,
		})
	}

	if len(opts) == 0 {
		opts = append(opts, QualityOption{
			Index:           0,
			Label:           "最佳画质（自动合并）",
			Tag:             "最佳画质",
			Format:          "bestvideo+bestaudio/best",
			Kind:            "video",
			Res:             0,
			ResolutionKnown: false,
		})
	}

	// Keep the legacy best-audio and MP3 indices stable. Extra tracks follow.
	for i, track := range tracks {
		codec := audioCodecName(track.ACodec)
		size := formatSizeBytes(track, info.Duration)
		sizeText := fmtBytes(size)
		parts := []string{"仅音频", codec}
		if track.Language != "" {
			parts = append(parts, track.Language)
		}
		if track.AudioChannels > 0 {
			parts = append(parts, fmt.Sprintf("%dch", track.AudioChannels))
		}
		if track.ABR > 0 {
			parts = append(parts, fmt.Sprintf("%.0f kbps", track.ABR))
		}
		if sizeText != "" {
			parts = append(parts, sizeText)
		}
		tag := "仅音频"
		if i > 0 {
			tag = fmt.Sprintf("音频 %s %d", codec, i+1)
		}
		opts = append(opts, QualityOption{
			Index: len(opts), Label: strings.Join(parts, " · "), Tag: tag, Format: track.FormatID,
			Kind: "audio", Size: size, SizeText: sizeText, AudioCodec: codec, AudioLanguage: track.Language,
		})
		if i == 0 {
			opts = append(opts, QualityOption{
				Index: len(opts), Label: "仅音频 · MP3", Tag: "MP3", Format: track.FormatID,
				Kind: "audio", Size: size, Convert: "mp3", AudioLanguage: track.Language,
			})
		}
	}
	return opts
}

var (
	reLoginErr    = regexp.MustCompile(`(?i)log ?in|logged|sign in|cookies|authentication|premium member|会员|not a bot|private video|age.?restrict|members.only`)
	reOutdatedErr = regexp.MustCompile(`(?i)unable to extract|requested format is not available|signature extraction failed`)
)

func classifyYtdlpError(raw, rawURL string, isExtra bool) (msg string, needsLogin, looksOutdated, sniffable bool) {
	needsLogin = reLoginErr.MatchString(raw)
	looksOutdated = reOutdatedErr.MatchString(raw)
	switch {
	case strings.Contains(raw, "Unsupported URL"):
		msg = "暂不支持直接解析此网站，可尝试使用「网页嗅探」捕获视频流"
		sniffable = !isExtra && strings.HasPrefix(rawURL, "http")
	case strings.Contains(strings.ToLower(raw), "not a bot"):
		msg = "YouTube 暂时拦截了当前节点，建议切换代理或在「账号中心」登录 YouTube"
		needsLogin = true
	case needsLogin:
		msg = "该内容需要登录后访问（点击「去登录」或在账号中心完成登录）"
	case strings.Contains(raw, "HTTP Error 403") || strings.Contains(raw, "Forbidden"):
		msg = "服务器拒绝访问 (403)：可稍后重试或在账号中心登录该网站"
		needsLogin = true
	case strings.Contains(raw, "HTTP Error 404"):
		msg = "资源不存在或已被删除 (404)"
	case strings.Contains(raw, "HTTP Error 429"):
		msg = "请求过于频繁 (429)，请稍后再试"
	case containsAny(strings.ToLower(raw), "timed out", "timeout", "connection", "proxyerror", "ssl"):
		msg = "网络连接失败：请检查网络或代理设置"
	case looksOutdated:
		msg = "该网站页面可能已改版，可稍后升级 Sift 或尝试网页嗅探"
		sniffable = !isExtra && strings.HasPrefix(rawURL, "http")
	default:
		clean := strings.TrimSpace(strings.TrimPrefix(raw, "ERROR:"))
		if len(clean) > 140 {
			clean = clean[:140] + "…"
		}
		if clean == "" {
			clean = "解析失败"
		}
		msg = clean
	}
	return
}

// ---------------------------------------------------------------- Download Queue

type DownloadRequest struct {
	VideoID         string    `json:"videoId"`
	OptionIndex     int       `json:"optionIndex"`
	OutDir          string    `json:"outDir"`
	SaveCover       *bool     `json:"saveCover"`
	SaveSubs        *bool     `json:"saveSubs"`
	SaveDanmaku     *bool     `json:"saveDanmaku"`
	Overwrite       bool      `json:"overwrite"`
	Section         []float64 `json:"section"`
	Precise         bool      `json:"precise"`
	CloudUpload     *bool     `json:"cloudUpload"`
	ClientRequestID string    `json:"clientRequestId,omitempty"`
}

func (m *MediaEngine) findTaskByClientRequestIDLocked(reqID string) *MediaTask {
	if reqID == "" {
		return nil
	}
	for _, id := range m.taskOrder {
		if t := m.tasks[id]; t != nil && t.ClientRequestID == reqID {
			return t
		}
	}
	return nil
}

func (m *MediaEngine) AddDownload(req DownloadRequest) (*MediaTask, error) {
	clientReqID := strings.TrimSpace(req.ClientRequestID)
	if len(clientReqID) > 128 {
		return nil, errors.New("clientRequestId 长度不能超过 128 字符")
	}

	m.mu.RLock()
	if clientReqID != "" {
		if existing := m.findTaskByClientRequestIDLocked(clientReqID); existing != nil {
			cp := snapshotTaskLocked(existing)
			m.mu.RUnlock()
			return &cp, nil
		}
	}
	parsed := m.videos[req.VideoID]
	if parsed == nil {
		m.mu.RUnlock()
		return nil, errors.New("解析结果已失效，请重新解析链接")
	}
	video := *parsed
	m.mu.RUnlock()
	if req.OptionIndex < 0 || req.OptionIndex >= len(video.Options) {
		return nil, errors.New("所选清晰度无效")
	}
	opt := video.Options[req.OptionIndex]
	var section []float64
	if len(req.Section) > 0 {
		if len(req.Section) != 2 ||
			math.IsNaN(req.Section[0]) || math.IsNaN(req.Section[1]) ||
			math.IsInf(req.Section[0], 0) || math.IsInf(req.Section[1], 0) ||
			req.Section[0] < 0 || req.Section[1] <= req.Section[0] {
			return nil, errors.New("无效的截取时间区间")
		}
		if opt.Kind == "gallery" || strings.HasPrefix(opt.Format, "gallery") {
			return nil, errors.New("图文帖子不支持时间片段截取")
		}
		if video.Duration > 0 && req.Section[0] >= video.Duration {
			return nil, fmt.Errorf("截取起点 %.1fs 超出视频总时长 %.1fs", req.Section[0], video.Duration)
		}
		section = []float64{req.Section[0], req.Section[1]}
	}

	s := m.settings.Get()
	outDir := strings.TrimSpace(req.OutDir)
	if outDir == "" {
		outDir = s.DownloadDir
	}
	if s.Subfolder == "platform" && video.Platform != "" {
		outDir = filepath.Join(outDir, fsutil.SanitizeName(video.Platform))
	} else if s.Subfolder == "platform_uploader" && video.Platform != "" {
		sub := fsutil.SanitizeName(video.Platform)
		if video.Uploader != "" {
			sub = filepath.Join(sub, fsutil.SanitizeName(video.Uploader))
		}
		outDir = filepath.Join(outDir, sub)
	}

	kindLabel := "视频"
	switch {
	case len(section) == 2:
		kindLabel = "视频片段"
	case opt.Kind == "audio":
		kindLabel = "音频"
	case opt.Kind == "gallery" || video.IsGallery:
		kindLabel = "图文"
	}
	outDir, err := filepath.Abs(outDir)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return nil, err
	}
	base := fsutil.BuildPackageDirName(firstNonEmpty(video.Platform, "媒体"), kindLabel, video.Title)
	var pkgDir string
	for i := 1; ; i++ {
		name := base
		if i > 1 {
			name = fmt.Sprintf("%s (%d)", base, i)
		}
		pkgDir = filepath.Join(outDir, name)
		if err := os.Mkdir(pkgDir, 0o755); err == nil {
			break
		} else if !errors.Is(err, os.ErrExist) {
			return nil, err
		}
	}

	saveCover := s.SaveCover
	if req.SaveCover != nil {
		saveCover = *req.SaveCover
	}
	saveSubs := s.SaveSubs
	if req.SaveSubs != nil {
		saveSubs = *req.SaveSubs
	}
	saveDanmaku := s.SaveDanmaku
	if req.SaveDanmaku != nil {
		saveDanmaku = *req.SaveDanmaku
	}
	cloudUp := s.CloudUpload
	if req.CloudUpload != nil {
		cloudUp = *req.CloudUpload
	}

	numID := m.seq.Add(1)
	qualTag := opt.Tag
	if len(section) == 2 {
		qualTag = fmt.Sprintf("%s [片段 %s-%s]", opt.Tag, fmtSecTag(section[0]), fmtSecTag(section[1]))
	}

	task := &MediaTask{
		ID:              fmt.Sprintf("vid-%d", numID),
		NumericID:       numID,
		Engine:          "media",
		Title:           video.Title,
		Platform:        video.Platform,
		Uploader:        video.Uploader,
		URL:             video.URL,
		Thumbnail:       video.Thumbnail,
		ThumbKey:        video.ThumbKey,
		ThumbData:       video.ThumbData,
		Quality:         qualTag,
		OptionLabel:     opt.Label,
		Kind:            opt.Kind,
		Status:          "queued",
		Rev:             1,
		StatusText:      statusTextMap["queued"],
		Total:           opt.Size,
		OutDir:          pkgDir,
		PackageDir:      pkgDir,
		FileExists:      true,
		SaveCover:       saveCover,
		SaveSubs:        saveSubs,
		SaveDanmaku:     saveDanmaku,
		Section:         section,
		Extras:          []string{},
		ClientRequestID: clientReqID,
		videoID:         video.VideoID,
		vkey:            video.VKey,
		option:          opt,
		precise:         req.Precise,
		overwrite:       req.Overwrite,
		cloudUpload:     cloudUp,
		extraHeaders:    video.ExtraHeaders,
		extraCookies:    video.ExtraCookies,
		biliCID:         video.BiliCID,
		origLang:        video.OrigLang,
		postMeta:        video.PostMeta,
		galleryImages:   video.GalleryImages,
		nativeStreams:   video.NativeStreams,
		nativeBGM:       video.NativeBGM,
		outputSettings:  captureOutputSettings(s),
		sniffed:         video.Sniffed,
	}

	if i, native := nativeStreamIndex(opt.Format); native && i < len(video.NativeStreams) {
		task.streamChoice = streamChoice(video.NativeStreams[i])
	}

	m.mu.Lock()
	if m.closing {
		m.mu.Unlock()
		_ = os.Remove(pkgDir)
		return nil, errors.New("下载引擎正在退出")
	}
	if clientReqID != "" {
		if existing := m.findTaskByClientRequestIDLocked(clientReqID); existing != nil {
			cp := snapshotTaskLocked(existing)
			m.mu.Unlock()
			_ = os.Remove(pkgDir)
			return &cp, nil
		}
	}
	m.tasks[numID] = task
	m.taskOrder = append([]int64{numID}, m.taskOrder...)
	if err := m.saveTasksLocked(); err != nil {
		delete(m.tasks, numID)
		m.taskOrder = m.taskOrder[1:]
		m.mu.Unlock()
		_ = os.Remove(pkgDir)
		return nil, err
	}
	snapshot := snapshotTaskLocked(task)
	m.startTaskLocked(task)
	m.mu.Unlock()
	m.emit("taskUpdate", map[string]any{"task": &snapshot})
	return &snapshot, nil
}

func fmtSecTag(sec float64) string {
	total := int(sec)
	h := total / 3600
	min := (total % 3600) / 60
	s := total % 60
	if h > 0 {
		return fmt.Sprintf("%dh%02dm%02ds", h, min, s)
	}
	return fmt.Sprintf("%dm%02ds", min, s)
}

func (m *MediaEngine) ListTasks() []*MediaTask {
	m.mu.RLock()
	out := make([]*MediaTask, 0, len(m.taskOrder))
	for _, id := range m.taskOrder {
		if t := m.tasks[id]; t != nil {
			cp := snapshotTaskLocked(t)
			out = append(out, &cp)
		}
	}
	m.mu.RUnlock()
	for _, cp := range out {
		if (cp.Status == "done" || cp.Status == "exists") && cp.Filepath != "" {
			_, err := os.Stat(cp.Filepath)
			cp.FileExists = err == nil
		} else {
			cp.FileExists = true
		}
	}
	return out
}

func (m *MediaEngine) parseTaskID(raw any) (int64, error) {
	switch v := raw.(type) {
	case string:
		v = strings.TrimPrefix(v, "vid-")
		return strconv.ParseInt(v, 10, 64)
	case float64:
		return int64(v), nil
	case int64:
		return v, nil
	default:
		return 0, errors.New("无效的任务 ID")
	}
}

func (m *MediaEngine) PauseTask(rawID any) (*MediaTask, error) {
	id, err := m.parseTaskID(rawID)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	t := m.tasks[id]
	if t == nil {
		m.mu.Unlock()
		return nil, errors.New("任务不存在")
	}
	if t.removing || m.closing {
		m.mu.Unlock()
		return nil, errors.New("任务正在删除或下载引擎正在退出")
	}
	if !(t.Status == "queued" || t.Status == "running" || t.Status == "merging") {
		cp := snapshotTaskLocked(t)
		m.mu.Unlock()
		return &cp, nil
	}
	previous := *t
	t.stopReason = "pause"
	cancel := t.cancelFn
	if t.Status == "queued" {
		t.Status = "paused"
		t.StatusText = statusTextMap["paused"]
	}
	t.Rev++
	if err := m.saveTasksLocked(); err != nil {
		*t = previous
		m.mu.Unlock()
		return nil, err
	}
	cp := snapshotTaskLocked(t)
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	m.emit("taskUpdate", map[string]any{"task": &cp})
	return &cp, nil
}

func (m *MediaEngine) CancelTask(rawID any) (*MediaTask, error) {
	id, err := m.parseTaskID(rawID)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	t := m.tasks[id]
	if t == nil {
		m.mu.Unlock()
		return nil, errors.New("任务不存在")
	}
	if t.removing || m.closing {
		m.mu.Unlock()
		return nil, errors.New("任务正在删除或下载引擎正在退出")
	}
	if !(t.Status != "done" && t.Status != "exists" && t.Status != "canceled") {
		cp := snapshotTaskLocked(t)
		m.mu.Unlock()
		return &cp, nil
	}
	previous := *t
	t.stopReason = "cancel"
	cancel := t.cancelFn
	if t.Status == "queued" || t.Status == "paused" || t.Status == "failed" {
		t.Status = "canceled"
		t.StatusText = statusTextMap["canceled"]
	}
	t.Rev++
	if err := m.saveTasksLocked(); err != nil {
		*t = previous
		m.mu.Unlock()
		return nil, err
	}
	cp := snapshotTaskLocked(t)
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	m.emit("taskUpdate", map[string]any{"task": &cp})
	return &cp, nil
}

func (m *MediaEngine) ResumeTask(rawID any) (*MediaTask, error) {
	id, err := m.parseTaskID(rawID)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	t := m.tasks[id]
	if t == nil {
		m.mu.Unlock()
		return nil, errors.New("任务不存在")
	}
	if t.removing || m.closing {
		m.mu.Unlock()
		return nil, errors.New("任务正在删除或下载引擎正在退出")
	}
	if t.doneCh != nil && (t.Status == "paused" || t.Status == "canceled" || t.Status == "failed") {
		done := t.doneCh
		m.mu.Unlock()
		<-done
		return m.ResumeTask(rawID)
	}
	if t.doneCh != nil || t.Status == "done" || t.Status == "exists" {
		cp := snapshotTaskLocked(t)
		m.mu.Unlock()
		return &cp, nil
	}
	previous := *t
	t.stopReason = ""
	t.Error = ""
	t.refreshNative = t.refreshNative || (t.revived && (strings.HasPrefix(t.option.Format, "native-") || t.option.Kind == "gallery"))
	t.Status = "queued"
	t.StatusText = statusTextMap["queued"]
	t.Rev++
	if err := m.saveTasksLocked(); err != nil {
		*t = previous
		m.mu.Unlock()
		return nil, err
	}
	cp := snapshotTaskLocked(t)
	m.startTaskLocked(t)
	m.mu.Unlock()
	m.emit("taskUpdate", map[string]any{"task": &cp})
	return &cp, nil
}

func (m *MediaEngine) RemoveTask(rawID any, deleteFile, removeHistory bool, otherReferences func() []fsutil.DownloadReference) (bool, error) {
	id, err := m.parseTaskID(rawID)
	if err != nil {
		return false, err
	}
	m.mu.Lock()
	t := m.tasks[id]
	if t == nil {
		m.mu.Unlock()
		return false, nil
	}
	if t.removing {
		m.mu.Unlock()
		return false, errors.New("任务正在删除")
	}
	t.removing = true
	t.stopReason = "cancel"
	cancel, done := t.cancelFn, t.doneCh
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		t.removing = false
		m.mu.Unlock()
	}()
	if cancel != nil {
		cancel()
	}
	if done != nil {
		<-done
	}

	m.mu.Lock()
	cp := snapshotTaskLocked(t)
	m.mu.Unlock()

	deletedFile := false
	if deleteFile {
		var refs []fsutil.DownloadReference
		if m.hist != nil {
			var err error
			refs, err = m.hist.DownloadReferences(cp.HistoryID, "")
			if err != nil {
				return false, err
			}
		}
		refs = append(refs, m.DownloadReferences(id, 0)...)
		if otherReferences != nil {
			refs = append(refs, otherReferences()...)
		}
		files := mediaOwnedFiles(cp)
		deleted, err := fsutil.RemoveOwnedFiles(cp.Filepath, cp.PackageDir, m.settings.Get().DownloadDir, files, refs, TrashFile)
		deletedFile = len(deleted) > 0
		if deletedFile {
			m.mu.Lock()
			t.removedOutputs = append(t.removedOutputs, deleted...)
			saveErr := m.saveTasksLocked()
			m.mu.Unlock()
			err = errors.Join(err, saveErr)
		}
		if err != nil {
			if deletedFile && m.hist != nil {
				err = errors.Join(err, m.hist.UpdateOwnedFiles(cp.HistoryID, fsutil.RemainingOwnedFiles(cp.Filepath, files, deleted)))
			}
			return deletedFile, err
		}
	}
	if removeHistory && cp.HistoryID > 0 && m.hist != nil {
		if err := m.hist.Delete(cp.HistoryID, false); err != nil {
			return deletedFile, err
		}
	}
	m.mu.Lock()
	order := slices.Clone(m.taskOrder)
	delete(m.tasks, id)
	m.taskOrder = slices.DeleteFunc(m.taskOrder, func(other int64) bool { return other == id })
	err = m.saveTasksLocked()
	if err != nil {
		m.tasks[id] = t
		m.taskOrder = order
	}
	m.mu.Unlock()
	return deletedFile, err
}

func (m *MediaEngine) RecordRemovedHistoryOutputs(historyID int64, deleted []string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	changed := false
	for _, task := range m.tasks {
		if task.HistoryID == historyID {
			task.removedOutputs = append(task.removedOutputs, deleted...)
			changed = true
		}
	}
	if changed {
		return m.saveTasksLocked()
	}
	return nil
}

func (m *MediaEngine) ForgetCompletedHistory(id int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	before := len(m.taskOrder)
	m.taskOrder = slices.DeleteFunc(m.taskOrder, func(taskID int64) bool {
		task := m.tasks[taskID]
		if task == nil || task.HistoryID != id || task.removing {
			return false
		}
		delete(m.tasks, taskID)
		return true
	})
	if len(m.taskOrder) != before {
		return m.saveTasksLocked()
	}
	return nil
}

func (m *MediaEngine) ClearDoneTasks() (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var removed []*MediaTask
	nextOrder := make([]int64, 0, len(m.taskOrder))
	for _, id := range m.taskOrder {
		t := m.tasks[id]
		if t != nil && !t.removing && t.doneCh == nil && (t.Status == "done" || t.Status == "exists" || t.Status == "canceled") {
			delete(m.tasks, id)
			removed = append(removed, t)
		} else if t != nil {
			nextOrder = append(nextOrder, id)
		}
	}
	if len(removed) == 0 {
		return 0, nil
	}
	previousOrder := m.taskOrder
	m.taskOrder = nextOrder
	if err := m.saveTasksLocked(); err != nil {
		for _, task := range removed {
			m.tasks[task.NumericID] = task
		}
		m.taskOrder = previousOrder
		return 0, err
	}
	return len(removed), nil
}

func (m *MediaEngine) RetryFailedTasks() int {
	m.mu.RLock()
	var ids []int64
	for _, id := range m.taskOrder {
		if t := m.tasks[id]; t != nil && t.Status == "failed" {
			ids = append(ids, id)
		}
	}
	m.mu.RUnlock()
	for _, id := range ids {
		_, _ = m.ResumeTask(id)
	}
	return len(ids)
}

func (m *MediaEngine) activeCount() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	n := 0
	for _, t := range m.tasks {
		if t.Status == "queued" || t.Status == "running" || t.Status == "merging" {
			n++
		}
	}
	return n
}

func (m *MediaEngine) emitTask(t *MediaTask, force bool) {
	m.mu.Lock()
	now := time.Now()
	if !force && t.Status == "running" && now.Sub(t.lastEmit) < 180*time.Millisecond {
		m.mu.Unlock()
		return
	}
	t.lastEmit = now
	cp := snapshotTaskLocked(t)
	m.mu.Unlock()
	m.emit("taskUpdate", map[string]any{"task": &cp})
}

func buildOutTemplate(tpl, qualTag string) string {
	safeQ := fsutil.SanitizeName(qualTag)
	switch tpl {
	case "title":
		return "%(title).100s.%(ext)s"
	case "title_id":
		return "%(title).80s [%(id)s].%(ext)s"
	case "uploader_title":
		return "%(uploader).30s - %(title).80s.%(ext)s"
	default:
		return fmt.Sprintf("%%(title).80s [%s].%%(ext)s", safeQ)
	}
}

func snapshotTaskLocked(t *MediaTask) MediaTask {
	cp := *t
	cp.Section = slices.Clone(t.Section)
	cp.Extras = slices.Clone(t.Extras)
	cp.OwnedFiles = slices.Clone(t.OwnedFiles)
	cp.Warnings = slices.Clone(t.Warnings)
	cp.removedOutputs = slices.Clone(t.removedOutputs)
	if t.ETA != nil {
		eta := *t.ETA
		cp.ETA = &eta
	}
	return cp
}

func mediaOwnedFiles(t MediaTask) []string {
	files := slices.Concat(t.OwnedFiles, t.Extras)
	if t.Filepath != "" && t.Filepath != t.PackageDir {
		files = append(files, t.Filepath)
	}
	if len(t.removedOutputs) > 0 {
		return fsutil.RemainingOwnedFiles(t.Filepath, files, t.removedOutputs)
	}
	return files
}

func (m *MediaEngine) DownloadReferences(excludeTask, excludeHistory int64) []fsutil.DownloadReference {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var refs []fsutil.DownloadReference
	for id, task := range m.tasks {
		if id == excludeTask || (excludeHistory > 0 && task.HistoryID == excludeHistory) {
			continue
		}
		ref := fsutil.DownloadReference{Files: mediaOwnedFiles(*task)}
		if task.doneCh != nil {
			ref.ActiveDir = task.PackageDir
		}
		refs = append(refs, ref)
	}
	return refs
}

func (m *MediaEngine) startTaskLocked(t *MediaTask) {
	ctx, cancel := context.WithCancel(m.baseCtx)
	done := make(chan struct{})
	t.doneCh, t.cancelFn = done, cancel
	m.workers.Add(1)
	go func() {
		defer m.workers.Done()
		defer cancel()
		m.runTask(ctx, t)
		m.mu.Lock()
		err := m.saveTasksLocked()
		t.doneCh, t.cancelFn = nil, nil
		close(done)
		m.mu.Unlock()
		if err != nil {
			m.emit("log", map[string]any{"level": "error", "message": err.Error()})
		}
	}()
}

func (m *MediaEngine) runTask(ctx context.Context, t *MediaTask) {
	if !m.limiter.Acquire(ctx) {
		return
	}
	defer m.limiter.Release()
	if m.checkTaskStopped(t) {
		return
	}
	s := t.outputSettings.apply(m.settings.Get())
	if t.revived {
		if t.sniffed {
			m.failTask(t, "嗅探媒体的会话已结束，请重新嗅探后下载", "")
			return
		}
		if info, err := os.Lstat(t.OutDir); err != nil || !info.IsDir() {
			m.failTask(t, "原下载目录无法访问，恢复后可重试", "")
			return
		}
	}
	if t.nativeOutput != nil && t.nativeOutput.finalizedIn(t.PackageDir) {
		_ = os.Remove(t.nativeOutput.Path + ".src.part")
		_ = os.Remove(t.nativeOutput.Path + ".part.state.json")
		_ = os.Remove(t.nativeOutput.Path + ".src.part.state.json")
		m.finishMediaTask(t, t.nativeOutput.Path, t.nativeOutput.Size, t.Kind, 0, s)
		return
	}
	if t.refreshNative {
		m.mu.Lock()
		t.Stage = "正在重新获取媒体地址…"
		t.Rev++
		m.mu.Unlock()
		m.emitTask(t, true)
		if err := m.refreshNativeSource(ctx, t, s.Proxy); err != nil {
			m.failTask(t, "恢复媒体地址失败："+Redact(err.Error()), "")
			return
		}
		if m.checkTaskStopped(t) {
			return
		}
	}

	if t.option.Kind == "gallery" || strings.HasPrefix(t.option.Format, "gallery") {
		m.runGalleryTask(ctx, t, s)
		return
	}
	if t.option.Format == "native-bgm" && t.nativeBGM != nil {
		m.runDirectStreamTask(ctx, t, *t.nativeBGM, s)
		return
	}
	if idx, ok := nativeStreamIndex(t.option.Format); ok && idx < len(t.nativeStreams) {
		m.runDirectStreamTask(ctx, t, t.nativeStreams[idx], s)
		return
	}

	m.mu.Lock()
	if t.stopReason == "pause" || t.stopReason == "cancel" {
		m.mu.Unlock()
		return
	}
	t.Status = "running"
	t.StatusText = statusTextMap["running"]
	t.Stage = "准备下载…"
	t.Rev++
	m.mu.Unlock()
	m.emitTask(t, true)

	ytdlp := m.findYtdlp()
	if ytdlp == "" {
		m.failTask(t, "未找到 yt-dlp 工具", "")
		return
	}

	ckFile, cleanupCk := WriteMergedCookieTemp(m.secrets, m.dataDir, t.extraCookies)
	defer cleanupCk()

	outtmpl := filepath.Join(t.OutDir, buildOutTemplate(s.FilenameTemplate, t.Quality))
	ffDir := ""
	if ff := m.findFFmpeg(); ff != "" {
		ffDir = filepath.Dir(ff)
	}
	effProxy := firstNonEmpty(s.Proxy, SystemProxy())
	rt := FindJSRuntime()

	var infoFile string
	var cleanupInfo func()
	if !t.revived {
		if rawInfo, ok := m.getInfoJSON(t.videoID, effProxy); ok {
			if path, cleanup, werr := writeInfoJSONTemp(rawInfo); werr == nil {
				infoFile = path
				cleanupInfo = cleanup
			}
		}
	}

	finalPath, rawErr, waitErr := m.execYtdlpDownload(ctx, t, s, ytdlp, outtmpl, ffDir, ckFile, effProxy, rt, infoFile)
	if cleanupInfo != nil {
		cleanupInfo()
		cleanupInfo = nil
	}

	// Safe fallback: if --load-info-json fails (expired direct URL, 403/410, section clip quirk, etc.),
	// invalidate the short-lived cache and seamlessly retry using the original URL.
	if infoFile != "" && waitErr != nil && ctx.Err() == nil && !m.checkTaskStopped(t) {
		m.invalidateInfoJSON(t.videoID)
		m.mu.Lock()
		t.Status = "running"
		t.StatusText = statusTextMap["running"]
		t.Speed = 0
		t.ETA = nil
		t.Stage = "解析缓存已过期，正在重新解析下载…"
		t.Rev++
		m.mu.Unlock()
		m.emitTask(t, true)
		finalPath, rawErr, waitErr = m.execYtdlpDownload(ctx, t, s, ytdlp, outtmpl, ffDir, ckFile, effProxy, rt, "")
	}

	m.mu.Lock()
	if finalPath != "" {
		t.OwnedFiles = append(t.OwnedFiles, finalPath)
	}
	if t.SaveCover {
		for _, ext := range []string{"jpg", "jpeg", "webp", "png", "avif"} {
			path := filepath.Join(t.PackageDir, "Cover."+ext)
			if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() {
				t.OwnedFiles = append(t.OwnedFiles, path)
			}
		}
	}
	t.Rev++
	m.mu.Unlock()

	if m.checkTaskStopped(t) {
		return
	}
	if waitErr != nil {
		if rawErr == "" {
			rawErr = waitErr.Error()
		}
		msg, needsLogin, _, _ := classifyYtdlpError(rawErr, t.URL, false)
		m.mu.Lock()
		t.NeedsLogin = needsLogin
		t.Rev++
		m.mu.Unlock()
		m.failTask(t, msg, rawErr)
		return
	}

	// Run optional best-effort subtitle fetch and Bilibili XML->ASS danmaku export concurrently
	// after main video merging finishes; optional FFmpeg burn-in runs afterwards so finalPath stays stable
	// during subtitle clip timeline alignment.
	wantSubs := t.SaveSubs && finalPath != ""
	wantDanmaku := t.SaveDanmaku && (t.Platform == "B站" || t.Platform == "B站番剧") && finalPath != "" && (m.danmakuFn != nil || m.bili != nil)
	var (
		subRes  subtitleDownloadResult
		assPath string
	)
	if wantSubs || wantDanmaku {
		stage := "正在获取字幕…"
		if wantSubs && wantDanmaku {
			stage = "正在并行获取字幕与弹幕…"
		} else if wantDanmaku {
			stage = "正在获取弹幕…"
		}
		m.mu.Lock()
		t.Status = "merging"
		t.StatusText = statusTextMap["merging"]
		t.Stage = stage
		t.Rev++
		m.mu.Unlock()
		m.emitTask(t, true)

		var postWg sync.WaitGroup
		if wantSubs {
			postWg.Add(1)
			go func() {
				defer postWg.Done()
				if m.subtitleFn != nil {
					subRes = m.subtitleFn(ctx, t, s, finalPath, ytdlp, ffDir, ckFile, effProxy, rt)
				} else {
					subRes = m.downloadSubtitlesBestEffort(ctx, t, s, finalPath, ytdlp, ffDir, ckFile, effProxy, rt)
				}
			}()
		}
		if wantDanmaku {
			postWg.Add(1)
			go func() {
				defer postWg.Done()
				var err error
				if m.danmakuFn != nil {
					assPath, err = m.danmakuFn(ctx, t.URL, t.biliCID, finalPath, s.Proxy)
				} else {
					assPath, err = m.bili.SaveDanmakuASS(ctx, t.URL, t.biliCID, finalPath, s.Proxy)
				}
				if err != nil {
					assPath = ""
				}
			}()
		}
		postWg.Wait()
	}

	if wantSubs {
		var subStatus string
		var subWarn string
		switch {
		case len(subRes.Saved) > 0:
			subStatus = "saved"
			if len(subRes.Failed) > 0 {
				subWarn = fmt.Sprintf("部分片段字幕时间轴对齐失败（已丢弃 %d 个未对齐字幕文件）：%s", len(subRes.Failed), strings.Join(subRes.Failed, "；"))
			}
		case len(subRes.Failed) > 0:
			subStatus = "align_failed"
			subWarn = fmt.Sprintf("片段字幕时间轴对齐失败（已丢弃 %d 个未对齐字幕文件，完整保留视频本体）：%s", len(subRes.Failed), strings.Join(subRes.Failed, "；"))
		case subRes.NeedsLogin:
			subStatus = "needs_login"
			subWarn = "外挂字幕需登录账号后获取，请在右上角「账号中心」登录后重试（视频本体已完整保留）"
			if t.Platform == "B站" || t.Platform == "B站番剧" {
				subWarn = "B站外挂/AI 字幕需登录 B站账号后获取，请在右上角「账号中心」扫码登录后重试（视频本体已完整保留）"
			}
		case subRes.RateLimited:
			subStatus = "rate_limited"
			subWarn = "字幕抓取触发平台限流 (429)，已跳过字幕并完整保留视频本体；如需 YouTube 字幕建议在账号中心登录或切换代理节点"
		case subRes.EmptyInClip > 0:
			subStatus = "empty_in_clip"
			subWarn = "所选片段时间范围内没有匹配的字幕条目，已完整保留视频本体"
		default:
			subStatus = "none"
		}

		m.mu.Lock()
		if len(subRes.Saved) > 0 {
			t.Extras = append(t.Extras, subRes.Saved...)
		}
		t.SubtitleStatus = subStatus
		if subWarn != "" {
			t.Warnings = append(t.Warnings, subWarn)
		}
		t.Rev++
		m.mu.Unlock()

		if subWarn != "" {
			level := "warn"
			if subStatus == "empty_in_clip" {
				level = "info"
			}
			m.emit("log", map[string]any{
				"level":   level,
				"message": subWarn,
			})
		}
	}

	if wantDanmaku && assPath != "" {
		m.mu.Lock()
		t.Extras = append(t.Extras, assPath)
		t.Rev++
		m.mu.Unlock()

		if s.BurnDanmaku && t.Kind == "video" {
			m.mu.Lock()
			t.Status = "merging"
			t.StatusText = statusTextMap["merging"]
			t.Speed = 0
			t.ETA = nil
			t.Stage = "正在烧录弹幕…"
			t.Rev++
			m.mu.Unlock()
			m.emitTask(t, true)

			burnedPath, burnErr := BurnDanmakuVideo(
				ctx,
				finalPath,
				assPath,
				BurnDanmakuOptions{
					FPS:          s.DanmakuFPS,
					Allow4K60:    s.Danmaku4K60,
					KeepOriginal: s.KeepOriginal,
				},
				func(pct int) {
					m.mu.Lock()
					t.Stage = fmt.Sprintf("正在烧录弹幕 (%d%%)…", pct)
					t.Rev++
					m.mu.Unlock()
					m.emitTask(t, false)
				},
			)
			if burnErr == nil && burnedPath != "" {
				m.mu.Lock()
				t.BurnedPath = burnedPath
				if s.KeepOriginal {
					t.Extras = append(t.Extras, burnedPath)
				}
				t.Rev++
				m.mu.Unlock()
				if !s.KeepOriginal {
					_ = os.Remove(finalPath)
					finalPath = burnedPath
				}
			} else if burnErr != nil && ctx.Err() == nil {
				m.emit("log", map[string]any{
					"level":   "warn",
					"message": "弹幕烧录压制失败，已保留原视频与 .ass 外挂弹幕：" + burnErr.Error(),
				})
			}
		}
	}

	var fsize int64
	if finalPath != "" {
		if st, err := os.Stat(finalPath); err == nil {
			fsize = st.Size()
		}
	}

	if m.checkTaskStopped(t) {
		return
	}
	ctype := "video"
	if t.Kind == "audio" {
		ctype = "audio"
	}
	m.finishMediaTask(t, finalPath, fsize, ctype, 0, s)
}

func buildYtdlpDownloadArgs(
	t *MediaTask,
	s Settings,
	outtmpl, ffDir, ckFile, effProxy string,
	rt JSRuntimeInfo,
	infoFile string,
) []string {
	args := []string{
		"-f", t.option.Format,
		"-o", outtmpl,
		"--continue",
		"--newline",
		"--progress",
		"--progress-delta", "0.2",
		"--no-warnings",
		"--retries", "5",
		"--fragment-retries", "5",
		"--concurrent-fragments", strconv.Itoa(max(1, s.FragmentThreads)),
	}
	if len(t.Section) == 0 {
		args = append(args, "--http-chunk-size", "10M")
	}
	if s.SpeedLimitKBPS > 0 {
		args = append(args, "--limit-rate", fmt.Sprintf("%dK", s.SpeedLimitKBPS))
	}
	args = append(args,
		"--progress-template", "download:SIFTPROG|%(progress.downloaded_bytes)s|%(progress.total_bytes)s|%(progress.total_bytes_estimate)s|%(progress.speed)s|%(progress.eta)s|%(progress.status)s|%(progress.fragment_index)s|%(progress.fragment_count)s|%(info.vcodec)s|%(info.acodec)s",
		"--progress-template", "postprocess:SIFTPOST|%(progress.postprocessor)s|%(progress.status)s",
		"--print", "after_move:SIFTPATH|%(filepath)s",
	)
	if ffDir != "" {
		args = append(args, "--ffmpeg-location", ffDir)
	}
	if t.option.Convert == "mp3" {
		args = append(args, "-x", "--audio-format", "mp3", "--audio-quality", "0")
	} else if t.option.Kind == "video" {
		args = append(args, "--merge-output-format", "mp4")
	}
	if effProxy != "" {
		args = append(args, "--proxy", effProxy)
	}
	if ckFile != "" {
		args = append(args, "--cookies", ckFile)
	} else if s.CookieMode == "file" && s.CookieFile != "" {
		args = append(args, "--cookies", s.CookieFile)
	} else if s.CookieMode == "browser" && s.CookieBrowser != "" {
		args = append(args, "--cookies-from-browser", s.CookieBrowser)
	}
	if rt.Flag != "" {
		args = append(args, "--no-js-runtimes", "--js-runtimes", rt.Flag)
	}
	if t.SaveCover {
		args = append(args, "--write-thumbnail", "-o", "thumbnail:"+filepath.Join(t.PackageDir, "Cover.%(ext)s"))
	}
	if s.EmbedCover && t.option.Kind != "gallery" {
		args = append(args, "--embed-thumbnail")
	}
	// Note: subtitles are downloaded in a separate best-effort pass after the main media finishes,
	// so YouTube / platform HTTP 429 rate-limits on auto-translated timedtext captions never abort the video download.
	if len(t.Section) == 2 {
		args = append(args, "--download-sections", fmt.Sprintf("*%.2f-%.2f", t.Section[0], t.Section[1]))
		if t.precise {
			args = append(args, "--force-keyframes-at-cuts")
		}
	}
	if t.revived {
		args = append(args, "--no-overwrites")
	} else if t.overwrite {
		args = append(args, "--force-overwrites")
	}
	if len(t.extraHeaders) > 0 {
		keys := make([]string, 0, len(t.extraHeaders))
		for k := range t.extraHeaders {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			v := t.extraHeaders[k]
			if k != "" && v != "" && !strings.EqualFold(k, "cookie") {
				args = append(args, "--add-header", k+":"+v)
			}
		}
	}
	if infoFile != "" {
		args = append(args, "--load-info-json", infoFile)
	} else {
		args = append(args, t.URL)
	}
	return args
}

func (m *MediaEngine) execYtdlpDownload(
	ctx context.Context,
	t *MediaTask,
	s Settings,
	ytdlp, outtmpl, ffDir, ckFile, effProxy string,
	rt JSRuntimeInfo,
	infoFile string,
) (string, string, error) {
	args := buildYtdlpDownloadArgs(t, s, outtmpl, ffDir, ckFile, effProxy, rt, infoFile)
	cmd := exec.CommandContext(ctx, ytdlp, args...)
	cmd.WaitDelay = time.Second
	cmd.Env = buildToolEnv(ffDir, effProxy)
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		return "", err.Error(), err
	}
	var stderrBuf bytes.Buffer
	cmd.Stderr = &stderrBuf

	if err := cmd.Start(); err != nil {
		return "", err.Error(), fmt.Errorf("启动下载失败：%w", err)
	}

	stopReading := context.AfterFunc(ctx, func() { _ = stdoutPipe.Close() })
	defer stopReading()
	var finalPath string
	scanner := bufio.NewScanner(stdoutPipe)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if prog, ok := parseYtdlpProgressLine(line); ok {
			m.mu.Lock()
			if prog.Downloaded > 0 {
				t.Downloaded = prog.Downloaded
			}
			if prog.Total > 0 {
				t.Total = prog.Total
			}
			effTotal := prog.Total
			if effTotal <= 0 {
				effTotal = t.Total
			}
			if effTotal > 0 && prog.Downloaded > 0 {
				t.Progress = math.Min(0.99, float64(prog.Downloaded)/float64(effTotal))
			} else if prog.FragCount > 0 && prog.FragIndex > 0 {
				t.Progress = math.Min(0.99, float64(prog.FragIndex)/float64(prog.FragCount))
			}
			if prog.Speed > 0 {
				t.Speed = prog.Speed
			} else if prog.Status == "finished" {
				t.Speed = 0
			}
			if prog.HasETA {
				v := prog.ETA
				t.ETA = &v
			} else if prog.Status == "finished" {
				t.ETA = nil
			}
			if prog.Status == "finished" {
				t.Status = "merging"
				t.StatusText = statusTextMap["merging"]
				t.Stage = "合并与后处理中…"
				if t.Progress < 0.99 {
					t.Progress = 0.99
				}
			} else {
				t.Status = "running"
				t.StatusText = statusTextMap["running"]
				t.Stage = prog.StageLabel()
			}
			t.Rev++
			m.mu.Unlock()
			m.emitTask(t, prog.Status == "finished")
		} else if pp, ppStatus, ok := parseYtdlpPostprocessLine(line); ok {
			m.mu.Lock()
			t.Status = "merging"
			t.StatusText = statusTextMap["merging"]
			t.Speed = 0
			t.ETA = nil
			if t.Progress < 0.99 {
				t.Progress = 0.99
			}
			t.Stage = postprocessorStageLabel(pp, ppStatus)
			t.Rev++
			m.mu.Unlock()
			m.emitTask(t, true)
		} else if strings.HasPrefix(line, "SIFTPATH|") {
			finalPath = strings.TrimSpace(strings.TrimPrefix(line, "SIFTPATH|"))
		} else if strings.Contains(line, "[Merger]") || strings.Contains(line, "[ExtractAudio]") {
			m.mu.Lock()
			t.Status = "merging"
			t.StatusText = statusTextMap["merging"]
			t.Speed = 0
			t.ETA = nil
			t.Stage = "正在合并音视频…"
			t.Rev++
			m.mu.Unlock()
			m.emitTask(t, true)
		}
	}

	waitErr := cmd.Wait()
	return finalPath, strings.TrimSpace(stderrBuf.String()), waitErr
}

type subtitleDownloadResult struct {
	Saved       []string
	RateLimited bool
	NeedsLogin  bool
	EmptyInClip int
	Failed      []string
}

func sanitizeSubLangCode(lang string) string {
	s := strings.TrimSpace(lang)
	if s == "" || len(s) > 16 {
		return ""
	}
	for _, r := range s {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_') {
			return ""
		}
	}
	return s
}

// buildSubtitleLangSelectors returns separate yt-dlp --sub-langs selectors for:
//   - manualLangs (Pass 1, --write-subs only): exact language codes including Bilibili's ai-zh/ai-en
//     without using "zh.*" wildcards that match 40+ YouTube auto-translated tracks and trigger HTTP 429.
//   - autoLangs (Pass 2, --write-auto-subs fallback only): tightly scoped exact codes (never "all" or "zh.*")
//     so YouTube auto-caption fallback never floods requests.
func buildSubtitleLangSelectors(mode, origLang string) (manualLangs, autoLangs string) {
	orig := sanitizeSubLangCode(origLang)
	appendUnique := func(base []string, extra string) []string {
		if extra == "" {
			return base
		}
		for _, item := range base {
			if strings.EqualFold(item, extra) {
				return base
			}
		}
		return append(base, extra)
	}

	switch mode {
	case "zh":
		manual := []string{"zh-Hans", "zh-Hant", "zh-CN", "zh-TW", "zh-HK", "zh", "ai-zh", "-live_chat", "-danmaku"}
		auto := []string{"zh-Hans", "zh-Hant", "zh-CN", "zh-TW", "zh-orig", "ai-zh", "-live_chat", "-danmaku"}
		return strings.Join(manual, ","), strings.Join(auto, ",")
	case "all":
		manual := []string{"all", "-live_chat", "-danmaku"}
		auto := []string{"zh-Hans", "zh-Hant", "zh-CN", "zh-TW", "zh-orig", "en-orig", "en", "ai-zh", "ai-en"}
		auto = appendUnique(auto, orig)
		auto = append(auto, "-live_chat", "-danmaku")
		return strings.Join(manual, ","), strings.Join(auto, ",")
	default: // zh_orig
		manual := []string{"zh-Hans", "zh-Hant", "zh-CN", "zh-TW", "zh-HK", "zh", "ai-zh", "en", "en-US", "en-GB", "en-orig", "ai-en"}
		manual = appendUnique(manual, orig)
		manual = append(manual, "-live_chat", "-danmaku")

		auto := []string{"zh-Hans", "zh-Hant", "zh-CN", "zh-TW", "zh-orig", "en-orig", "en", "ai-zh", "ai-en"}
		auto = appendUnique(auto, orig)
		auto = append(auto, "-live_chat", "-danmaku")
		return strings.Join(manual, ","), strings.Join(auto, ",")
	}
}

func scanSubtitleFiles(dir, basePrefix string) []string {
	var files []string
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	for _, ent := range entries {
		if ent.IsDir() {
			continue
		}
		name := ent.Name()
		if !strings.HasPrefix(name, basePrefix) || strings.EqualFold(name, basePrefix+"ass") {
			continue
		}
		ext := strings.ToLower(filepath.Ext(name))
		if ext == ".srt" || ext == ".vtt" || ext == ".ass" || ext == ".lrc" {
			files = append(files, filepath.Join(dir, name))
		}
	}
	sort.Strings(files)
	return files
}

func (m *MediaEngine) downloadSubtitlesBestEffort(
	parentCtx context.Context,
	t *MediaTask,
	s Settings,
	finalPath, ytdlp, ffDir, ckFile, effProxy string,
	rt JSRuntimeInfo,
) subtitleDownloadResult {
	subCtx, cancel := context.WithTimeout(parentCtx, 75*time.Second)
	defer cancel()

	manualLangs, autoLangs := buildSubtitleLangSelectors(s.SubLangs, t.origLang)
	stem := strings.TrimSuffix(finalPath, filepath.Ext(finalPath))
	subOut := stem + ".%(ext)s"
	dir := filepath.Dir(finalPath)
	basePrefix := filepath.Base(stem) + "."

	buildCommonArgs := func() []string {
		args := []string{
			"--skip-download",
			"--ignore-errors",
			"--no-abort-on-error",
			"--convert-subs", "srt",
			"-o", subOut,
		}
		if ffDir != "" {
			args = append(args, "--ffmpeg-location", ffDir)
		}
		if effProxy != "" {
			args = append(args, "--proxy", effProxy)
		}
		if ckFile != "" {
			args = append(args, "--cookies", ckFile)
		} else if s.CookieMode == "file" && s.CookieFile != "" {
			args = append(args, "--cookies", s.CookieFile)
		} else if s.CookieMode == "browser" && s.CookieBrowser != "" {
			args = append(args, "--cookies-from-browser", s.CookieBrowser)
		}
		if rt.Flag != "" {
			args = append(args, "--no-js-runtimes", "--js-runtimes", rt.Flag)
		}
		for k, v := range t.extraHeaders {
			if k != "" && v != "" && !strings.EqualFold(k, "cookie") {
				args = append(args, "--add-header", k+":"+v)
			}
		}
		return args
	}

	runYtdlpPass := func(passFlags ...string) string {
		args := append(buildCommonArgs(), passFlags...)
		args = append(args, t.URL)
		cmd := exec.CommandContext(subCtx, ytdlp, args...)
		cmd.Env = buildToolEnv(ffDir, effProxy)
		var outBuf, errBuf bytes.Buffer
		cmd.Stdout = &outBuf
		cmd.Stderr = &errBuf
		_ = cmd.Run()
		return strings.ToLower(outBuf.String() + "\n" + errBuf.String())
	}

	var res subtitleDownloadResult
	var logAll strings.Builder

	// Pass 1: uploader/manual subtitles ONLY (avoids YouTube auto-translation 429 flood).
	log1 := runYtdlpPass("--write-subs", "--no-write-auto-subs", "--sub-langs", manualLangs)
	logAll.WriteString(log1)
	rawFiles := scanSubtitleFiles(dir, basePrefix)

	// Pass 1.5: Bilibili native WBI player/v2 fallback (captures ai-zh/ai-en & uploader CC directly).
	if len(rawFiles) == 0 && (t.Platform == "B站" || t.Platform == "B站番剧") && m.bili != nil && subCtx.Err() == nil {
		extraCookies := LoadAllCookies(m.secrets, m.dataDir, t.extraCookies)
		if s.CookieMode == "file" && s.CookieFile != "" {
			if raw, rerr := os.ReadFile(s.CookieFile); rerr == nil {
				extraCookies = append(extraCookies, ParseNetscapeCookies(string(raw))...)
			}
		}
		saved, needsLogin, _ := m.bili.SaveSubtitlesSRT(subCtx, t.URL, t.biliCID, finalPath, s.SubLangs, effProxy, extraCookies...)
		if len(saved) > 0 {
			rawFiles = scanSubtitleFiles(dir, basePrefix)
		} else if needsLogin {
			res.NeedsLogin = true
		}
	}

	if strings.Contains(log1, "subtitles are only available when logged in") {
		res.NeedsLogin = true
	}

	// Pass 2: tightly scoped auto-captions fallback when Pass 1 + Bilibili native yielded nothing.
	if len(rawFiles) == 0 && !res.NeedsLogin && subCtx.Err() == nil {
		log2 := runYtdlpPass("--no-write-subs", "--write-auto-subs", "--sleep-subtitles", "1", "--sub-langs", autoLangs)
		logAll.WriteString("\n")
		logAll.WriteString(log2)
		rawFiles = scanSubtitleFiles(dir, basePrefix)
	}

	combined := logAll.String()
	res.RateLimited = strings.Contains(combined, "429") || strings.Contains(combined, "too many requests")

	// If the video was clipped to a section, align every subtitle file to the
	// actual output timeline and discard any file that cannot be safely aligned.
	if len(t.Section) == 2 && t.Section[1] > t.Section[0] && len(rawFiles) > 0 {
		clipStart, clipEnd := ResolveClipWindow(subCtx, finalPath, t.Section[0], t.Section[1], t.precise)
		for _, fp := range rawFiles {
			kept, clipErr := ClipSubtitleFileInPlace(fp, clipStart, clipEnd)
			if clipErr != nil {
				res.Failed = append(res.Failed, fmt.Sprintf("%s: %v", filepath.Base(fp), clipErr))
				continue
			}
			if kept == 0 {
				res.EmptyInClip++
				continue
			}
			res.Saved = append(res.Saved, fp)
		}
		return res
	}

	res.Saved = rawFiles
	return res
}

type ytdlpProgress struct {
	Downloaded int64
	Total      int64
	Speed      float64
	ETA        float64
	HasETA     bool
	Status     string
	FragIndex  int
	FragCount  int
	VCodec     string
	ACodec     string
}

func (p ytdlpProgress) StageLabel() string {
	if p.FragCount > 0 && p.FragIndex > 0 && p.Total <= 0 {
		return fmt.Sprintf("下载分片 %d/%d", p.FragIndex, p.FragCount)
	}
	hasV := p.VCodec != "" && !strings.EqualFold(p.VCodec, "none") && !strings.EqualFold(p.VCodec, "NA")
	hasA := p.ACodec != "" && !strings.EqualFold(p.ACodec, "none") && !strings.EqualFold(p.ACodec, "NA")
	if hasV && !hasA {
		return "下载视频轨"
	}
	if hasA && !hasV {
		return "下载音频轨"
	}
	return "下载中"
}

func parseProgFloat(raw string) (float64, bool) {
	s := strings.TrimSpace(raw)
	if s == "" || strings.EqualFold(s, "NA") || strings.EqualFold(s, "None") {
		return 0, false
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return 0, false
	}
	return v, true
}

func parseProgBytes(raw string) int64 {
	if v, ok := parseProgFloat(raw); ok && v > 0 {
		return int64(math.Round(v))
	}
	return 0
}

func parseProgInt(raw string) int {
	if v, ok := parseProgFloat(raw); ok && v > 0 {
		return int(math.Round(v))
	}
	return 0
}

func parseYtdlpProgressLine(line string) (ytdlpProgress, bool) {
	if !strings.HasPrefix(line, "SIFTPROG|") {
		return ytdlpProgress{}, false
	}
	parts := strings.Split(line, "|")
	if len(parts) < 7 {
		return ytdlpProgress{}, false
	}
	dl := parseProgBytes(parts[1])
	tot := parseProgBytes(parts[2])
	if tot <= 0 {
		tot = parseProgBytes(parts[3])
	}
	spd, _ := parseProgFloat(parts[4])
	etaVal, hasETA := parseProgFloat(parts[5])
	p := ytdlpProgress{
		Downloaded: dl,
		Total:      tot,
		Speed:      spd,
		ETA:        etaVal,
		HasETA:     hasETA,
		Status:     strings.TrimSpace(parts[6]),
	}
	if len(parts) >= 9 {
		p.FragIndex = parseProgInt(parts[7])
		p.FragCount = parseProgInt(parts[8])
	}
	if len(parts) >= 11 {
		p.VCodec = strings.TrimSpace(parts[9])
		p.ACodec = strings.TrimSpace(parts[10])
	}
	return p, true
}

func parseYtdlpPostprocessLine(line string) (string, string, bool) {
	if !strings.HasPrefix(line, "SIFTPOST|") {
		return "", "", false
	}
	parts := strings.Split(line, "|")
	if len(parts) < 3 {
		return "", "", false
	}
	return strings.TrimSpace(parts[1]), strings.TrimSpace(parts[2]), true
}

func postprocessorStageLabel(pp, status string) string {
	low := strings.ToLower(pp)
	switch {
	case strings.Contains(low, "merger"):
		return "正在合并音视频…"
	case strings.Contains(low, "extractaudio"):
		return "正在转码音频…"
	case strings.Contains(low, "embedthumbnail"):
		return "正在写入封面…"
	case strings.Contains(low, "thumbnail"):
		return "正在处理封面…"
	case strings.Contains(low, "subtitle"):
		return "正在处理字幕…"
	default:
		if status == "finished" {
			return "后处理完成…"
		}
		return "合并与后处理中…"
	}
}

func (m *MediaEngine) failTask(t *MediaTask, msg, raw string) {
	if m.checkTaskStopped(t) {
		return
	}
	m.mu.Lock()
	t.Status = "failed"
	t.StatusText = statusTextMap["failed"]
	t.Speed = 0
	t.ETA = nil
	t.Error = msg
	t.Stage = "下载失败"
	t.Rev++
	m.mu.Unlock()
	m.emitTask(t, true)
	if raw != "" {
		m.emit("log", map[string]any{"level": "error", "message": Redact(raw)})
	}
}

// DownloadCover saves the high-res thumbnail of a parsed video to disk.
func (m *MediaEngine) DownloadCover(ctx context.Context, videoID, outDir string) (map[string]any, error) {
	m.mu.RLock()
	v := m.videos[videoID]
	m.mu.RUnlock()
	if v == nil {
		return nil, errors.New("解析结果已失效")
	}
	thumb := v.Thumbnail
	if thumb == "" {
		return nil, errors.New("该视频没有可下载的封面")
	}
	if strings.HasPrefix(thumb, "http://") {
		thumb = "https://" + thumb[7:]
	}
	s := m.settings.Get()
	if strings.TrimSpace(outDir) == "" {
		outDir = s.DownloadDir
	}
	pkgDir := filepath.Join(outDir, fsutil.BuildPackageDirName(firstNonEmpty(v.Platform, "媒体"), "封面", v.Title))
	if err := os.MkdirAll(pkgDir, 0o755); err != nil {
		return nil, err
	}
	ext := ".jpg"
	if u, err := url.Parse(thumb); err == nil {
		e := strings.ToLower(filepath.Ext(u.Path))
		if e == ".jpg" || e == ".jpeg" || e == ".png" || e == ".webp" {
			ext = e
		}
	}
	dest := filepath.Join(pkgDir, fsutil.SanitizeName(v.Title)+"_封面"+ext)
	client := NewHTTPClient(s.Proxy, 20*time.Second)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, thumb, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", browserUA)
	if ref := RefererForThumb(thumb, v.WebpageURL); ref != "" {
		req.Header.Set("Referer", ref)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("下载封面失败 (HTTP %d)", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 20<<20))
	if err != nil {
		return nil, err
	}
	if err := fsutil.WriteFileAtomic(dest, data); err != nil {
		return nil, err
	}
	return map[string]any{"path": dest, "size": len(data)}, nil
}

func (m *MediaEngine) GetCollection(colID string) (*ParsedCollection, error) {
	m.mu.RLock()
	col := m.collections[colID]
	m.mu.RUnlock()
	if col == nil {
		return nil, errors.New("选集列表已失效，请重新解析")
	}
	return col, nil
}

func (m *MediaEngine) StoreCollection(col *ParsedCollection) *ParsedCollection {
	if col.CollectionID == "" {
		col.CollectionID = fmt.Sprintf("col-%d", m.seq.Add(1))
	}
	m.mu.Lock()
	m.collections[col.CollectionID] = col
	m.mu.Unlock()
	return col
}
