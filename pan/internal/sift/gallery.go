package sift

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"pandl/internal/engine"
	"pandl/internal/fsutil"
)

// nativeMultiConnMinSize is the minimum file size (8 MiB) for upgrading a
// Range-capable native direct stream to multi-connection segmented download.
var nativeMultiConnMinSize int64 = 8 << 20

type exportedImage struct {
	Index   int
	RelPath string
	LiveRel string
	Caption string
}

func buildGalleryOptions(res *NativeExtractResult) []QualityOption {
	n := len(res.Images)
	lives := 0
	maxW, maxH := 0, 0
	for _, im := range res.Images {
		if im.LiveURL != "" {
			lives++
		}
		if im.Width*im.Height > maxW*maxH {
			maxW, maxH = im.Width, im.Height
		}
	}
	dim := ""
	if maxW > 0 && maxH > 0 {
		dim = fmt.Sprintf("%d×%d", maxW, maxH)
	}

	var opts []QualityOption
	// Option 0 (Default): Markdown + Webpage Screenshot + All Original Images (+ Live Photos if any)
	{
		parts := []string{"Markdown 图文 + 网页截图"}
		if n > 0 {
			pic := fmt.Sprintf("全部 %d 张原图", n)
			if lives > 0 {
				pic += fmt.Sprintf(" + %d 段实况", lives)
			}
			parts = append(parts, pic)
		} else {
			parts = []string{"Markdown 正文 + 网页截图"}
		}
		if dim != "" {
			parts = append(parts, dim)
		}
		fmtCode := "gallery+md+shot"
		if lives > 0 {
			fmtCode = "gallery+md+shot+live"
		}
		opts = append(opts, QualityOption{
			Index:  len(opts),
			Label:  strings.Join(parts, " · "),
			Tag:    "Markdown+截图",
			Format: fmtCode,
			Kind:   "gallery",
		})
	}

	// Option 1: Markdown + Images (without webpage screenshot)
	{
		lbl := "Markdown 正文（不含截图）"
		if n > 0 {
			lbl = fmt.Sprintf("Markdown 图文 · 全部 %d 张原图（不含截图）", n)
		}
		fmtCode := "gallery+md"
		if lives > 0 {
			fmtCode = "gallery+md+live"
		}
		opts = append(opts, QualityOption{
			Index:  len(opts),
			Label:  lbl,
			Tag:    "Markdown",
			Format: fmtCode,
			Kind:   "gallery",
		})
	}

	// Option 2: Raw images only
	if n > 0 {
		parts := []string{fmt.Sprintf("仅下载全部 %d 张原图", n)}
		if dim != "" {
			parts = append(parts, dim)
		}
		opts = append(opts, QualityOption{
			Index:  len(opts),
			Label:  strings.Join(parts, " · "),
			Tag:    "原图",
			Format: "gallery+raw",
			Kind:   "gallery",
		})
	}

	// Attached videos (mixed photo+video post, e.g. X/Weibo)
	for i, st := range res.Streams {
		opts = append(opts, QualityOption{
			Index:    len(opts),
			Label:    "附带视频 · " + st.Label,
			Tag:      st.Tag,
			Format:   fmt.Sprintf("native-stream:%d", i),
			Kind:     "video",
			Res:      minPositive(st.Width, st.Height),
			Size:     st.Size,
			SizeText: fmtBytes(st.Size),
		})
	}

	// Optional BGM audio
	if res.BGM != nil {
		opts = append(opts, QualityOption{
			Index:    len(opts),
			Label:    res.BGM.Label,
			Tag:      res.BGM.Tag,
			Format:   "native-bgm",
			Kind:     "audio",
			Size:     res.BGM.Size,
			SizeText: fmtBytes(res.BGM.Size),
		})
	}
	return opts
}

func buildNativeVideoOptions(res *NativeExtractResult) []QualityOption {
	var opts []QualityOption
	for i, st := range res.Streams {
		resVal := minPositive(st.Width, st.Height)
		opts = append(opts, QualityOption{
			Index:           len(opts),
			Label:           st.Label,
			Tag:             st.Tag,
			Format:          fmt.Sprintf("native-stream:%d", i),
			Kind:            "video",
			Res:             resVal,
			ResolutionKnown: resVal > 0,
			Size:            st.Size,
			SizeText:        fmtBytes(st.Size),
		})
	}
	if res.BGM != nil {
		opts = append(opts, QualityOption{
			Index:    len(opts),
			Label:    res.BGM.Label,
			Tag:      res.BGM.Tag,
			Format:   "native-bgm",
			Kind:     "audio",
			Size:     res.BGM.Size,
			SizeText: fmtBytes(res.BGM.Size),
		})
	}
	return opts
}

func gallerySummaryText(images []GalleryImage) string {
	n := len(images)
	if n == 0 {
		return "图文正文 · Markdown + 截图"
	}
	lives := 0
	for _, im := range images {
		if im.LiveURL != "" {
			lives++
		}
	}
	if lives > 0 {
		return fmt.Sprintf("%d 张图片 · %d 段实况 · Markdown + 截图", n, lives)
	}
	return fmt.Sprintf("%d 张图片 · Markdown + 截图", n)
}

func yamlQuote(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", " ", "\r", "")
	return `"` + r.Replace(strings.TrimSpace(s)) + `"`
}

