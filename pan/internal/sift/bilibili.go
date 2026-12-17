package sift

import (
	"compress/flate"
	"compress/gzip"
	"context"
	"crypto/md5"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	qrcode "github.com/skip2/go-qrcode"
)

const (
	biliTVAppKey = "4409e2ce8ffd12b8"
	biliTVAppSec = "59b43e04ad6965f34319062b478f83dd"
)

var (
	reBiliSpace  = regexp.MustCompile(`space\.bilibili\.com/(\d+)`)
	reBiliFav    = regexp.MustCompile(`(?:favlist\?[^#]*\bfid=|medialist/detail/ml)(\d+)`)
	reBiliToview = regexp.MustCompile(`bilibili\.com/(?:list/watchlater|watchlater)`)
)

type biliQRSession struct {
	mode   string
	key    string
	client *http.Client
}

type biliSource struct {
	Key   string
	Kind  string // "fav" | "watchlater" | "space"
	ID    string
	Label string
	Count int
}

type BilibiliService struct {
	dataDir    string
	secrets    *SecretStore
	settings   *SettingsStore
	apiBaseURL string // optional override for tests; defaults to https://api.bilibili.com

	mu  sync.Mutex
	seq atomic.Int64
	qrs map[string]*biliQRSession
}

func (b *BilibiliService) apiBase() string {
	if b != nil && strings.TrimSpace(b.apiBaseURL) != "" {
		return strings.TrimRight(strings.TrimSpace(b.apiBaseURL), "/")
	}
	return "https://api.bilibili.com"
}

func NewBilibiliService(dataDir string, secrets *SecretStore, settings *SettingsStore) *BilibiliService {
	return &BilibiliService{
		dataDir:  dataDir,
		secrets:  secrets,
		settings: settings,
		qrs:      map[string]*biliQRSession{},
	}
}

func (b *BilibiliService) cookiePath() string {
	return filepath.Join(b.dataDir, "cookies", "bilibili.bin")
}

func (b *BilibiliService) IsLoggedIn() bool {
	_, err := os.Stat(b.cookiePath())
	return err == nil
}

func (b *BilibiliService) LoadCookies() []NetscapeCookie {
	raw, err := b.secrets.ReadFile(b.cookiePath())
	if err != nil {
		return nil
	}
	return ParseNetscapeCookies(string(raw))
}

func (b *BilibiliService) SaveCookies(cookies []NetscapeCookie) error {
	return b.secrets.WriteFile(b.cookiePath(), []byte(DumpNetscapeCookies(cookies)))
}

func (b *BilibiliService) Logout() {
	b.secrets.Remove(b.cookiePath())
	b.secrets.Remove(filepath.Join(b.dataDir, "cookies", "bilibili_meta.bin"))
}

func (b *BilibiliService) authedClient(proxyStr string, timeout time.Duration) (*http.Client, string) {
	c := NewHTTPClient(proxyStr, timeout)
	cookies := b.LoadCookies()
	return c, CookieHeaderForURL(cookies, "https://api.bilibili.com/")
}

func (b *BilibiliService) AccountInfo(ctx context.Context, live bool) map[string]any {
	if !b.IsLoggedIn() {
		return map[string]any{"loggedIn": false}
	}
	if !live {
		return map[string]any{"loggedIn": true}
	}
	s := b.settings.Get()
	client, ck := b.authedClient(s.Proxy, 10*time.Second)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.bilibili.com/x/web-interface/nav", nil)
	if err != nil {
		return map[string]any{"loggedIn": true}
	}
	req.Header.Set("User-Agent", browserUA)
	req.Header.Set("Referer", "https://www.bilibili.com/")
	if ck != "" {
		req.Header.Set("Cookie", ck)
	}
	resp, err := client.Do(req)
	if err != nil {
		return map[string]any{"loggedIn": true, "error": err.Error()}
	}
	defer resp.Body.Close()
	var body struct {
		Data struct {
			IsLogin   bool   `json:"isLogin"`
			Uname     string `json:"uname"`
			Mid       int64  `json:"mid"`
			VipStatus int    `json:"vipStatus"`
			VipLabel  struct {
				Text string `json:"text"`
			} `json:"vip_label"`
		} `json:"data"`
	}
	if json.NewDecoder(resp.Body).Decode(&body) != nil {
		return map[string]any{"loggedIn": true}
	}
	if !body.Data.IsLogin {
		return map[string]any{"loggedIn": false, "expired": true}
	}
	vip := body.Data.VipStatus == 1
	label := body.Data.VipLabel.Text
	if label == "" && vip {
		label = "大会员"
	}
	return map[string]any{
		"loggedIn":  true,
		"name":      body.Data.Uname,
		"mid":       body.Data.Mid,
		"vip":       vip,
		"vip_label": label,
	}
}

