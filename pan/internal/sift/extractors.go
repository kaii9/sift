package sift

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	mobileSafariUA = "Mozilla/5.0 (iPhone; CPU iPhone OS 17_4 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.4 Mobile/15E148 Safari/604.1"
	mobileChromeUA = "Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Mobile Safari/537.36"
	desktopUA      = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
)

// GalleryImage represents a single image (and optional Live Photo video) inside a gallery/post.
type GalleryImage struct {
	URL     string            `json:"url"`
	AltURLs []string          `json:"altUrls,omitempty"`
	Ext     string            `json:"ext"`
	Width   int               `json:"width,omitempty"`
	Height  int               `json:"height,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
	LiveURL string            `json:"liveUrl,omitempty"`
	LiveExt string            `json:"liveExt,omitempty"`
	Caption string            `json:"caption,omitempty"`
}

// DirectStream represents a directly downloadable video/audio stream resolved natively in Go.
type DirectStream struct {
	FormatID string            `json:"formatId"`
	Label    string            `json:"label"`
	Tag      string            `json:"tag"`
	Kind     string            `json:"kind"` // "video" | "audio"
	URL      string            `json:"url"`
	AltURLs  []string          `json:"altUrls,omitempty"`
	Ext      string            `json:"ext"`
	Width    int               `json:"width,omitempty"`
	Height   int               `json:"height,omitempty"`
	FPS      float64           `json:"fps,omitempty"`
	VCodec   string            `json:"vcodec,omitempty"`
	ACodec   string            `json:"acodec,omitempty"`
	Size     int64             `json:"size,omitempty"`
	Headers  map[string]string `json:"headers,omitempty"`
}

// PostMeta stores rich post content & metadata for Markdown archival.
type PostMeta struct {
	Title        string   `json:"title"`
	Description  string   `json:"description"`
	Author       string   `json:"author"`
	AuthorHandle string   `json:"authorHandle,omitempty"`
	AuthorURL    string   `json:"authorUrl,omitempty"`
	Platform     string   `json:"platform"`
	WebpageURL   string   `json:"webpageUrl"`
	Timestamp    int64    `json:"timestamp,omitempty"`
	Likes        int64    `json:"likes,omitempty"`
	Comments     int64    `json:"comments,omitempty"`
	Reposts      int64    `json:"reposts,omitempty"`
	Tags         []string `json:"tags,omitempty"`
	Subreddit    string   `json:"subreddit,omitempty"`
	QuotedAuthor string   `json:"quotedAuthor,omitempty"`
	QuotedText   string   `json:"quotedText,omitempty"`
}

// NativeExtractResult is returned by native Go extractors for videos, galleries, or mixed posts.
type NativeExtractResult struct {
	VKey         string
	Platform     string
	Post         PostMeta
	Thumbnail    string
	Duration     float64
	Images       []GalleryImage
	Streams      []DirectStream
	BGM          *DirectStream
	ExtraHeaders map[string]string
	IsGallery    bool
}

var (
	reDouyinURL    = regexp.MustCompile(`(?i)^https?://(?:v\.douyin\.com/[\w-]+|(?:www\.|m\.)?(?:ies)?douyin\.com/(?:share/)?(?:video|note|slides)/\d+|(?:www\.)?douyin\.com/[^?#]*\?(?:[^#]*&)?modal_id=\d+)`)
	reDouyinID     = regexp.MustCompile(`(?i)(?:/(?:video|note|slides)/(\d+)|[?&]modal_id=(\d+))`)
	reKuaishouURL  = regexp.MustCompile(`(?i)^https?://(?:(?:v\.kuaishou\.com|v\.kuaishouapp\.com)/[\w-]+|(?:www\.)?kuaishou\.com/(?:f/[\w-]+|short-video/\w+)|(?:v\.m\.chenzhongtech\.com|m\.gifshow\.com|c\.kuaishou\.com|v\.m\.kuaishou\.com)/fw/photo/\w+)`)
	reKuaishouID   = regexp.MustCompile(`(?i)(?:/short-video/(\w+)|/photo/(\w+)|[?&]photoId=(\w+))`)
	reXHSURL       = regexp.MustCompile(`(?i)^https?://(?:(?:www\.)?xhslink\.com/(?:[a-z]/)?[\w-]+|(?:www\.)?(?:xiaohongshu|rednote)\.com/(?:explore|discovery/item|user/profile/[\da-f]+)/[\da-f]{24})`)
	reXHSID        = regexp.MustCompile(`(?i)/(?:explore|discovery/item|user/profile/[\da-f]+)/([\da-f]{24})`)
	reTikTokURL    = regexp.MustCompile(`(?i)^https?://(?:(?:www\.|m\.)?tiktokv?\.com/@[^/]+/(?:photo|video)/\d+|(?:vm|vt)\.tiktok\.com/[\w-]+)`)
	reTikTokPhoto  = regexp.MustCompile(`(?i)tiktokv?\.com/@[^/]+/photo/(\d+)`)
	reTwitterURL   = regexp.MustCompile(`(?i)^https?://(?:(?:www\.|mobile\.)?(?:x|twitter)\.com/(?:[^/]+/)?status(?:es)?/(\d+))`)
	reWeiboURL     = regexp.MustCompile(`(?i)^https?://(?:(?:www\.)?weibo\.com/(?:\d+/([A-Za-z0-9]+)|detail/(\d+)|status/(\d+))|m\.weibo\.cn/(?:status|detail)/([A-Za-z0-9]+))`)
	reInstagramURL = regexp.MustCompile(`(?i)^https?://(?:www\.)?instagram\.com/(?:[^/]+/)?(p|reel|reels|tv)/([A-Za-z0-9_-]+)`)
	reRedditURL    = regexp.MustCompile(`(?i)^https?://(?:(?:www\.|old\.|new\.|m\.)?reddit\.com/(?:r/[^/]+/)?comments/([a-z0-9]+)|redd\.it/([a-z0-9]+))`)
	reFacebookURL  = regexp.MustCompile(`(?i)^https?://(?:(?:www\.|m\.|mbasic\.|web\.)?facebook\.com/|fb\.watch/)`)
	reVimeoURL     = regexp.MustCompile(`(?i)^https?://(?:www\.|player\.)?vimeo\.com/`)
	reTwitchURL    = regexp.MustCompile(`(?i)^https?://(?:(?:www\.|m\.|clips\.)?twitch\.tv/)`)
	reImageExtURL  = regexp.MustCompile(`(?i)\.(jpe?g|png|webp|gif|heic|avif)(?:[?#~!]|$)`)
	reImageExtQ    = regexp.MustCompile(`(?i)[?&]format=(jpe?g|png|webp|gif)`)
	reRangeTotal   = regexp.MustCompile(`/(\d+)$`)
	reHTMLTag      = regexp.MustCompile(`<[^>]+>`)
	reBRTag        = regexp.MustCompile(`(?i)<br\s*/?>|</p>|</div>|</li>`)
	reOGMeta       = regexp.MustCompile(`(?is)<meta\s+[^>]*?(?:property|name)=["']([^"']+)["'][^>]*?content=["']([^"']*)["'][^>]*?>|<meta\s+[^>]*?content=["']([^"']*)["'][^>]*?(?:property|name)=["']([^"']+)["'][^>]*?>`)
)

// TryNativeExtractBeforeYtdlp runs pure-Go extractors for platforms where native parsing
// is superior to yt-dlp (Douyin, Kuaishou, Xiaohongshu, TikTok Photo Mode).
// Returns (nil, nil) if the URL should proceed to yt-dlp.
func TryNativeExtractBeforeYtdlp(ctx context.Context, rawURL, proxy string, cookies []NetscapeCookie) (*NativeExtractResult, error) {
	switch {
	case reDouyinURL.MatchString(rawURL):
		return extractDouyin(ctx, rawURL, proxy, cookies)
	case reKuaishouURL.MatchString(rawURL):
		return extractKuaishou(ctx, rawURL, proxy, cookies)
	case reXHSURL.MatchString(rawURL):
		return extractXiaoHongShu(ctx, rawURL, proxy, cookies)
	case reTikTokPhoto.MatchString(rawURL):
		return extractTikTokPhoto(ctx, rawURL, proxy, cookies)
	case reTikTokURL.MatchString(rawURL) && (strings.Contains(strings.ToLower(rawURL), "vm.tiktok.com") || strings.Contains(strings.ToLower(rawURL), "vt.tiktok.com")):
		// Follow TikTok short link: only handle natively if it resolves to a /photo/ post
		finalURL, err := resolveFinalURL(ctx, rawURL, proxy, desktopUA, cookies)
		if err == nil && reTikTokPhoto.MatchString(finalURL) {
			return extractTikTokPhoto(ctx, finalURL, proxy, cookies)
		}
		return nil, nil
	}
	return nil, nil
}

// TryNativeExtractFallback runs pure-Go social post/gallery extractors when yt-dlp fails
// (e.g., pure-photo or pure-text posts on X/Twitter, Weibo, Instagram, Reddit, Facebook, TikTok, Vimeo, Twitch).
func TryNativeExtractFallback(ctx context.Context, rawURL, proxy string, cookies []NetscapeCookie) (*NativeExtractResult, error) {
	switch {
	case reTwitterURL.MatchString(rawURL):
		return extractTwitterPost(ctx, rawURL, proxy, cookies)
	case reWeiboURL.MatchString(rawURL):
		return extractWeiboPost(ctx, rawURL, proxy, cookies)
	case reInstagramURL.MatchString(rawURL):
		return extractInstagramPost(ctx, rawURL, proxy, cookies)
	case reRedditURL.MatchString(rawURL):
		return extractRedditPost(ctx, rawURL, proxy, cookies)
	case reTikTokURL.MatchString(rawURL):
		return extractTikTokPhoto(ctx, rawURL, proxy, cookies)
	case reFacebookURL.MatchString(rawURL):
		return extractGenericSocialPost(ctx, rawURL, "Facebook", proxy, cookies)
	case reVimeoURL.MatchString(rawURL):
		return extractGenericSocialPost(ctx, rawURL, "Vimeo", proxy, cookies)
	case reTwitchURL.MatchString(rawURL):
		return extractGenericSocialPost(ctx, rawURL, "Twitch", proxy, cookies)
	}
	return nil, nil
}

