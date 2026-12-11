package sift

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"pandl/internal/fsutil"
)

const (
	thumbMaxBytes = 4 << 20
	browserUA     = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
)

var (
	reBVID = regexp.MustCompile(`\b(BV[0-9A-Za-z]{10})\b`)
	reYTID = regexp.MustCompile(`(?:youtu\.be/|youtube\.com/(?:watch\?.*?v=|shorts/|embed/))([A-Za-z0-9_-]{11})`)
)

// ThumbCache provides anti-hotlink proxied fetching and persistent local disk caching for covers.
type ThumbCache struct {
	dir string
}

func NewThumbCache(dataDir string) *ThumbCache {
	return &ThumbCache{dir: filepath.Join(dataDir, "thumbs")}
}

func ThumbKey(seed string) string {
	if seed == "" {
		return ""
	}
	sum := sha1.Sum([]byte(seed))
	return hex.EncodeToString(sum[:])[:20]
}

func sniffImageMIME(raw []byte) string {
	if len(raw) < 12 {
		return ""
	}
	if raw[0] == 0xff && raw[1] == 0xd8 && raw[2] == 0xff {
		return "image/jpeg"
	}
	if bytes.Equal(raw[:8], []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}) {
		return "image/png"
	}
	if string(raw[:4]) == "RIFF" && string(raw[8:12]) == "WEBP" {
		return "image/webp"
	}
	if string(raw[:4]) == "GIF8" {
		return "image/gif"
	}
	if string(raw[4:8]) == "ftyp" {
		brand := string(raw[8:12])
		if brand == "avif" || brand == "avis" || brand == "mif1" {
			return "image/avif"
		}
	}
	return ""
}

func bytesToDataURI(raw []byte) string {
	mime := sniffImageMIME(raw)
	if mime == "" {
		return ""
	}
	return "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(raw)
}

func (tc *ThumbCache) cachePath(key string) string {
	return filepath.Join(tc.dir, key+".img")
}

func (tc *ThumbCache) ReadCached(key string) string {
	if key == "" {
		return ""
	}
	p := tc.cachePath(key)
	info, err := os.Stat(p)
	if err != nil || info.IsDir() || info.Size() > thumbMaxBytes {
		return ""
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	return bytesToDataURI(raw)
}

func (tc *ThumbCache) writeCache(key string, raw []byte) {
	if key == "" || len(raw) == 0 || len(raw) > thumbMaxBytes {
		return
	}
	_ = os.MkdirAll(tc.dir, 0o755)
	_ = fsutil.WriteFileAtomicMode(tc.cachePath(key), raw, 0o644)
}

func findLocalCover(fp string) []byte {
	if fp == "" {
		return nil
	}
	info, err := os.Stat(fp)
	if err != nil {
		return nil
	}
	isImg := func(name string) bool {
		switch strings.ToLower(filepath.Ext(name)) {
		case ".jpg", ".jpeg", ".png", ".webp", ".gif":
			return true
		}
		return false
	}
	readIfOk := func(p string) []byte {
		st, err := os.Stat(p)
		if err != nil || st.IsDir() || st.Size() > thumbMaxBytes {
			return nil
		}
		b, _ := os.ReadFile(p)
		return b
	}
	if info.IsDir() {
		entries, err := os.ReadDir(fp)
		if err != nil {
			return nil
		}
		sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
		for _, e := range entries {
			if !e.IsDir() && isImg(e.Name()) {
				if b := readIfOk(filepath.Join(fp, e.Name())); len(b) > 0 {
					return b
				}
			}
		}
		return nil
	}
	if isImg(fp) {
		return readIfOk(fp)
	}
	stem := strings.TrimSuffix(fp, filepath.Ext(fp))
	for _, suf := range []string{"", "_封面", ".cover"} {
		for _, ext := range []string{".jpg", ".jpeg", ".png", ".webp"} {
			if b := readIfOk(stem + suf + ext); len(b) > 0 {
				return b
			}
		}
	}
	return nil
}

func RefererForThumb(thumbURL, pageURL string) string {
	if u, err := url.Parse(thumbURL); err == nil {
		h := strings.ToLower(u.Hostname())
		switch {
		case containsAny(h, "hdslb.com", "bilibili.com", "bilivideo.com"):
			return "https://www.bilibili.com/"
		case containsAny(h, "xhscdn.com", "xiaohongshu.com"):
			return "https://www.xiaohongshu.com/"
		case containsAny(h, "douyinpic.com", "douyinvod.com", "byteimg.com", "ibytedtos.com"):
			return "https://www.douyin.com/"
		case containsAny(h, "sinaimg.cn", "weibo.com"):
			return "https://weibo.com/"
		case containsAny(h, "kwimgs.com", "kuaishou.com"):
			return "https://www.kuaishou.com/"
		case containsAny(h, "cdninstagram.com", "fbcdn.net"):
			return "https://www.instagram.com/"
		}
	}
	if u, err := url.Parse(pageURL); err == nil && (u.Scheme == "http" || u.Scheme == "https") {
		return u.Scheme + "://" + u.Host + "/"
	}
	return ""
}

func resolveMissingThumbURL(ctx context.Context, pageURL, proxyStr string) string {
	if pageURL == "" {
		return ""
	}
	if m := reYTID.FindStringSubmatch(pageURL); len(m) == 2 {
		return "https://i.ytimg.com/vi/" + m[1] + "/hqdefault.jpg"
	}
	if m := reBVID.FindStringSubmatch(pageURL); len(m) == 2 {
		client := NewHTTPClient(proxyStr, 8*time.Second)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet,
			"https://api.bilibili.com/x/web-interface/view?bvid="+m[1], nil)
		if err != nil {
			return ""
		}
		req.Header.Set("User-Agent", browserUA)
		req.Header.Set("Referer", "https://www.bilibili.com/")
		resp, err := client.Do(req)
		if err != nil {
			return ""
		}
		defer resp.Body.Close()
		var body struct {
			Data struct {
				Pic string `json:"pic"`
			} `json:"data"`
		}
		if json.NewDecoder(resp.Body).Decode(&body) == nil && body.Data.Pic != "" {
			pic := body.Data.Pic
			if strings.HasPrefix(pic, "//") {
				pic = "https:" + pic
			} else if strings.HasPrefix(pic, "http://") {
				pic = "https://" + pic[7:]
			}
			return pic
		}
	}
	return ""
}

