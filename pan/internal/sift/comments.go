package sift

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"pandl/internal/fsutil"
)

type CommentOptions struct {
	Sort    string   `json:"sort"` // "hot" | "time"
	MaxMain int      `json:"max_main"`
	Formats []string `json:"formats"`
	OutRoot string   `json:"out_root"`
}

type CommentItem struct {
	ID      string        `json:"id"`
	Author  string        `json:"author"`
	Content string        `json:"content"`
	Likes   int           `json:"likes"`
	Time    string        `json:"time"`
	Replies []CommentItem `json:"replies,omitempty"`
}

type CommentService struct {
	settings *SettingsStore
	bili     *BilibiliService
	emit     func(event string, data any)

	mu      sync.Mutex
	seq     atomic.Int64
	cancels map[string]context.CancelFunc
	last    map[string]string
}

func NewCommentService(settings *SettingsStore, bili *BilibiliService, emit func(string, any)) *CommentService {
	return &CommentService{
		settings: settings,
		bili:     bili,
		emit:     emit,
		cancels:  map[string]context.CancelFunc{},
		last:     map[string]string{},
	}
}

func IsCommentSupported(rawURL string) bool {
	u := strings.ToLower(rawURL)
	return reBVID.MatchString(rawURL) || reYTID.MatchString(rawURL) ||
		strings.Contains(u, "bilibili.com/video/") || strings.Contains(u, "youtube.com/watch") || strings.Contains(u, "youtu.be/")
}

func (c *CommentService) Start(rawURL string, opts CommentOptions) (map[string]any, error) {
	u := strings.TrimSpace(rawURL)
	if !IsCommentSupported(u) {
		return nil, errors.New("目前支持 B站 与 YouTube 视频评论导出")
	}
	if opts.MaxMain <= 0 {
		opts.MaxMain = 500
	}
	if opts.Sort == "" {
		opts.Sort = "hot"
	}
	if len(opts.Formats) == 0 {
		opts.Formats = []string{"html", "csv"}
	}
	ctx, cancel := context.WithCancel(context.Background())
	jobID := fmt.Sprintf("cmt-%d", c.seq.Add(1))
	c.mu.Lock()
	c.cancels[jobID] = cancel
	c.mu.Unlock()

	go c.run(ctx, jobID, u, opts)
	return map[string]any{"jobId": jobID, "url": u}, nil
}

func (c *CommentService) Cancel(jobID string) bool {
	c.mu.Lock()
	fn := c.cancels[jobID]
	c.mu.Unlock()
	if fn != nil {
		fn()
		return true
	}
	return false
}

func (c *CommentService) LastExport(rawURL string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.last[rawURL]
}

func (c *CommentService) run(ctx context.Context, jobID, rawURL string, opts CommentOptions) {
	defer func() {
		c.mu.Lock()
		delete(c.cancels, jobID)
		c.mu.Unlock()
	}()

	s := c.settings.Get()
	var title string
	var items []CommentItem
	var err error
	plat := "媒体"

	if m := reBVID.FindStringSubmatch(rawURL); len(m) == 2 {
		plat = "B站"
		title, items, err = c.fetchBilibili(ctx, jobID, m[1], opts, s.Proxy)
	} else if m := reYTID.FindStringSubmatch(rawURL); len(m) == 2 {
		plat = "YouTube"
		title, items, err = c.fetchYouTube(ctx, jobID, m[1], opts, s.Proxy, s.YtAPIKey)
	} else {
		err = errors.New("无法提取视频 ID")
	}

	if err != nil {
		stopped := ""
		if errors.Is(err, context.Canceled) {
			stopped = "canceled"
		}
		c.emit("commentDone", map[string]any{
			"jobId": jobID, "ok": false, "error": err.Error(), "stopped": stopped,
		})
		return
	}

	root := opts.OutRoot
	if root == "" {
		root = s.DownloadDir
	}
	outDir := filepath.Join(root, fsutil.BuildPackageDirName(plat, "评论", firstNonEmpty(title, "video")))
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		c.emit("commentDone", map[string]any{"jobId": jobID, "ok": false, "error": err.Error()})
		return
	}

	files := map[string]string{}
	totalCount := 0
	for _, it := range items {
		totalCount += 1 + len(it.Replies)
	}

	for _, f := range opts.Formats {
		switch strings.ToLower(f) {
		case "html":
			p := filepath.Join(outDir, "comments.html")
			if werr := writeCommentsHTML(p, title, rawURL, items); werr == nil {
				files["html"] = p
			}
		case "csv":
			p := filepath.Join(outDir, "comments.csv")
			if werr := writeCommentsCSV(p, items); werr == nil {
				files["csv"] = p
			}
		}
	}

	c.mu.Lock()
	c.last[rawURL] = outDir
	c.mu.Unlock()

	c.emit("commentDone", map[string]any{
		"jobId": jobID, "ok": true, "outDir": outDir, "files": files, "count": totalCount, "stopped": "",
	})
}