// ---------------------------------------------------------------- Common HTTP / JSON / MP4 Helpers

func imageExtFromURL(rawURL, fallback string) string {
	if m := reImageExtURL.FindStringSubmatch(rawURL); len(m) == 2 {
		ext := strings.ToLower(m[1])
		if ext == "jpeg" {
			return "jpg"
		}
		return ext
	}
	if m := reImageExtQ.FindStringSubmatch(rawURL); len(m) == 2 {
		ext := strings.ToLower(m[1])
		if ext == "jpeg" {
			return "jpg"
		}
		return ext
	}
	if fallback == "" {
		return "jpg"
	}
	return fallback
}

func httpFetch(ctx context.Context, rawURL, proxy string, headers map[string]string, cookies []NetscapeCookie, extraCookieHeader string) (body []byte, finalURL string, respHdr http.Header, status int, err error) {
	client := NewHTTPClient(proxy, 22*time.Second)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, rawURL, nil, 0, err
	}
	for k, v := range headers {
		if k != "" && v != "" {
			req.Header.Set(k, v)
		}
	}
	if req.Header.Get("User-Agent") == "" {
		req.Header.Set("User-Agent", desktopUA)
	}
	ck := CookieHeaderForURL(cookies, rawURL)
	if extraCookieHeader != "" {
		if ck != "" {
			ck = ck + "; " + extraCookieHeader
		} else {
			ck = extraCookieHeader
		}
	}
	if ck != "" {
		req.Header.Set("Cookie", ck)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, rawURL, nil, 0, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 12<<20))
	if err != nil {
		return nil, resp.Request.URL.String(), resp.Header, resp.StatusCode, err
	}
	return data, resp.Request.URL.String(), resp.Header, resp.StatusCode, nil
}

func resolveFinalURL(ctx context.Context, rawURL, proxy, ua string, cookies []NetscapeCookie) (string, error) {
	client := NewHTTPClient(proxy, 15*time.Second)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return rawURL, err
	}
	req.Header.Set("User-Agent", firstNonEmpty(ua, desktopUA))
	if ck := CookieHeaderForURL(cookies, rawURL); ck != "" {
		req.Header.Set("Cookie", ck)
	}
	resp, err := client.Do(req)
	if err != nil {
		return rawURL, err
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	_ = resp.Body.Close()
	return resp.Request.URL.String(), nil
}

// extractJSObject finds marker (e.g., "window._ROUTER_DATA") in HTML, locates the opening '{',
// and extracts the balanced JSON/JS object string.
func extractJSObject(page, marker string) (string, bool) {
	idx := strings.Index(page, marker)
	if idx < 0 {
		return "", false
	}
	rest := page[idx+len(marker):]
	start := strings.IndexByte(rest, '{')
	if start < 0 || start > 64 {
		return "", false
	}
	s := rest[start:]
	depth := 0
	inStr := false
	var quote byte
	escaped := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if inStr {
			if escaped {
				escaped = false
				continue
			}
			if c == '\\' {
				escaped = true
				continue
			}
			if c == quote {
				inStr = false
			}
			continue
		}
		switch c {
		case '"', '\'':
			inStr = true
			quote = c
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return s[:i+1], true
			}
		}
	}
	return "", false
}

// sanitizeJSJSON converts common JS-only tokens (undefined, NaN) outside strings into valid JSON null.
func sanitizeJSJSON(raw string) []byte {
	var b bytes.Buffer
	b.Grow(len(raw))
	inStr := false
	escaped := false
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if inStr {
			b.WriteByte(c)
			if escaped {
				escaped = false
			} else if c == '\\' {
				escaped = true
			} else if c == '"' {
				inStr = false
			}
			continue
		}
		if c == '"' {
			inStr = true
			b.WriteByte(c)
			continue
		}
		if strings.HasPrefix(raw[i:], "undefined") && isWordBoundary(raw, i, 9) {
			b.WriteString("null")
			i += 8
			continue
		}
		if strings.HasPrefix(raw[i:], "NaN") && isWordBoundary(raw, i, 3) {
			b.WriteString("null")
			i += 2
			continue
		}
		b.WriteByte(c)
	}
	return b.Bytes()
}

func isWordBoundary(s string, idx, n int) bool {
	if idx > 0 {
		prev := s[idx-1]
		if (prev >= 'a' && prev <= 'z') || (prev >= 'A' && prev <= 'Z') || (prev >= '0' && prev <= '9') || prev == '_' || prev == '$' {
			return false
		}
	}
	if idx+n < len(s) {
		next := s[idx+n]
		if (next >= 'a' && next <= 'z') || (next >= 'A' && next <= 'Z') || (next >= '0' && next <= '9') || next == '_' || next == '$' {
			return false
		}
	}
	return true
}

// probeMP4Header parses tkhd & stsd boxes from the first 64KB of an MP4 stream.
func probeMP4Header(data []byte) (width, height int, vcodec string) {
	pos := 0
	for {
		idx := bytes.Index(data[pos:], []byte("tkhd"))
		if idx < 0 {
			break
		}
		p := pos + idx
		if p < 4 || p+92 > len(data) {
			break
		}
		base := p - 4
		ver := data[base+8]
		off := base + 8 + 4 + 20 + 16
		if ver == 1 {
			off = base + 8 + 4 + 32 + 16
		}
		if off+44 > len(data) {
			break
		}
		matA := int32(binary.BigEndian.Uint32(data[off : off+4]))
		matB := int32(binary.BigEndian.Uint32(data[off+4 : off+8]))
		w := int(binary.BigEndian.Uint32(data[off+36:off+40]) >> 16)
		h := int(binary.BigEndian.Uint32(data[off+40:off+44]) >> 16)
		if w > 0 && h > 0 {
			if matA == 0 && matB != 0 {
				w, h = h, w
			}
			width, height = w, h
			break
		}
		pos = p + 4
	}
	codecs := map[string]string{
		"avc1": "h264", "avc3": "h264", "hvc1": "h265", "hev1": "h265", "av01": "av1", "vp09": "vp9",
	}
	pos = 0
	for {
		idx := bytes.Index(data[pos:], []byte("stsd"))
		if idx < 0 {
			break
		}
		p := pos + idx
		if p < 4 || p+20 > len(data) {
			break
		}
		tag := string(data[p+16 : p+20])
		if c, ok := codecs[tag]; ok {
			vcodec = c
			break
		}
		pos = p + 4
	}
	return
}

func stripHTMLToMarkdown(raw string) string {
	if raw == "" {
		return ""
	}
	s := reBRTag.ReplaceAllString(raw, "\n")
	s = reHTMLTag.ReplaceAllString(s, "")
	s = html.UnescapeString(s)
	lines := strings.Split(s, "\n")
	out := make([]string, 0, len(lines))
	blank := false
	for _, l := range lines {
		t := strings.TrimSpace(l)
		if t == "" {
			if !blank && len(out) > 0 {
				out = append(out, "")
				blank = true
			}
			continue
		}
		out = append(out, t)
		blank = false
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

func compactTitle(s, fallback string) string {
	t := strings.Join(strings.Fields(s), " ")
	if t == "" {
		return fallback
	}
	r := []rune(t)
	if len(r) > 100 {
		return string(r[:100])
	}
	return t
}

func asMap(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

func asSlice(v any) []any {
	s, _ := v.([]any)
	return s
}

func asStr(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case float64:
		if x == math.Trunc(x) {
			return strconv.FormatInt(int64(x), 10)
		}
		return strconv.FormatFloat(x, 'f', -1, 64)
	case json.Number:
		return x.String()
	}
	return ""
}

func asInt64(v any) int64 {
	switch x := v.(type) {
	case float64:
		return int64(x)
	case int64:
		return x
	case int:
		return int64(x)
	case string:
		n, _ := strconv.ParseInt(strings.TrimSpace(x), 10, 64)
		return n
	}
	return 0
}

func asFloat(v any) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case int64:
		return float64(x)
	case int:
		return float64(x)
	case string:
		f, _ := strconv.ParseFloat(strings.TrimSpace(x), 64)
		return f
	}
	return 0
}

func firstURL(list []any) string {
	for _, x := range list {
		if u := strings.TrimSpace(asStr(x)); strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "https://") {
			return u
		}
	}
	return ""
}

func allURLs(list []any) []string {
	var out []string
	seen := map[string]bool{}
	for _, x := range list {
		u := strings.TrimSpace(asStr(x))
		if (strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "https://")) && !seen[u] {
			seen[u] = true
			out = append(out, u)
		}
	}
	return out
}

func formatDirectStreamLabel(tag, vcodec string, size int64) string {
	parts := []string{firstNonEmpty(tag, "原画")}
	if fam := codecFamily(vcodec); fam != "" {
		parts = append(parts, fam)
	}
	if sz := fmtBytes(size); sz != "" {
		parts = append(parts, sz)
	}
	return strings.Join(parts, " · ")
}

// ---------------------------------------------------------------- 1. 抖音 (Douyin)