func biliSignTV(params url.Values) url.Values {
	params.Set("appkey", biliTVAppKey)
	params.Set("local_id", "0")
	params.Set("ts", strconv.FormatInt(time.Now().Unix(), 10))
	encoded := params.Encode()
	sum := md5.Sum([]byte(encoded + biliTVAppSec))
	params.Set("sign", hex.EncodeToString(sum[:]))
	return params
}

func encodeQRDataURI(content string) (string, error) {
	png, err := qrcode.Encode(content, qrcode.Medium, 256)
	if err != nil {
		return "", err
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(png), nil
}

func (b *BilibiliService) StartQR(ctx context.Context, mode string) (map[string]any, error) {
	if mode != "web" {
		mode = "tv"
	}
	s := b.settings.Get()
	jar, _ := cookiejar.New(nil)
	client := NewHTTPClient(s.Proxy, 12*time.Second)
	client.Jar = jar

	var qrURL, qrKey string
	if mode == "tv" {
		form := biliSignTV(url.Values{})
		req, err := http.NewRequestWithContext(ctx, http.MethodPost,
			"https://passport.bilibili.com/x/passport-tv-login/qrcode/auth_code",
			strings.NewReader(form.Encode()))
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", "Mozilla/5.0 BiliTV")
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		var body struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
			Data    struct {
				URL      string `json:"url"`
				AuthCode string `json:"auth_code"`
			} `json:"data"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
			return nil, err
		}
		if body.Code != 0 || body.Data.URL == "" {
			return nil, errors.New(firstNonEmpty(body.Message, "获取 B站 二维码失败"))
		}
		qrURL, qrKey = body.Data.URL, body.Data.AuthCode
	} else {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet,
			"https://passport.bilibili.com/x/passport-login/web/qrcode/generate?source=main-fe-header", nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", browserUA)
		req.Header.Set("Referer", "https://www.bilibili.com/")
		resp, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		var body struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
			Data    struct {
				URL       string `json:"url"`
				QrcodeKey string `json:"qrcode_key"`
			} `json:"data"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
			return nil, err
		}
		if body.Code != 0 || body.Data.URL == "" {
			return nil, errors.New(firstNonEmpty(body.Message, "获取 B站 网页二维码失败"))
		}
		qrURL, qrKey = body.Data.URL, body.Data.QrcodeKey
	}

	img, err := encodeQRDataURI(qrURL)
	if err != nil {
		return nil, err
	}
	qrID := fmt.Sprintf("biliqr-%d", b.seq.Add(1))
	b.mu.Lock()
	b.qrs[qrID] = &biliQRSession{mode: mode, key: qrKey, client: client}
	b.mu.Unlock()

	hint := "请打开手机哔哩哔哩 App 扫码登录"
	if mode == "tv" {
		hint += "（长效模式）"
	}
	return map[string]any{
		"qrId":  qrID,
		"mode":  mode,
		"url":   qrURL,
		"image": img,
		"hint":  hint,
	}, nil
}