func (c *CommentService) fetchBilibili(ctx context.Context, jobID, bvid string, opts CommentOptions, proxyStr string) (string, []CommentItem, error) {
	c.emit("commentProgress", map[string]any{"jobId": jobID, "phase": "resolve", "done": 0, "total": opts.MaxMain, "message": "正在获取 B站视频信息…"})
	client, ck := c.bili.authedClient(proxyStr, 15*time.Second)

	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.bilibili.com/x/web-interface/view?bvid="+bvid, nil)
	req.Header.Set("User-Agent", browserUA)
	req.Header.Set("Referer", "https://www.bilibili.com/")
	if ck != "" {
		req.Header.Set("Cookie", ck)
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", nil, err
	}
	var view struct {
		Code int `json:"code"`
		Data struct {
			AID   int64  `json:"aid"`
			Title string `json:"title"`
		} `json:"data"`
	}
	decErr := json.NewDecoder(resp.Body).Decode(&view)
	_ = resp.Body.Close()
	if decErr != nil || view.Data.AID == 0 {
		return "", nil, errors.New("获取 B站视频 AID 失败")
	}

	sortCode := 2
	if opts.Sort == "time" {
		sortCode = 0
	}
	var items []CommentItem
	for pn := 1; len(items) < opts.MaxMain && pn <= 100; pn++ {
		if ctx.Err() != nil {
			return "", nil, ctx.Err()
		}
		u := fmt.Sprintf("https://api.bilibili.com/x/v2/reply?type=1&oid=%d&sort=%d&pn=%d&ps=20", view.Data.AID, sortCode, pn)
		r2, _ := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		r2.Header.Set("User-Agent", browserUA)
		r2.Header.Set("Referer", "https://www.bilibili.com/video/"+bvid)
		if ck != "" {
			r2.Header.Set("Cookie", ck)
		}
		res2, err := client.Do(r2)
		if err != nil {
			break
		}
		var page struct {
			Code int `json:"code"`
			Data struct {
				Page struct {
					Count int `json:"count"`
				} `json:"page"`
				Replies []struct {
					RPID   int64 `json:"rpid"`
					Like   int   `json:"like"`
					CTime  int64 `json:"ctime"`
					Member struct {
						Uname string `json:"uname"`
					} `json:"member"`
					Content struct {
						Message string `json:"message"`
					} `json:"content"`
					Replies []struct {
						RPID   int64 `json:"rpid"`
						Like   int   `json:"like"`
						CTime  int64 `json:"ctime"`
						Member struct {
							Uname string `json:"uname"`
						} `json:"member"`
						Content struct {
							Message string `json:"message"`
						} `json:"content"`
					} `json:"replies"`
				} `json:"replies"`
			} `json:"data"`
		}
		_ = json.NewDecoder(res2.Body).Decode(&page)
		_ = res2.Body.Close()
		if len(page.Data.Replies) == 0 {
			break
		}
		for _, r := range page.Data.Replies {
			it := CommentItem{
				ID:      strconv.FormatInt(r.RPID, 10),
				Author:  r.Member.Uname,
				Content: r.Content.Message,
				Likes:   r.Like,
				Time:    time.Unix(r.CTime, 0).Format("2006-01-02 15:04"),
			}
			for _, sub := range r.Replies {
				it.Replies = append(it.Replies, CommentItem{
					ID:      strconv.FormatInt(sub.RPID, 10),
					Author:  sub.Member.Uname,
					Content: sub.Content.Message,
					Likes:   sub.Like,
					Time:    time.Unix(sub.CTime, 0).Format("2006-01-02 15:04"),
				})
			}
			items = append(items, it)
			if len(items) >= opts.MaxMain {
				break
			}
		}
		total := min(opts.MaxMain, max(len(items), page.Data.Page.Count))
		c.emit("commentProgress", map[string]any{
			"jobId": jobID, "phase": "fetch", "done": len(items), "total": total,
			"message": fmt.Sprintf("已抓取 %d 条主评论…", len(items)),
		})
		time.Sleep(180 * time.Millisecond)
	}
	return view.Data.Title, items, nil
}