func extractDouyin(ctx context.Context, rawURL, proxy string, cookies []NetscapeCookie) (*NativeExtractResult, error) {
	hdrs := map[string]string{"User-Agent": mobileSafariUA, "Referer": "https://www.douyin.com/"}
	var awemeID string
	if m := reDouyinID.FindStringSubmatch(rawURL); len(m) >= 3 {
		awemeID = firstNonEmpty(m[1], m[2])
	}
	if awemeID == "" {
		resolved, err := resolveFinalURL(ctx, rawURL, proxy, mobileSafariUA, cookies)
		if err != nil {
			return nil, fmt.Errorf("解析抖音短链接失败：%w", err)
		}
		if m := reDouyinID.FindStringSubmatch(resolved); len(m) >= 3 {
			awemeID = firstNonEmpty(m[1], m[2])
		}
	}
	if awemeID == "" {
		return nil, errors.New("无法从链接中识别抖音作品 ID")
	}

	pageURL := fmt.Sprintf("https://www.iesdouyin.com/share/video/%s/", awemeID)
	var item map[string]any
	var lastReason string
	for attempt := 0; attempt < 3; attempt++ {
		body, _, _, _, err := httpFetch(ctx, pageURL, proxy, hdrs, cookies, "gfkadpd=1243,16720")
		if err != nil {
			if attempt == 2 {
				return nil, fmt.Errorf("访问抖音分享页失败：%w", err)
			}
			continue
		}
		rawObj, ok := extractJSObject(string(body), "window._ROUTER_DATA")
		if !ok {
			continue
		}
		var router map[string]any
		if json.Unmarshal(sanitizeJSJSON(rawObj), &router) != nil {
			continue
		}
		for _, v := range asMap(router["loaderData"]) {
			res := asMap(asMap(v)["videoInfoRes"])
			if res == nil {
				continue
			}
			if list := asSlice(res["item_list"]); len(list) > 0 {
				item = asMap(list[0])
				break
			}
			if fl := asSlice(res["filter_list"]); len(fl) > 0 {
				f0 := asMap(fl[0])
				lastReason = firstNonEmpty(asStr(f0["detail_msg"]), asStr(f0["filter_reason"]))
			}
		}
		if item != nil {
			break
		}
	}
	if item == nil {
		if lastReason != "" {
			return nil, fmt.Errorf("抖音未返回作品数据：%s", lastReason)
		}
		return nil, errors.New("抖音未返回作品数据（可能已删除、设为私密或需登录）")
	}

	desc := strings.TrimSpace(asStr(item["desc"]))
	author := asMap(item["author"])
	stats := asMap(item["statistics"])
	title := compactTitle(desc, "抖音_"+awemeID)
	webURL := fmt.Sprintf("https://www.douyin.com/video/%s", awemeID)
	post := PostMeta{
		Title:        title,
		Description:  desc,
		Author:       asStr(author["nickname"]),
		AuthorHandle: firstNonEmpty(asStr(author["unique_id"]), asStr(author["short_id"])),
		Platform:     "抖音",
		WebpageURL:   webURL,
		Timestamp:    asInt64(item["create_time"]),
		Likes:        asInt64(stats["digg_count"]),
		Comments:     asInt64(stats["comment_count"]),
	}

	// Optional background music
	var bgm *DirectStream
	if musicURL := firstURL(asSlice(asMap(asMap(item["music"])["play_url"])["url_list"])); musicURL != "" {
		ext := "m4a"
		if strings.Contains(strings.ToLower(musicURL), ".mp3") {
			ext = "mp3"
		}
		bgm = &DirectStream{
			FormatID: "music",
			Label:    "仅音频 · 背景音乐",
			Tag:      "背景音乐",
			Kind:     "audio",
			URL:      musicURL,
			Ext:      ext,
			ACodec:   ext,
			Headers:  hdrs,
		}
	}

	// Gallery / Note post
	if rawImgs := asSlice(item["images"]); len(rawImgs) > 0 {
		var imgs []GalleryImage
		for _, ri := range rawImgs {
			im := asMap(ri)
			urls := allURLs(asSlice(im["url_list"]))
			if len(urls) == 0 {
				continue
			}
			mainURL := urls[len(urls)-1]
			for _, u := range urls {
				if imageExtFromURL(u, "") == "jpg" {
					mainURL = u
				}
			}
			var alts []string
			for _, u := range urls {
				if u != mainURL {
					alts = append(alts, u)
				}
			}
			gi := GalleryImage{
				URL:     mainURL,
				AltURLs: alts,
				Ext:     imageExtFromURL(mainURL, "jpg"),
				Width:   int(asInt64(im["width"])),
				Height:  int(asInt64(im["height"])),
				Headers: hdrs,
			}
			if live := firstURL(asSlice(asMap(asMap(im["video"])["play_addr"])["url_list"])); live != "" {
				gi.LiveURL = strings.ReplaceAll(live, "/playwm/", "/play/")
				gi.LiveExt = "mp4"
			}
			imgs = append(imgs, gi)
		}
		if len(imgs) > 0 {
			return &NativeExtractResult{
				VKey:         "Douyin:" + awemeID,
				Platform:     "抖音",
				Post:         post,
				Thumbnail:    imgs[0].URL,
				Images:       imgs,
				BGM:          bgm,
				ExtraHeaders: hdrs,
				IsGallery:    true,
			}, nil
		}
	}

	// Video post
	vid := asMap(item["video"])
	cover := firstURL(asSlice(asMap(vid["cover"])["url_list"]))
	dur := asFloat(vid["duration"]) / 1000.0
	uri := strings.TrimSpace(asStr(asMap(vid["play_addr"])["uri"]))
	srcW, srcH := int(asInt64(vid["width"])), int(asInt64(vid["height"]))

	var streams []DirectStream
	if uri != "" {
		client := NewHTTPClient(proxy, 12*time.Second)
		seenSizes := map[int64]int{}
		for _, ratio := range []string{"540p", "720p", "1080p", "default"} {
			playURL := fmt.Sprintf("https://aweme.snssdk.com/aweme/v1/play/?video_id=%s&ratio=%s&line=0", url.QueryEscape(uri), ratio)
			req, _ := http.NewRequestWithContext(ctx, http.MethodGet, playURL, nil)
			req.Header.Set("User-Agent", mobileSafariUA)
			req.Header.Set("Referer", "https://www.douyin.com/")
			req.Header.Set("Range", "bytes=0-65535")
			resp, err := client.Do(req)
			if err != nil {
				continue
			}
			head, _ := io.ReadAll(io.LimitReader(resp.Body, 65536))
			cr := resp.Header.Get("Content-Range")
			cl := resp.ContentLength
			_ = resp.Body.Close()
			if resp.StatusCode >= 400 || len(head) < 64 {
				continue
			}
			var sz int64
			if m := reRangeTotal.FindStringSubmatch(cr); len(m) == 2 {
				sz, _ = strconv.ParseInt(m[1], 10, 64)
			} else if cl > 65536 {
				sz = cl
			}
			w, h, vc := probeMP4Header(head)
			if sz > 0 {
				if idx, dup := seenSizes[sz]; dup {
					if ratio == "default" {
						streams[idx].FormatID = "original"
						streams[idx].Tag = "原画"
						streams[idx].Label = formatDirectStreamLabel("原画", streams[idx].VCodec, sz)
					}
					continue
				}
			}
			if ratio == "default" && (w == 0 || h == 0) {
				w, h = srcW, srcH
			}
			shortSide := h
			if w > 0 && h > 0 && w < h {
				shortSide = w
			}
			tag := resLabel(shortSide)
			if ratio == "default" {
				tag = firstNonEmpty(resLabel(shortSide), "原画")
				if tag != "默认画质" {
					tag += " 原画"
				} else {
					tag = "原画"
				}
			}
			streams = append(streams, DirectStream{
				FormatID: ratio,
				Tag:      tag,
				Label:    formatDirectStreamLabel(tag, vc, sz),
				Kind:     "video",
				URL:      playURL,
				Ext:      "mp4",
				Width:    w,
				Height:   h,
				VCodec:   vc,
				ACodec:   "aac",
				Size:     sz,
				Headers:  hdrs,
			})
			if sz > 0 {
				seenSizes[sz] = len(streams) - 1
			}
		}
	}
	if len(streams) == 0 {
		if play := firstURL(asSlice(asMap(vid["play_addr"])["url_list"])); play != "" {
			cleanPlay := strings.ReplaceAll(play, "/playwm/", "/play/")
			shortSide := min(srcW, srcH)
			if shortSide <= 0 {
				shortSide = max(srcW, srcH)
			}
			tag := resLabel(shortSide)
			streams = append(streams, DirectStream{
				FormatID: "default",
				Tag:      tag,
				Label:    formatDirectStreamLabel(tag, "h264", 0),
				Kind:     "video",
				URL:      cleanPlay,
				Ext:      "mp4",
				Width:    srcW,
				Height:   srcH,
				VCodec:   "h264",
				ACodec:   "aac",
				Headers:  hdrs,
			})
		}
	}
	if len(streams) == 0 {
		return nil, errors.New("未找到抖音视频下载地址")
	}
	sort.SliceStable(streams, func(i, j int) bool {
		ri := min(streams[i].Width, streams[i].Height)
		rj := min(streams[j].Width, streams[j].Height)
		if ri != rj {
			return ri > rj
		}
		return streams[i].Size > streams[j].Size
	})

	return &NativeExtractResult{
		VKey:         "Douyin:" + awemeID,
		Platform:     "抖音",
		Post:         post,
		Thumbnail:    cover,
		Duration:     dur,
		Streams:      streams,
		BGM:          bgm,
		ExtraHeaders: hdrs,
	}, nil
}

// ---------------------------------------------------------------- 2. 快手 (Kuaishou)