func (b *BilibiliService) PollQR(ctx context.Context, qrID string) map[string]any {
	b.mu.Lock()
	sess := b.qrs[qrID]
	b.mu.Unlock()
	if sess == nil {
		return map[string]any{"status": "expired", "message": "二维码已失效"}
	}

	var status, msg string
	if sess.mode == "tv" {
		form := biliSignTV(url.Values{"auth_code": {sess.key}})
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost,
			"https://passport.bilibili.com/x/passport-tv-login/qrcode/poll",
			strings.NewReader(form.Encode()))
		req.Header.Set("User-Agent", "Mozilla/5.0 BiliTV")
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp, err := sess.client.Do(req)
		if err != nil {
			return map[string]any{"status": "waiting", "message": err.Error()}
		}
		defer resp.Body.Close()
		var body struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
			Data    struct {
				CookieInfo struct {
					Cookies []struct {
						Name    string `json:"name"`
						Value   string `json:"value"`
						Expires int64  `json:"expires"`
					} `json:"cookies"`
				} `json:"cookie_info"`
			} `json:"data"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&body)
		msg = body.Message
		switch body.Code {
		case 86039:
			status = "waiting"
		case 86090:
			status = "scanned"
		case 86038:
			status = "expired"
		case 0:
			var jar []NetscapeCookie
			for _, c := range body.Data.CookieInfo.Cookies {
				jar = append(jar, NetscapeCookie{
					Domain: ".bilibili.com", Path: "/", Expires: c.Expires, Name: c.Name, Value: c.Value,
				})
			}
			if len(jar) > 0 {
				_ = b.SaveCookies(jar)
				status = "success"
			} else {
				status = "error"
				msg = "未返回网页 Cookie"
			}
		default:
			status = "error"
		}
	} else {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet,
			"https://passport.bilibili.com/x/passport-login/web/qrcode/poll?source=main-fe-header&qrcode_key="+url.QueryEscape(sess.key), nil)
		req.Header.Set("User-Agent", browserUA)
		req.Header.Set("Referer", "https://www.bilibili.com/")
		resp, err := sess.client.Do(req)
		if err != nil {
			return map[string]any{"status": "waiting", "message": err.Error()}
		}
		defer resp.Body.Close()
		var body struct {
			Data struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
			} `json:"data"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&body)
		msg = body.Data.Message
		switch body.Data.Code {
		case 86101:
			status = "waiting"
		case 86090:
			status = "scanned"
		case 86038:
			status = "expired"
		case 0:
			u, _ := url.Parse("https://www.bilibili.com/")
			var jar []NetscapeCookie
			for _, c := range sess.client.Jar.Cookies(u) {
				jar = append(jar, NetscapeCookie{
					Domain: ".bilibili.com", Path: "/", Expires: time.Now().Add(180 * 24 * time.Hour).Unix(),
					Name: c.Name, Value: c.Value,
				})
			}
			if len(jar) > 0 {
				_ = b.SaveCookies(jar)
				status = "success"
			} else {
				status = "error"
			}
		default:
			status = "error"
		}
	}

	var acc any
	if status == "success" || status == "expired" || status == "error" {
		b.mu.Lock()
		delete(b.qrs, qrID)
		b.mu.Unlock()
	}
	if status == "success" {
		acc = b.AccountInfo(ctx, true)
	}
	return map[string]any{"status": status, "message": msg, "account": acc}
}

// ---------------------------------------------------------------- Bilibili Lists / Favorites

func (b *BilibiliService) IsListURL(u string) bool {
	if !strings.Contains(u, "bilibili.com") {
		return false
	}
	return reBiliSpace.MatchString(u) || reBiliFav.MatchString(u) || reBiliToview.MatchString(u)
}

func (b *BilibiliService) FetchListCollection(ctx context.Context, rawURL, proxyStr string) (*ParsedCollection, error) {
	if reBiliToview.MatchString(rawURL) {
		entries, err := b.fetchWatchLater(ctx, proxyStr)
		if err != nil {
			return nil, err
		}
		return &ParsedCollection{
			Title:        "稍后再看",
			Platform:     "B站",
			Kind:         "稍后再看",
			Summary:      fmt.Sprintf("共 %d 个视频", len(entries)),
			ActiveSource: "watchlater",
			Sources:      []CollectionSource{{Key: "watchlater", Label: "稍后再看", Count: len(entries)}},
			Entries:      entries,
		}, nil
	}
	if m := reBiliFav.FindStringSubmatch(rawURL); len(m) == 2 {
		title, entries, err := b.fetchFavFolder(ctx, m[1], proxyStr)
		if err != nil {
			return nil, err
		}
		return &ParsedCollection{
			Title:        firstNonEmpty(title, "B站收藏夹"),
			Platform:     "B站",
			Kind:         "收藏夹",
			Summary:      fmt.Sprintf("共 %d 个视频", len(entries)),
			ActiveSource: "fav:" + m[1],
			Sources:      []CollectionSource{{Key: "fav:" + m[1], Label: firstNonEmpty(title, "收藏夹"), Count: len(entries)}},
			Entries:      entries,
		}, nil
	}
	if m := reBiliSpace.FindStringSubmatch(rawURL); len(m) == 2 {
		return b.fetchUserFavoritesByMid(ctx, m[1], proxyStr, false)
	}
	return nil, errors.New("无法识别该 B站列表地址")
}

func (b *BilibiliService) MyFavorites(ctx context.Context) (*ParsedCollection, error) {
	if !b.IsLoggedIn() {
		return nil, errors.New("请先在账号中心扫码登录 B站")
	}
	info := b.AccountInfo(ctx, true)
	midVal, _ := info["mid"].(int64)
	if midVal <= 0 {
		return nil, errors.New("B站登录已过期，请重新扫码")
	}
	return b.fetchUserFavoritesByMid(ctx, strconv.FormatInt(midVal, 10), b.settings.Get().Proxy, true)
}