// RenderPostMarkdown generates a self-contained, Obsidian/Typora-friendly Markdown archive
// linking downloaded local images, Live Photos, BGM, and webpage screenshot.
func RenderPostMarkdown(post PostMeta, images []exportedImage, screenshotRel, bgmRel, screenshotNote string) string {
	var b strings.Builder
	b.WriteString("---\n")
	fmt.Fprintf(&b, "title: %s\n", yamlQuote(post.Title))
	fmt.Fprintf(&b, "platform: %s\n", yamlQuote(post.Platform))
	if post.Author != "" {
		fmt.Fprintf(&b, "author: %s\n", yamlQuote(post.Author))
	}
	if post.AuthorHandle != "" {
		fmt.Fprintf(&b, "author_handle: %s\n", yamlQuote(post.AuthorHandle))
	}
	if post.Subreddit != "" {
		fmt.Fprintf(&b, "subreddit: %s\n", yamlQuote(post.Subreddit))
	}
	if post.WebpageURL != "" {
		fmt.Fprintf(&b, "source_url: %s\n", yamlQuote(post.WebpageURL))
	}
	if post.Timestamp > 0 {
		fmt.Fprintf(&b, "published_at: %s\n", yamlQuote(time.Unix(post.Timestamp, 0).Local().Format("2006-01-02 15:04:05")))
	}
	fmt.Fprintf(&b, "exported_at: %s\n", yamlQuote(time.Now().Format("2006-01-02 15:04:05")))
	if post.Likes > 0 {
		fmt.Fprintf(&b, "likes: %d\n", post.Likes)
	}
	if post.Comments > 0 {
		fmt.Fprintf(&b, "comments: %d\n", post.Comments)
	}
	if post.Reposts > 0 {
		fmt.Fprintf(&b, "reposts: %d\n", post.Reposts)
	}
	if len(post.Tags) > 0 {
		quoted := make([]string, 0, len(post.Tags))
		for _, tg := range post.Tags {
			quoted = append(quoted, yamlQuote(tg))
		}
		fmt.Fprintf(&b, "tags: [%s]\n", strings.Join(quoted, ", "))
	}
	fmt.Fprintf(&b, "images: %d\n", len(images))
	if screenshotRel != "" {
		fmt.Fprintf(&b, "screenshot: %s\n", yamlQuote(screenshotRel))
	}
	b.WriteString("---\n\n")

	fmt.Fprintf(&b, "# %s\n\n", firstNonEmpty(post.Title, "图文存档"))

	var metaBits []string
	if post.Platform != "" {
		metaBits = append(metaBits, "**来源**："+post.Platform)
	}
	if post.Subreddit != "" {
		metaBits = append(metaBits, "**版块**："+post.Subreddit)
	}
	if post.Author != "" {
		a := post.Author
		if post.AuthorHandle != "" && !strings.EqualFold(post.AuthorHandle, post.Author) {
			a += " (@" + strings.TrimPrefix(post.AuthorHandle, "@") + ")"
		}
		metaBits = append(metaBits, "**作者**："+a)
	}
	if post.Timestamp > 0 {
		metaBits = append(metaBits, "**发布时间**："+time.Unix(post.Timestamp, 0).Local().Format("2006-01-02 15:04"))
	}
	if post.WebpageURL != "" {
		metaBits = append(metaBits, fmt.Sprintf("**原文链接**：[查看原帖](%s)", post.WebpageURL))
	}
	if len(metaBits) > 0 {
		b.WriteString("> " + strings.Join(metaBits, " · ") + "\n")
	}
	var statBits []string
	if post.Likes > 0 {
		statBits = append(statBits, fmt.Sprintf("赞 %d", post.Likes))
	}
	if post.Comments > 0 {
		statBits = append(statBits, fmt.Sprintf("评论 %d", post.Comments))
	}
	if post.Reposts > 0 {
		statBits = append(statBits, fmt.Sprintf("转发 %d", post.Reposts))
	}
	if len(statBits) > 0 {
		b.WriteString("> " + strings.Join(statBits, " · ") + "\n")
	}
	b.WriteString("\n")

	if strings.TrimSpace(post.Description) != "" {
		b.WriteString("## 正文内容\n\n")
		b.WriteString(strings.TrimSpace(post.Description))
		b.WriteString("\n\n")
	}

	if strings.TrimSpace(post.QuotedText) != "" {
		b.WriteString("### 引用内容")
		if post.QuotedAuthor != "" {
			b.WriteString("（" + post.QuotedAuthor + "）")
		}
		b.WriteString("\n\n")
		for _, line := range strings.Split(strings.TrimSpace(post.QuotedText), "\n") {
			b.WriteString("> " + line + "\n")
		}
		b.WriteString("\n")
	}

	if len(post.Tags) > 0 {
		var htags []string
		for _, tg := range post.Tags {
			htags = append(htags, "`#"+strings.TrimPrefix(tg, "#")+"`")
		}
		b.WriteString("**标签**：" + strings.Join(htags, " ") + "\n\n")
	}

	if len(images) > 0 {
		fmt.Fprintf(&b, "## 图片内容（共 %d 张）\n\n", len(images))
		for _, im := range images {
			alt := fmt.Sprintf("图 %d", im.Index)
			if im.Caption != "" {
				alt = im.Caption
			}
			fmt.Fprintf(&b, "![%s](%s)\n", alt, filepath.ToSlash(im.RelPath))
			if im.Caption != "" {
				fmt.Fprintf(&b, "*%s*\n", im.Caption)
			}
			if im.LiveRel != "" {
				fmt.Fprintf(&b, "- 实况视频：[%s](%s)\n", filepath.Base(im.LiveRel), filepath.ToSlash(im.LiveRel))
			}
			b.WriteString("\n")
		}
	}

	if bgmRel != "" {
		fmt.Fprintf(&b, "## 背景音乐\n\n- [%s](%s)\n\n", filepath.Base(bgmRel), filepath.ToSlash(bgmRel))
	}

	if screenshotRel != "" {
		b.WriteString("## 原网页截图\n\n")
		fmt.Fprintf(&b, "![原网页截图](%s)\n", filepath.ToSlash(screenshotRel))
	} else if screenshotNote != "" {
		b.WriteString("## 原网页截图\n\n")
		fmt.Fprintf(&b, "> %s\n", screenshotNote)
	}

	return b.String()
}

// ---------------------------------------------------------------- MediaEngine Gallery & Native Stream Runners