func extractKuaishou(ctx context.Context, rawURL, proxy string, cookies []NetscapeCookie) (*NativeExtractResult, error) {
	deskHdrs := map[string]string{"User-Agent": desktopUA, "Referer": "https://www.kuaishou.com/"}
	mobHdrs := map[string]string{"User-Agent": mobileChromeUA, "Referer": "https://m.gifshow.com/"}

	pageURL := rawURL
	if !strings.Contains(rawURL, "/short-video/") && !strings.Contains(rawURL, "/fw/photo/") {
		if resolved, err := resolveFinalURL(ctx, rawURL, proxy, desktopUA, cookies); err == nil && resolved != "" {
			pageURL = resolved
		}
	}
	var photoID string
	if m := reKuaishouID.FindStringSubmatch(pageURL); len(m) >= 4 {
		photoID = firstNonEmpty(m[1], m[2], m[3])
	}
	if photoID == "" {
		return nil, errors.New("无法从链接中识别快手作品 ID")
	}

	// 1. Try desktop page window.__APOLLO_STATE__
	deskURL := fmt.Sprintf("https://www.kuaishou.com/short-video/%s", photoID)
	if body, _, _, status, err := httpFetch(ctx, deskURL, proxy, deskHdrs, cookies, ""); err == nil && status < 400 {
		if rawState, ok := extractJSObject(string(body), "window.__APOLLO_STATE__"); ok {
			var state map[string]any
			if json.Unmarshal(sanitizeJSJSON(rawState), &state) == nil {
				client := asMap(state["defaultClient"])
				photo := asMap(client["VisionVideoDetailPhoto:"+photoID])
				if photo == nil {
					for k, v := range client {
						if strings.HasPrefix(k, "VisionVideoDetailPhoto:") {
							photo = asMap(v)
							break
						}
					}
				}
				if photo != nil {
					var streams []DirectStream
					res := asMap(asMap(photo["videoResource"])["json"])
					for _, ck := range []struct{ key, vc string }{{"h264", "h264"}, {"hevc", "h265"}} {
						for _, aset := range asSlice(asMap(res[ck.key])["adaptationSet"]) {
							for _, repAny := range asSlice(asMap(aset)["representation"]) {
								rep := asMap(repAny)
								ru := strings.TrimSpace(asStr(rep["url"]))
								if ru == "" {
									continue
								}
								w, h := int(asInt64(rep["width"])), int(asInt64(rep["height"]))
								sz := asInt64(rep["fileSize"])
								tag := firstNonEmpty(asStr(rep["qualityLabel"]), resLabel(minPositive(w, h)))
								streams = append(streams, DirectStream{
									FormatID: ck.key + "-" + firstNonEmpty(asStr(rep["qualityType"]), asStr(rep["id"])),
									Tag:      tag,
									Label:    formatDirectStreamLabel(tag, ck.vc, sz),
									Kind:     "video",
									URL:      ru,
									Ext:      "mp4",
									Width:    w,
									Height:   h,
									FPS:      asFloat(rep["frameRate"]),
									VCodec:   ck.vc,
									ACodec:   "aac",
									Size:     sz,
									Headers:  deskHdrs,
								})
							}
						}
					}
					if len(streams) == 0 {
						for _, pair := range []struct{ k, vc string }{{"photoUrl", "h264"}, {"photoH265Url", "h265"}} {
							if u := strings.TrimSpace(asStr(photo[pair.k])); strings.HasPrefix(u, "http") {
								streams = append(streams, DirectStream{
									FormatID: pair.k, Tag: "默认画质", Label: formatDirectStreamLabel("默认画质", pair.vc, 0),
									Kind: "video", URL: u, Ext: "mp4", VCodec: pair.vc, ACodec: "aac", Headers: deskHdrs,
								})
							}
						}
					}
					if len(streams) > 0 {
						var authorName string
						for k, v := range client {
							if strings.HasPrefix(k, "VisionVideoDetailAuthor:") {
								authorName = asStr(asMap(v)["name"])
								break
							}
						}
						caption := strings.TrimSpace(asStr(photo["caption"]))
						sortStreamsDesc(streams)
						return &NativeExtractResult{
							VKey:     "Kuaishou:" + photoID,
							Platform: "快手",
							Post: PostMeta{
								Title:       compactTitle(caption, "快手_"+photoID),
								Description: caption,
								Author:      authorName,
								Platform:    "快手",
								WebpageURL:  deskURL,
								Timestamp:   asInt64(photo["timestamp"]) / 1000,
								Likes:       asInt64(photo["realLikeCount"]),
							},
							Thumbnail:    asStr(photo["coverUrl"]),
							Duration:     asFloat(photo["duration"]) / 1000.0,
							Streams:      streams,
							ExtraHeaders: deskHdrs,
						}, nil
					}
				}
			}
		}
	}

	// 2. Mobile share page fallback (works for both videos AND photo atlas!)
	mobURL := fmt.Sprintf("https://m.gifshow.com/fw/photo/%s", photoID)
	body, _, _, _, err := httpFetch(ctx, mobURL, proxy, mobHdrs, cookies, "")
	if err != nil {
		return nil, fmt.Errorf("访问快手分享页失败：%w", err)
	}
	pageStr := string(body)
	rawState, ok := extractJSObject(pageStr, "window.INIT_STATE")
	if !ok {
		if strings.Contains(strings.ToLower(pageStr), "captcha") {
			return nil, errors.New("快手要求人机验证，请在「账号中心」登录快手或稍后重试")
		}
		return nil, errors.New("快手未返回作品数据（可能已删除、私密或触发验证）")
	}
	var state map[string]any
	if err := json.Unmarshal(sanitizeJSJSON(rawState), &state); err != nil {
		return nil, fmt.Errorf("解析快手数据失败：%w", err)
	}
	var photo map[string]any
	for _, v := range state {
		m := asMap(v)
		if p := asMap(m["photo"]); p != nil && asStr(p["photoId"]) != "" {
			photo = p
			break
		}
	}
	if photo == nil {
		return nil, errors.New("快手未返回作品数据（可能已删除或设为私密）")
	}

	caption := strings.TrimSpace(asStr(photo["caption"]))
	post := PostMeta{
		Title:       compactTitle(caption, "快手_"+photoID),
		Description: caption,
		Author:      asStr(photo["userName"]),
		Platform:    "快手",
		WebpageURL:  deskURL,
		Timestamp:   asInt64(photo["timestamp"]) / 1000,
		Likes:       asInt64(photo["likeCount"]),
	}
	var cover string
	if covers := asSlice(photo["coverUrls"]); len(covers) > 0 {
		cover = asStr(asMap(covers[0])["url"])
	}

	// Check atlas (快手图集)
	atlas := extractKuaishouAtlas(photo)
	photoType := strings.ToUpper(asStr(photo["photoType"]))
	if (photoType != "" && photoType != "VIDEO") || (len(atlas) > 0 && len(asSlice(photo["mainMvUrls"])) == 0) {
		if res := buildKuaishouGallery(photoID, post, cover, atlas, mobHdrs); res != nil {
			return res, nil
		}
	}

	// Video streams
	var streams []DirectStream
	for _, aset := range asSlice(asMap(photo["manifest"])["adaptationSet"]) {
		for _, repAny := range asSlice(asMap(aset)["representation"]) {
			rep := asMap(repAny)
			ru := strings.TrimSpace(asStr(rep["url"]))
			if ru == "" {
				continue
			}
			w, h := int(asInt64(rep["width"])), int(asInt64(rep["height"]))
			sz := asInt64(rep["fileSize"])
			vc := asStr(rep["videoCodec"])
			if vc == "avc" {
				vc = "h264"
			} else if vc == "hevc" {
				vc = "h265"
			}
			tag := firstNonEmpty(asStr(rep["qualityLabel"]), resLabel(minPositive(w, h)))
			streams = append(streams, DirectStream{
				FormatID: firstNonEmpty(vc, "v") + "-" + firstNonEmpty(asStr(rep["qualityType"]), asStr(rep["id"])),
				Tag:      tag,
				Label:    formatDirectStreamLabel(tag, vc, sz),
				Kind:     "video",
				URL:      ru,
				Ext:      "mp4",
				Width:    w,
				Height:   h,
				FPS:      asFloat(rep["frameRate"]),
				VCodec:   vc,
				ACodec:   "aac",
				Size:     sz,
				Headers:  mobHdrs,
			})
		}
	}
	if len(streams) == 0 {
		if mvs := asSlice(photo["mainMvUrls"]); len(mvs) > 0 {
			if u := strings.TrimSpace(asStr(asMap(mvs[0])["url"])); strings.HasPrefix(u, "http") {
				w, h := int(asInt64(photo["width"])), int(asInt64(photo["height"]))
				tag := resLabel(minPositive(w, h))
				streams = append(streams, DirectStream{
					FormatID: "main", Tag: tag, Label: formatDirectStreamLabel(tag, "h264", 0),
					Kind: "video", URL: u, Ext: "mp4", Width: w, Height: h, ACodec: "aac", Headers: mobHdrs,
				})
			}
		}
	}
	if len(streams) == 0 && len(atlas) > 0 {
		if res := buildKuaishouGallery(photoID, post, cover, atlas, mobHdrs); res != nil {
			return res, nil
		}
	}
	if len(streams) == 0 {
		return nil, errors.New("未找到快手视频或图集地址")
	}
	sortStreamsDesc(streams)
	return &NativeExtractResult{
		VKey:         "Kuaishou:" + photoID,
		Platform:     "快手",
		Post:         post,
		Thumbnail:    cover,
		Duration:     asFloat(photo["duration"]) / 1000.0,
		Streams:      streams,
		ExtraHeaders: mobHdrs,
	}, nil
}

func extractKuaishouAtlas(photo map[string]any) map[string]any {
	for _, k := range []string{"ext_params", "extParams"} {
		if a := asMap(asMap(photo[k])["atlas"]); len(a) > 0 {
			return a
		}
	}
	if a := asMap(photo["atlas"]); len(a) > 0 {
		return a
	}
	return nil
}