func (b *BilibiliService) fetchUserFavoritesByMid(ctx context.Context, mid, proxyStr string, includeWatchLater bool) (*ParsedCollection, error) {
	client, ck := b.authedClient(proxyStr, 15*time.Second)
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet,
		"https://api.bilibili.com/x/v3/fav/folder/created/list-all?up_mid="+mid, nil)
	req.Header.Set("User-Agent", browserUA)
	req.Header.Set("Referer", "https://space.bilibili.com/"+mid)
	if ck != "" {
		req.Header.Set("Cookie", ck)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var body struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			List []struct {
				ID         int64  `json:"id"`
				Title      string `json:"title"`
				MediaCount int    `json:"media_count"`
			} `json:"list"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return nil, err
	}
	var srcs []biliSource
	var uiSrcs []CollectionSource
	for _, f := range body.Data.List {
		key := fmt.Sprintf("fav:%d", f.ID)
		srcs = append(srcs, biliSource{Key: key, Kind: "fav", ID: strconv.FormatInt(f.ID, 10), Label: f.Title, Count: f.MediaCount})
		uiSrcs = append(uiSrcs, CollectionSource{Key: key, Label: f.Title, Count: f.MediaCount})
	}
	if includeWatchLater {
		srcs = append(srcs, biliSource{Key: "watchlater", Kind: "watchlater", Label: "稍后再看"})
		uiSrcs = append(uiSrcs, CollectionSource{Key: "watchlater", Label: "稍后再看"})
	}
	if len(srcs) == 0 {
		return nil, errors.New("没有找到公开收藏夹")
	}

	var entries []CollectionEntry
	active := srcs[0].Key
	if srcs[0].Kind == "fav" {
		_, entries, err = b.fetchFavFolder(ctx, srcs[0].ID, proxyStr)
	} else {
		entries, err = b.fetchWatchLater(ctx, proxyStr)
	}
	if err != nil {
		return nil, err
	}
	return &ParsedCollection{
		Title:        srcs[0].Label,
		Platform:     "B站",
		Kind:         "收藏夹",
		Summary:      fmt.Sprintf("%d 个列表 · 当前 %d 个视频", len(srcs), len(entries)),
		ActiveSource: active,
		Sources:      uiSrcs,
		Entries:      entries,
		BiliMID:      mid,
		BiliSources:  srcs,
	}, nil
}

func (b *BilibiliService) SwitchCollectionSource(ctx context.Context, col *ParsedCollection, sourceKey string) (*ParsedCollection, error) {
	proxyStr := b.settings.Get().Proxy
	var entries []CollectionEntry
	var title string
	var err error
	if sourceKey == "watchlater" {
		title = "稍后再看"
		entries, err = b.fetchWatchLater(ctx, proxyStr)
	} else if strings.HasPrefix(sourceKey, "fav:") {
		fid := strings.TrimPrefix(sourceKey, "fav:")
		title, entries, err = b.fetchFavFolder(ctx, fid, proxyStr)
	} else {
		return nil, errors.New("未知列表来源")
	}
	if err != nil {
		return nil, err
	}
	col.ActiveSource = sourceKey
	if title != "" {
		col.Title = title
	}
	col.Entries = entries
	col.Summary = fmt.Sprintf("%d 个列表 · 当前 %d 个视频", max(1, len(col.Sources)), len(entries))
	return col, nil
}

func (b *BilibiliService) fetchFavFolder(ctx context.Context, fid, proxyStr string) (string, []CollectionEntry, error) {
	client, ck := b.authedClient(proxyStr, 15*time.Second)
	var title string
	var entries []CollectionEntry
	for page := 1; page <= 25; page++ {
		u := fmt.Sprintf("https://api.bilibili.com/x/v3/fav/resource/list?media_id=%s&pn=%d&ps=20&platform=web", fid, page)
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		req.Header.Set("User-Agent", browserUA)
		req.Header.Set("Referer", "https://www.bilibili.com/")
		if ck != "" {
			req.Header.Set("Cookie", ck)
		}
		resp, err := client.Do(req)
		if err != nil {
			return "", nil, err
		}
		var body struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
			Data    struct {
				HasMore bool `json:"has_more"`
				Info    struct {
					Title string `json:"title"`
				} `json:"info"`
				Medias []struct {
					BVID     string  `json:"bvid"`
					Title    string  `json:"title"`
					Cover    string  `json:"cover"`
					Duration float64 `json:"duration"`
					Attr     int     `json:"attr"`
					Upper    struct {
						Name string `json:"name"`
					} `json:"upper"`
				} `json:"medias"`
			} `json:"data"`
		}
		decErr := json.NewDecoder(resp.Body).Decode(&body)
		_ = resp.Body.Close()
		if decErr != nil {
			return "", nil, decErr
		}
		if body.Code != 0 {
			return "", nil, errors.New(firstNonEmpty(body.Message, "读取收藏夹失败"))
		}
		if title == "" {
			title = body.Data.Info.Title
		}
		for _, m := range body.Data.Medias {
			if m.BVID == "" || m.Attr == 9 || m.Title == "已失效视频" {
				continue
			}
			entries = append(entries, CollectionEntry{
				Index:     len(entries),
				ID:        m.BVID,
				Title:     m.Title,
				URL:       "https://www.bilibili.com/video/" + m.BVID,
				Duration:  m.Duration,
				Uploader:  m.Upper.Name,
				Thumbnail: m.Cover,
			})
		}
		if !body.Data.HasMore || len(body.Data.Medias) == 0 {
			break
		}
	}
	return title, entries, nil
}

func (b *BilibiliService) fetchWatchLater(ctx context.Context, proxyStr string) ([]CollectionEntry, error) {
	client, ck := b.authedClient(proxyStr, 15*time.Second)
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.bilibili.com/x/v2/history/toview/web", nil)
	req.Header.Set("User-Agent", browserUA)
	req.Header.Set("Referer", "https://www.bilibili.com/")
	if ck != "" {
		req.Header.Set("Cookie", ck)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var body struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			List []struct {
				BVID     string  `json:"bvid"`
				Title    string  `json:"title"`
				Pic      string  `json:"pic"`
				Duration float64 `json:"duration"`
				Owner    struct {
					Name string `json:"name"`
				} `json:"owner"`
			} `json:"list"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return nil, err
	}
	if body.Code != 0 {
		return nil, errors.New(firstNonEmpty(body.Message, "请先登录 B站 查看稍后再看"))
	}
	entries := make([]CollectionEntry, 0, len(body.Data.List))
	for _, item := range body.Data.List {
		if item.BVID == "" {
			continue
		}
		entries = append(entries, CollectionEntry{
			Index:     len(entries),
			ID:        item.BVID,
			Title:     item.Title,
			URL:       "https://www.bilibili.com/video/" + item.BVID,
			Duration:  item.Duration,
			Uploader:  item.Owner.Name,
			Thumbnail: item.Pic,
		})
	}
	return entries, nil
}

