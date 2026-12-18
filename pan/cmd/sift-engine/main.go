// sift-engine: Sift (析流) 统一 Go 1.25 后台主引擎（零 Python 常驻进程）。
//
// 集成了全部后台能力：
//   - 视频/图文解析与下载队列（按需调用外部 yt-dlp / ffmpeg）
//   - 百度网盘 / 夸克网盘 / 123云盘 / Mega / Telegram / BitTorrent
//   - B站扫码/收藏夹/弹幕、Chrome CDP 网站登录与网页嗅探、评论导出、Google Drive、封面代理缓存、SQLite 资料库
//
// 通过单一 UTF-8 NDJSON stdin/stdout 管道与 Tauri 2 桌面宿主通信。
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"pandl/internal/config"
	"pandl/internal/core"
	"pandl/internal/fsutil"
	"pandl/internal/provider/telegram"
	"pandl/internal/queue"
	"pandl/internal/share"
	"pandl/internal/sift"
)

const engineVersion = "2.8.0"

func main() {
	dataDirFlag := flag.String("data", "", "用户数据目录（留空使用系统默认）")
	appVerFlag := flag.String("app-version", sift.AppVersion, "软件版本号")
	httpAddrFlag := flag.String("http", "", "独立启用远程网页访问监听地址（如 100.x.y.z:8787 或 :8787）")
	webDirFlag := flag.String("web-dir", "", "前端静态文件目录（留空自动探测 web/ 或 desktop/dist）")
	tokenFlag := flag.String("token", "", "固定远程访问令牌（留空则使用环境变量 SIFT_WEB_TOKEN 或自动生成加密持久化令牌）")
	headlessFlag := flag.Bool("headless", false, "无桌面宿主模式：仅运行后台与 HTTP 服务，按 Ctrl+C / SIGTERM 退出")
	flag.Parse()

	log.SetOutput(os.Stderr)
	log.SetFlags(log.Ltime)

	out := &writer{w: bufio.NewWriter(os.Stdout)}
	hub := newEventHub(out, *headlessFlag)
	fatal := func(msg string) {
		if *headlessFlag {
			log.Printf("致命错误：%s", msg)
		} else {
			out.send(event{Event: "fatal", Data: msg})
		}
		os.Exit(2)
	}

	dataDir := strings.TrimSpace(*dataDirFlag)
	if dataDir == "" {
		dataDir = sift.DefaultDataDir()
	}
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		fatal("无法创建数据目录：" + err.Error())
	}
	panDataDir := filepath.Join(dataDir, "pan")
	if err := os.MkdirAll(panDataDir, 0o755); err != nil {
		fatal("无法创建网盘数据目录：" + err.Error())
	}
	unlock, err := lockDir(panDataDir)
	if err != nil {
		fatal("Sift 数据目录正被另一个窗口占用，请先关闭它")
	}
	defer unlock()

	settingsStore := sift.LoadSettings(dataDir)
	curSettings := settingsStore.Get()
	secrets := sift.NewSecretStore(dataDir)
	thumbs := sift.NewThumbCache(dataDir)
	hist, err := sift.OpenHistory(dataDir, thumbs)
	if err != nil {
		fatal("打开资料库失败：" + err.Error())
	}
	defer hist.Close()

	prot, err := secrets.PanProtector()
	if err != nil {
		fatal("初始化本地加密密钥失败：" + err.Error())
	}

	emitFn := func(ev string, data any) {
		hub.emit(event{Event: ev, Data: data})
	}

	biliSvc := sift.NewBilibiliService(dataDir, secrets, settingsStore)
	browserSvc := sift.NewBrowserService(dataDir, secrets, settingsStore, emitFn)
	gdriveSvc := sift.NewGDriveService(dataDir, secrets, settingsStore, emitFn)
	commentSvc := sift.NewCommentService(settingsStore, biliSvc, emitFn)
	mediaEng := sift.NewMediaEngine(dataDir, settingsStore, secrets, hist, thumbs, biliSvc, browserSvc, gdriveSvc, emitFn)
	if err := mediaEng.LoadSavedTasks(); err != nil {
		fatal("读取媒体下载队列失败：" + err.Error())
	}

	bridge := newBridge(hub)
	panDefaults := config.Defaults(curSettings.DownloadDir)
	panDefaults.MaxConcurrent = curSettings.MaxConcurrent
	panDefaults.ConnsPerTask = curSettings.Connections
	panDefaults.SpeedLimitKB = int64(curSettings.SpeedLimitKBPS)
	panCore, err := core.New(core.Options{
		Interactive: true,
		DataDir:     panDataDir,
		Defaults:    panDefaults,
		Events:      bridge,
		Protector:   prot,
		AppVersion:  *appVerFlag,
		Archive: func(task queue.TaskView) error {
			if err := hist.RecordPanCompletion(task); err != nil {
				return err
			}
			bridge.HistoryChanged()
			return nil
		},
		RemoveOutput: func(task queue.TaskView, refs []fsutil.DownloadReference) ([]string, error) {
			stored, err := hist.DownloadReferences(0, sift.PanHistoryKey(task))
			if err != nil {
				return nil, err
			}
			refs = append(refs, stored...)
			refs = append(refs, mediaEng.DownloadReferences(0, 0)...)
			deleted, err := fsutil.RemoveOwnedFiles(task.FilePath, task.PackageDir, settingsStore.Get().DownloadDir, task.OwnedFiles, refs, sift.TrashFile)
			if err != nil && len(deleted) > 0 {
				remaining := fsutil.RemainingOwnedFiles(task.FilePath, task.OwnedFiles, deleted)
				err = errors.Join(err, hist.UpdateOwnedFilesForKey(sift.PanHistoryKey(task), remaining))
			}
			return deleted, err
		},
	})
	if err != nil {
		fatal("网盘/BT 核心启动失败：" + err.Error())
	}
	panCore.Telegram.SetEvents(bridge)
	effProxy := sift.NormalizeGoProxyURL(curSettings.Proxy)
	if effProxy == "" {
		effProxy = sift.NormalizeGoProxyURL(sift.SystemProxy())
	}
	if effProxy != "" {
		panCore.Telegram.SetProxy(effProxy)
	}
	syncPanQueueSettings(panCore.Queue, curSettings)
	panCore.Start()

	srv := &server{
		dataDir:    dataDir,
		panDataDir: panDataDir,
		appVersion: *appVerFlag,
		settings:   settingsStore,
		secrets:    secrets,
		thumbs:     thumbs,
		hist:       hist,
		bili:       biliSvc,
		browser:    browserSvc,
		gdrive:     gdriveSvc,
		comments:   commentSvc,
		media:      mediaEng,
		pan:        panCore,
		out:        out,
		hub:        hub,
		inflight:   map[int64]context.CancelFunc{},
	}
	srv.base, srv.stop = context.WithCancel(context.Background())

	readyPayload := func() map[string]any {
		return map[string]any{
			"appName":     sift.AppName,
			"appCnName":   sift.AppCnName,
			"version":     engineVersion,
			"platform":    sift.PlatformTag(),
			"dataDir":     dataDir,
			"panDataDir":  panDataDir,
			"downloadDir": settingsStore.Get().DownloadDir,
			"settings":    panCore.Queue.Settings(),
		}
	}

	cliToken := strings.TrimSpace(*tokenFlag)
	if cliToken == "" {
		cliToken = strings.TrimSpace(os.Getenv("SIFT_WEB_TOKEN"))
	}
	httpAddr := strings.TrimSpace(*httpAddrFlag)
	if httpAddr == "" && *headlessFlag {
		httpAddr = fmt.Sprintf("127.0.0.1:%d", curSettings.RemotePort)
	}
	srv.remote = newRemoteServer(srv, hub, httpAddr, *webDirFlag, cliToken, readyPayload)
	if httpAddr != "" {
		if err := srv.remote.StartFromCLI(); err != nil {
			fatal("启动远程 HTTP 服务失败：" + err.Error())
		}
		st := srv.remote.Status()
		log.Printf("[remote] Sift Web 服务已启动：%s（可访问地址：%v）", st.ListenAddr, st.URLs)
	} else if curSettings.RemoteEnabled {
		st := srv.remote.ApplySettings(curSettings)
		if st.Error != "" {
			log.Printf("[remote] 自动启动远程访问失败：%s", st.Error)
		}
	}

	srv.bots = newBotManager(srv, hub)
	srv.bots.StartSaved()

	hub.emit(event{Event: "ready", Data: readyPayload()})

	mediaEng.StartSavedTasks()

	if *headlessFlag {
		sigCh := make(chan os.Signal, 2)
		signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
		<-sigCh
		srv.shutdown(bridge)
		return
	}

	in := bufio.NewReaderSize(os.Stdin, 2<<20)
	for {
		line, err := in.ReadBytes('\n')
		if len(line) > 0 {
			var req request
			if jerr := json.Unmarshal(line, &req); jerr != nil {
				log.Printf("无法识别的请求：%v", jerr)
			} else if req.Method == "shutdown" {
				srv.shutdown(bridge)
				if req.ID != 0 {
					out.send(reply{ID: req.ID, Result: true})
				}
				return
			} else {
				srv.handle(req)
			}
		}
		if err != nil {
			if !errors.Is(err, io.EOF) {
				log.Printf("读取请求失败：%v", err)
			}
			srv.shutdown(bridge)
			return
		}
	}
}