func buildKuaishouGallery(photoID string, post PostMeta, cover string, atlas map[string]any, hdrs map[string]string) *NativeExtractResult {
	var cdns []string
	seenCDN := map[string]bool{}
	addCDN := func(c string) {
		c = strings.Trim(strings.TrimSpace(c), "/")
		if c != "" && !seenCDN[c] {
			seenCDN[c] = true
			cdns = append(cdns, c)
		}
	}
	if list := asSlice(atlas["cdn"]); len(list) > 0 {
		for _, c := range list {
			addCDN(asStr(c))
		}
	} else if s := asStr(atlas["cdn"]); s != "" {
		addCDN(s)
	}
	for _, c := range asSlice(atlas["cdnList"]) {
		addCDN(asStr(asMap(c)["cdn"]))
	}
	if len(cdns) == 0 {
		cdns = []string{"p2.a.yximgs.com"}
	}

	sizes := asSlice(atlas["size"])
	var imgs []GalleryImage
	for i, pAny := range asSlice(atlas["list"]) {
		p := strings.TrimSpace(asStr(pAny))
		if p == "" {
			continue
		}
		var urls []string
		if strings.HasPrefix(p, "http") {
			urls = []string{p}
		} else {
			for _, c := range cdns {
				urls = append(urls, "https://"+c+"/"+strings.TrimLeft(p, "/"))
			}
		}
		var w, h int
		if i < len(sizes) {
			sm := asMap(sizes[i])
			w, h = int(asInt64(sm["w"])), int(asInt64(sm["h"]))
		}
		imgs = append(imgs, GalleryImage{
			URL:     urls[0],
			AltURLs: urls[1:],
			Ext:     imageExtFromURL(urls[0], "jpg"),
			Width:   w,
			Height:  h,
			Headers: hdrs,
		})
	}
	if len(imgs) == 0 {
		return nil
	}
	var bgm *DirectStream
	if mus := strings.TrimSpace(asStr(atlas["music"])); mus != "" {
		murl := mus
		if !strings.HasPrefix(murl, "http") {
			murl = "https://" + cdns[0] + "/" + strings.TrimLeft(mus, "/")
		}
		ext := "m4a"
		if strings.Contains(strings.ToLower(murl), ".mp3") {
			ext = "mp3"
		}
		bgm = &DirectStream{
			FormatID: "music", Label: "仅音频 · 背景音乐", Tag: "背景音乐",
			Kind: "audio", URL: murl, Ext: ext, ACodec: ext, Headers: hdrs,
		}
	}
	return &NativeExtractResult{
		VKey:         "Kuaishou:" + photoID,
		Platform:     "快手",
		Post:         post,
		Thumbnail:    firstNonEmpty(cover, imgs[0].URL),
		Images:       imgs,
		BGM:          bgm,
		ExtraHeaders: hdrs,
		IsGallery:    true,
	}
}

// ---------------------------------------------------------------- 3. 小红书 (XiaoHongShu)

func extractXiaoHongShu(ctx context.Context, rawURL, proxy string, cookies []NetscapeCookie) (*NativeExtractResult, error) {
	hdrs := map[string]string{"User-Agent": desktopUA, "Referer": "https://www.xiaohongshu.com/"}
	targetURL := rawURL
	var noteID string
	if m := reXHSID.FindStringSubmatch(targetURL); len(m) == 2 {
		noteID = m[1]
	}
	if noteID == "" {
		resolved, err := resolveFinalURL(ctx, rawURL, proxy, desktopUA, cookies)
		if err != nil {
			return nil, fmt.Errorf("解析小红书短链接失败：%w", err)
		}
		targetURL = resolved
		if m := reXHSID.FindStringSubmatch(targetURL); len(m) == 2 {
			noteID = m[1]
		}
	}
	if noteID == "" {
		return nil, errors.New("无法识别小红书笔记 ID（请从 App/网页「分享」复制完整链接）")
	}

	body, finalURL, _, _, err := httpFetch(ctx, targetURL, proxy, hdrs, cookies, "")
	if err != nil {
		return nil, fmt.Errorf("访问小红书笔记页失败：%w", err)
	}
	pageStr := string(body)
	rawState, ok := extractJSObject(pageStr, "window.__INITIAL_STATE__")
	if !ok {
		if strings.Contains(strings.ToLower(finalURL), "/login") {
			return nil, errors.New("小红书要求登录后才能查看此笔记，请先在「账号中心」登录小红书")
		}
		return nil, errors.New("小红书未返回笔记内容（链接需带完整 xsec_token，或先在账号中心登录小红书）")
	}
	var state map[string]any
	if err := json.Unmarshal(sanitizeJSJSON(rawState), &state); err != nil {
		return nil, fmt.Errorf("解析小红书页面数据失败：%w", err)
	}
	detailMap := asMap(asMap(state["note"])["noteDetailMap"])
	note := asMap(asMap(detailMap[noteID])["note"])
	if note == nil {
		for _, v := range detailMap {
			if n := asMap(asMap(v)["note"]); len(n) > 0 {
				note = n
				break
			}
		}
	}
	if len(note) == 0 {
		return nil, errors.New("小红书未返回笔记内容：请使用带 xsec_token 的分享链接，或在「账号中心」登录小红书")
	}

	user := asMap(note["user"])
	inter := asMap(note["interactInfo"])
	rawTitle := strings.TrimSpace(asStr(note["title"]))
	desc := strings.TrimSpace(asStr(note["desc"]))
	title := compactTitle(firstNonEmpty(rawTitle, desc), "小红书_"+noteID)
	var tags []string
	for _, t := range asSlice(note["tagList"]) {
		if n := strings.TrimSpace(asStr(asMap(t)["name"])); n != "" {
			tags = append(tags, n)
		}
	}
	post := PostMeta{
		Title:       title,
		Description: desc,
		Author:      firstNonEmpty(asStr(user["nickname"]), asStr(user["nickName"])),
		Platform:    "小红书",
		WebpageURL:  finalURL,
		Timestamp:   asInt64(note["time"]) / 1000,
		Likes:       asInt64(inter["likedCount"]),
		Comments:    asInt64(inter["commentCount"]),
		Tags:        tags,
	}

	// Video note
	if strings.EqualFold(asStr(note["type"]), "video") {
		streamMap := asMap(asMap(asMap(note["video"])["media"])["stream"])
		var streams []DirectStream
		for codecKey, arrAny := range streamMap {
			for _, stAny := range asSlice(arrAny) {
				st := asMap(stAny)
				var urls []string
				if u := strings.TrimSpace(asStr(st["masterUrl"])); strings.HasPrefix(u, "http") {
					urls = append(urls, u)
				}
				urls = append(urls, allURLs(asSlice(st["backupUrls"]))...)
				if len(urls) == 0 {
					continue
				}
				w, h := int(asInt64(st["width"])), int(asInt64(st["height"]))
				sz := asInt64(st["size"])
				vc := firstNonEmpty(asStr(st["videoCodec"]), codecKey)
				tag := resLabel(minPositive(w, h))
				streams = append(streams, DirectStream{
					FormatID: fmt.Sprintf("%s-%d", codecKey, len(streams)),
					Tag:      tag,
					Label:    formatDirectStreamLabel(tag, vc, sz),
					Kind:     "video",
					URL:      urls[0],
					AltURLs:  urls[1:],
					Ext:      "mp4",
					Width:    w,
					Height:   h,
					FPS:      asFloat(st["fps"]),
					VCodec:   vc,
					ACodec:   firstNonEmpty(asStr(st["audioCodec"]), "aac"),
					Size:     sz,
					Headers:  hdrs,
				})
			}
		}
		if len(streams) > 0 {
			sortStreamsDesc(streams)
			var cover string
			if il := asSlice(note["imageList"]); len(il) > 0 {
				cover = firstNonEmpty(asStr(asMap(il[0])["urlDefault"]), asStr(asMap(il[0])["url"]))
			}
			return &NativeExtractResult{
				VKey:         "XiaoHongShu:" + noteID,
				Platform:     "小红书",
				Post:         post,
				Thumbnail:    cover,
				Duration:     asFloat(asMap(asMap(note["video"])["capa"])["duration"]),
				Streams:      streams,
				ExtraHeaders: hdrs,
			}, nil
		}
	}

	// Gallery / Image note (supports Live Photo!)
	var imgs []GalleryImage
	for _, ri := range asSlice(note["imageList"]) {
		im := asMap(ri)
		shown := firstNonEmpty(asStr(im["urlDefault"]), asStr(im["url"]))
		if shown == "" {
			for _, inf := range asSlice(im["infoList"]) {
				if u := asStr(asMap(inf)["url"]); u != "" {
					shown = u
					break
				}
			}
		}
		if shown == "" {
			continue
		}
		if strings.HasPrefix(shown, "http://") {
			shown = "https://" + shown[7:]
		}
		// Extract original high-res image token -> sns-img-bd.xhscdn.com/<token>?imageView2/format/jpg
		token := extractXHSToken(shown)
		var urls []string
		ext := imageExtFromURL(shown, "webp")
		if token != "" {
			urls = append(urls,
				"https://sns-img-bd.xhscdn.com/"+token+"?imageView2/format/jpg",
				"https://ci.xiaohongshu.com/"+token+"?imageView2/format/jpg",
				"https://sns-img-bd.xhscdn.com/"+token,
			)
			ext = "jpg"
		}
		urls = append(urls, shown)
		gi := GalleryImage{
			URL:     urls[0],
			AltURLs: urls[1:],
			Ext:     ext,
			Width:   int(asInt64(im["width"])),
			Height:  int(asInt64(im["height"])),
			Headers: hdrs,
		}
		if lp, _ := im["livePhoto"].(bool); lp {
			stMap := asMap(im["stream"])
			for _, ck := range []string{"h264", "h265"} {
				for _, sItem := range asSlice(stMap[ck]) {
					sm := asMap(sItem)
					if lu := firstNonEmpty(asStr(sm["masterUrl"]), firstURL(asSlice(sm["backupUrls"]))); lu != "" {
						gi.LiveURL = lu
						gi.LiveExt = "mp4"
						break
					}
				}
				if gi.LiveURL != "" {
					break
				}
			}
		}
		imgs = append(imgs, gi)
	}
	if len(imgs) == 0 {
		return nil, errors.New("小红书笔记中未提取到图片或视频")
	}
	return &NativeExtractResult{
		VKey:         "XiaoHongShu:" + noteID,
		Platform:     "小红书",
		Post:         post,
		Thumbnail:    imgs[0].URL,
		Images:       imgs,
		ExtraHeaders: hdrs,
		IsGallery:    true,
	}, nil
}

func extractXHSToken(shown string) string {
	noQuery := strings.SplitN(shown, "?", 2)[0]
	parts := strings.Split(noQuery, "/")
	if len(parts) <= 5 {
		return ""
	}
	joined := strings.Join(parts[5:], "/")
	return strings.SplitN(joined, "!", 2)[0]
}

// ---------------------------------------------------------------- 4. TikTok Photo Mode