// ---------------------------------------------------------------- Bilibili XML -> ASS Danmaku

type biliDanmakuXML struct {
	Items []struct {
		Attr string `xml:"p,attr"`
		Text string `xml:",chardata"`
	} `xml:"d"`
}

func (b *BilibiliService) SaveDanmakuASS(ctx context.Context, pageURL string, cid int64, videoPath, proxyStr string) (string, error) {
	client, ck := b.authedClient(proxyStr, 15*time.Second)
	if cid <= 0 {
		if m := reBVID.FindStringSubmatch(pageURL); len(m) == 2 {
			req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.bilibili.com/x/web-interface/view?bvid="+m[1], nil)
			req.Header.Set("User-Agent", browserUA)
			req.Header.Set("Referer", "https://www.bilibili.com/")
			if ck != "" {
				req.Header.Set("Cookie", ck)
			}
			if resp, err := client.Do(req); err == nil {
				var v struct {
					Data struct {
						CID int64 `json:"cid"`
					} `json:"data"`
				}
				_ = json.NewDecoder(resp.Body).Decode(&v)
				_ = resp.Body.Close()
				cid = v.Data.CID
			}
		}
	}
	if cid <= 0 {
		return "", nil
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("https://comment.bilibili.com/%d.xml", cid), nil)
	req.Header.Set("User-Agent", browserUA)
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", nil
	}
	var reader io.Reader = resp.Body
	switch strings.ToLower(resp.Header.Get("Content-Encoding")) {
	case "gzip":
		if gr, gerr := gzip.NewReader(resp.Body); gerr == nil {
			defer gr.Close()
			reader = gr
		}
	case "deflate":
		fr := flate.NewReader(resp.Body)
		defer fr.Close()
		reader = fr
	}
	rawXML, err := io.ReadAll(io.LimitReader(reader, 16<<20))
	if err != nil || len(rawXML) == 0 {
		return "", err
	}
	var doc biliDanmakuXML
	if err := xml.Unmarshal(rawXML, &doc); err != nil || len(doc.Items) == 0 {
		return "", err
	}

	type dm struct {
		t     float64
		mode  int
		color int
		text  string
	}
	list := make([]dm, 0, len(doc.Items))
	for _, it := range doc.Items {
		parts := strings.Split(it.Attr, ",")
		if len(parts) < 4 {
			continue
		}
		t, _ := strconv.ParseFloat(parts[0], 64)
		mode, _ := strconv.Atoi(parts[1])
		color, _ := strconv.Atoi(parts[3])
		txt := strings.NewReplacer("\r", "", "\n", " ", "{", "｛", "}", "｝").Replace(strings.TrimSpace(it.Text))
		if txt == "" {
			continue
		}
		list = append(list, dm{t: t, mode: mode, color: color, text: txt})
	}
	sort.Slice(list, func(i, j int) bool { return list[i].t < list[j].t })

	var ass strings.Builder
	ass.WriteString("[Script Info]\nScriptType: v4.00+\nPlayResX: 1920\nPlayResY: 1080\nScaledBorderAndShadow: yes\n\n")
	ass.WriteString("[V4+ Styles]\nFormat: Name, Fontname, Fontsize, PrimaryColour, SecondaryColour, OutlineColour, BackColour, Bold, Italic, Underline, StrikeOut, ScaleX, ScaleY, Spacing, Angle, BorderStyle, Outline, Shadow, Alignment, MarginL, MarginR, MarginV, Encoding\n")
	ass.WriteString("Style: R2L,PingFang SC,44,&H33FFFFFF,&H00FFFFFF,&H66000000,&H00000000,1,0,0,0,100,100,0,0,1,1.6,0,8,0,0,0,1\n")
	ass.WriteString("Style: TOP,PingFang SC,44,&H33FFFFFF,&H00FFFFFF,&H66000000,&H00000000,1,0,0,0,100,100,0,0,1,1.6,0,8,0,0,0,1\n\n")
	ass.WriteString("[Events]\nFormat: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text\n")

	tracks := make([]float64, 14)
	for _, d := range list {
		r := (d.color >> 16) & 0xff
		g := (d.color >> 8) & 0xff
		bl := d.color & 0xff
		colorTag := ""
		if d.color != 0xffffff && d.color != 0 {
			colorTag = fmt.Sprintf("\\c&H%02X%02X%02X&", bl, g, r)
		}
		if d.mode == 4 || d.mode == 5 {
			y := 60
			if d.mode == 4 {
				y = 980
			}
			fmt.Fprintf(&ass, "Dialogue: 1,%s,%s,TOP,,0,0,0,,{\\an8\\pos(960,%d)%s}%s\n",
				fmtASSTime(d.t), fmtASSTime(d.t+4.0), y, colorTag, d.text)
			continue
		}
		row := 0
		for i, until := range tracks {
			if until <= d.t {
				row = i
				break
			}
			if tracks[i] < tracks[row] {
				row = i
			}
		}
		tracks[row] = d.t + 3.2
		y := 54 + row*54
		textWidth := len([]rune(d.text)) * 44
		fmt.Fprintf(&ass, "Dialogue: 0,%s,%s,R2L,,0,0,0,,{\\move(%d,%d,%d,%d)%s}%s\n",
			fmtASSTime(d.t), fmtASSTime(d.t+9.5), 1920+textWidth/2, y, -textWidth/2, y, colorTag, d.text)
	}

	assPath := strings.TrimSuffix(videoPath, filepath.Ext(videoPath)) + ".ass"
	if err := os.WriteFile(assPath, []byte(ass.String()), 0o644); err != nil {
		return "", err
	}
	return assPath, nil
}