// ---------------------------------------------------------------- NDJSON Wire

type reply struct {
	ID     int64  `json:"id"`
	Result any    `json:"result"`
	Error  string `json:"error,omitempty"`
}

type event struct {
	Event string `json:"event"`
	Data  any    `json:"data,omitempty"`
}

type writer struct {
	mu sync.Mutex
	w  *bufio.Writer
}

func (w *writer) send(v any) {
	b, err := json.Marshal(v)
	if err != nil {
		log.Printf("JSON 编码失败：%v", err)
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	_, _ = w.w.Write(b)
	_ = w.w.WriteByte('\n')
	_ = w.w.Flush()
}

type request struct {
	ID     int64           `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

// ---------------------------------------------------------------- Server

type server struct {
	dataDir    string
	panDataDir string
	appVersion string
	settings   *sift.SettingsStore
	secrets    *sift.SecretStore
	thumbs     *sift.ThumbCache
	hist       *sift.History
	bili       *sift.BilibiliService
	browser    *sift.BrowserService
	gdrive     *sift.GDriveService
	comments   *sift.CommentService
	media      *sift.MediaEngine
	pan        *core.Core
	out        *writer
	hub        *eventHub
	remote     *remoteServer
	bots       *botManager

	base     context.Context
	stop     context.CancelFunc
	mu       sync.Mutex
	inflight map[int64]context.CancelFunc
	removeMu sync.Mutex
	wg       sync.WaitGroup
	once     sync.Once
}

var inlineMethods = map[string]bool{
	"ping": true, "capabilities": true, "cancel": true, "detect": true, "detectLinks": true,
	"settingsGet": true, "settingsSave": true, "openPath": true, "revealPath": true, "openUrl": true,
	"taskList": true, "taskPause": true, "taskCancel": true,
	"taskClearDone": true, "taskRetryFailed": true,
	"historyList": true, "historyParses": true, "historyFacets": true, "historySections": true,
	"historyRename": true, "historyCreateSection": true, "historyDeleteSection": true,
	"historyMove": true, "recordPanParse": true, "checkPaths": true, "resolveFileId": true,
	"remoteStatus": true, "remoteConfigure": true, "remoteRotateToken": true, "botStatus": true,
	"commentCancel": true, "sniffStop": true, "closeShare": true, "accounts": true, "logout": true,
	"listTasks": true, "pause": true, "resume": true, "pauseMany": true, "resumeMany": true,
	"pauseAll": true, "resumeAll": true, "clearCompleted": true, "retryFailed": true,
	"getSettings": true, "saveSettings": true, "pendingCaptchas": true, "submitCaptcha": true, "cancelCaptcha": true,
	"tgStatus": true, "tgConfig": true, "tgLoginState": true, "tgCancelLogin": true, "tgDetect": true, "tgClose": true,
}

func (s *server) handle(req request) {
	if inlineMethods[req.Method] {
		s.run(req)
		return
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		s.run(req)
	}()
}

func (s *server) run(req request) {
	ctx, cancel := context.WithCancel(s.base)
	defer cancel()
	if req.ID != 0 {
		s.mu.Lock()
		s.inflight[req.ID] = cancel
		s.mu.Unlock()
		defer func() {
			s.mu.Lock()
			delete(s.inflight, req.ID)
			s.mu.Unlock()
		}()
	}
	res, err := s.dispatch(ctx, req.Method, req.Params)
	s.sendReply(req.ID, res, err)
}

func (s *server) sendReply(id int64, res any, err error) {
	if id == 0 {
		return
	}
	if err != nil {
		msg := sift.Redact(err.Error())
		if errors.Is(err, context.Canceled) {
			msg = "已取消"
		}
		s.out.send(reply{ID: id, Error: msg})
		return
	}
	s.out.send(reply{ID: id, Result: res})
}

func (s *server) shutdown(b *bridge) {
	s.once.Do(func() {
		s.stop()
		if s.bots != nil {
			s.bots.Stop()
		}
		if s.remote != nil {
			s.remote.Stop()
		}
		if s.hub != nil {
			s.hub.closeAll()
		}
		s.media.Shutdown()
		s.browser.Shutdown()
		s.pan.Close()
		b.close()
	})
}

func syncPanQueueSettings(q *queue.Manager, cur sift.Settings) {
	if q == nil {
		return
	}
	panCfg := q.Settings()
	panChanged := false
	if cur.DownloadDir != "" && panCfg.DownloadDir != cur.DownloadDir {
		panCfg.DownloadDir = cur.DownloadDir
		panChanged = true
	}
	if cur.MaxConcurrent >= 1 && panCfg.MaxConcurrent != cur.MaxConcurrent {
		panCfg.MaxConcurrent = cur.MaxConcurrent
		panChanged = true
	}
	if cur.Connections >= 1 && panCfg.ConnsPerTask != cur.Connections {
		panCfg.ConnsPerTask = cur.Connections
		panChanged = true
	}
	wantLimit := int64(max(0, cur.SpeedLimitKBPS))
	if panCfg.SpeedLimitKB != wantLimit {
		panCfg.SpeedLimitKB = wantLimit
		panChanged = true
	}
	if panChanged {
		_, _ = q.UpdateSettings(panCfg)
	}
}

func decodeMap(raw json.RawMessage) map[string]any {
	m := map[string]any{}
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &m)
	}
	return m
}

func strField(m map[string]any, k string) string {
	v, _ := m[k].(string)
	return v
}

func boolField(m map[string]any, k string, def bool) bool {
	if v, ok := m[k].(bool); ok {
		return v
	}
	return def
}

func int64Field(m map[string]any, k string) int64 {
	switch v := m[k].(type) {
	case float64:
		return int64(v)
	case int64:
		return v
	case int:
		return int64(v)
	}
	return 0
}

func (s *server) dispatch(ctx context.Context, method string, raw json.RawMessage) (any, error) {
	// ---- 1. Sift Core / Media / History / Accounts / Tools
	switch method {
	case "ping":
		return engineVersion, nil

	case "capabilities":
		return map[string]any{
			"engineVersion":        engineVersion,
			"appVersion":           s.appVersion,
			"httpRpc":              true,
			"sse":                  true,
			"subtitleSearch":       true,
			"sectionSubtitleAlign": true,
			"nativeSectionClip":    true,
			"clientRequestId":      true,
			"readOnlyParse":        true,
			"isolateParseEvents":   true,
			"subtitleStatus":       true,
		}, nil

	case "bootstrap":
		return s.rpcBootstrap(), nil

	case "detectLinks":
		m := decodeMap(raw)
		return sift.DetectLinks(strField(m, "text")), nil

	case "settingsGet":
		return s.settings.Get(), nil

	case "settingsSave":
		m := decodeMap(raw)
		patch, ok := m["settings"].(map[string]any)
		if !ok {
			patch = m
		}
		updated, err := s.settings.Update(patch)
		if err != nil {
			return nil, err
		}
		// Sync proxy, concurrency limit, speed limit & download dir across media & pan queues
		s.media.SetMaxConcurrent(updated.MaxConcurrent)
		s.media.SetSpeedLimitKBPS(updated.SpeedLimitKBPS)
		effProxy := sift.NormalizeGoProxyURL(updated.Proxy)
		if effProxy == "" {
			effProxy = sift.NormalizeGoProxyURL(sift.SystemProxy())
		}
		s.pan.Telegram.SetProxy(effProxy)
		syncPanQueueSettings(s.pan.Queue, updated)
		return updated, nil

	case "openPath":
		p := strings.TrimSpace(strField(decodeMap(raw), "path"))
		if p == "" {
			return false, errors.New("路径为空")
		}
		if _, err := os.Stat(p); err != nil {
			return false, errors.New("本地文件不存在或已被移动")
		}
		if err := sift.OpenPath(p); err != nil {
			return false, err
		}
		return true, nil

	case "revealPath":
		p := strings.TrimSpace(strField(decodeMap(raw), "path"))
		if p == "" {
			return false, errors.New("路径为空")
		}
		if _, err := os.Stat(p); err != nil {
			return false, errors.New("本地文件不存在或已被移动")
		}
		if err := sift.RevealInFolder(p); err != nil {
			return false, err
		}
		return true, nil

	case "checkPaths":
		var p struct {
			Paths []string `json:"paths"`
		}
		_ = json.Unmarshal(raw, &p)
		res := make(map[string]bool, len(p.Paths))
		for _, item := range p.Paths {
			item = strings.TrimSpace(item)
			if item == "" {
				continue
			}
			_, err := os.Stat(item)
			res[item] = err == nil
		}
		return res, nil

	case "resolveFileId":
		m := decodeMap(raw)
		if id := int64Field(m, "historyId"); id > 0 {
			if _, _, ok := s.hist.DownloadRecordForServing(id); ok {
				return map[string]any{"id": id}, nil
			}
		}
		id := s.hist.FindDownloadID(strField(m, "vkey"), strField(m, "filepath"))
		return map[string]any{"id": id}, nil

	case "remoteStatus":
		if s.remote == nil {
			return RemoteStatus{}, nil
		}
		return s.remote.Status(), nil

	case "remoteConfigure":
		m := decodeMap(raw)
		patch := map[string]any{}
		if v, ok := m["enabled"].(bool); ok {
			patch["remote_enabled"] = v
		}
		if v := strings.TrimSpace(strField(m, "bind")); v != "" {
			patch["remote_bind"] = v
		}
		if v := int(int64Field(m, "port")); v > 0 {
			patch["remote_port"] = v
		}
		if v, ok := m["trustTailscale"].(bool); ok {
			patch["remote_trust_tailscale"] = v
		}
		updated, err := s.settings.Update(patch)
		if err != nil {
			return nil, err
		}
		if s.remote == nil {
			return RemoteStatus{}, nil
		}
		return s.remote.ApplySettings(updated), nil

	case "remoteRotateToken":
		if s.remote == nil {
			return RemoteStatus{}, errors.New("远程服务未初始化")
		}
		return s.remote.RotateToken()

	case "remoteRestartTunnel":
		if s.remote == nil {
			return RemoteStatus{}, errors.New("远程服务未初始化")
		}
		return s.remote.RestartTunnel(), nil

	case "remoteInstallCloudflared":
		if s.remote == nil {
			return RemoteStatus{}, errors.New("远程服务未初始化")
		}
		return s.remote.InstallCloudflared(ctx)

	case "botStatus":
		if s.bots == nil {
			return BotStatus{}, nil
		}
		return s.bots.Status(), nil

	case "botConfigure":
		if s.bots == nil {
			return BotStatus{}, errors.New("机器人服务未初始化")
		}
		return s.bots.Configure(decodeMap(raw))

	case "botTest":
		if s.bots == nil {
			return nil, errors.New("机器人服务未初始化")
		}
		m := decodeMap(raw)
		return s.bots.TestConnection(ctx, strField(m, "platform"), m)

	case "openUrl":
		_ = sift.OpenURL(strField(decodeMap(raw), "url"))
		return true, nil

	case "fetchThumbnail":
		m := decodeMap(raw)
		tURL := strField(m, "url")
		pageURL := strField(m, "pageUrl")
		tKey := strField(m, "thumbKey")
		fp := strField(m, "filepath")
		rowID := int64Field(m, "rowId")
		isParse := boolField(m, "isParse", false)
		res := s.thumbs.Fetch(ctx, tURL, pageURL, tKey, fp, s.settings.Get().Proxy)
		if rowID > 0 && res.ThumbURL != "" && tURL == "" {
			s.hist.UpdateThumb(rowID, res.ThumbURL, isParse)
		}
		return res, nil

	// ---- Parsing & Collections
	case "parse":
		var p struct {
			URLs          any              `json:"urls"`
			Probe         *bool            `json:"probe"`
			Extra         *sift.ParseExtra `json:"extra"`
			ReadOnly      bool             `json:"readOnly"`
			IsolateEvents bool             `json:"isolateEvents"`
		}
		_ = json.Unmarshal(raw, &p)
		var urls []string
		switch v := p.URLs.(type) {
		case string:
			urls = sift.ExtractURLs(v)
			if len(urls) == 0 && strings.TrimSpace(v) != "" {
				urls = []string{strings.TrimSpace(v)}
			}
		case []any:
			for _, item := range v {
				if str, ok := item.(string); ok && strings.TrimSpace(str) != "" {
					urls = append(urls, strings.TrimSpace(str))
				}
			}
		}
		if len(urls) == 0 {
			return nil, errors.New("请提供至少一个有效链接")
		}
		probe := true
		if p.Probe != nil {
			probe = *p.Probe
		}
		jobID, list := s.media.SubmitParseWithOptions(urls, sift.ParseOptions{
			Probe:         probe,
			Extra:         p.Extra,
			ReadOnly:      p.ReadOnly,
			IsolateEvents: p.IsolateEvents,
		})
		return map[string]any{"jobId": jobID, "urls": list}, nil

	case "biliMyFavorites":
		col, err := s.bili.MyFavorites(ctx)
		if err != nil {
			return nil, err
		}
		return s.media.StoreCollection(col), nil

	case "collectionSwitch":
		m := decodeMap(raw)
		col, err := s.media.GetCollection(strField(m, "collectionId"))
		if err != nil {
			return nil, err
		}
		return s.bili.SwitchCollectionSource(ctx, col, strField(m, "sourceKey"))

	case "collectionLoadLazy":
		m := decodeMap(raw)
		return s.media.GetCollection(strField(m, "collectionId"))

	// ---- Sniffer
	case "sniffStart":
		m := decodeMap(raw)
		return s.browser.SniffStart(strField(m, "url"), strField(m, "mode"))

	case "sniffParse":
		m := decodeMap(raw)
		mediaURL, extra, err := s.browser.SniffResourceExtra(strField(m, "sniffId"), strField(m, "resourceId"))
		if err != nil {
			return nil, err
		}
		jobID, list := s.media.SubmitParse([]string{mediaURL}, false, extra)
		return map[string]any{"jobId": jobID, "urls": list}, nil

	case "sniffStop":
		return s.browser.SniffStop(strField(decodeMap(raw), "sniffId")), nil

	// ---- Media Download Queue
	case "download":
		var req sift.DownloadRequest
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, err
		}
		return s.media.AddDownload(req)

	case "downloadCover":
		m := decodeMap(raw)
		return s.media.DownloadCover(ctx, strField(m, "videoId"), strField(m, "outDir"))

	case "taskList":
		return s.media.ListTasks(), nil

	case "taskPause":
		return s.media.PauseTask(decodeMap(raw)["taskId"])

	case "taskResume":
		return s.media.ResumeTask(decodeMap(raw)["taskId"])

	case "taskCancel":
		return s.media.CancelTask(decodeMap(raw)["taskId"])

	case "taskRemove":
		s.removeMu.Lock()
		defer s.removeMu.Unlock()
		m := decodeMap(raw)
		deletedFile, err := s.media.RemoveTask(
			m["taskId"],
			boolField(m, "deleteFile", false),
			boolField(m, "removeHistory", true),
			func() []fsutil.DownloadReference { return s.pan.Queue.DownloadReferences("") },
		)
		return map[string]any{"ok": err == nil, "deletedFile": deletedFile}, err

	case "taskClearDone":
		return s.media.ClearDoneTasks()

	case "taskRetryFailed":
		return s.media.RetryFailedTasks(), nil

	// ---- Bilibili Account
	case "biliAccount":
		m := decodeMap(raw)
		return s.bili.AccountInfo(ctx, boolField(m, "live", true)), nil

	case "biliQrStart":
		return s.bili.StartQR(ctx, strField(decodeMap(raw), "mode"))

	case "biliQrPoll":
		return s.bili.PollQR(ctx, strField(decodeMap(raw), "qrId")), nil

	case "biliLogout":
		s.bili.Logout()
		return true, nil

	// ---- Built-in Browser Site Login
	case "siteLoginList":
		return s.browser.SiteLoginList(), nil

	case "siteLoginOpen":
		m := decodeMap(raw)
		return s.browser.SiteLoginOpen(strField(m, "key"), strField(m, "url"))

	case "siteLoginFinish":
		m := decodeMap(raw)
		return s.browser.SiteLoginFinish(ctx, strField(m, "key"), strField(m, "url"))

	case "siteLoginCancel":
		s.browser.SiteLoginCancel()
		return true, nil

	case "siteLoginLogout":
		return s.browser.SiteLoginLogout(strField(decodeMap(raw), "key")), nil

	case "siteLoginRefresh":
		return s.browser.SiteLoginList(), nil

	// ---- Google Drive
	case "gdriveStatus":
		return s.gdrive.Status(), nil

	case "gdriveImportClient":
		if err := s.gdrive.ImportClient(strField(decodeMap(raw), "path")); err != nil {
			return nil, err
		}
		return s.gdrive.Status(), nil

	case "gdriveConnect":
		if err := s.gdrive.Connect(ctx); err != nil {
			return nil, err
		}
		return s.gdrive.Status(), nil

	case "gdriveDisconnect":
		s.gdrive.Disconnect()
		return s.gdrive.Status(), nil

	case "gdriveUpload":
		m := decodeMap(raw)
		p := strField(m, "path")
		title := strField(m, "title")
		plat := strField(m, "platform")
		keepLocal := boolField(m, "keepLocal", s.settings.Get().CloudKeepLocal)
		jid, err := s.gdrive.AddUpload(p, []string{"Sift", plat}, title, keepLocal)
		if err != nil {
			return nil, err
		}
		st := s.gdrive.Status()
		return map[string]any{"jobId": jid, "jobs": st["jobs"]}, nil

	case "gdriveCancel":
		s.gdrive.CancelJob(int64Field(decodeMap(raw), "jobId"))
		return map[string]any{"jobs": s.gdrive.Status()["jobs"]}, nil

	case "gdriveRetry":
		s.gdrive.RetryJob(int64Field(decodeMap(raw), "jobId"))
		return map[string]any{"jobs": s.gdrive.Status()["jobs"]}, nil

	// ---- Comments
	case "commentStart":
		var p struct {
			URL     string              `json:"url"`
			Options sift.CommentOptions `json:"options"`
		}
		_ = json.Unmarshal(raw, &p)
		return s.comments.Start(p.URL, p.Options)

	case "commentCancel":
		return s.comments.Cancel(strField(decodeMap(raw), "jobId")), nil

	case "commentLast":
		return s.comments.LastExport(strField(decodeMap(raw), "url")), nil

	// ---- History / Library
	case "historyList":
		m := decodeMap(raw)
		var sec *int64
		if _, ok := m["section"]; ok && m["section"] != nil {
			v := int64Field(m, "section")
			sec = &v
		}
		return s.hist.RecentFilteredWithContentType(
			strField(m, "search"),
			int(int64Field(m, "limit")),
			sec,
			strField(m, "kind"),
			strField(m, "source"),
			strField(m, "contentType"),
		), nil

	case "historyParses":
		m := decodeMap(raw)
		var sec *int64
		if _, ok := m["section"]; ok && m["section"] != nil {
			v := int64Field(m, "section")
			sec = &v
		}
		return s.hist.ParsesFiltered(
			strField(m, "search"),
			int(int64Field(m, "limit")),
			strField(m, "kind"),
			sec,
			strField(m, "source"),
		), nil

	case "historyFacets":
		m := decodeMap(raw)
		return s.hist.Facets(boolField(m, "isParse", false)), nil

	case "historySections":
		return s.hist.Sections(strField(decodeMap(raw), "kind")), nil

	case "historyDelete":
		s.removeMu.Lock()
		defer s.removeMu.Unlock()
		m := decodeMap(raw)
		id := int64Field(m, "id")
		isParse := boolField(m, "isParse", false)
		deletedFile := false
		panID := ""
		if !isParse {
			var err error
			key, err := s.hist.DownloadKey(id)
			if err != nil {
				return nil, err
			}
			panID = panTaskID(key)
			if boolField(m, "deleteFile", false) {
				deleted, err := s.hist.DeleteDownloadFiles(id, s.settings.Get().DownloadDir, func(key string) []fsutil.DownloadReference {
					refs := s.media.DownloadReferences(0, id)
					return append(refs, s.pan.Queue.DownloadReferences(panTaskID(key))...)
				})
				deletedFile = len(deleted) > 0
				if err != nil {
					if deletedFile {
						err = errors.Join(err, s.media.RecordRemovedHistoryOutputs(id, deleted))
						if panID != "" {
							s.pan.Queue.RecordRemovedOutputs(panID, deleted)
						}
					}
					return nil, fmt.Errorf("删除本地文件失败：%w", err)
				}
			}
		}
		if err := s.hist.Delete(id, isParse); err != nil {
			return nil, err
		}
		if !isParse {
			if err := s.media.ForgetCompletedHistory(id); err != nil {
				return nil, err
			}
			if panID != "" {
				if task, err := s.pan.Queue.Get(panID); err == nil && task.Status == queue.StatusCompleted {
					if err := s.pan.Queue.Remove(panID, false); err != nil {
						return nil, err
					}
				}
			}
		}
		return map[string]any{"ok": true, "deletedFile": deletedFile}, nil

	case "historyRename":
		m := decodeMap(raw)
		s.hist.Rename(int64Field(m, "id"), strField(m, "title"), boolField(m, "isParse", false))
		return true, nil

	case "historyClearPreview", "historyClear":
		var p struct {
			Scope sift.HistoryScope `json:"scope"`
			IDs   []int64           `json:"ids"`
		}
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, err
		}
		if method == "historyClearPreview" {
			return s.hist.PreviewClear(p.Scope)
		}
		return s.hist.ClearConfirmed(p.Scope, p.IDs)

	case "historyCreateSection":
		m := decodeMap(raw)
		id, err := s.hist.CreateSection(strField(m, "name"), strField(m, "kind"))
		if err != nil {
			return nil, err
		}
		return map[string]any{"id": id}, nil

	case "historyDeleteSection":
		return s.hist.DeleteSection(int64Field(decodeMap(raw), "id")), nil

	case "historyMove":
		var p struct {
			IDs       []int64 `json:"ids"`
			SectionID *int64  `json:"sectionId"`
			IsParse   bool    `json:"isParse"`
		}
		_ = json.Unmarshal(raw, &p)
		s.hist.Move(p.IDs, p.SectionID, p.IsParse)
		return true, nil

	case "recordPanParse":
		m := decodeMap(raw)
		pkey := strField(m, "pkey")
		if pkey == "" {
			pkey = fmt.Sprintf("pan:%s:%s", strField(m, "platform"), strField(m, "url"))
		}
		id, err := s.hist.AddParse(
			"pan", pkey, strField(m, "title"), strField(m, "platform"), strField(m, "uploader"),
			strField(m, "url"), strField(m, "info"), int(int64Field(m, "count")), int64Field(m, "size"),
			strField(m, "thumb"), strField(m, "contentType"),
		)
		return map[string]any{"id": id}, err

	// ---- Runtime Info & Official App Update
	case "coreVersion":
		v := s.media.YtdlpVersion()
		return map[string]any{
			"current":       v,
			"bundled":       v,
			"ffmpegVersion": s.media.FFmpegVersion(),
		}, nil

	case "runtimeStatus":
		rt := sift.FindJSRuntime()
		ff, ffBundled := sift.FindBinaryEx("ffmpeg")
		ffp, _ := sift.FindBinaryEx("ffprobe")
		exe, _ := os.Executable()
		return map[string]any{
			"enginePath":    exe,
			"ytDlpPath":     sift.FindBinary("yt-dlp"),
			"ffmpegPath":    ff,
			"ffprobePath":   ffp,
			"quickjsPath":   sift.FindBinary("qjs"),
			"supported":     true,
			"version":       rt.Label,
			"bundled":       rt.Bundled,
			"path":          rt.Path,
			"ffmpegOk":      ff != "",
			"ffmpegBundled": ffBundled,
			"ffmpegVersion": s.media.FFmpegVersion(),
			"ffprobeOk":     ffp != "",
		}, nil

	case "appUpdateCheck":
		m := decodeMap(raw)
		repo := strField(m, "repo")
		if repo == "" {
			if v, ok := s.settings.Get().Extra["update_repo"].(string); ok {
				repo = v
			}
		}
		return sift.CheckOfficialUpdate(ctx, repo, s.appVersion, s.settings.Get().Proxy)
	}

	// ---- 2. Pan / BT / Telegram Engine RPCs (formerly pan-engine)
	return s.dispatchPan(ctx, method, raw)
}

func (s *server) rpcBootstrap() map[string]any {
	cur := s.settings.Get()
	ff, ffBundled := sift.FindBinaryEx("ffmpeg")
	ffp, _ := sift.FindBinaryEx("ffprobe")
	ffDir := ""
	if ff != "" {
		ffDir = filepath.Dir(ff)
	}
	bExe, bName := sift.FindBrowser()
	rt := sift.FindJSRuntime()
	return map[string]any{
		"appName":          sift.AppName,
		"appCnName":        sift.AppCnName,
		"appVersion":       s.appVersion,
		"platform":         sift.PlatformTag(),
		"osLabel":          sift.OSNameLabel(),
		"fileManager":      sift.FileManagerName(),
		"cryptoLabel":      sift.CryptoStoreLabel(),
		"dataDir":          s.dataDir,
		"panDataDir":       s.panDataDir,
		"downloadDir":      cur.DownloadDir,
		"settings":         cur,
		"optionLabels":     sift.OptionLabels(),
		"ffmpegOk":         ff != "",
		"ffmpegBundled":    ffBundled,
		"ffmpegVersion":    s.media.FFmpegVersionCached(),
		"ffprobeOk":        ffp != "",
		"ffmpegDir":        ffDir,
		"jsRuntime":        map[string]any{"supported": true, "version": rt.Label, "bundled": rt.Bundled},
		"browserAvailable": bExe != "",
		"browserName":      bName,
		"biliLoggedIn":     s.bili.IsLoggedIn(),
		"siteLogins":       s.browser.SiteLoginList(),
		"gdrive":           s.gdrive.Status(),
		"historyCounts":    s.hist.Counts(),
		"tasks":            s.media.ListTasks(),
		"systemProxy":      sift.SystemProxy(),
	}
}

// ---------------------------------------------------------------- Pan / BT / Telegram Dispatch

type panParams struct {
	Text          string           `json:"text"`
	Link          share.Link       `json:"link"`
	Pwd           string           `json:"pwd"`
	SessionID     string           `json:"sessionId"`
	DirID         string           `json:"dirId"`
	Entries       []share.Entry    `json:"entries"`
	SaveDir       string           `json:"saveDir"`
	Provider      string           `json:"provider"`
	QRID          string           `json:"qrId"`
	Token         string           `json:"token"`
	ID            string           `json:"id"`
	IDs           []string         `json:"ids"`
	DeleteFile    bool             `json:"deleteFile"`
	RemoveHistory *bool            `json:"removeHistory"`
	Code          string           `json:"code"`
	Settings      *config.Settings `json:"settings"`
	Request       int64            `json:"request"`
	URL           string           `json:"url"`
	URLs          []string         `json:"urls"`
	Kind          string           `json:"kind"`
	Limit         int              `json:"limit"`
	Phone         string           `json:"phone"`
	Password      string           `json:"password"`
	APIID         int              `json:"apiId"`
	APIHash       string           `json:"apiHash"`
	Proxy         string           `json:"proxy"`
}

func (s *server) dispatchPan(ctx context.Context, method string, raw json.RawMessage) (any, error) {
	var p panParams
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, fmt.Errorf("参数格式不对：%w", err)
		}
	}
	c := s.pan
	q := c.Queue
	switch method {
	case "debugStacks":
		buf := make([]byte, 4<<20)
		return string(buf[:runtime.Stack(buf, true)]), nil
	case "cancel":
		s.mu.Lock()
		cancel := s.inflight[p.Request]
		s.mu.Unlock()
		if cancel != nil {
			cancel()
		}
		return nil, nil

	case "detect":
		return c.Detect(p.Text), nil
	case "addDirect":
		urls := p.URLs
		if len(urls) == 0 && strings.TrimSpace(p.URL) != "" {
			urls = []string{strings.TrimSpace(p.URL)}
		}
		return c.AddDirect(urls, p.SaveDir), nil
	case "openShare":
		return c.OpenShare(ctx, p.Link, p.Pwd)
	case "listDir":
		return c.ListShareDir(ctx, p.SessionID, p.DirID)
	case "listTree":
		return c.ListShareTree(ctx, p.SessionID, p.IDs)
	case "addShareTasks":
		return c.AddShareTasks(ctx, p.SessionID, p.Entries, p.SaveDir)
	case "closeShare":
		c.CloseShare(p.SessionID)
		return nil, nil
	case "downloadNote":
		return c.ShareDownloadNote(p.SessionID)

	case "accounts":
		return c.Accounts(), nil
	case "startQR":
		return c.StartQRLogin(ctx, p.Provider)
	case "pollQR":
		return c.PollQRLogin(ctx, p.Provider, p.QRID)
	case "loginToken":
		return c.LoginWithToken(ctx, p.Provider, p.Token)
	case "refreshAccount":
		return c.RefreshAccount(ctx, p.Provider)
	case "logout":
		return nil, c.Logout(p.Provider)

	case "listTasks":
		return q.List(), nil
	case "pause":
		return nil, q.Pause(p.ID)
	case "resume":
		return nil, q.Resume(p.ID)
	case "pauseMany":
		return nil, each(p.IDs, q.Pause)
	case "resumeMany":
		return nil, each(p.IDs, q.Resume)
	case "removeMany":
		s.removeMu.Lock()
		defer s.removeMu.Unlock()
		removeHistory := p.RemoveHistory == nil || *p.RemoveHistory
		deleted := false
		err := each(p.IDs, func(id string) error {
			task, _ := q.Get(id)
			removed, err := q.RemoveWithResult(id, p.DeleteFile)
			if err != nil {
				return err
			}
			deleted = deleted || removed
			if removeHistory && task.ID != "" {
				return s.hist.DeleteDownloadKey(sift.PanHistoryKey(task))
			}
			return nil
		})
		return map[string]any{"deletedFile": deleted}, err

	case "pauseAll":
		q.PauseAll()
		return nil, nil
	case "resumeAll":
		q.ResumeAll()
		return nil, nil
	case "clearCompleted":
		q.ClearCompleted()
		return nil, nil
	case "retryFailed":
		return q.RetryFailed(), nil
	case "getSettings":
		return q.Settings(), nil
	case "saveSettings":
		if p.Settings == nil {
			return nil, errors.New("缺少设置")
		}
		saved, err := q.UpdateSettings(*p.Settings)
		if err == nil {
			s.media.SetSpeedLimitKBPS(int(saved.SpeedLimitKB))
		}
		return saved, err

	case "pendingCaptchas":
		return c.PendingCaptchas(), nil
	case "submitCaptcha":
		return nil, c.SubmitCaptcha(p.ID, p.Code)
	case "cancelCaptcha":
		return nil, c.CancelCaptcha(p.ID)
	}

	if strings.HasPrefix(method, "tg") {
		t := c.Telegram
		switch method {
		case "tgStatus":
			return t.Status(), nil
		case "tgConfig":
			t.SetProxy(p.Proxy)
			return nil, nil
		case "tgSetApi":
			if err := t.SetAPI(ctx, p.APIID, p.APIHash); err != nil {
				return nil, err
			}
			return t.Status(), nil
		case "tgDetect":
			links := telegram.FindLinks(p.Text)
			if links == nil {
				links = []telegram.Link{}
			}
			return links, nil
		case "tgLoginQR":
			return t.StartQR(ctx)
		case "tgLoginState":
			return t.LoginState(), nil
		case "tgSendCode":
			return t.SendCode(ctx, p.Phone)
		case "tgResendCode":
			return t.ResendCode(ctx)
		case "tgSignIn":
			return t.SignIn(ctx, p.Code)
		case "tgPassword":
			return t.Password(ctx, p.Password)
		case "tgCancelLogin":
			t.CancelLogin()
			return nil, nil
		case "tgLogout":
			return nil, t.Logout(ctx)
		case "tgDialogs":
			return t.Dialogs(ctx)
		case "tgOpen":
			l, ok := telegram.ParseLink(p.URL)
			if !ok {
				return nil, errors.New("不是 Telegram 频道 / 消息链接")
			}
			return t.Open(ctx, l)
		case "tgScan":
			return t.Scan(ctx, p.SessionID, p.Kind, p.Limit)
		case "tgThumbs":
			return t.Thumbs(ctx, p.SessionID, p.IDs)
		case "tgDownload":
			return c.AddTelegramTasks(p.SessionID, p.IDs, p.SaveDir)
		case "tgClose":
			t.CloseSession(p.SessionID)
			return nil, nil
		}
	}
	return nil, fmt.Errorf("未知的方法：%s", method)
}

func panTaskID(key string) string {
	parts := strings.SplitN(key, ":", 3)
	if len(parts) == 3 && parts[0] == "pan" {
		return parts[2]
	}
	return ""
}

func each(ids []string, fn func(string) error) error {
	var first error
	for _, id := range ids {
		if err := fn(id); err != nil && first == nil {
			first = err
		}
	}
	return first
}

// ---------------------------------------------------------------- Batched Pan/TG Event Bridge

type tasksChanged struct {
	Updated []queue.TaskView `json:"updated"`
	Removed []string         `json:"removed"`
}

type bridge struct {
	hub            *eventHub
	mu             sync.Mutex
	index          map[string]int
	updated        []queue.TaskView
	removed        []string
	gone           map[string]bool
	progress       *queue.Progress
	addProg        *core.AddProgress
	listProg       map[string]core.ListProgress
	scanProg       map[string]telegram.ScanProgress
	captcha        bool
	historyChanged bool
	wake           chan struct{}
	quit           chan struct{}
	done           chan struct{}
}

func newBridge(hub *eventHub) *bridge {
	b := &bridge{
		hub: hub, index: map[string]int{}, gone: map[string]bool{},
		wake: make(chan struct{}, 1), quit: make(chan struct{}), done: make(chan struct{}),
	}
	go b.loop()
	return b
}

func (b *bridge) loop() {
	defer close(b.done)
	for {
		select {
		case <-b.wake:
		case <-b.quit:
			b.flush()
			return
		}
		b.flush()
		select {
		case <-b.quit:
			b.flush()
			return
		case <-time.After(120 * time.Millisecond):
		}
	}
}

func (b *bridge) signal() {
	select {
	case b.wake <- struct{}{}:
	default:
	}
}

func (b *bridge) flush() {
	b.mu.Lock()
	changed := tasksChanged{Updated: b.updated, Removed: b.removed}
	progress, addProg, listProg, scanProg, captcha := b.progress, b.addProg, b.listProg, b.scanProg, b.captcha
	historyChanged := b.historyChanged
	b.historyChanged = false
	b.index, b.gone = map[string]int{}, map[string]bool{}
	b.updated, b.removed, b.progress, b.addProg, b.listProg, b.scanProg, b.captcha = nil, nil, nil, nil, nil, nil, false
	b.mu.Unlock()

	if len(changed.Updated) > 0 || len(changed.Removed) > 0 {
		if changed.Updated == nil {
			changed.Updated = []queue.TaskView{}
		}
		if changed.Removed == nil {
			changed.Removed = []string{}
		}
		b.hub.emit(event{Event: "tasks", Data: changed})
	}
	if progress != nil {
		b.hub.emit(event{Event: "progress", Data: progress})
	}
	if addProg != nil {
		b.hub.emit(event{Event: "addProgress", Data: addProg})
	}
	for _, p := range listProg {
		b.hub.emit(event{Event: "listProgress", Data: p})
	}
	for _, p := range scanProg {
		b.hub.emit(event{Event: "tgScanProgress", Data: p})
	}
	if captcha {
		b.hub.emit(event{Event: "captcha"})
	}
	if historyChanged {
		b.hub.emit(event{Event: "historyChanged"})
	}
}

func (b *bridge) HistoryChanged() {
	b.mu.Lock()
	b.historyChanged = true
	b.mu.Unlock()
	b.signal()
}

func (b *bridge) TaskUpdated(v queue.TaskView) {
	b.mu.Lock()
	if !b.gone[v.ID] {
		if i, ok := b.index[v.ID]; ok {
			b.updated[i] = v
		} else {
			b.index[v.ID] = len(b.updated)
			b.updated = append(b.updated, v)
		}
	}
	b.mu.Unlock()
	b.signal()
}

func (b *bridge) TaskRemoved(id string) {
	b.mu.Lock()
	if !b.gone[id] {
		b.gone[id] = true
		b.removed = append(b.removed, id)
		if i, ok := b.index[id]; ok {
			b.updated = append(b.updated[:i], b.updated[i+1:]...)
			delete(b.index, id)
			for k, j := range b.index {
				if j > i {
					b.index[k] = j - 1
				}
			}
		}
	}
	b.mu.Unlock()
	b.signal()
}

func (b *bridge) Progress(p queue.Progress) {
	b.mu.Lock()
	b.progress = &p
	b.mu.Unlock()
	b.signal()
}

func (b *bridge) AddProgress(p core.AddProgress) {
	b.mu.Lock()
	b.addProg = &p
	b.mu.Unlock()
	b.signal()
}

func (b *bridge) ListProgress(p core.ListProgress) {
	if len(p.Entries) > 0 {
		b.hub.emit(event{Event: "listProgress", Data: p})
		return
	}
	b.mu.Lock()
	if b.listProg == nil {
		b.listProg = map[string]core.ListProgress{}
	}
	b.listProg[p.SessionID+"\x00"+p.DirID] = p
	b.mu.Unlock()
	b.signal()
}

func (b *bridge) ScanProgress(p telegram.ScanProgress) {
	b.mu.Lock()
	if b.scanProg == nil {
		b.scanProg = map[string]telegram.ScanProgress{}
	}
	b.scanProg[p.SessionID+"\x00"+p.Kind] = p
	b.mu.Unlock()
	b.signal()
}

func (b *bridge) CaptchaAsked() {
	b.mu.Lock()
	b.captcha = true
	b.mu.Unlock()
	b.signal()
}

func (b *bridge) close() {
	select {
	case <-b.quit:
	default:
		close(b.quit)
	}
	<-b.done
}