func extractTikTokPhoto(ctx context.Context, rawURL, proxy string, cookies []NetscapeCookie) (*NativeExtractResult, error) {
	hdrs := map[string]string{"User-Agent": desktopUA, "Referer": "https://www.tiktok.com/"}
	body, finalURL, _, _, err := httpFetch(ctx, rawURL, proxy, hdrs, cookies, "")
	if err != nil {
		return nil, fmt.Errorf("访问 TikTok 页面失败：%w", err)
	}
	pageStr := string(body)
	const marker = `id="__UNIVERSAL_DATA_FOR_REHYDRATION__"`
	idx := strings.Index(pageStr, marker)
	if idx < 0 {
		return extractGenericSocialPost(ctx, finalURL, "TikTok", proxy, cookies)
	}
	rest := pageStr[idx:]
	gt := strings.IndexByte(rest, '>')
	end := strings.Index(rest, "</script>")
	if gt < 0 || end <= gt {
		return extractGenericSocialPost(ctx, finalURL, "TikTok", proxy, cookies)
	}
	var root map[string]any
	if err := json.Unmarshal([]byte(rest[gt+1:end]), &root); err != nil {
		return extractGenericSocialPost(ctx, finalURL, "TikTok", proxy, cookies)
	}
	scope := asMap(root["__DEFAULT_SCOPE__"])
	detail := asMap(scope["webapp.video-detail"])
	item := asMap(asMap(detail["itemInfo"])["itemStruct"])
	if len(item) == 0 {
		return extractGenericSocialPost(ctx, finalURL, "TikTok", proxy, cookies)
	}

	itemID := firstNonEmpty(asStr(item["id"]), "tiktok")
	desc := strings.TrimSpace(asStr(item["desc"]))
	author := asMap(item["author"])
	stats := asMap(item["stats"])
	post := PostMeta{
		Title:        compactTitle(desc, firstNonEmpty(asStr(author["nickname"]), "TikTok")+" 的图文"),
		Description:  desc,
		Author:       asStr(author["nickname"]),
		AuthorHandle: asStr(author["uniqueId"]),
		Platform:     "TikTok",
		WebpageURL:   finalURL,
		Timestamp:    asInt64(item["createTime"]),
		Likes:        asInt64(stats["diggCount"]),
		Comments:     asInt64(stats["commentCount"]),
		Reposts:      asInt64(stats["shareCount"]),
	}

	var imgs []GalleryImage
	for _, ri := range asSlice(asMap(item["imagePost"])["images"]) {
		im := asMap(ri)
		urls := allURLs(asSlice(asMap(im["imageURL"])["urlList"]))
		if len(urls) == 0 {
			continue
		}
		sort.SliceStable(urls, func(i, j int) bool {
			return imageExtFromURL(urls[i], "") == "jpg" && imageExtFromURL(urls[j], "") != "jpg"
		})
		imgs = append(imgs, GalleryImage{
			URL:     urls[0],
			AltURLs: urls[1:],
			Ext:     imageExtFromURL(urls[0], "jpg"),
			Width:   int(asInt64(im["imageWidth"])),
			Height:  int(asInt64(im["imageHeight"])),
			Headers: hdrs,
		})
	}
	if len(imgs) == 0 {
		return nil, nil // Not a photo post; let yt-dlp handle video
	}
	var bgm *DirectStream
	if murl := strings.TrimSpace(asStr(asMap(item["music"])["playUrl"])); strings.HasPrefix(murl, "http") {
		bgm = &DirectStream{
			FormatID: "music", Label: "仅音频 · 背景音乐", Tag: "背景音乐",
			Kind: "audio", URL: murl, Ext: "mp3", ACodec: "mp3", Headers: hdrs,
		}
	}
	return &NativeExtractResult{
		VKey:         "TikTok:" + itemID,
		Platform:     "TikTok",
		Post:         post,
		Thumbnail:    imgs[0].URL,
		Images:       imgs,
		BGM:          bgm,
		ExtraHeaders: hdrs,
		IsGallery:    true,
	}, nil
}

// ---------------------------------------------------------------- 5. X / Twitter (图文 + 纯文 + 视频兜底)

func extractTwitterPost(ctx context.Context, rawURL, proxy string, cookies []NetscapeCookie) (*NativeExtractResult, error) {
	m := reTwitterURL.FindStringSubmatch(rawURL)
	if len(m) < 2 {
		return nil, nil
	}
	twID := m[1]
	hdrs := map[string]string{"User-Agent": desktopUA, "Accept": "application/json"}

	// Primary: FxTwitter JSON API (returns full text, orig photos, videos, quote tweet cleanly without auth)
	apiURL := "https://api.fxtwitter.com/status/" + twID
	body, _, _, status, err := httpFetch(ctx, apiURL, proxy, hdrs, nil, "")
	if err == nil && status == http.StatusOK {
		var resp struct {
			Code  int `json:"code"`
			Tweet struct {
				ID        string `json:"id"`
				URL       string `json:"url"`
				Text      string `json:"text"`
				CreatedTS int64  `json:"created_timestamp"`
				Likes     int64  `json:"likes"`
				Retweets  int64  `json:"retweets"`
				Replies   int64  `json:"replies"`
				Author    struct {
					Name       string `json:"name"`
					ScreenName string `json:"screen_name"`
					URL        string `json:"url"`
				} `json:"author"`
				Media struct {
					Photos []struct {
						URL    string `json:"url"`
						Width  int    `json:"width"`
						Height int    `json:"height"`
					} `json:"photos"`
					Videos []struct {
						URL          string  `json:"url"`
						ThumbnailURL string  `json:"thumbnail_url"`
						Duration     float64 `json:"duration"`
						Width        int     `json:"width"`
						Height       int     `json:"height"`
					} `json:"videos"`
				} `json:"media"`
				Quote *struct {
					Text   string `json:"text"`
					Author struct {
						Name       string `json:"name"`
						ScreenName string `json:"screen_name"`
					} `json:"author"`
				} `json:"quote"`
			} `json:"tweet"`
		}
		if json.Unmarshal(body, &resp) == nil && resp.Tweet.ID != "" {
			tw := resp.Tweet
			post := PostMeta{
				Title:        compactTitle(tw.Text, firstNonEmpty(tw.Author.Name, "X")+" 的推文"),
				Description:  tw.Text,
				Author:       tw.Author.Name,
				AuthorHandle: tw.Author.ScreenName,
				AuthorURL:    tw.Author.URL,
				Platform:     "X",
				WebpageURL:   firstNonEmpty(tw.URL, fmt.Sprintf("https://x.com/i/status/%s", twID)),
				Timestamp:    tw.CreatedTS,
				Likes:        tw.Likes,
				Comments:     tw.Replies,
				Reposts:      tw.Retweets,
			}
			if tw.Quote != nil {
				post.QuotedAuthor = firstNonEmpty(tw.Quote.Author.Name, tw.Quote.Author.ScreenName)
				post.QuotedText = tw.Quote.Text
			}

			var imgs []GalleryImage
			for _, p := range tw.Media.Photos {
				if p.URL == "" {
					continue
				}
				origURL, alts, ext := twitterOrigPhotoURL(p.URL)
				imgs = append(imgs, GalleryImage{
					URL: origURL, AltURLs: alts, Ext: ext, Width: p.Width, Height: p.Height,
				})
			}
			var streams []DirectStream
			var dur float64
			var thumb string
			for idx, v := range tw.Media.Videos {
				if v.URL == "" {
					continue
				}
				if dur == 0 {
					dur = v.Duration
				}
				if thumb == "" {
					thumb = v.ThumbnailURL
				}
				tag := resLabel(minPositive(v.Width, v.Height))
				streams = append(streams, DirectStream{
					FormatID: fmt.Sprintf("x-vid-%d", idx),
					Tag:      tag,
					Label:    formatDirectStreamLabel(tag, "h264", 0),
					Kind:     "video",
					URL:      v.URL,
					Ext:      "mp4",
					Width:    v.Width,
					Height:   v.Height,
					VCodec:   "h264",
					ACodec:   "aac",
				})
			}

			// If video-only and streams found (yt-dlp fallback), return video; otherwise return gallery/post Markdown+screenshot!
			if len(imgs) == 0 && len(streams) > 0 {
				return &NativeExtractResult{
					VKey:      "Twitter:" + twID,
					Platform:  "X",
					Post:      post,
					Thumbnail: thumb,
					Duration:  dur,
					Streams:   streams,
				}, nil
			}
			if thumb == "" && len(imgs) > 0 {
				thumb = imgs[0].URL
			}
			return &NativeExtractResult{
				VKey:      "Twitter:" + twID,
				Platform:  "X",
				Post:      post,
				Thumbnail: thumb,
				Images:    imgs,
				Streams:   streams,
				IsGallery: true,
			}, nil
		}
	}

	// Fallback: Twitter official syndication endpoint
	synURL := fmt.Sprintf("https://cdn.syndication.twimg.com/tweet-result?id=%s&lang=zh&token=sift", twID)
	body, _, _, status, err = httpFetch(ctx, synURL, proxy, hdrs, cookies, "")
	if err == nil && status == http.StatusOK {
		var st map[string]any
		if json.Unmarshal(body, &st) == nil && asStr(st["text"]) != "" {
			user := asMap(st["user"])
			text := strings.TrimSpace(asStr(st["text"]))
			var imgs []GalleryImage
			for _, pAny := range asSlice(st["photos"]) {
				pm := asMap(pAny)
				if u := asStr(pm["url"]); u != "" {
					orig, alts, ext := twitterOrigPhotoURL(u)
					imgs = append(imgs, GalleryImage{
						URL: orig, AltURLs: alts, Ext: ext,
						Width: int(asInt64(pm["width"])), Height: int(asInt64(pm["height"])),
					})
				}
			}
			post := PostMeta{
				Title:        compactTitle(text, firstNonEmpty(asStr(user["name"]), "X")+" 的推文"),
				Description:  text,
				Author:       asStr(user["name"]),
				AuthorHandle: asStr(user["screen_name"]),
				Platform:     "X",
				WebpageURL:   fmt.Sprintf("https://x.com/i/status/%s", twID),
				Likes:        asInt64(st["favorite_count"]),
			}
			thumb := ""
			if len(imgs) > 0 {
				thumb = imgs[0].URL
			}
			return &NativeExtractResult{
				VKey:      "Twitter:" + twID,
				Platform:  "X",
				Post:      post,
				Thumbnail: thumb,
				Images:    imgs,
				IsGallery: true,
			}, nil
		}
	}

	return extractGenericSocialPost(ctx, rawURL, "X", proxy, cookies)
}