func fmtASSTime(sec float64) string {
	if sec < 0 {
		sec = 0
	}
	cs := int(sec*100 + 0.5)
	h := cs / 360000
	cs %= 360000
	m := cs / 6000
	cs %= 6000
	s := cs / 100
	cs %= 100
	return fmt.Sprintf("%d:%02d:%02d.%02d", h, m, s, cs)
}

// ---------------------------------------------------------------- Bilibili WBI + Native Subtitle SRT

var biliWbiMixinTab = []int{
	46, 47, 18, 2, 53, 8, 23, 32, 15, 50, 10, 31, 58, 3, 45, 35,
	27, 43, 5, 49, 33, 9, 42, 19, 29, 28, 14, 39, 12, 38, 41, 13,
	37, 48, 7, 16, 24, 55, 40, 61, 26, 17, 0, 1, 60, 51, 30, 4,
	22, 25, 54, 21, 56, 59, 6, 63, 57, 62, 11, 36, 20, 34, 44, 52,
}

func biliWbiMixinKey(imgURL, subURL string) string {
	keyPart := func(u string) string {
		if idx := strings.LastIndex(u, "/"); idx >= 0 {
			u = u[idx+1:]
		}
		if dot := strings.Index(u, "."); dot >= 0 {
			u = u[:dot]
		}
		return u
	}
	raw := keyPart(imgURL) + keyPart(subURL)
	if len(raw) == 0 {
		return ""
	}
	var out strings.Builder
	out.Grow(32)
	for _, idx := range biliWbiMixinTab {
		if idx < len(raw) {
			out.WriteByte(raw[idx])
			if out.Len() >= 32 {
				break
			}
		}
	}
	return out.String()
}