func (c *CommentService) fetchYouTube(ctx context.Context, jobID, videoID string, opts CommentOptions, proxyStr, apiKey string) (string, []CommentItem, error) {
	if strings.TrimSpace(apiKey) == "" {
		return "", nil, errors.New("导出 YouTube 评论请在「设置 → 网络与代理」填写 YouTube Data API v3 密钥")
	}
	client := NewHTTPClient(proxyStr, 15*time.Second)
	order := "relevance"
	if opts.Sort == "time" {
		order = "time"
	}
	var items []CommentItem
	pageToken := ""
	for len(items) < opts.MaxMain {
		if ctx.Err() != nil {
			return "", nil, ctx.Err()
		}
		q := url.Values{
			"part":       {"snippet,replies"},
			"videoId":    {videoID},
			"maxResults": {"100"},
			"order":      {order},
			"textFormat": {"plainText"},
			"key":        {apiKey},
		}
		if pageToken != "" {
			q.Set("pageToken", pageToken)
		}
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet,
			"https://www.googleapis.com/youtube/v3/commentThreads?"+q.Encode(), nil)
		resp, err := client.Do(req)
		if err != nil {
			return "", nil, err
		}
		var body struct {
			NextPageToken string `json:"nextPageToken"`
			Items         []struct {
				ID      string `json:"id"`
				Snippet struct {
					TopLevelComment struct {
						Snippet struct {
							AuthorDisplayName string `json:"authorDisplayName"`
							TextDisplay       string `json:"textDisplay"`
							LikeCount         int    `json:"likeCount"`
							PublishedAt       string `json:"publishedAt"`
						} `json:"snippet"`
					} `json:"topLevelComment"`
				} `json:"snippet"`
				Replies struct {
					Comments []struct {
						ID      string `json:"id"`
						Snippet struct {
							AuthorDisplayName string `json:"authorDisplayName"`
							TextDisplay       string `json:"textDisplay"`
							LikeCount         int    `json:"likeCount"`
							PublishedAt       string `json:"publishedAt"`
						} `json:"snippet"`
					} `json:"comments"`
				} `json:"replies"`
			} `json:"items"`
		}
		decErr := json.NewDecoder(resp.Body).Decode(&body)
		_ = resp.Body.Close()
		if decErr != nil {
			return "", nil, decErr
		}
		for _, th := range body.Items {
			top := th.Snippet.TopLevelComment.Snippet
			it := CommentItem{
				ID: th.ID, Author: top.AuthorDisplayName, Content: top.TextDisplay,
				Likes: top.LikeCount, Time: top.PublishedAt,
			}
			for _, r := range th.Replies.Comments {
				it.Replies = append(it.Replies, CommentItem{
					ID: r.ID, Author: r.Snippet.AuthorDisplayName, Content: r.Snippet.TextDisplay,
					Likes: r.Snippet.LikeCount, Time: r.Snippet.PublishedAt,
				})
			}
			items = append(items, it)
			if len(items) >= opts.MaxMain {
				break
			}
		}
		c.emit("commentProgress", map[string]any{
			"jobId": jobID, "phase": "fetch", "done": len(items), "total": opts.MaxMain,
			"message": fmt.Sprintf("已抓取 %d 条 YouTube 主评论…", len(items)),
		})
		if body.NextPageToken == "" {
			break
		}
		pageToken = body.NextPageToken
	}
	return "YouTube_" + videoID, items, nil
}