func twitterOrigPhotoURL(raw string) (orig string, alts []string, ext string) {
	ext = imageExtFromURL(raw, "jpg")
	noQ := strings.SplitN(raw, "?", 2)[0]
	if dot := strings.LastIndex(noQ, "."); dot > strings.LastIndex(noQ, "/") {
		base := noQ[:dot]
		return fmt.Sprintf("%s?format=%s&name=orig", base, ext),
			[]string{fmt.Sprintf("%s?format=%s&name=4096x4096", base, ext), raw}, ext
	}
	return raw, nil, ext
}

// ---------------------------------------------------------------- 6. 微博 (Weibo 图文 + 长文 + 实况 + 视频)

func extractWeiboPost(ctx context.Context, rawURL, proxy string, cookies []NetscapeCookie) (*NativeExtractResult, error) {
	m := reWeiboURL.FindStringSubmatch(rawURL)
	if len(m) < 5 {
		return nil, nil
	}
	wbID := firstNonEmpty(m[1], m[2], m[3], m[4])
	hdrs := map[string]string{
		"User-Agent":       desktopUA,
		"Referer":          "https://weibo.com/",
		"X-Requested-With": "XMLHttpRequest",
		"Accept":           "application/json, text/plain, */*",
	}
	imgHdrs := map[string]string{"User-Agent": desktopUA, "Referer": "https://weibo.com/"}

	// 1. Desktop Ajax API
	var data map[string]any
	if body, _, _, status, err := httpFetch(ctx, "https://weibo.com/ajax/statuses/show?id="+url.QueryEscape(wbID), proxy, hdrs, cookies, ""); err == nil && status == http.StatusOK {
		var obj map[string]any
		if json.Unmarshal(body, &obj) == nil && asStr(obj["idstr"]) != "" {
			data = obj
		}
	}
	// 2. Mobile API fallback (often works without login!)
	if data == nil {
		mobHdrs := map[string]string{"User-Agent": mobileSafariUA, "Referer": "https://m.weibo.cn/", "X-Requested-With": "XMLHttpRequest"}
		if body, _, _, status, err := httpFetch(ctx, "https://m.weibo.cn/statuses/show?id="+url.QueryEscape(wbID), proxy, mobHdrs, cookies, ""); err == nil && status == http.StatusOK {
			var wrap map[string]any
			if json.Unmarshal(body, &wrap) == nil {
				if d := asMap(wrap["data"]); len(d) > 0 {
					data = d
				}
			}
		}
	}
	if data == nil {
		return extractGenericSocialPost(ctx, rawURL, "微博", proxy, cookies)
	}

	user := asMap(data["user"])
	text := firstNonEmpty(strings.TrimSpace(asStr(data["text_raw"])), stripHTMLToMarkdown(asStr(data["text"])))
	// Fetch longText if truncated
	if isLong, _ := data["isLongText"].(bool); isLong {
		idStr := firstNonEmpty(asStr(data["mblogid"]), asStr(data["idstr"]), wbID)
		if lbody, _, _, lstat, lerr := httpFetch(ctx, "https://weibo.com/ajax/statuses/longtext?id="+url.QueryEscape(idStr), proxy, hdrs, cookies, ""); lerr == nil && lstat == http.StatusOK {
			var lobj map[string]any
			if json.Unmarshal(lbody, &lobj) == nil {
				if lt := strings.TrimSpace(asStr(asMap(lobj["data"])["longTextContent"])); lt != "" {
					text = lt
				}
			}
		}
	}

	var imgs []GalleryImage
	// Desktop pic_infos map ordered by pic_ids
	picInfos := asMap(data["pic_infos"])
	if len(picInfos) > 0 {
		picIDs := asSlice(data["pic_ids"])
		if len(picIDs) == 0 {
			for k := range picInfos {
				picIDs = append(picIDs, k)
			}
		}
		for _, idAny := range picIDs {
			pi := asMap(picInfos[asStr(idAny)])
			if pi == nil {
				continue
			}
			var urls []string
			var w, h int
			for _, sizeKey := range []string{"largest", "original", "mw2000", "large", "bmiddle"} {
				sz := asMap(pi[sizeKey])
				if u := strings.TrimSpace(asStr(sz["url"])); strings.HasPrefix(u, "http") {
					if w == 0 {
						w, h = int(asInt64(sz["width"])), int(asInt64(sz["height"]))
					}
					urls = append(urls, u)
				}
			}
			if len(urls) == 0 {
				continue
			}
			gi := GalleryImage{
				URL: urls[0], AltURLs: urls[1:], Ext: imageExtFromURL(urls[0], "jpg"),
				Width: w, Height: h, Headers: imgHdrs,
			}
			if lv := strings.TrimSpace(asStr(pi["video"])); strings.HasPrefix(lv, "http") {
				gi.LiveURL = lv
				gi.LiveExt = "mp4"
			}
			imgs = append(imgs, gi)
		}
	}
	// Mobile pics array fallback
	if len(imgs) == 0 {
		for _, pAny := range asSlice(data["pics"]) {
			pm := asMap(pAny)
			large := asMap(pm["large"])
			u := firstNonEmpty(asStr(large["url"]), asStr(pm["url"]))
			if u == "" {
				continue
			}
			var alts []string
			if u2 := asStr(pm["url"]); u2 != "" && u2 != u {
				alts = append(alts, u2)
			}
			imgs = append(imgs, GalleryImage{
				URL: u, AltURLs: alts, Ext: imageExtFromURL(u, "jpg"), Headers: imgHdrs,
			})
		}
	}

	// Video stream check (page_info.media_info)
	var streams []DirectStream
	if mi := asMap(asMap(data["page_info"])["media_info"]); len(mi) > 0 {
		for _, k := range []string{"mp4_720p_mp4", "stream_url_hd", "mp4_hd_url", "stream_url", "mp4_sd_url"} {
			if u := strings.TrimSpace(asStr(mi[k])); strings.HasPrefix(u, "http") {
				tag := "高清"
				if strings.Contains(k, "720") {
					tag = "720P"
				} else if strings.Contains(k, "sd") {
					tag = "标清"
				}
				streams = append(streams, DirectStream{
					FormatID: k, Tag: tag, Label: formatDirectStreamLabel(tag, "h264", 0),
					Kind: "video", URL: u, Ext: "mp4", VCodec: "h264", ACodec: "aac", Headers: imgHdrs,
				})
			}
		}
	}

	authorName := asStr(user["screen_name"])
	post := PostMeta{
		Title:       compactTitle(text, firstNonEmpty(authorName, "微博")+" 的微博"),
		Description: text,
		Author:      authorName,
		Platform:    "微博",
		WebpageURL:  rawURL,
		Likes:       asInt64(data["attitudes_count"]),
		Comments:    asInt64(data["comments_count"]),
		Reposts:     asInt64(data["reposts_count"]),
	}
	if len(imgs) == 0 && len(streams) > 0 {
		return &NativeExtractResult{
			VKey:         "Weibo:" + firstNonEmpty(asStr(data["idstr"]), wbID),
			Platform:     "微博",
			Post:         post,
			Thumbnail:    asStr(asMap(data["page_info"])["page_pic"]),
			Streams:      streams,
			ExtraHeaders: imgHdrs,
		}, nil
	}
	thumb := ""
	if len(imgs) > 0 {
		thumb = imgs[0].URL
	}
	return &NativeExtractResult{
		VKey:         "Weibo:" + firstNonEmpty(asStr(data["idstr"]), wbID),
		Platform:     "微博",
		Post:         post,
		Thumbnail:    thumb,
		Images:       imgs,
		Streams:      streams,
		ExtraHeaders: imgHdrs,
		IsGallery:    true,
	}, nil
}

// ---------------------------------------------------------------- 7. Instagram (图文 + 轮播 Carousel)

func extractInstagramPost(ctx context.Context, rawURL, proxy string, cookies []NetscapeCookie) (*NativeExtractResult, error) {
	m := reInstagramURL.FindStringSubmatch(rawURL)
	if len(m) < 3 {
		return nil, nil
	}
	code := m[2]
	hdrs := map[string]string{
		"User-Agent":       desktopUA,
		"Referer":          "https://www.instagram.com/",
		"X-IG-App-ID":      "936619743392459",
		"X-Requested-With": "XMLHttpRequest",
	}
	imgHdrs := map[string]string{"User-Agent": desktopUA, "Referer": "https://www.instagram.com/"}

	// 1. Authenticated JSON endpoint (?__a=1&__d=dis)
	apiURL := fmt.Sprintf("https://www.instagram.com/p/%s/?__a=1&__d=dis", code)
	if body, _, _, status, err := httpFetch(ctx, apiURL, proxy, hdrs, cookies, ""); err == nil && status == http.StatusOK && bytes.HasPrefix(bytes.TrimSpace(body), []byte("{")) {
		var obj map[string]any
		if json.Unmarshal(body, &obj) == nil {
			items := asSlice(obj["items"])
			var prod map[string]any
			if len(items) > 0 {
				prod = asMap(items[0])
			} else if g := asMap(asMap(obj["graphql"])["shortcode_media"]); len(g) > 0 {
				prod = g
			}
			if prod != nil {
				caption := firstNonEmpty(
					asStr(asMap(prod["caption"])["text"]),
					asStr(asMap(asMap(asSlice(asMap(prod["edge_media_to_caption"])["edges"])[0])["node"])["text"]),
				)
				author := firstNonEmpty(asStr(asMap(prod["user"])["username"]), asStr(asMap(prod["owner"])["username"]))
				var imgs []GalleryImage
				carousel := asSlice(prod["carousel_media"])
				if len(carousel) == 0 {
					carousel = []any{prod}
				}
				for _, ciAny := range carousel {
					ci := asMap(ciAny)
					cands := asSlice(asMap(ci["image_versions2"])["candidates"])
					if len(cands) == 0 {
						if du := asStr(ci["display_url"]); du != "" {
							imgs = append(imgs, GalleryImage{URL: du, Ext: imageExtFromURL(du, "jpg"), Headers: imgHdrs})
						}
						continue
					}
					var bestURL string
					var bestW, bestH int
					var alts []string
					for _, cAny := range cands {
						cm := asMap(cAny)
						u := asStr(cm["url"])
						w, h := int(asInt64(cm["width"])), int(asInt64(cm["height"]))
						if u == "" {
							continue
						}
						if w*h > bestW*bestH {
							if bestURL != "" {
								alts = append(alts, bestURL)
							}
							bestURL, bestW, bestH = u, w, h
						} else {
							alts = append(alts, u)
						}
					}
					if bestURL != "" {
						imgs = append(imgs, GalleryImage{
							URL: bestURL, AltURLs: alts, Ext: imageExtFromURL(bestURL, "jpg"),
							Width: bestW, Height: bestH, Headers: imgHdrs,
						})
					}
				}
				if len(imgs) > 0 {
					return &NativeExtractResult{
						VKey:     "Instagram:" + code,
						Platform: "Instagram",
						Post: PostMeta{
							Title:       compactTitle(caption, firstNonEmpty(author, "Instagram")+" 的帖子"),
							Description: caption,
							Author:      author,
							Platform:    "Instagram",
							WebpageURL:  fmt.Sprintf("https://www.instagram.com/p/%s/", code),
							Likes:       asInt64(prod["like_count"]),
							Comments:    asInt64(prod["comment_count"]),
						},
						Thumbnail:    imgs[0].URL,
						Images:       imgs,
						ExtraHeaders: imgHdrs,
						IsGallery:    true,
					}, nil
				}
			}
		}
	}

	// 2. Public embed captioned fallback
	embedURL := fmt.Sprintf("https://www.instagram.com/p/%s/embed/captioned/", code)
	if res, err := extractGenericSocialPost(ctx, embedURL, "Instagram", proxy, cookies); err == nil && res != nil {
		res.VKey = "Instagram:" + code
		res.Post.WebpageURL = fmt.Sprintf("https://www.instagram.com/p/%s/", code)
		return res, nil
	}
	return extractGenericSocialPost(ctx, rawURL, "Instagram", proxy, cookies)
}