func biliSignWbiQuery(params map[string]string, mixinKey string, nowUnix int64) string {
	if nowUnix <= 0 {
		nowUnix = time.Now().Unix()
	}
	vals := url.Values{}
	filterChars := strings.NewReplacer("!", "", "'", "", "(", "", ")", "", "*", "")
	for k, v := range params {
		vals.Set(k, filterChars.Replace(v))
	}
	vals.Set("wts", strconv.FormatInt(nowUnix, 10))
	encoded := strings.ReplaceAll(vals.Encode(), "+", "%20")
	sum := md5.Sum([]byte(encoded + mixinKey))
	return encoded + "&w_rid=" + hex.EncodeToString(sum[:])
}

type biliSubtitleTrack struct {
	Lan         string `json:"lan"`
	LanDoc      string `json:"lan_doc"`
	SubtitleURL string `json:"subtitle_url"`
}

func isBiliChineseLan(lan string) bool {
	l := strings.ToLower(strings.TrimSpace(lan))
	return strings.HasPrefix(l, "zh") || l == "ai-zh" || l == "cn" || l == "chs" || l == "cht"
}

func isBiliEnglishLan(lan string) bool {
	l := strings.ToLower(strings.TrimSpace(lan))
	return l == "en" || strings.HasPrefix(l, "en-") || strings.HasPrefix(l, "en_") || l == "ai-en"
}

func selectBiliSubtitleTracks(tracks []biliSubtitleTrack, mode string) []biliSubtitleTrack {
	valid := make([]biliSubtitleTrack, 0, len(tracks))
	for _, tr := range tracks {
		if strings.TrimSpace(tr.SubtitleURL) != "" {
			valid = append(valid, tr)
		}
	}
	if len(valid) == 0 {
		return nil
	}
	if mode == "all" {
		return valid
	}
	var chosen []biliSubtitleTrack
	for _, tr := range valid {
		if mode == "zh" {
			if isBiliChineseLan(tr.Lan) {
				chosen = append(chosen, tr)
			}
		} else {
			if isBiliChineseLan(tr.Lan) || isBiliEnglishLan(tr.Lan) {
				chosen = append(chosen, tr)
			}
		}
	}
	if len(chosen) == 0 {
		return valid[:1]
	}
	return chosen
}