func (m *MediaEngine) runGalleryTask(ctx context.Context, t *MediaTask, s Settings) {
	m.mu.Lock()
	if t.stopReason == "pause" || t.stopReason == "cancel" {
		m.mu.Unlock()
		return
	}
	t.Status = "running"
	t.StatusText = statusTextMap["running"]
	t.Stage = "准备保存图文资源…"
	t.Rev++
	m.mu.Unlock()
	m.emitTask(t, true)

	wantMD := strings.Contains(t.option.Format, "+md")
	wantShot := strings.Contains(t.option.Format, "+shot")
	wantLive := strings.Contains(t.option.Format, "+live")
	images := t.galleryImages
	cookies := LoadAllCookies(m.secrets, m.dataDir, t.extraCookies)

	assetsDir := filepath.Join(t.PackageDir, "assets")
	if !wantMD {
		assetsDir = t.PackageDir
	}
	if len(images) > 0 || t.nativeBGM != nil {
		if err := os.MkdirAll(assetsDir, 0o755); err != nil {
			m.failTask(t, "创建保存目录失败："+err.Error(), err.Error())
			return
		}
	}

	// Calculate total steps for smooth progress bar
	totalSteps := len(images)
	if wantLive {
		for _, im := range images {
			if im.LiveURL != "" {
				totalSteps++
			}
		}
	}
	if wantShot {
		totalSteps++
	}
	if wantMD {
		totalSteps++
	}
	if totalSteps <= 0 {
		totalSteps = 1
	}

	var doneSteps atomic.Int64
	var imagesDone atomic.Int64
	var shotDone atomic.Bool
	var totalBytes atomic.Int64
	client := NewHTTPClient(s.Proxy, 45*time.Second)

	workCtx, cancelWork := context.WithCancel(ctx)
	defer cancelWork()

	width := 2
	if len(images) >= 100 {
		width = 3
	}

	// Capture webpage screenshot concurrently with original images/live photos so Chrome load overlaps network I/O.
	canShot := wantShot && (m.screenshotFn != nil || m.browser != nil)
	screenshotRel := ""
	screenshotNote := ""
	var shotWg sync.WaitGroup
	if canShot {
		shotPath := filepath.Join(t.PackageDir, "screenshot.png")
		shotURL := firstNonEmpty(t.postMeta.WebpageURL, t.URL)
		captureShot := m.screenshotFn
		if captureShot == nil {
			captureShot = m.browser.CapturePageScreenshot
		}
		shotWg.Add(1)
		go func() {
			defer shotWg.Done()
			defer shotDone.Store(true)
			if serr := captureShot(workCtx, shotURL, shotPath, cookies); serr == nil {
				screenshotRel = "screenshot.png"
				if st, statErr := os.Stat(shotPath); statErr == nil {
					totalBytes.Add(st.Size())
				}
				m.mu.Lock()
				t.OwnedFiles = append(t.OwnedFiles, shotPath)
				t.Rev++
				m.mu.Unlock()
			} else if !errors.Is(serr, context.Canceled) && workCtx.Err() == nil {
				screenshotNote = fmt.Sprintf("未能自动捕获网页截图（%s），正文与原图已完整保存。", Redact(serr.Error()))
			}
			if workCtx.Err() != nil {
				return
			}
			step := doneSteps.Add(1)
			m.mu.Lock()
			t.Downloaded = totalBytes.Load()
			t.Progress = math.Min(0.97, float64(step)/float64(totalSteps))
			if int(imagesDone.Load()) >= len(images) && wantMD {
				t.Stage = "正在生成 Markdown 文档…"
			}
			t.Rev++
			m.mu.Unlock()
			m.emitTask(t, false)
		}()
	}

	exported := make([]exportedImage, len(images))
	var firstErr error
	var errMu sync.Mutex
	var imgWg sync.WaitGroup
	dlSem := make(chan struct{}, 6)

	for idx, im := range images {
		i := idx
		img := im
		imgWg.Add(1)
		go func() {
			defer imgWg.Done()
			select {
			case dlSem <- struct{}{}:
				defer func() { <-dlSem }()
			case <-workCtx.Done():
				return
			}
			ext := firstNonEmpty(img.Ext, "jpg")
			fname := fmt.Sprintf("%0*d.%s", width, i+1, ext)
			dest := filepath.Join(assetsDir, fname)
			urls := append([]string{img.URL}, img.AltURLs...)
			n, err := downloadWithFallbackLimited(workCtx, client, urls, dest, img.Headers, cookies, m.rateLimiter)
			if err != nil {
				errMu.Lock()
				if firstErr == nil {
					firstErr = fmt.Errorf("第 %d 张图片下载失败：%w", i+1, err)
				}
				errMu.Unlock()
				return
			}
			totalBytes.Add(n)
			rel := fname
			if wantMD {
				rel = filepath.Join("assets", fname)
			}
			ei := exportedImage{Index: i + 1, RelPath: rel, Caption: img.Caption}

			imgCnt := int(imagesDone.Add(1))
			step := doneSteps.Add(1)
			m.mu.Lock()
			t.OwnedFiles = append(t.OwnedFiles, dest)
			t.Downloaded = totalBytes.Load()
			t.Progress = math.Min(0.95, float64(step)/float64(totalSteps))
			if imgCnt >= len(images) && canShot && !shotDone.Load() {
				t.Stage = "正在截取原网页高清截图…"
			} else {
				t.Stage = fmt.Sprintf("下载图片 %d/%d", min(imgCnt, len(images)), len(images))
			}
			t.Rev++
			m.mu.Unlock()
			m.emitTask(t, false)

			if wantLive && img.LiveURL != "" {
				lExt := firstNonEmpty(img.LiveExt, "mp4")
				lName := fmt.Sprintf("%0*d.%s", width, i+1, lExt)
				lDest := filepath.Join(assetsDir, lName)
				if ln, lerr := downloadWithFallbackLimited(workCtx, client, []string{img.LiveURL}, lDest, img.Headers, cookies, m.rateLimiter); lerr == nil {
					totalBytes.Add(ln)
					if wantMD {
						ei.LiveRel = filepath.Join("assets", lName)
					} else {
						ei.LiveRel = lName
					}
					m.mu.Lock()
					t.OwnedFiles = append(t.OwnedFiles, lDest)
					t.Rev++
					m.mu.Unlock()
				}
				step2 := doneSteps.Add(1)
				m.mu.Lock()
				t.Downloaded = totalBytes.Load()
				t.Progress = math.Min(0.95, float64(step2)/float64(totalSteps))
				t.Rev++
				m.mu.Unlock()
				m.emitTask(t, false)
			}
			exported[i] = ei
		}()
	}
	imgWg.Wait()

	if m.checkTaskStopped(t) {
		cancelWork()
		shotWg.Wait()
		return
	}
	if firstErr != nil && len(images) > 0 {
		// Check if at least some images succeeded
		okCount := 0
		for _, ei := range exported {
			if ei.RelPath != "" {
				okCount++
			}
		}
		if okCount == 0 {
			cancelWork()
			shotWg.Wait()
			m.failTask(t, firstErr.Error(), firstErr.Error())
			return
		}
	}

	if canShot && !shotDone.Load() {
		m.mu.Lock()
		t.Stage = "正在截取原网页高清截图…"
		t.Rev++
		m.mu.Unlock()
		m.emitTask(t, true)
	}
	shotWg.Wait()

	// Keep only successfully downloaded images
	validExported := make([]exportedImage, 0, len(exported))
	for _, ei := range exported {
		if ei.RelPath != "" {
			validExported = append(validExported, ei)
		}
	}

	if m.checkTaskStopped(t) {
		return
	}

	// Render & write Markdown document
	finalPath := t.PackageDir
	if wantMD {
		m.mu.Lock()
		t.Stage = "正在生成 Markdown 文档…"
		t.Rev++
		m.mu.Unlock()
		m.emitTask(t, true)

		post := t.postMeta
		if post.Title == "" {
			post.Title = t.Title
		}
		if post.Platform == "" {
			post.Platform = t.Platform
		}
		if post.WebpageURL == "" {
			post.WebpageURL = t.URL
		}
		mdContent := RenderPostMarkdown(post, validExported, screenshotRel, "", screenshotNote)
		mdName := fsutil.SanitizeName(firstNonEmpty(t.Title, "post")) + ".md"
		mdPath := filepath.Join(t.PackageDir, mdName)
		if err := fsutil.WriteFileAtomic(mdPath, []byte(mdContent)); err != nil {
			m.failTask(t, "写入 Markdown 文件失败："+err.Error(), err.Error())
			return
		}
		totalBytes.Add(int64(len(mdContent)))
		finalPath = mdPath
	}

	finalSize := totalBytes.Load()
	m.finishMediaTask(t, finalPath, finalSize, "gallery", len(validExported), s)
}