// ---------------------------------------------------------------- 8. Reddit (多图 Gallery + Markdown 长文 + 单图)

func extractRedditPost(ctx context.Context, rawURL, proxy string, cookies []NetscapeCookie) (*NativeExtractResult, error) {
	m := reRedditURL.FindStringSubmatch(rawURL)
	if len(m) < 3 {
		return nil, nil
	}
	postID := firstNonEmpty(m[1], m[2])
	jsonURL := fmt.Sprintf("https://www.reddit.com/comments/%s.json?raw_json=1", postID)
	hdrs := map[string]string{
		"User-Agent": "SiftDesktop/2.7 (macOS; +https://github.com/sift)",
		"Accept":     "application/json",
	}
	body, _, _, status, err := httpFetch(ctx, jsonURL, proxy, hdrs, cookies, "")
	if err != nil || status >= 400 {
		return extractGenericSocialPost(ctx, rawURL, "Reddit", proxy, cookies)
	}
	var listing []any
	if err := json.Unmarshal(body, &listing); err != nil || len(listing) == 0 {
		return extractGenericSocialPost(ctx, rawURL, "Reddit", proxy, cookies)
	}
	children := asSlice(asMap(asMap(listing[0])["data"])["children"])
	if len(children) == 0 {
		return nil, errors.New("Reddit 帖子为空或已删除")
	}
	d := asMap(asMap(children[0])["data"])
	title := compactTitle(asStr(d["title"]), "Reddit_"+postID)
	selftext := strings.TrimSpace(asStr(d["selftext"]))
	author := asStr(d["author"])
	sub := asStr(d["subreddit_name_prefixed"])
	perm := asStr(d["permalink"])
	webURL := rawURL
	if perm != "" {
		webURL = "https://www.reddit.com" + perm
	}

	var imgs []GalleryImage
	// 1. Multi-image Gallery (gallery_data + media_metadata)
	mediaMeta := asMap(d["media_metadata"])
	if gd := asMap(d["gallery_data"]); len(gd) > 0 && len(mediaMeta) > 0 {
		for _, itAny := range asSlice(gd["items"]) {
			it := asMap(itAny)
			mid := asStr(it["media_id"])
			mm := asMap(mediaMeta[mid])
			src := asMap(mm["s"])
			u := firstNonEmpty(asStr(src["u"]), asStr(src["gif"]))
			if u == "" {
				continue
			}
			imgs = append(imgs, GalleryImage{
				URL:     html.UnescapeString(u),
				Ext:     imageExtFromURL(u, "jpg"),
				Width:   int(asInt64(src["x"])),
				Height:  int(asInt64(src["y"])),
				Caption: asStr(it["caption"]),
			})
		}
	}
	// 2. Single direct image (i.redd.it / i.imgur.com / preview)
	if len(imgs) == 0 {
		overURL := asStr(d["url_overridden_by_dest"])
		if overURL == "" {
			overURL = asStr(d["url"])
		}
		if reImageExtURL.MatchString(overURL) {
			imgs = append(imgs, GalleryImage{URL: overURL, Ext: imageExtFromURL(overURL, "jpg")})
		} else if previews := asSlice(asMap(d["preview"])["images"]); len(previews) > 0 {
			src := asMap(asMap(previews[0])["source"])
			if u := html.UnescapeString(asStr(src["url"])); strings.HasPrefix(u, "http") {
				imgs = append(imgs, GalleryImage{
					URL: u, Ext: imageExtFromURL(u, "jpg"),
					Width: int(asInt64(src["width"])), Height: int(asInt64(src["height"])),
				})
			}
		}
	}

	post := PostMeta{
		Title:       title,
		Description: selftext,
		Author:      author,
		Subreddit:   sub,
		Platform:    "Reddit",
		WebpageURL:  webURL,
		Timestamp:   asInt64(d["created_utc"]),
		Likes:       asInt64(d["score"]),
		Comments:    asInt64(d["num_comments"]),
	}
	thumb := ""
	if len(imgs) > 0 {
		thumb = imgs[0].URL
	}
	return &NativeExtractResult{
		VKey:      "Reddit:" + postID,
		Platform:  "Reddit",
		Post:      post,
		Thumbnail: thumb,
		Images:    imgs,
		IsGallery: true,
	}, nil
}

// ---------------------------------------------------------------- 9. Facebook / Vimeo / Twitch / Generic Post Fallback

func extractGenericSocialPost(ctx context.Context, rawURL, platform, proxy string, cookies []NetscapeCookie) (*NativeExtractResult, error) {
	hdrs := map[string]string{"User-Agent": desktopUA, "Accept-Language": "zh-CN,zh;q=0.9,en;q=0.8"}
	body, finalURL, respHdr, status, err := httpFetch(ctx, rawURL, proxy, hdrs, cookies, "")
	if err != nil {
		return nil, err
	}
	if status >= 400 {
		return nil, fmt.Errorf("网页访问失败 (HTTP %d)", status)
	}
	ct := strings.ToLower(respHdr.Get("Content-Type"))
	if ct != "" && !strings.Contains(ct, "html") && !strings.Contains(ct, "xml") && !strings.Contains(ct, "text") {
		return nil, nil // Binary file — let Direct File detector handle it!
	}

	pageStr := string(body)
	meta := map[string]string{}
	for _, m := range reOGMeta.FindAllStringSubmatch(pageStr, -1) {
		k := strings.ToLower(strings.TrimSpace(firstNonEmpty(m[1], m[4])))
		v := html.UnescapeString(strings.TrimSpace(firstNonEmpty(m[2], m[3])))
		if k != "" && v != "" && meta[k] == "" {
			meta[k] = v
		}
	}
	htmlTitle := ""
	if tm := reHTMLTitle.FindStringSubmatch(pageStr); len(tm) == 2 {
		htmlTitle = html.UnescapeString(strings.TrimSpace(tm[1]))
	}
	title := compactTitle(firstNonEmpty(meta["og:title"], meta["twitter:title"], htmlTitle), platform+" 帖子")
	desc := firstNonEmpty(meta["og:description"], meta["twitter:description"], meta["description"])
	author := firstNonEmpty(meta["author"], meta["article:author"], meta["twitter:creator"], meta["og:site_name"])

	var imgs []GalleryImage
	seenImg := map[string]bool{}
	addImg := func(u string) {
		u = html.UnescapeString(strings.TrimSpace(u))
		if strings.HasPrefix(u, "//") {
			u = "https:" + u
		}
		if (strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "https://")) && !seenImg[u] {
			seenImg[u] = true
			imgs = append(imgs, GalleryImage{
				URL:     u,
				Ext:     imageExtFromURL(u, "jpg"),
				Headers: map[string]string{"User-Agent": desktopUA, "Referer": finalURL},
			})
		}
	}
	if u := meta["og:image"]; u != "" {
		addImg(u)
	}
	if u := meta["twitter:image"]; u != "" {
		addImg(u)
	}
	if title == "" && desc == "" && len(imgs) == 0 {
		return nil, nil
	}

	thumb := ""
	if len(imgs) > 0 {
		thumb = imgs[0].URL
	}
	return &NativeExtractResult{
		VKey:     fmt.Sprintf("%s:%s", platform, ThumbKey(finalURL)),
		Platform: platform,
		Post: PostMeta{
			Title:       title,
			Description: desc,
			Author:      author,
			Platform:    platform,
			WebpageURL:  finalURL,
		},
		Thumbnail:    thumb,
		Images:       imgs,
		ExtraHeaders: map[string]string{"User-Agent": desktopUA, "Referer": finalURL},
		IsGallery:    true,
	}, nil
}

func minPositive(a, b int) int {
	if a > 0 && b > 0 {
		if a < b {
			return a
		}
		return b
	}
	if a > 0 {
		return a
	}
	return b
}

func sortStreamsDesc(streams []DirectStream) {
	sort.SliceStable(streams, func(i, j int) bool {
		ri := minPositive(streams[i].Width, streams[i].Height)
		rj := minPositive(streams[j].Width, streams[j].Height)
		if ri != rj {
			return ri > rj
		}
		return streams[i].Size > streams[j].Size
	})
}