func biliSubtitleJSONToSRT(raw []byte) (string, int, error) {
	var payload struct {
		Body []struct {
			From    float64 `json:"from"`
			To      float64 `json:"to"`
			Content string  `json:"content"`
		} `json:"body"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return "", 0, err
	}
	cues := make([]SubtitleCue, 0, len(payload.Body))
	for _, item := range payload.Body {
		text := strings.TrimSpace(item.Content)
		if text == "" {
			continue
		}
		start := item.From
		if start < 0 {
			start = 0
		}
		end := item.To
		if end <= start {
			end = start + 0.2
		}
		startMS := int64(start*1000 + 0.5)
		endMS := int64(end*1000 + 0.5)
		if endMS <= startMS {
			endMS = startMS + 200
		}
		cues = append(cues, SubtitleCue{StartMS: startMS, EndMS: endMS, Text: text})
	}
	if len(cues) == 0 {
		return "", 0, nil
	}
	return FormatSRT(cues), len(cues), nil
}

func sanitizeBiliSubLan(lan string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(lan) {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return "sub"
	}
	return b.String()
}

// SaveSubtitlesSRT fetches Bilibili uploader or AI closed-caption subtitles via Bilibili's
// player/wbi/v2 API and writes standard .srt files alongside videoPath.
func (b *BilibiliService) SaveSubtitlesSRT(
	ctx context.Context,
	pageURL string,
	cid int64,
	videoPath, subLangMode, proxyStr string,
	extraCookies ...NetscapeCookie,
) (saved []string, needsLogin bool, err error) {
	bvid := ""
	if m := reBVID.FindStringSubmatch(pageURL); len(m) == 2 {
		bvid = m[1]
	}
	if bvid == "" && cid <= 0 {
		return nil, false, nil
	}

	client := NewHTTPClient(proxyStr, 15*time.Second)
	var cookies []NetscapeCookie
	if b != nil {
		cookies = append(cookies, b.LoadCookies()...)
	}
	cookies = append(cookies, extraCookies...)
	ck := CookieHeaderForURL(cookies, "https://api.bilibili.com/")
	hasAuthCookie := strings.Contains(strings.ToUpper(ck), "SESSDATA=")
	base := b.apiBase()

	doGet := func(targetURL string, withCookies bool) ([]byte, int, error) {
		req, rerr := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
		if rerr != nil {
			return nil, 0, rerr
		}
		req.Header.Set("User-Agent", browserUA)
		req.Header.Set("Referer", "https://www.bilibili.com/")
		if withCookies && ck != "" {
			req.Header.Set("Cookie", ck)
		}
		resp, derr := client.Do(req)
		if derr != nil {
			return nil, 0, derr
		}
		defer resp.Body.Close()
		var reader io.Reader = resp.Body
		switch strings.ToLower(resp.Header.Get("Content-Encoding")) {
		case "gzip":
			if gr, gerr := gzip.NewReader(resp.Body); gerr == nil {
				defer gr.Close()
				reader = gr
			}
		case "deflate":
			fr := flate.NewReader(resp.Body)
			defer fr.Close()
			reader = fr
		}
		data, rerr := io.ReadAll(io.LimitReader(reader, 8<<20))
		return data, resp.StatusCode, rerr
	}

	// Resolve CID from BVID if unknown (respecting ?p=N multi-part index).
	if cid <= 0 && bvid != "" {
		if body, code, gerr := doGet(base+"/x/web-interface/view?bvid="+url.QueryEscape(bvid), true); gerr == nil && code == http.StatusOK {
			var view struct {
				Data struct {
					CID   int64 `json:"cid"`
					Pages []struct {
						Page int   `json:"page"`
						CID  int64 `json:"cid"`
					} `json:"pages"`
				} `json:"data"`
			}
			if json.Unmarshal(body, &view) == nil {
				cid = view.Data.CID
				if u, perr := url.Parse(pageURL); perr == nil {
					if pNum, aerr := strconv.Atoi(u.Query().Get("p")); aerr == nil && pNum >= 1 {
						for _, pg := range view.Data.Pages {
							if pg.Page == pNum && pg.CID > 0 {
								cid = pg.CID
								break
							}
						}
					}
				}
			}
		}
	}
	if cid <= 0 {
		return nil, !hasAuthCookie, nil
	}

	// Fetch WBI keys from /x/web-interface/nav for signed /x/player/wbi/v2 request.
	mixinKey := ""
	if navBytes, code, gerr := doGet(base+"/x/web-interface/nav", true); gerr == nil && code == http.StatusOK {
		var nav struct {
			Data struct {
				WbiImg struct {
					ImgURL string `json:"img_url"`
					SubURL string `json:"sub_url"`
				} `json:"wbi_img"`
			} `json:"data"`
		}
		if json.Unmarshal(navBytes, &nav) == nil {
			mixinKey = biliWbiMixinKey(nav.Data.WbiImg.ImgURL, nav.Data.WbiImg.SubURL)
		}
	}

	playerParams := map[string]string{"cid": strconv.FormatInt(cid, 10)}
	if bvid != "" {
		playerParams["bvid"] = bvid
	}
	var playerURL string
	if mixinKey != "" {
		playerURL = base + "/x/player/wbi/v2?" + biliSignWbiQuery(playerParams, mixinKey, time.Now().Unix())
	} else {
		q := url.Values{}
		for k, v := range playerParams {
			q.Set(k, v)
		}
		playerURL = base + "/x/player/v2?" + q.Encode()
	}

	body, code, gerr := doGet(playerURL, true)
	if gerr != nil {
		return nil, false, gerr
	}
	if code != http.StatusOK {
		return nil, !hasAuthCookie, fmt.Errorf("bilibili player api HTTP %d", code)
	}
	var player struct {
		Code int `json:"code"`
		Data struct {
			NeedLoginSubtitle bool `json:"need_login_subtitle"`
			Subtitle          struct {
				Subtitles []biliSubtitleTrack `json:"subtitles"`
			} `json:"subtitle"`
		} `json:"data"`
	}
	if uerr := json.Unmarshal(body, &player); uerr != nil {
		return nil, false, uerr
	}

	tracks := selectBiliSubtitleTracks(player.Data.Subtitle.Subtitles, subLangMode)
	if len(tracks) == 0 {
		if player.Data.NeedLoginSubtitle || !hasAuthCookie {
			return nil, true, nil
		}
		return nil, false, nil
	}

	stem := strings.TrimSuffix(videoPath, filepath.Ext(videoPath))
	seenLan := map[string]bool{}
	for _, tr := range tracks {
		lan := sanitizeBiliSubLan(tr.Lan)
		if seenLan[lan] {
			continue
		}
		seenLan[lan] = true

		subURL := strings.TrimSpace(tr.SubtitleURL)
		if strings.HasPrefix(subURL, "//") {
			subURL = "https:" + subURL
		}
		subData, scode, serr := doGet(subURL, false)
		if serr != nil || scode != http.StatusOK || len(subData) == 0 {
			continue
		}
		srtText, count, cerr := biliSubtitleJSONToSRT(subData)
		if cerr != nil || count == 0 {
			continue
		}
		outPath := stem + "." + lan + ".srt"
		if werr := os.WriteFile(outPath, []byte(srtText), 0o644); werr != nil {
			continue
		}
		saved = append(saved, outPath)
	}
	return saved, false, nil
}