type ThumbResult struct {
	DataURI  string `json:"dataUri"`
	ThumbURL string `json:"thumbUrl"`
	ThumbKey string `json:"thumbKey"`
}

func (tc *ThumbCache) Fetch(ctx context.Context, thumbURL, pageURL, cacheKey, fp, proxyStr string) ThumbResult {
	resolved := strings.TrimSpace(thumbURL)
	if strings.HasPrefix(resolved, "//") {
		resolved = "https:" + resolved
	}
	key := cacheKey
	if key == "" {
		key = ThumbKey(firstNonEmpty(resolved, pageURL, fp))
	}
	if cached := tc.ReadCached(key); cached != "" {
		return ThumbResult{DataURI: cached, ThumbURL: resolved, ThumbKey: key}
	}

	if localRaw := findLocalCover(fp); len(localRaw) > 0 {
		if uri := bytesToDataURI(localRaw); uri != "" {
			tc.writeCache(key, localRaw)
			return ThumbResult{DataURI: uri, ThumbURL: resolved, ThumbKey: key}
		}
	}

	if resolved == "" && pageURL != "" {
		resolved = resolveMissingThumbURL(ctx, pageURL, proxyStr)
		if resolved != "" && cacheKey == "" {
			key = ThumbKey(resolved)
			if cached := tc.ReadCached(key); cached != "" {
				return ThumbResult{DataURI: cached, ThumbURL: resolved, ThumbKey: key}
			}
		}
	}

	if resolved == "" || (!strings.HasPrefix(resolved, "http://") && !strings.HasPrefix(resolved, "https://")) {
		return ThumbResult{ThumbURL: resolved, ThumbKey: key}
	}

	candidates := []string{resolved}
	if strings.HasPrefix(resolved, "http://") {
		candidates = append([]string{"https://" + resolved[7:]}, resolved)
	}

	client := NewHTTPClient(proxyStr, 12*time.Second)
	ref := RefererForThumb(resolved, pageURL)

	for _, u := range candidates {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			continue
		}
		req.Header.Set("User-Agent", browserUA)
		req.Header.Set("Accept", "image/avif,image/webp,image/apng,image/*,*/*;q=0.8")
		if ref != "" {
			req.Header.Set("Referer", ref)
		}
		resp, err := client.Do(req)
		if err != nil {
			continue
		}
		raw, rerr := io.ReadAll(io.LimitReader(resp.Body, thumbMaxBytes+1))
		_ = resp.Body.Close()
		if rerr != nil || resp.StatusCode != http.StatusOK || len(raw) > thumbMaxBytes {
			continue
		}
		if uri := bytesToDataURI(raw); uri != "" {
			tc.writeCache(key, raw)
			return ThumbResult{DataURI: uri, ThumbURL: u, ThumbKey: key}
		}
	}
	return ThumbResult{ThumbURL: resolved, ThumbKey: key}
}