func (m *MediaEngine) runDirectStreamTask(ctx context.Context, t *MediaTask, st DirectStream, s Settings) {
	m.mu.Lock()
	if t.stopReason == "pause" || t.stopReason == "cancel" {
		m.mu.Unlock()
		return
	}
	t.Status = "running"
	t.StatusText = statusTextMap["running"]
	t.Stage = "正在连接媒体流…"
	t.Rev++
	m.mu.Unlock()
	m.emitTask(t, true)

	ext := firstNonEmpty(st.Ext, "mp4")
	baseName := fsutil.SanitizeName(firstNonEmpty(t.Title, "media"))
	if t.Quality != "" && s.FilenameTemplate != "title" {
		baseName = fsutil.SanitizeName(fmt.Sprintf("%s [%s]", baseName, t.Quality))
	}
	dest := filepath.Join(t.PackageDir, baseName+"."+ext)
	partial := dest + ".part"
	if _, err := os.Lstat(dest); !errors.Is(err, os.ErrNotExist) {
		m.failTask(t, "目标文件已存在或无法访问，续传文件已保留", "")
		return
	}

	wantsSection := len(t.Section) > 0
	var secStart, secEnd float64
	var ffBin string
	if wantsSection {
		if len(t.Section) != 2 ||
			math.IsNaN(t.Section[0]) || math.IsNaN(t.Section[1]) ||
			math.IsInf(t.Section[0], 0) || math.IsInf(t.Section[1], 0) ||
			t.Section[0] < 0 || t.Section[1] <= t.Section[0] {
			m.failTask(t, "无效的截取时间区间", "")
			return
		}
		secStart, secEnd = t.Section[0], t.Section[1]
		ffBin = m.findFFmpeg()
		if ffBin == "" {
			m.failTask(t, "原生流截取片段需要内置 FFmpeg，未找到 ffmpeg 工具", "")
			return
		}
	}

	// For section trims, stage the full untrimmed stream in .src.part (never dest/.part)
	// so crash/restart recovery can never mistake the untrimmed download for the final clip.
	downloadTarget := partial
	srcPartial := ""
	if wantsSection {
		srcPartial = dest + ".src.part"
		downloadTarget = srcPartial
	}

	cookies := LoadAllCookies(m.secrets, m.dataDir, t.extraCookies)
	client := NewDownloadHTTPClient(s.Proxy) // streaming/Range download: HTTP/1.1 without gzip, bounded by ctx
	urls := append([]string{st.URL}, st.AltURLs...)
	statePath := downloadTarget + ".state.json"

	m.mu.Lock()
	if !slices.Contains(t.OwnedFiles, downloadTarget) {
		t.OwnedFiles = append(t.OwnedFiles, downloadTarget)
	}
	if !slices.Contains(t.OwnedFiles, statePath) {
		t.OwnedFiles = append(t.OwnedFiles, statePath)
	}
	m.mu.Unlock()

	var dlErr error
	for _, u := range urls {
		if strings.TrimSpace(u) == "" {
			continue
		}
		dlErr = m.downloadNativeStreamURL(ctx, client, u, downloadTarget, statePath, st.Headers, cookies, s, t)
		if dlErr == nil || errors.Is(dlErr, context.Canceled) {
			break
		}
	}
	if m.checkTaskStopped(t) {
		if t.stopReason == "cancel" {
			_ = os.Remove(statePath)
			_ = os.Remove(downloadTarget)
			if wantsSection {
				_ = os.Remove(srcPartial)
			}
		}
		return
	}
	if dlErr != nil {
		m.failTask(t, "下载失败："+dlErr.Error(), dlErr.Error())
		return
	}
	_ = os.Remove(statePath)
	if _, err := os.Lstat(dest); !errors.Is(err, os.ErrNotExist) {
		m.failTask(t, "目标文件已存在或无法访问，续传文件已保留", "")
		return
	}

	if wantsSection {
		_, _, srcDur := ProbeVideoMedia(ctx, srcPartial)
		if srcDur > 0 && secStart >= srcDur-0.05 {
			_ = os.Remove(srcPartial)
			m.failTask(t, fmt.Sprintf("截取起点 %.1fs 超出源媒体总时长 %.1fs", secStart, srcDur), "")
			return
		}
		effDur := secEnd - secStart
		if srcDur > 0 && secEnd > srcDur {
			effDur = srcDur - secStart
		}
		if effDur <= 0.01 {
			_ = os.Remove(srcPartial)
			m.failTask(t, "截取区间时长过短，无法生成有效片段", "")
			return
		}

		m.mu.Lock()
		t.Status = "merging"
		t.StatusText = statusTextMap["merging"]
		t.Speed = 0
		t.ETA = nil
		t.Stage = "正在裁剪片段…"
		t.Rev++
		m.mu.Unlock()
		m.emitTask(t, true)

		clipTmp := filepath.Join(t.PackageDir, ".sift-clip-"+baseName+"."+ext)
		_ = os.Remove(clipTmp)
		rawErr, trimErr := trimNativeStreamFile(ctx, ffBin, srcPartial, clipTmp, ext, st.Kind == "audio", secStart, effDur, t.precise)
		if m.checkTaskStopped(t) {
			_ = os.Remove(clipTmp)
			if t.stopReason == "cancel" {
				_ = os.Remove(srcPartial)
			}
			return
		}
		if trimErr != nil {
			_ = os.Remove(clipTmp)
			m.failTask(t, "片段裁剪失败："+firstNonEmpty(trimTailLine(rawErr), trimErr.Error()), rawErr)
			return
		}
		clipInfo, statErr := os.Lstat(clipTmp)
		if statErr != nil || !clipInfo.Mode().IsRegular() || clipInfo.Size() == 0 {
			_ = os.Remove(clipTmp)
			m.failTask(t, "片段裁剪未生成有效输出文件", rawErr)
			return
		}
		if _, _, outDur := ProbeVideoMedia(ctx, clipTmp); outDur > 0 {
			if t.precise && math.Abs(outDur-effDur) > 0.5 {
				_ = os.Remove(clipTmp)
				m.failTask(t, fmt.Sprintf("精准裁剪输出时长异常（期望 %.2fs，实际 %.2fs）", effDur, outDur), rawErr)
				return
			}
			if !t.precise && srcDur > 0 && effDur < srcDur-1.0 && outDur >= srcDur-0.05 {
				_ = os.Remove(clipTmp)
				m.failTask(t, fmt.Sprintf("快速裁剪未生效（源时长 %.2fs，输出 %.2fs），建议改用精准裁剪", srcDur, outDur), rawErr)
				return
			}
		}
		_ = os.Remove(partial)
		if err := os.Rename(clipTmp, partial); err != nil {
			_ = os.Remove(clipTmp)
			m.failTask(t, "暂存裁剪片段失败："+err.Error(), err.Error())
			return
		}
	}

	info, err := os.Lstat(partial)
	if err != nil || !info.Mode().IsRegular() {
		m.failTask(t, "无法读取已下载的媒体内容", "")
		return
	}
	m.mu.Lock()
	t.nativeOutput = &nativeMediaOutput{Path: dest, Size: info.Size(), ModTime: info.ModTime()}
	err = m.saveTasksLocked()
	m.mu.Unlock()
	if err != nil {
		m.failTask(t, err.Error(), "")
		return
	}
	if m.checkTaskStopped(t) {
		return
	}
	if err := os.Rename(partial, dest); err != nil {
		m.failTask(t, "保存文件失败："+err.Error(), err.Error())
		return
	}
	if srcPartial != "" {
		_ = os.Remove(srcPartial)
	}
	_ = os.Remove(statePath)
	m.mu.Lock()
	t.OwnedFiles = slices.DeleteFunc(t.OwnedFiles, func(p string) bool {
		return p == downloadTarget || p == statePath || p == partial
	})
	if !slices.Contains(t.OwnedFiles, dest) {
		t.OwnedFiles = append(t.OwnedFiles, dest)
	}
	m.mu.Unlock()

	// Optional cover image alongside direct video
	if t.SaveCover && t.Thumbnail != "" {
		cExt := imageExtFromURL(t.Thumbnail, "jpg")
		cDest := filepath.Join(t.PackageDir, baseName+"_封面."+cExt)
		if _, err := downloadWithFallbackLimited(ctx, NewHTTPClient(s.Proxy, 20*time.Second), []string{t.Thumbnail}, cDest, st.Headers, cookies, m.rateLimiter); err == nil {
			m.mu.Lock()
			t.OwnedFiles = append(t.OwnedFiles, cDest)
			t.Rev++
			m.mu.Unlock()
		}
	}

	ctype := "video"
	if st.Kind == "audio" {
		ctype = "audio"
	}
	m.finishMediaTask(t, dest, info.Size(), ctype, 0, s)
}

