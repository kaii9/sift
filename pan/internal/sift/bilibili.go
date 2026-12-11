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
	dataDir  string
	secrets  *SecretStore
	settings *SettingsStore

	mu  sync.Mutex
	seq atomic.Int64
	qrs map[string]*biliQRSession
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