func writeCommentsCSV(path string, items []CommentItem) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	_, _ = f.Write([]byte{0xEF, 0xBB, 0xBF}) // UTF-8 BOM for Excel
	w := csv.NewWriter(f)
	_ = w.Write([]string{"层级", "作者", "点赞", "时间", "评论内容"})
	for _, it := range items {
		_ = w.Write([]string{"主评论", it.Author, strconv.Itoa(it.Likes), it.Time, it.Content})
		for _, sub := range it.Replies {
			_ = w.Write([]string{"回复", sub.Author, strconv.Itoa(sub.Likes), sub.Time, sub.Content})
		}
	}
	w.Flush()
	return w.Error()
}

func writeCommentsHTML(path, title, srcURL string, items []CommentItem) error {
	var b strings.Builder
	b.WriteString(`<!doctype html><html lang="zh-CN"><head><meta charset="utf-8"><meta name="color-scheme" content="light dark"><title>`)
	b.WriteString(html.EscapeString(title))
	b.WriteString(` - 评论归档</title><style>
body{font-family:-apple-system,BlinkMacSystemFont,"PingFang SC",sans-serif;max-width:780px;margin:32px auto;padding:0 20px;line-height:1.6;color:#0f172a;background:#f7f8fa}
@media(prefers-color-scheme:dark){body{color:#eef2f8;background:#0e1014}.card{background:#141820;border-color:#262c38}.sub{background:#1a202c}}
.card{background:#fff;border:1px solid #e2e8f0;border-radius:14px;padding:14px 16px;margin:12px 0}
.meta{font-size:12px;opacity:.65;margin-bottom:6px}.sub{background:#f1f5f9;border-radius:10px;padding:8px 12px;margin-top:8px;font-size:13px}
</style></head><body><h1>`)
	b.WriteString(html.EscapeString(title))
	b.WriteString(`</h1><p class="meta"><a href="`)
	b.WriteString(html.EscapeString(srcURL))
	b.WriteString(`" target="_blank">`)
	b.WriteString(html.EscapeString(srcURL))
	fmt.Fprintf(&b, `</a> · 共 %d 条主评论</p>`, len(items))
	for _, it := range items {
		b.WriteString(`<div class="card"><div class="meta"><strong>`)
		b.WriteString(html.EscapeString(it.Author))
		fmt.Fprintf(&b, `</strong> · 👍 %d · %s</div><div>%s</div>`,
			it.Likes, html.EscapeString(it.Time), strings.ReplaceAll(html.EscapeString(it.Content), "\n", "<br>"))
		for _, sub := range it.Replies {
			b.WriteString(`<div class="sub"><div class="meta"><strong>`)
			b.WriteString(html.EscapeString(sub.Author))
			fmt.Fprintf(&b, `</strong> · 👍 %d · %s</div><div>%s</div></div>`,
				sub.Likes, html.EscapeString(sub.Time), strings.ReplaceAll(html.EscapeString(sub.Content), "\n", "<br>"))
		}
		b.WriteString(`</div>`)
	}
	b.WriteString(`</body></html>`)
	return os.WriteFile(path, []byte(b.String()), 0o644)
}