func buildNativeStreamHeaders(rawURL string, headers map[string]string, cookies []NetscapeCookie) http.Header {
	hdr := make(http.Header, len(headers)+2)
	for k, v := range headers {
		if k != "" && v != "" {
			hdr.Set(k, v)
		}
	}
	if hdr.Get("User-Agent") == "" {
		hdr.Set("User-Agent", desktopUA)
	}
	if ck := CookieHeaderForURL(cookies, rawURL); ck != "" {
		hdr.Set("Cookie", ck)
	}
	return hdr
}

// probeNativeStreamRange tests whether rawURL serves 206 byte ranges with a known total size
// and does not advertise Accept-Ranges: none.
func probeNativeStreamRange(ctx context.Context, client *http.Client, rawURL string, hdr http.Header) (size int64, supportsRange bool, ok bool) {
	pctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(pctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return 0, false, false
	}
	for k, vals := range hdr {
		req.Header[k] = append([]string(nil), vals...)
	}
	req.Header.Set("Range", "bytes=0-0")

	resp, err := client.Do(req)
	if err != nil {
		return 0, false, false
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		return 0, false, false
	}
	acceptRanges := strings.ToLower(strings.TrimSpace(resp.Header.Get("Accept-Ranges")))
	if resp.StatusCode == http.StatusPartialContent {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		if acceptRanges == "none" {
			return 0, false, true
		}
		var start, end int64
		var totalStr string
		n, _ := fmt.Sscanf(strings.TrimSpace(resp.Header.Get("Content-Range")), "bytes %d-%d/%s", &start, &end, &totalStr)
		if n == 3 && start == 0 && totalStr != "" && totalStr != "*" {
			if total, perr := strconv.ParseInt(totalStr, 10, 64); perr == nil && total > 0 {
				return total, true, true
			}
		}
		return 0, false, true
	}
	if resp.StatusCode == http.StatusOK {
		return resp.ContentLength, false, true
	}
	return 0, false, false
}

func (m *MediaEngine) downloadNativeStreamURL(
	ctx context.Context,
	client *http.Client,
	rawURL, partialPath, statePath string,
	headers map[string]string,
	cookies []NetscapeCookie,
	s Settings,
	t *MediaTask,
) error {
	// If an existing sequential .part file is present without a multi-connection checkpoint,
	// keep resuming sequentially with streamToFile instead of truncating it.
	_, partErr := os.Lstat(partialPath)
	_, stateErr := os.Lstat(statePath)
	hasLegacyPartial := partErr == nil && errors.Is(stateErr, os.ErrNotExist)
	hasSavedMultiState := partErr == nil && stateErr == nil

	conns := max(1, s.Connections)
	hdr := buildNativeStreamHeaders(rawURL, headers, cookies)

	if !hasLegacyPartial && !strings.Contains(strings.ToLower(rawURL), ".m3u8") && (conns > 1 || hasSavedMultiState) {
		size, supportsRange, probeOK := probeNativeStreamRange(ctx, client, rawURL, hdr)
		if probeOK && supportsRange && size > nativeMultiConnMinSize {
			return m.downloadNativeMultiConn(ctx, client, rawURL, hdr, partialPath, statePath, size, conns, t)
		}
		// If a stale multi-connection state existed for a resource that no longer supports Range, clean it before single-stream fallback.
		if hasSavedMultiState && probeOK && !supportsRange {
			_ = os.Remove(statePath)
			_ = os.Remove(partialPath)
		}
	}
	return m.streamToFile(ctx, client, rawURL, partialPath, headers, cookies, t)
}

func (m *MediaEngine) downloadNativeMultiConn(
	ctx context.Context,
	client *http.Client,
	rawURL string,
	hdr http.Header,
	partialPath, statePath string,
	size int64,
	conns int,
	t *MediaTask,
) error {
	var saved engine.State
	if err := fsutil.ReadJSON(statePath, &saved); err != nil {
		saved = engine.State{}
	}

	var recvCounter atomic.Int64
	getSource := func(_ context.Context, _ bool) (*engine.Source, error) {
		return &engine.Source{
			URL:    rawURL,
			Header: hdr.Clone(),
			Size:   size,
		}, nil
	}

	dl := engine.New(engine.Options{
		Path:     partialPath,
		Conns:    conns,
		MinSplit: 1 << 20,
		BufSize:  256 << 10,
		Client:   client,
		Limiter:  m.rateLimiter,
		Counter:  &recvCounter,
	}, getSource, saved)

	doneCh := make(chan struct{})
	var reporterWg sync.WaitGroup
	reporterWg.Add(1)
	go func() {
		defer reporterWg.Done()
		ticker := time.NewTicker(250 * time.Millisecond)
		defer ticker.Stop()
		lastTime := time.Now()
		var lastRecv int64
		ticks := 0
		for {
			select {
			case <-doneCh:
				return
			case now := <-ticker.C:
				ticks++
				curRecv := recvCounter.Load()
				dt := now.Sub(lastTime).Seconds()
				spd := 0.0
				if dt > 0 {
					spd = float64(curRecv-lastRecv) / dt
				}
				doneBytes := dl.Downloaded()
				totalBytes := dl.Size()
				if totalBytes <= 0 {
					totalBytes = size
				}
				active := dl.ActiveConns()
				stage := "下载中"
				if active > 1 {
					stage = fmt.Sprintf("多线程下载中 (%d 连接)", active)
				}
				m.mu.Lock()
				t.Downloaded = doneBytes
				if totalBytes > 0 {
					t.Total = totalBytes
					t.Progress = math.Min(0.99, float64(doneBytes)/float64(totalBytes))
				}
				t.Speed = spd
				if totalBytes > doneBytes && spd > 0 {
					eta := float64(totalBytes-doneBytes) / spd
					t.ETA = &eta
				} else {
					t.ETA = nil
				}
				t.Stage = stage
				t.Rev++
				m.mu.Unlock()
				m.emitTask(t, false)
				if ticks%6 == 0 {
					_ = fsutil.WriteJSON(statePath, dl.Checkpoint())
				}
				lastTime = now
				lastRecv = curRecv
			}
		}
	}()

	err := dl.Run(ctx)
	close(doneCh)
	reporterWg.Wait()

	if err != nil {
		if ctx.Err() != nil {
			m.mu.RLock()
			stopReason := t.stopReason
			m.mu.RUnlock()
			if stopReason == "cancel" {
				_ = os.Remove(statePath)
				_ = os.Remove(partialPath)
			} else {
				_ = fsutil.WriteJSON(statePath, dl.Checkpoint())
			}
		} else {
			_ = fsutil.WriteJSON(statePath, dl.Checkpoint())
		}
		return err
	}

	_ = os.Remove(statePath)
	m.mu.Lock()
	t.Downloaded = size
	t.Total = size
	t.Progress = 0.99
	t.Speed = 0
	t.ETA = nil
	t.Rev++
	m.mu.Unlock()
	return nil
}

func (m *MediaEngine) streamToFile(ctx context.Context, client *http.Client, rawURL, partialPath string, headers map[string]string, cookies []NetscapeCookie, t *MediaTask) error {
	var offset int64
	if st, err := os.Lstat(partialPath); err == nil {
		if !st.Mode().IsRegular() {
			return errors.New("断点续传文件类型不受支持")
		}
		offset = st.Size()
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	for k, v := range headers {
		if k != "" && v != "" {
			req.Header.Set(k, v)
		}
	}
	if req.Header.Get("User-Agent") == "" {
		req.Header.Set("User-Agent", desktopUA)
	}
	if ck := CookieHeaderForURL(cookies, rawURL); ck != "" {
		req.Header.Set("Cookie", ck)
	}
	if offset > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
	}

	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusRequestedRangeNotSatisfiable && offset > 0 {
		// A 416 also occurs if the remote file shrank. Only an exact size
		// match means the partial file already contains the entire response.
		if resp.Header.Get("Content-Range") == fmt.Sprintf("bytes */%d", offset) {
			return nil
		}
		return errors.New("远端文件大小已变化，无法安全续传")
	}
	if resp.StatusCode >= 400 {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	flag := os.O_CREATE | os.O_WRONLY | os.O_TRUNC
	var total int64
	if resp.StatusCode == http.StatusPartialContent {
		var start, end int64
		var remoteSize string
		n, _ := fmt.Sscanf(resp.Header.Get("Content-Range"), "bytes %d-%d/%s", &start, &end, &remoteSize)
		if n != 3 || start != offset || end < start {
			return errors.New("服务器返回的下载范围与断点不一致")
		}
		if resp.ContentLength >= 0 && resp.ContentLength != end-start+1 {
			return errors.New("服务器返回的下载范围与内容长度不一致")
		}
		if remoteSize != "*" {
			size, err := strconv.ParseInt(remoteSize, 10, 64)
			if err != nil || size != end+1 {
				return errors.New("服务器未返回剩余的完整媒体内容")
			}
		}
		flag = os.O_CREATE | os.O_WRONLY | os.O_APPEND
		total = end + 1
	} else {
		offset = 0
		if resp.ContentLength > 0 {
			total = resp.ContentLength
		}
	}

	f, err := os.OpenFile(partialPath, flag, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()

	buf := make([]byte, 256*1024)
	done := offset
	lastTime := time.Now()
	var lastBytes int64 = offset
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if m.rateLimiter != nil {
				if werr := m.rateLimiter.WaitN(ctx, n); werr != nil {
					return werr
				}
			}
			if total > 0 && int64(n) > total-done {
				return errors.New("服务器返回的媒体内容超出预期长度")
			}
			if _, werr := f.Write(buf[:n]); werr != nil {
				return werr
			}
			done += int64(n)
			now := time.Now()
			if dt := now.Sub(lastTime).Seconds(); dt >= 0.25 {
				spd := float64(done-lastBytes) / dt
				m.mu.Lock()
				t.Downloaded = done
				if total > 0 {
					t.Total = total
					t.Progress = math.Min(0.99, float64(done)/float64(total))
				}
				t.Speed = spd
				if total > done && spd > 0 {
					eta := float64(total-done) / spd
					t.ETA = &eta
				}
				t.Stage = "下载中"
				t.Rev++
				m.mu.Unlock()
				m.emitTask(t, false)
				lastTime = now
				lastBytes = done
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return rerr
		}
	}
	if total > 0 && done != total {
		return io.ErrUnexpectedEOF
	}
	return f.Close()
}

func (m *MediaEngine) checkTaskStopped(t *MediaTask) bool {
	m.mu.Lock()
	var status string
	switch {
	case t.stopReason == "pause":
		status = "paused"
	case t.stopReason == "cancel":
		status = "canceled"
	case m.baseCtx.Err() != nil:
		status = "queued"
	}
	if status == "" {
		m.mu.Unlock()
		return false
	}
	setStoppedState(t, status)
	t.Rev++
	m.mu.Unlock()
	m.emitTask(t, true)
	return true
}

func (m *MediaEngine) finishMediaTask(t *MediaTask, finalPath string, fsize int64, ctype string, count int, s Settings) {
	m.mu.Lock()
	cp := snapshotTaskLocked(t)
	cp.Filepath = finalPath
	if fsize > 0 {
		cp.Total = fsize
		cp.Downloaded = fsize
	}
	m.mu.Unlock()

	var recID int64
	var archiveErr error
	if m.hist != nil {
		recID, archiveErr = m.hist.AddRecordWithPackage(
			cp.vkey, cp.Title, cp.Platform, cp.Uploader, cp.URL, cp.Quality, cp.Filepath, cp.PackageDir,
			cp.Total, "video", count, cp.Thumbnail, ctype, mediaOwnedFiles(cp)...,
		)
	}
	if archiveErr != nil {
		m.emit("log", map[string]any{"level": "error", "message": "保存媒体历史失败：" + archiveErr.Error()})
	}

	m.mu.Lock()
	t.Status = "done"
	t.StatusText = statusTextMap["done"]
	t.Progress = 1.0
	t.Speed = 0
	t.ETA = nil
	t.Stage = "已完成"
	t.Filepath = finalPath
	t.FileExists = true
	if fsize > 0 {
		t.Total = fsize
		t.Downloaded = fsize
	}
	if recID > 0 {
		t.HistoryID = recID
	}
	t.Rev++
	cp = snapshotTaskLocked(t)
	m.mu.Unlock()

	m.emitTask(t, true)

	allDone := m.activeCount() == 0
	m.emit("taskDone", map[string]any{"task": &cp, "allDone": allDone})

	if allDone && s.NotifySound {
		PlayDoneSound()
	}
	if allDone && s.OpenDirWhenDone && cp.OutDir != "" {
		_ = OpenPath(cp.OutDir)
	}
	if cp.cloudUpload && cp.Filepath != "" && m.gdrive != nil && m.gdrive.Connected() {
		_, _ = m.gdrive.AddUpload(cp.Filepath, []string{"Sift", firstNonEmpty(cp.Platform, "视频")}, cp.Title, s.CloudKeepLocal)
	}
}

func downloadWithFallback(ctx context.Context, client *http.Client, urls []string, dest string, headers map[string]string, cookies []NetscapeCookie) (int64, error) {
	return downloadWithFallbackLimited(ctx, client, urls, dest, headers, cookies, nil)
}

func downloadWithFallbackLimited(ctx context.Context, client *http.Client, urls []string, dest string, headers map[string]string, cookies []NetscapeCookie, limiter *engine.RateLimiter) (int64, error) {
	var lastErr error
	for _, u := range urls {
		u = strings.TrimSpace(u)
		if u == "" {
			continue
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			lastErr = err
			continue
		}
		for k, v := range headers {
			if k != "" && v != "" {
				req.Header.Set(k, v)
			}
		}
		if req.Header.Get("User-Agent") == "" {
			req.Header.Set("User-Agent", desktopUA)
		}
		if ck := CookieHeaderForURL(cookies, u); ck != "" {
			req.Header.Set("Cookie", ck)
		}
		resp, err := client.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		if resp.StatusCode >= 400 {
			lastErr = fmt.Errorf("HTTP %d", resp.StatusCode)
			_ = resp.Body.Close()
			continue
		}
		var bodyBuf bytes.Buffer
		limited := io.LimitReader(resp.Body, 128<<20)
		readBuf := make([]byte, 64*1024)
		var readErr error
		for {
			n, rerr := limited.Read(readBuf)
			if n > 0 {
				if limiter != nil {
					if werr := limiter.WaitN(ctx, n); werr != nil {
						readErr = werr
						break
					}
				}
				_, _ = bodyBuf.Write(readBuf[:n])
			}
			if rerr == io.EOF {
				break
			}
			if rerr != nil {
				readErr = rerr
				break
			}
		}
		_ = resp.Body.Close()
		if readErr != nil {
			if errors.Is(readErr, context.Canceled) {
				return 0, readErr
			}
			lastErr = readErr
			continue
		}
		data := bodyBuf.Bytes()
		if len(data) == 0 {
			lastErr = errors.New("空响应")
			continue
		}
		if err := fsutil.WriteFileAtomic(dest, data); err != nil {
			return 0, err
		}
		return int64(len(data)), nil
	}
	if lastErr == nil {
		lastErr = errors.New("无可用下载地址")
	}
	return 0, lastErr
}

func trimNativeStreamFile(
	ctx context.Context,
	ffBin, srcPath, outPath, ext string,
	audioOnly bool,
	start, dur float64,
	precise bool,
) (string, error) {
	extLow := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(ext), "."))
	args := []string{
		"-y", "-hide_banner", "-loglevel", "error",
		"-ss", fmt.Sprintf("%.3f", start),
		"-i", srcPath,
		"-t", fmt.Sprintf("%.3f", dur),
	}
	if audioOnly {
		args = append(args, "-vn")
		if !precise {
			args = append(args, "-c:a", "copy")
		} else {
			switch extLow {
			case "mp3":
				args = append(args, "-c:a", "libmp3lame", "-q:a", "2")
			case "flac":
				args = append(args, "-c:a", "flac")
			case "opus":
				args = append(args, "-c:a", "libopus", "-b:a", "160k")
			case "wav":
				args = append(args, "-c:a", "pcm_s16le")
			default:
				args = append(args, "-c:a", "aac", "-b:a", "192k")
			}
		}
		if extLow == "m4a" || extLow == "mp4" {
			args = append(args, "-movflags", "+faststart")
		}
	} else {
		args = append(args, "-map", "0:v:0?", "-map", "0:a:0?")
		if !precise {
			args = append(args, "-c", "copy")
		} else if extLow == "webm" {
			args = append(args, "-c:v", "libvpx", "-crf", "20", "-b:v", "1M", "-c:a", "libopus")
		} else {
			args = append(args,
				"-c:v", "libx264", "-preset", "veryfast", "-crf", "20", "-pix_fmt", "yuv420p",
				"-c:a", "aac", "-b:a", "192k",
			)
		}
		if extLow == "mp4" || extLow == "m4v" || extLow == "mov" {
			args = append(args, "-movflags", "+faststart")
		}
	}
	args = append(args, outPath)

	cmd := HideCmd(exec.CommandContext(ctx, ffBin, args...))
	cmd.WaitDelay = time.Second
	var errBuf bytes.Buffer
	cmd.Stderr = &errBuf
	err := cmd.Run()
	return strings.TrimSpace(errBuf.String()), err
}

func trimTailLine(raw string) string {
	lines := strings.Split(strings.TrimSpace(raw), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if s := strings.TrimSpace(lines[i]); s != "" {
			return s
		}
	}
	return ""
}
