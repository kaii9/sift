package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"pandl/internal/queue"
	"pandl/internal/sift"
)

const (
	botDedupCapacity        = 512
	botProgressEditInterval = 3 * time.Second
	botMaxURLsPerMessage    = 5
)

// BotConfig is persisted encrypted via SecretStore in <dataDir>/bots_config.enc.
type BotConfig struct {
	QualityPreset string `json:"qualityPreset"` // "best" | "1080p" | "720p" | "audio"

	TelegramEnabled      bool   `json:"telegramEnabled"`
	TelegramToken        string `json:"telegramToken"`
	TelegramAllowedUsers string `json:"telegramAllowedUsers"`
	TelegramAutoDownload bool   `json:"telegramAutoDownload"`
	TelegramSendFile     bool   `json:"telegramSendFile"`

	FeishuEnabled      bool   `json:"feishuEnabled"`
	FeishuDomain       string `json:"feishuDomain"` // "feishu" | "lark"
	FeishuAppID        string `json:"feishuAppId"`
	FeishuAppSecret    string `json:"feishuAppSecret"`
	FeishuAllowedUsers string `json:"feishuAllowedUsers"`
	FeishuAutoDownload bool   `json:"feishuAutoDownload"`
	FeishuSendFile     bool   `json:"feishuSendFile"`
}

func defaultBotConfig() BotConfig {
	return BotConfig{
		QualityPreset:        "best",
		TelegramAutoDownload: true,
		TelegramSendFile:     false,
		FeishuDomain:         "feishu",
		FeishuAutoDownload:   true,
		FeishuSendFile:       false,
	}
}

func (c *BotConfig) normalize() {
	switch c.QualityPreset {
	case "best", "1080p", "720p", "audio":
	default:
		c.QualityPreset = "best"
	}
	switch c.FeishuDomain {
	case "feishu", "lark":
	default:
		c.FeishuDomain = "feishu"
	}
	c.TelegramToken = strings.TrimSpace(c.TelegramToken)
	c.TelegramAllowedUsers = strings.TrimSpace(c.TelegramAllowedUsers)
	c.FeishuAppID = strings.TrimSpace(c.FeishuAppID)
	c.FeishuAppSecret = strings.TrimSpace(c.FeishuAppSecret)
	c.FeishuAllowedUsers = strings.TrimSpace(c.FeishuAllowedUsers)
}

type BotAdapterStatus struct {
	Enabled        bool   `json:"enabled"`
	Connected      bool   `json:"connected"`
	State          string `json:"state"` // "off" | "connecting" | "connected" | "error"
	BotName        string `json:"botName,omitempty"`
	BotUsername    string `json:"botUsername,omitempty"`
	LastSeenUserID string `json:"lastSeenUserId,omitempty"`
	LastError      string `json:"lastError,omitempty"`
	HasSecret      bool   `json:"hasSecret"`
	SecretPreview  string `json:"secretPreview,omitempty"`
	AllowedUsers   string `json:"allowedUsers"`
	AutoDownload   bool   `json:"autoDownload"`
	SendFile       bool   `json:"sendFile"`
	AppID          string `json:"appId,omitempty"`
	Domain         string `json:"domain,omitempty"`
}

type BotStatus struct {
	QualityPreset string           `json:"qualityPreset"`
	Telegram      BotAdapterStatus `json:"telegram"`
	Feishu        BotAdapterStatus `json:"feishu"`
}

type botButton struct {
	Label string
	Data  string
}

type botMessage struct {
	Title   string
	Body    string
	Tone    string // "info" | "progress" | "success" | "error"
	Buttons []botButton
}

type botMessenger interface {
	Platform() string // "telegram" | "feishu"
	SendMessage(ctx context.Context, chatID string, msg botMessage) (msgID string, err error)
	UpdateMessage(ctx context.Context, chatID, msgID string, msg botMessage) error
	SendFile(ctx context.Context, chatID, filePath, caption string) error
	MaxFileSize() int64
}

type pendingBotParse struct {
	messenger    botMessenger
	chatID       string
	msgID        string
	rawURL       string
	autoDownload bool
	sendFile     bool
	createdAt    time.Time
}

type trackedBotTask struct {
	messenger botMessenger
	chatID    string
	msgID     string
	title     string
	quality   string
	sendFile  bool
	lastEdit  time.Time
	lastStage string
	done      bool
}

type pendingPickMenu struct {
	videoID   string
	video     sift.ParsedVideo
	options   []sift.QualityOption
	msgID     string
	sendFile  bool
	createdAt time.Time
}

type botRuntimeState struct {
	cancel    context.CancelFunc
	done      chan struct{}
	state     string
	connected bool
	botName   string
	botUser   string
	lastSeen  string
	lastErr   string
	runner    botMessenger
}

type botManager struct {
	srv        *server
	hub        *eventHub
	configPath string

	mu            sync.Mutex
	cfg           BotConfig
	tg            botRuntimeState
	fs            botRuntimeState
	dedupOrder    []string
	dedupSet      map[string]struct{}
	pendingParses map[string]*pendingBotParse
	trackedMedia  map[string]*trackedBotTask
	trackedPan    map[string]*trackedBotTask
	pendingPicks  map[string]*pendingPickMenu // key: platform + ":" + chatID

	unhook  func()
	evCh    chan event
	stopCh  chan struct{}
	stopped sync.Once
}

func newBotManager(srv *server, hub *eventHub) *botManager {
	bm := &botManager{
		srv:           srv,
		hub:           hub,
		configPath:    filepath.Join(srv.dataDir, "bots_config.enc"),
		cfg:           defaultBotConfig(),
		tg:            botRuntimeState{state: "off"},
		fs:            botRuntimeState{state: "off"},
		dedupSet:      map[string]struct{}{},
		pendingParses: map[string]*pendingBotParse{},
		trackedMedia:  map[string]*trackedBotTask{},
		trackedPan:    map[string]*trackedBotTask{},
		pendingPicks:  map[string]*pendingPickMenu{},
		evCh:          make(chan event, 256),
		stopCh:        make(chan struct{}),
	}
	bm.loadConfig()
	if hub != nil {
		bm.unhook = hub.addHook(func(ev event) {
			switch ev.Event {
			case "parseResult", "parseError", "parseCollection", "directFileDetected", "taskUpdate", "taskDone", "tasks":
				select {
				case bm.evCh <- ev:
				default:
				}
			}
		})
	}
	go bm.eventLoop()
	return bm
}

func (bm *botManager) StartSaved() {
	bm.mu.Lock()
	cfg := bm.cfg
	bm.mu.Unlock()
	if cfg.TelegramEnabled && cfg.TelegramToken != "" {
		bm.restartTelegramLockedWrap(cfg)
	}
	if cfg.FeishuEnabled && cfg.FeishuAppID != "" && cfg.FeishuAppSecret != "" {
		bm.restartFeishuLockedWrap(cfg)
	}
}

func (bm *botManager) Stop() {
	bm.stopped.Do(func() {
		if bm.unhook != nil {
			bm.unhook()
		}
		bm.stopAdapter("telegram")
		bm.stopAdapter("feishu")
		close(bm.stopCh)
	})
}

func (bm *botManager) loadConfig() {
	if bm.srv == nil || bm.srv.secrets == nil {
		return
	}
	raw, err := bm.srv.secrets.ReadFile(bm.configPath)
	if err != nil || len(raw) == 0 {
		return
	}
	cfg := defaultBotConfig()
	if err := json.Unmarshal(raw, &cfg); err == nil {
		cfg.normalize()
		bm.cfg = cfg
	}
}

func (bm *botManager) saveConfigLocked() error {
	if bm.srv == nil || bm.srv.secrets == nil {
		return nil
	}
	b, err := json.Marshal(bm.cfg)
	if err != nil {
		return err
	}
	return bm.srv.secrets.WriteFile(bm.configPath, b)
}

func maskBotSecret(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if len(s) <= 8 {
		return "••••••••"
	}
	return s[:4] + "••••" + s[len(s)-4:]
}

func (bm *botManager) Status() BotStatus {
	bm.mu.Lock()
	defer bm.mu.Unlock()
	return BotStatus{
		QualityPreset: bm.cfg.QualityPreset,
		Telegram: BotAdapterStatus{
			Enabled:        bm.cfg.TelegramEnabled,
			Connected:      bm.tg.connected,
			State:          bm.tg.state,
			BotName:        bm.tg.botName,
			BotUsername:    bm.tg.botUser,
			LastSeenUserID: bm.tg.lastSeen,
			LastError:      bm.tg.lastErr,
			HasSecret:      bm.cfg.TelegramToken != "",
			SecretPreview:  maskBotSecret(bm.cfg.TelegramToken),
			AllowedUsers:   bm.cfg.TelegramAllowedUsers,
			AutoDownload:   bm.cfg.TelegramAutoDownload,
			SendFile:       bm.cfg.TelegramSendFile,
		},
		Feishu: BotAdapterStatus{
			Enabled:        bm.cfg.FeishuEnabled,
			Connected:      bm.fs.connected,
			State:          bm.fs.state,
			BotName:        bm.fs.botName,
			LastSeenUserID: bm.fs.lastSeen,
			LastError:      bm.fs.lastErr,
			HasSecret:      bm.cfg.FeishuAppSecret != "",
			SecretPreview:  maskBotSecret(bm.cfg.FeishuAppSecret),
			AllowedUsers:   bm.cfg.FeishuAllowedUsers,
			AutoDownload:   bm.cfg.FeishuAutoDownload,
			SendFile:       bm.cfg.FeishuSendFile,
			AppID:          bm.cfg.FeishuAppID,
			Domain:         bm.cfg.FeishuDomain,
		},
	}
}

func (bm *botManager) emitStatus() {
	if bm.hub != nil {
		bm.hub.emit(event{Event: "botStatus", Data: bm.Status()})
	}
}

// Configure updates Bot settings atomically and starts/stops/restarts affected adapters.
func (bm *botManager) Configure(patch map[string]any) (BotStatus, error) {
	bm.mu.Lock()
	prev := bm.cfg
	next := bm.cfg

	if v, ok := patch["qualityPreset"].(string); ok && v != "" {
		next.QualityPreset = v
	}
	if v, ok := patch["telegramEnabled"].(bool); ok {
		next.TelegramEnabled = v
	}
	if v, ok := patch["telegramToken"].(string); ok {
		if t := strings.TrimSpace(v); t != "" {
			next.TelegramToken = t
		}
	}
	if v, ok := patch["clearTelegramToken"].(bool); ok && v {
		next.TelegramToken = ""
		next.TelegramEnabled = false
	}
	if v, ok := patch["telegramAllowedUsers"].(string); ok {
		next.TelegramAllowedUsers = v
	}
	if v, ok := patch["telegramAutoDownload"].(bool); ok {
		next.TelegramAutoDownload = v
	}
	if v, ok := patch["telegramSendFile"].(bool); ok {
		next.TelegramSendFile = v
	}

	if v, ok := patch["feishuEnabled"].(bool); ok {
		next.FeishuEnabled = v
	}
	if v, ok := patch["feishuDomain"].(string); ok && v != "" {
		next.FeishuDomain = v
	}
	if v, ok := patch["feishuAppId"].(string); ok {
		next.FeishuAppID = v
	}
	if v, ok := patch["feishuAppSecret"].(string); ok {
		if sec := strings.TrimSpace(v); sec != "" {
			next.FeishuAppSecret = sec
		}
	}
	if v, ok := patch["clearFeishuSecret"].(bool); ok && v {
		next.FeishuAppSecret = ""
		next.FeishuEnabled = false
	}
	if v, ok := patch["feishuAllowedUsers"].(string); ok {
		next.FeishuAllowedUsers = v
	}
	if v, ok := patch["feishuAutoDownload"].(bool); ok {
		next.FeishuAutoDownload = v
	}
	if v, ok := patch["feishuSendFile"].(bool); ok {
		next.FeishuSendFile = v
	}

	next.normalize()
	bm.cfg = next
	if err := bm.saveConfigLocked(); err != nil {
		bm.cfg = prev
		bm.mu.Unlock()
		return bm.Status(), err
	}
	tgChanged := prev.TelegramEnabled != next.TelegramEnabled || prev.TelegramToken != next.TelegramToken
	fsChanged := prev.FeishuEnabled != next.FeishuEnabled || prev.FeishuAppID != next.FeishuAppID ||
		prev.FeishuAppSecret != next.FeishuAppSecret || prev.FeishuDomain != next.FeishuDomain
	bm.mu.Unlock()

	if tgChanged {
		if next.TelegramEnabled {
			bm.restartTelegramLockedWrap(next)
		} else {
			bm.stopAdapter("telegram")
		}
	}
	if fsChanged {
		if next.FeishuEnabled {
			bm.restartFeishuLockedWrap(next)
		} else {
			bm.stopAdapter("feishu")
		}
	}
	bm.emitStatus()
	return bm.Status(), nil
}

// TestConnection tests Telegram or Feishu credentials without needing to toggle them on first.
func (bm *botManager) TestConnection(ctx context.Context, platform string, patch map[string]any) (map[string]any, error) {
	bm.mu.Lock()
	cfg := bm.cfg
	bm.mu.Unlock()

	switch platform {
	case "telegram":
		tok := strings.TrimSpace(strField(patch, "telegramToken"))
		if tok == "" {
			tok = cfg.TelegramToken
		}
		if tok == "" {
			return nil, errors.New("请先填写 Telegram Bot Token")
		}
		adapter := newTelegramBotAdapter(bm, tok, "", bm.effectiveProxy())
		info, err := adapter.verifyToken(ctx)
		if err != nil {
			return nil, err
		}
		return map[string]any{
			"ok":          true,
			"botName":     info.FirstName,
			"botUsername": info.Username,
		}, nil

	case "feishu":
		appID := strings.TrimSpace(strField(patch, "feishuAppId"))
		if appID == "" {
			appID = cfg.FeishuAppID
		}
		appSecret := strings.TrimSpace(strField(patch, "feishuAppSecret"))
		if appSecret == "" {
			appSecret = cfg.FeishuAppSecret
		}
		domain := strings.TrimSpace(strField(patch, "feishuDomain"))
		if domain == "" {
			domain = cfg.FeishuDomain
		}
		if appID == "" || appSecret == "" {
			return nil, errors.New("请先填写飞书 App ID 和 App Secret")
		}
		adapter := newFeishuBotAdapter(bm, domain, appID, appSecret, "", bm.effectiveProxy())
		name, err := adapter.verifyCredentials(ctx)
		if err != nil {
			return nil, err
		}
		return map[string]any{
			"ok":      true,
			"botName": name,
		}, nil

	default:
		return nil, errors.New("未知机器人平台：" + platform)
	}
}

func (bm *botManager) effectiveProxy() string {
	if bm.srv != nil && bm.srv.settings != nil {
		if p := strings.TrimSpace(bm.srv.settings.Get().Proxy); p != "" {
			return p
		}
	}
	return sift.SystemProxy()
}

func (bm *botManager) httpClient(timeout time.Duration) *http.Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	if norm := sift.NormalizeGoProxyURL(bm.effectiveProxy()); norm != "" {
		if pu, err := url.Parse(norm); err == nil {
			tr.Proxy = http.ProxyURL(pu)
		}
	}
	return &http.Client{Transport: tr, Timeout: timeout}
}

func (bm *botManager) stopAdapter(platform string) {
	bm.mu.Lock()
	var st *botRuntimeState
	if platform == "telegram" {
		st = &bm.tg
	} else {
		st = &bm.fs
	}
	cancel := st.cancel
	done := st.done
	st.cancel = nil
	st.done = nil
	st.runner = nil
	st.connected = false
	st.state = "off"
	st.lastErr = ""
	bm.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if done != nil {
		select {
		case <-done:
		case <-time.After(3 * time.Second):
		}
	}
}

func (bm *botManager) restartTelegramLockedWrap(cfg BotConfig) {
	bm.stopAdapter("telegram")
	if cfg.TelegramToken == "" {
		bm.setAdapterState("telegram", "error", false, "", "", "请先填写 Telegram Bot Token")
		return
	}
	ctx, cancel := context.WithCancel(bm.srv.base)
	done := make(chan struct{})
	adapter := newTelegramBotAdapter(bm, cfg.TelegramToken, "", bm.effectiveProxy())
	bm.mu.Lock()
	bm.tg.cancel = cancel
	bm.tg.done = done
	bm.tg.runner = adapter
	bm.tg.state = "connecting"
	bm.tg.connected = false
	bm.tg.lastErr = ""
	bm.mu.Unlock()
	bm.emitStatus()

	go func() {
		defer close(done)
		adapter.run(ctx)
	}()
}

func (bm *botManager) restartFeishuLockedWrap(cfg BotConfig) {
	bm.stopAdapter("feishu")
	if cfg.FeishuAppID == "" || cfg.FeishuAppSecret == "" {
		bm.setAdapterState("feishu", "error", false, "", "", "请先填写飞书 App ID 和 App Secret")
		return
	}
	ctx, cancel := context.WithCancel(bm.srv.base)
	done := make(chan struct{})
	adapter := newFeishuBotAdapter(bm, cfg.FeishuDomain, cfg.FeishuAppID, cfg.FeishuAppSecret, "", bm.effectiveProxy())
	bm.mu.Lock()
	bm.fs.cancel = cancel
	bm.fs.done = done
	bm.fs.runner = adapter
	bm.fs.state = "connecting"
	bm.fs.connected = false
	bm.fs.lastErr = ""
	bm.mu.Unlock()
	bm.emitStatus()

	go func() {
		defer close(done)
		adapter.run(ctx)
	}()
}

func (bm *botManager) setAdapterState(platform, state string, connected bool, botName, botUser, errMsg string) {
	bm.mu.Lock()
	var st *botRuntimeState
	if platform == "telegram" {
		st = &bm.tg
	} else {
		st = &bm.fs
	}
	// Do not overwrite an explicit "off" state from a winding-down goroutine.
	if st.cancel == nil && state != "error" {
		bm.mu.Unlock()
		return
	}
	st.state = state
	st.connected = connected
	if botName != "" {
		st.botName = botName
	}
	if botUser != "" {
		st.botUser = botUser
	}
	st.lastErr = errMsg
	bm.mu.Unlock()
	bm.emitStatus()
}

func (bm *botManager) recordSeenUser(platform, userID string) {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return
	}
	changed := false
	bm.mu.Lock()
	if platform == "telegram" {
		if bm.tg.lastSeen != userID {
			bm.tg.lastSeen = userID
			changed = true
		}
	} else {
		if bm.fs.lastSeen != userID {
			bm.fs.lastSeen = userID
			changed = true
		}
	}
	bm.mu.Unlock()
	if changed {
		bm.emitStatus()
	}
}

func parseAllowList(raw string) map[string]bool {
	out := map[string]bool{}
	for _, field := range strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ';' || r == ' ' || r == '\n' || r == '\r' || r == '\t' || r == '，'
	}) {
		if id := strings.TrimSpace(field); id != "" {
			out[id] = true
		}
	}
	return out
}

// authorizeSender enforces fail-closed whitelist checks.
// Returns (allowed, whitelistEmpty).
func (bm *botManager) authorizeSender(platform, senderID, chatID string) (bool, bool) {
	bm.mu.Lock()
	var raw string
	if platform == "telegram" {
		raw = bm.cfg.TelegramAllowedUsers
	} else {
		raw = bm.cfg.FeishuAllowedUsers
	}
	bm.mu.Unlock()
	allow := parseAllowList(raw)
	if len(allow) == 0 {
		return false, true
	}
	if senderID != "" && allow[senderID] {
		return true, false
	}
	if chatID != "" && allow[chatID] {
		return true, false
	}
	return false, false
}

func (bm *botManager) markDedup(key string) bool {
	if key == "" {
		return true
	}
	bm.mu.Lock()
	defer bm.mu.Unlock()
	if _, exists := bm.dedupSet[key]; exists {
		return false
	}
	bm.dedupSet[key] = struct{}{}
	bm.dedupOrder = append(bm.dedupOrder, key)
	if len(bm.dedupOrder) > botDedupCapacity {
		evict := bm.dedupOrder[0]
		bm.dedupOrder = bm.dedupOrder[1:]
		delete(bm.dedupSet, evict)
	}
	return true
}

func (bm *botManager) remoteBaseURL() string {
	if bm.srv == nil || bm.srv.remote == nil {
		return ""
	}
	st := bm.srv.remote.Status()
	if !st.Running || len(st.URLs) == 0 {
		return ""
	}
	// Prefer non-loopback reachable URL (Tailscale / Cloudflare / LAN)
	for _, u := range st.URLs {
		if !strings.Contains(u, "127.0.0.1") && !strings.Contains(u, "localhost") {
			return strings.TrimRight(u, "/")
		}
	}
	return ""
}

// ---------------------------------------------------------------- Unified Incoming Message & Action Router

func (bm *botManager) handleIncomingMessage(ctx context.Context, m botMessenger, senderID, chatID, dedupKey, rawText string) {
	if !bm.markDedup(m.Platform() + ":" + dedupKey) {
		return
	}
	bm.recordSeenUser(m.Platform(), senderID)

	text := strings.TrimSpace(rawText)
	if text == "" {
		return
	}
	lower := strings.ToLower(text)

	// /whoami or /id always replies with the sender's ID so first-time whitelist pairing is effortless.
	if lower == "/whoami" || lower == "/id" || text == "我的id" || text == "我的ID" {
		allowed, empty := bm.authorizeSender(m.Platform(), senderID, chatID)
		statusLine := "✅ 已在白名单内，可直接发送链接下载。"
		if empty {
			statusLine = "⚠️ 白名单为空，请将上方 ID 填入 Sift「偏好设置 → 机器人遥控」并保存。"
		} else if !allowed {
			statusLine = "⛔ 当前 ID 不在允许的白名单内。"
		}
		_, _ = m.SendMessage(ctx, chatID, botMessage{
			Title: "身份信息",
			Tone:  "info",
			Body:  fmt.Sprintf("你的用户 ID：`%s`\n会话 ID：`%s`\n%s", senderID, chatID, statusLine),
		})
		return
	}

	// Enforce fail-closed whitelist before executing any command or download.
	allowed, empty := bm.authorizeSender(m.Platform(), senderID, chatID)
	if !allowed {
		if empty {
			_, _ = m.SendMessage(ctx, chatID, botMessage{
				Title: "请先完成白名单绑定",
				Tone:  "info",
				Body: fmt.Sprintf(
					"出于安全考虑，白名单为空时不会执行下载。\n\n你的用户 ID：`%s`\n请在电脑端打开 Sift → **偏好设置 → 机器人遥控**，点击 **「一键填入白名单」** 并保存后即可使用。",
					senderID,
				),
			})
		} else {
			log.Printf("[bot:%s] ignored unauthorized sender=%s chat=%s", m.Platform(), senderID, chatID)
		}
		return
	}

	// Built-in commands
	switch {
	case lower == "/start" || lower == "/help" || text == "帮助":
		bm.sendHelp(ctx, m, chatID)
		return
	case lower == "/status" || text == "状态" || text == "进度":
		bm.sendStatusSummary(ctx, m, chatID)
		return
	case lower == "/recent" || text == "最近" || text == "历史":
		bm.sendRecentHistory(ctx, m, chatID)
		return
	case strings.HasPrefix(lower, "/cancel") || text == "取消":
		bm.handleCancelCommand(ctx, m, chatID, strings.TrimSpace(strings.TrimPrefix(lower, "/cancel")))
		return
	case strings.HasPrefix(lower, "/mode"):
		bm.handleModeCommand(ctx, m, chatID, strings.TrimSpace(strings.TrimPrefix(lower, "/mode")))
		return
	}

	// Numeric reply fallback ("1".."6") when user has an active pick-quality prompt in this chat.
	if idx, err := strconv.Atoi(text); err == nil && idx >= 1 && idx <= 6 {
		if bm.tryHandleNumericPick(ctx, m, chatID, idx-1) {
			return
		}
	}

	// Extract and route links (Magnet / Cloud / Media / Direct HTTP)
	bm.handleLinksMessage(ctx, m, chatID, text)
}

func (bm *botManager) sendHelp(ctx context.Context, m botMessenger, chatID string) {
	bm.mu.Lock()
	auto := bm.cfg.TelegramAutoDownload
	if m.Platform() == "feishu" {
		auto = bm.cfg.FeishuAutoDownload
	}
	preset := bm.cfg.QualityPreset
	bm.mu.Unlock()

	modeDesc := fmt.Sprintf("自动下载（预设：%s）", preset)
	if !auto {
		modeDesc = "手动选画质（解析后发按钮）"
	}
	body := strings.Join([]string{
		"直接发送视频、图文、磁力或直链，Sift 会自动在本机电脑解析并下载。",
		"",
		"**当前模式**：" + modeDesc,
		"",
		"**常用指令**：",
		"• `/status` — 查看当前下载进度",
		"• `/recent` — 查看最近完成的 5 条记录",
		"• `/mode auto` — 切换为发链接直接自动下载",
		"• `/mode pick` — 切换为解析后发按钮选画质",
		"• `/cancel` — 取消当前正在进行的下载",
		"• `/whoami` — 查看当前用户 ID",
	}, "\n")
	_, _ = m.SendMessage(ctx, chatID, botMessage{Title: "Sift · 析流 机器人指令", Tone: "info", Body: body})
}

func (bm *botManager) sendStatusSummary(ctx context.Context, m botMessenger, chatID string) {
	var lines []string
	active := 0
	if bm.srv != nil && bm.srv.media != nil {
		for _, t := range bm.srv.media.ListTasks() {
			if t.Status == "downloading" || t.Status == "queued" || t.Status == "merging" || t.Status == "processing" {
				active++
				spd := ""
				if t.Speed > 0 {
					spd = " · " + formatBotBytes(int64(t.Speed)) + "/s"
				}
				lines = append(lines, fmt.Sprintf("• %s — **%.0f%%**%s（%s）", truncateRunes(t.Title, 32), t.Progress, spd, t.StatusText))
			}
		}
	}
	if bm.srv != nil && bm.srv.pan != nil {
		for _, t := range bm.srv.pan.Queue.List() {
			if t.Status == queue.StatusRunning || t.Status == queue.StatusQueued {
				active++
				pct := 0.0
				if t.Size > 0 {
					pct = float64(t.Downloaded) * 100 / float64(t.Size)
				}
				lines = append(lines, fmt.Sprintf("• %s — **%.0f%%**（%s）", truncateRunes(t.Name, 32), pct, t.Provider))
			}
		}
	}
	if active == 0 {
		lines = append(lines, "当前没有正在进行的下载任务。直接发送链接即可开始下载。")
	}
	_, _ = m.SendMessage(ctx, chatID, botMessage{
		Title: fmt.Sprintf("下载队列（进行中 %d）", active),
		Tone:  "info",
		Body:  strings.Join(lines, "\n"),
	})
}

func (bm *botManager) sendRecentHistory(ctx context.Context, m botMessenger, chatID string) {
	if bm.srv == nil || bm.srv.hist == nil {
		return
	}
	rows := bm.srv.hist.RecentFiltered("", 5, nil, "", "")
	if len(rows) == 0 {
		_, _ = m.SendMessage(ctx, chatID, botMessage{Title: "最近下载", Tone: "info", Body: "资料库暂无下载记录。"})
		return
	}
	remoteBase := bm.remoteBaseURL()
	var lines []string
	for i, r := range rows {
		line := fmt.Sprintf("%d. **%s**", i+1, truncateRunes(r.Title, 36))
		if r.Platform != "" || r.Size > 0 {
			meta := []string{}
			if r.Platform != "" {
				meta = append(meta, r.Platform)
			}
			if r.Quality != "" {
				meta = append(meta, r.Quality)
			}
			if r.Size > 0 {
				meta = append(meta, formatBotBytes(r.Size))
			}
			line += "（" + strings.Join(meta, " · ") + "）"
		}
		if remoteBase != "" && r.ID > 0 {
			line += fmt.Sprintf("\n   在线播放/下载：%s/api/files/%d", remoteBase, r.ID)
		}
		lines = append(lines, line)
	}
	_, _ = m.SendMessage(ctx, chatID, botMessage{
		Title: "最近完成的下载",
		Tone:  "info",
		Body:  strings.Join(lines, "\n"),
	})
}

func (bm *botManager) handleCancelCommand(ctx context.Context, m botMessenger, chatID, arg string) {
	if bm.srv == nil || bm.srv.media == nil {
		return
	}
	cancelled := 0
	for _, t := range bm.srv.media.ListTasks() {
		if t.Status != "downloading" && t.Status != "queued" && t.Status != "merging" {
			continue
		}
		if arg != "" && t.ID != arg && strconv.FormatInt(t.NumericID, 10) != arg {
			continue
		}
		if _, err := bm.srv.media.CancelTask(t.ID); err == nil {
			cancelled++
		}
	}
	if cancelled == 0 {
		_, _ = m.SendMessage(ctx, chatID, botMessage{Title: "取消任务", Tone: "info", Body: "当前没有可取消的活跃下载任务。"})
		return
	}
	_, _ = m.SendMessage(ctx, chatID, botMessage{
		Title: "已取消下载",
		Tone:  "info",
		Body:  fmt.Sprintf("已取消 %d 个正在进行的任务。", cancelled),
	})
}

func (bm *botManager) handleModeCommand(ctx context.Context, m botMessenger, chatID, arg string) {
	var auto bool
	switch arg {
	case "auto", "自动":
		auto = true
	case "pick", "手动", "选画质":
		auto = false
	default:
		_, _ = m.SendMessage(ctx, chatID, botMessage{
			Title: "模式切换",
			Tone:  "info",
			Body:  "用法：`/mode auto`（发链接自动下）或 `/mode pick`（发按钮选画质）。",
		})
		return
	}
	patch := map[string]any{}
	if m.Platform() == "telegram" {
		patch["telegramAutoDownload"] = auto
	} else {
		patch["feishuAutoDownload"] = auto
	}
	_, _ = bm.Configure(patch)
	label := "自动下载"
	if !auto {
		label = "手动按钮选画质"
	}
	_, _ = m.SendMessage(ctx, chatID, botMessage{
		Title: "已切换下载模式",
		Tone:  "success",
		Body:  "当前已切换为：**" + label + "**",
	})
}

func (bm *botManager) handleLinksMessage(ctx context.Context, m botMessenger, chatID, text string) {
	var panLinks []string
	var directOrMagnet []string
	var cloudLinks []struct{ provider, url string }

	if bm.srv != nil && bm.srv.pan != nil {
		detected := bm.srv.pan.Detect(text)
		for _, item := range detected.Shares {
			u := strings.TrimSpace(item.URL)
			if u == "" {
				continue
			}
			panLinks = append(panLinks, u)
			cloudLinks = append(cloudLinks, struct{ provider, url string }{
				provider: firstNonEmptyStr(item.ProviderName, item.Provider, "网盘"),
				url:      u,
			})
		}
	}

	panSet := map[string]bool{}
	for _, u := range panLinks {
		panSet[u] = true
	}

	var mediaURLs []string
	for _, u := range sift.ExtractURLs(text) {
		if panSet[u] {
			continue
		}
		if strings.HasPrefix(strings.ToLower(u), "magnet:") {
			cloudLinks = append(cloudLinks, struct{ provider, url string }{"BT/磁力", u})
			continue
		}
		mediaURLs = append(mediaURLs, u)
	}

	if len(directOrMagnet) == 0 && len(cloudLinks) == 0 && len(mediaURLs) == 0 {
		_, _ = m.SendMessage(ctx, chatID, botMessage{
			Title: "未识别到链接",
			Tone:  "info",
			Body:  "请发送包含视频、图文、磁力或网盘链接的消息，或发送 `/help` 查看指令。",
		})
		return
	}

	bm.mu.Lock()
	autoDL := bm.cfg.TelegramAutoDownload
	sendFile := bm.cfg.TelegramSendFile
	if m.Platform() == "feishu" {
		autoDL = bm.cfg.FeishuAutoDownload
		sendFile = bm.cfg.FeishuSendFile
	}
	bm.mu.Unlock()

	downloadDir := ""
	if bm.srv != nil && bm.srv.settings != nil {
		downloadDir = bm.srv.settings.Get().DownloadDir
	}

	// 1. Handle Direct HTTP file downloads immediately via Pan queue
	if len(directOrMagnet) > 0 && bm.srv != nil && bm.srv.pan != nil {
		if len(directOrMagnet) > botMaxURLsPerMessage {
			directOrMagnet = directOrMagnet[:botMaxURLsPerMessage]
		}
		res := bm.srv.pan.AddDirect(directOrMagnet, downloadDir)
		for _, t := range res.Added {
			msgID, _ := m.SendMessage(ctx, chatID, botMessage{
				Title: "已加入直链下载",
				Tone:  "progress",
				Body:  fmt.Sprintf("正在下载：**%s**", truncateRunes(t.Name, 48)),
			})
			bm.mu.Lock()
			bm.trackedPan[t.ID] = &trackedBotTask{
				messenger: m,
				chatID:    chatID,
				msgID:     msgID,
				title:     t.Name,
				quality:   t.Provider,
				sendFile:  sendFile,
				lastEdit:  time.Now(),
			}
			bm.mu.Unlock()
		}
	}

	// 2. Cloud share links need file tree selection -> provide Remote Web deep-link if available
	if len(cloudLinks) > 0 {
		remoteBase := bm.remoteBaseURL()
		var lines []string
		for _, cl := range cloudLinks {
			line := fmt.Sprintf("• 检测到 **%s** 网盘分享链接：`%s`", cl.provider, truncateRunes(cl.url, 60))
			if remoteBase != "" {
				line += fmt.Sprintf("\n  点此在手机网页选文件：%s/?url=%s", remoteBase, url.QueryEscape(cl.url))
			} else {
				line += "\n  网盘分享需挑选目录文件，请在电脑端或开启「手机远程网页访问」后打开。"
			}
			lines = append(lines, line)
		}
		_, _ = m.SendMessage(ctx, chatID, botMessage{
			Title: "网盘分享链接",
			Tone:  "info",
			Body:  strings.Join(lines, "\n"),
		})
	}

	// 3. Handle Video / Gallery / Social media links via MediaEngine
	if len(mediaURLs) > botMaxURLsPerMessage {
		mediaURLs = mediaURLs[:botMaxURLsPerMessage]
	}
	for _, u := range mediaURLs {
		if bm.srv == nil || bm.srv.media == nil {
			continue
		}
		msgID, _ := m.SendMessage(ctx, chatID, botMessage{
			Title: "正在解析链接",
			Tone:  "info",
			Body:  fmt.Sprintf("⏳ 正在解析：`%s`", truncateRunes(u, 64)),
		})
		jobID, _ := bm.srv.media.SubmitParse([]string{u}, true, nil)
		bm.mu.Lock()
		bm.pendingParses[jobID] = &pendingBotParse{
			messenger:    m,
			chatID:       chatID,
			msgID:        msgID,
			rawURL:       u,
			autoDownload: autoDL,
			sendFile:     sendFile,
			createdAt:    time.Now(),
		}
		bm.mu.Unlock()
	}
}

func (bm *botManager) tryHandleNumericPick(ctx context.Context, m botMessenger, chatID string, optIdx int) bool {
	key := m.Platform() + ":" + chatID
	bm.mu.Lock()
	pick := bm.pendingPicks[key]
	if pick == nil || time.Since(pick.createdAt) > 15*time.Minute || optIdx < 0 || optIdx >= len(pick.options) {
		bm.mu.Unlock()
		return false
	}
	delete(bm.pendingPicks, key)
	bm.mu.Unlock()

	chosen := pick.options[optIdx]
	msg := bm.startPickedDownload(m, chatID, pick.msgID, pick.videoID, chosen.Index, pick.sendFile)
	if pick.msgID != "" {
		_ = m.UpdateMessage(ctx, chatID, pick.msgID, msg)
	} else {
		_, _ = m.SendMessage(ctx, chatID, msg)
	}
	return true
}

// handleActionCallback handles Telegram Inline Keyboard clicks and Feishu Interactive Card button clicks.
func (bm *botManager) handleActionCallback(ctx context.Context, m botMessenger, senderID, chatID, msgID, actionData string) (botMessage, bool) {
	allowed, _ := bm.authorizeSender(m.Platform(), senderID, chatID)
	if !allowed {
		return botMessage{Title: "无权限", Tone: "error", Body: "当前账号不在白名单内。"}, false
	}
	if strings.HasPrefix(actionData, "cancel:") {
		bm.mu.Lock()
		delete(bm.pendingPicks, m.Platform()+":"+chatID)
		bm.mu.Unlock()
		return botMessage{Title: "已取消", Tone: "info", Body: "已取消本次下载选择。"}, true
	}
	if strings.HasPrefix(actionData, "dl:") {
		parts := strings.Split(actionData, ":")
		if len(parts) != 3 {
			return botMessage{Title: "无效操作", Tone: "error", Body: "按钮参数无效，请重新发送链接。"}, true
		}
		videoID := parts[1]
		optIdx, err := strconv.Atoi(parts[2])
		if err != nil {
			return botMessage{Title: "无效画质", Tone: "error", Body: "画质索引无效，请重新发送链接。"}, true
		}
		bm.mu.Lock()
		delete(bm.pendingPicks, m.Platform()+":"+chatID)
		sendFile := bm.cfg.TelegramSendFile
		if m.Platform() == "feishu" {
			sendFile = bm.cfg.FeishuSendFile
		}
		bm.mu.Unlock()
		return bm.startPickedDownload(m, chatID, msgID, videoID, optIdx, sendFile), true
	}
	return botMessage{}, false
}

func (bm *botManager) startPickedDownload(m botMessenger, chatID, msgID, videoID string, optIdx int, sendFile bool) botMessage {
	if bm.srv == nil || bm.srv.media == nil {
		return botMessage{Title: "引擎未就绪", Tone: "error", Body: "下载引擎尚未初始化。"}
	}
	task, err := bm.srv.media.AddDownload(sift.DownloadRequest{
		VideoID:     videoID,
		OptionIndex: optIdx,
	})
	if err != nil {
		return botMessage{Title: "无法开始下载", Tone: "error", Body: err.Error()}
	}
	bm.mu.Lock()
	bm.trackedMedia[task.ID] = &trackedBotTask{
		messenger: m,
		chatID:    chatID,
		msgID:     msgID,
		title:     task.Title,
		quality:   firstNonEmptyStr(task.OptionLabel, task.Quality),
		sendFile:  sendFile,
		lastEdit:  time.Now(),
	}
	bm.mu.Unlock()
	return botMessage{
		Title: "已开始下载",
		Tone:  "progress",
		Body: fmt.Sprintf(
			"⬇️ **%s**\n规格：%s\n进度：准备中…",
			truncateRunes(task.Title, 48),
			firstNonEmptyStr(task.OptionLabel, task.Quality),
		),
	}
}

// ---------------------------------------------------------------- Engine Event Listener

func (bm *botManager) eventLoop() {
	cleanupTicker := time.NewTicker(5 * time.Minute)
	defer cleanupTicker.Stop()
	for {
		select {
		case <-bm.stopCh:
			return
		case <-cleanupTicker.C:
			bm.pruneStaleState()
		case ev := <-bm.evCh:
			bm.handleEngineEvent(ev)
		}
	}
}

func (bm *botManager) pruneStaleState() {
	now := time.Now()
	bm.mu.Lock()
	for k, p := range bm.pendingParses {
		if now.Sub(p.createdAt) > 15*time.Minute {
			delete(bm.pendingParses, k)
		}
	}
	for k, p := range bm.pendingPicks {
		if now.Sub(p.createdAt) > 30*time.Minute {
			delete(bm.pendingPicks, k)
		}
	}
	bm.mu.Unlock()
}

func (bm *botManager) handleEngineEvent(ev event) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	switch ev.Event {
	case "parseResult":
		m, ok := ev.Data.(map[string]any)
		if !ok {
			return
		}
		jobID, _ := m["jobId"].(string)
		video, ok := m["video"].(*sift.ParsedVideo)
		if !ok || video == nil || jobID == "" {
			return
		}
		bm.mu.Lock()
		pending := bm.pendingParses[jobID]
		delete(bm.pendingParses, jobID)
		preset := bm.cfg.QualityPreset
		bm.mu.Unlock()
		if pending == nil {
			return
		}
		if len(video.Options) == 0 {
			bm.deliverOrUpdate(ctx, pending.messenger, pending.chatID, pending.msgID, botMessage{
				Title: "解析失败",
				Tone:  "error",
				Body:  "未能提取到可下载的媒体流。",
			})
			return
		}
		if pending.autoDownload {
			optIdx := pickOptionForPreset(video.Options, preset)
			msg := bm.startPickedDownload(pending.messenger, pending.chatID, pending.msgID, video.VideoID, optIdx, pending.sendFile)
			bm.deliverOrUpdate(ctx, pending.messenger, pending.chatID, pending.msgID, msg)
			return
		}
		// Interactive pick-quality mode
		choices := selectTopBotOptions(video.Options, 5)
		buttons := make([]botButton, 0, len(choices)+1)
		var optLines []string
		for i, opt := range choices {
			lbl := compactOptionLabel(opt)
			buttons = append(buttons, botButton{
				Label: lbl,
				Data:  fmt.Sprintf("dl:%s:%d", video.VideoID, opt.Index),
			})
			optLines = append(optLines, fmt.Sprintf("%d. %s", i+1, lbl))
		}
		buttons = append(buttons, botButton{Label: "取消", Data: "cancel:" + video.VideoID})

		bm.mu.Lock()
		bm.pendingPicks[pending.messenger.Platform()+":"+pending.chatID] = &pendingPickMenu{
			videoID:   video.VideoID,
			video:     *video,
			options:   choices,
			msgID:     pending.msgID,
			sendFile:  pending.sendFile,
			createdAt: time.Now(),
		}
		bm.mu.Unlock()

		meta := []string{}
		if video.Platform != "" {
			meta = append(meta, video.Platform)
		}
		if video.Uploader != "" {
			meta = append(meta, video.Uploader)
		}
		if video.Duration > 0 {
			meta = append(meta, formatBotDuration(video.Duration))
		}
		body := fmt.Sprintf("**%s**", truncateRunes(video.Title, 64))
		if len(meta) > 0 {
			body += "\n" + strings.Join(meta, " · ")
		}
		body += "\n\n点击下方按钮选择画质（也可直接回复序号 `1`–`" + strconv.Itoa(len(choices)) + "`）：\n" + strings.Join(optLines, "\n")
		bm.deliverOrUpdate(ctx, pending.messenger, pending.chatID, pending.msgID, botMessage{
			Title:   "解析成功 · 请选择画质",
			Tone:    "info",
			Body:    body,
			Buttons: buttons,
		})

	case "parseError":
		m, ok := ev.Data.(map[string]any)
		if !ok {
			return
		}
		jobID, _ := m["jobId"].(string)
		msgText, _ := m["message"].(string)
		bm.mu.Lock()
		pending := bm.pendingParses[jobID]
		delete(bm.pendingParses, jobID)
		bm.mu.Unlock()
		if pending == nil {
			return
		}
		bm.deliverOrUpdate(ctx, pending.messenger, pending.chatID, pending.msgID, botMessage{
			Title: "解析失败",
			Tone:  "error",
			Body:  firstNonEmptyStr(msgText, "解析链接失败"),
		})

	case "parseCollection":
		m, ok := ev.Data.(map[string]any)
		if !ok {
			return
		}
		jobID, _ := m["jobId"].(string)
		col, _ := m["collection"].(*sift.ParsedCollection)
		bm.mu.Lock()
		pending := bm.pendingParses[jobID]
		delete(bm.pendingParses, jobID)
		bm.mu.Unlock()
		if pending == nil || col == nil {
			return
		}
		body := fmt.Sprintf("检测到合集 **%s**（共 %d 条内容）。请发送单条视频链接，或在桌面端 / 网页端批量勾选。", truncateRunes(col.Title, 48), len(col.Entries))
		if rb := bm.remoteBaseURL(); rb != "" {
			body += fmt.Sprintf("\n网页端直达：%s/?url=%s", rb, url.QueryEscape(pending.rawURL))
		}
		bm.deliverOrUpdate(ctx, pending.messenger, pending.chatID, pending.msgID, botMessage{
			Title: "检测到合集 / 列表",
			Tone:  "info",
			Body:  body,
		})

	case "directFileDetected":
		m, ok := ev.Data.(map[string]any)
		if !ok {
			return
		}
		jobID, _ := m["jobId"].(string)
		rawURL, _ := m["url"].(string)
		fname, _ := m["fileName"].(string)
		bm.mu.Lock()
		pending := bm.pendingParses[jobID]
		delete(bm.pendingParses, jobID)
		bm.mu.Unlock()
		if pending == nil || bm.srv == nil || bm.srv.pan == nil {
			return
		}
		res := bm.srv.pan.AddDirect([]string{rawURL}, bm.srv.settings.Get().DownloadDir)
		if len(res.Added) == 0 {
			return
		}
		t := res.Added[0]
		bm.mu.Lock()
		bm.trackedPan[t.ID] = &trackedBotTask{
			messenger: pending.messenger,
			chatID:    pending.chatID,
			msgID:     pending.msgID,
			title:     firstNonEmptyStr(fname, t.Name, rawURL),
			quality:   "直链",
			sendFile:  pending.sendFile,
			lastEdit:  time.Now(),
		}
		bm.mu.Unlock()
		bm.deliverOrUpdate(ctx, pending.messenger, pending.chatID, pending.msgID, botMessage{
			Title: "已开始直链下载",
			Tone:  "progress",
			Body:  fmt.Sprintf("⬇️ **%s**", truncateRunes(firstNonEmptyStr(fname, rawURL), 48)),
		})

	case "taskUpdate":
		m, ok := ev.Data.(map[string]any)
		if !ok {
			return
		}
		t, ok := m["task"].(*sift.MediaTask)
		if !ok || t == nil {
			return
		}
		bm.handleMediaTaskUpdate(ctx, t, false)

	case "taskDone":
		m, ok := ev.Data.(map[string]any)
		if !ok {
			return
		}
		t, ok := m["task"].(*sift.MediaTask)
		if !ok || t == nil {
			return
		}
		bm.handleMediaTaskUpdate(ctx, t, true)

	case "tasks":
		if diff, ok := ev.Data.(tasksChanged); ok {
			bm.handlePanTasksUpdate(ctx, diff.Updated)
		}
	}
}

func (bm *botManager) handleMediaTaskUpdate(ctx context.Context, t *sift.MediaTask, isDoneEvent bool) {
	bm.mu.Lock()
	tr := bm.trackedMedia[t.ID]
	if tr == nil || tr.done {
		bm.mu.Unlock()
		return
	}
	terminal := isDoneEvent || t.Status == "done" || t.Status == "exists" || t.Status == "error" || t.Status == "cancelled"
	now := time.Now()
	if !terminal && now.Sub(tr.lastEdit) < botProgressEditInterval && tr.lastStage == t.Stage {
		bm.mu.Unlock()
		return
	}
	tr.lastEdit = now
	tr.lastStage = t.Stage
	if terminal {
		tr.done = true
		delete(bm.trackedMedia, t.ID)
	}
	m := tr.messenger
	chatID := tr.chatID
	msgID := tr.msgID
	sendFile := tr.sendFile
	quality := tr.quality
	bm.mu.Unlock()

	switch {
	case isDoneEvent || t.Status == "done" || t.Status == "exists":
		filePath := firstNonEmptyStr(t.BurnedPath, t.Filepath)
		var size int64
		if st, err := os.Stat(filePath); err == nil && !st.IsDir() {
			size = st.Size()
		} else if t.Total > 0 {
			size = t.Total
		}
		lines := []string{
			fmt.Sprintf("**%s**", truncateRunes(t.Title, 56)),
		}
		meta := []string{}
		if quality != "" {
			meta = append(meta, quality)
		}
		if size > 0 {
			meta = append(meta, formatBotBytes(size))
		}
		if len(meta) > 0 {
			lines = append(lines, "规格："+strings.Join(meta, " · "))
		}
		if filePath != "" {
			lines = append(lines, "已保存：`"+filepath.Base(filePath)+"`")
		}
		if rb := bm.remoteBaseURL(); rb != "" && t.HistoryID > 0 {
			lines = append(lines, fmt.Sprintf("在线观看 / 存相册：%s/api/files/%d", rb, t.HistoryID))
		}
		bm.deliverOrUpdate(ctx, m, chatID, msgID, botMessage{
			Title: "✅ 下载完成",
			Tone:  "success",
			Body:  strings.Join(lines, "\n"),
		})
		if sendFile && filePath != "" && size > 0 && size <= m.MaxFileSize() {
			go func(fp, caption string) {
				fctx, fcancel := context.WithTimeout(context.Background(), 2*time.Minute)
				defer fcancel()
				if err := m.SendFile(fctx, chatID, fp, caption); err != nil {
					log.Printf("[bot:%s] send file failed: %v", m.Platform(), err)
				}
			}(filePath, truncateRunes(t.Title, 64))
		}

	case t.Status == "error":
		bm.deliverOrUpdate(ctx, m, chatID, msgID, botMessage{
			Title: "❌ 下载失败",
			Tone:  "error",
			Body:  fmt.Sprintf("**%s**\n原因：%s", truncateRunes(t.Title, 48), firstNonEmptyStr(t.Error, t.StatusText, "未知错误")),
		})

	case t.Status == "cancelled":
		bm.deliverOrUpdate(ctx, m, chatID, msgID, botMessage{
			Title: "已取消下载",
			Tone:  "info",
			Body:  fmt.Sprintf("**%s** 已取消。", truncateRunes(t.Title, 48)),
		})

	default:
		bar := renderProgressBar(t.Progress)
		spd := ""
		if t.Speed > 0 {
			spd = " · " + formatBotBytes(int64(t.Speed)) + "/s"
		}
		stage := firstNonEmptyStr(t.StatusText, t.Stage, "下载中")
		bm.deliverOrUpdate(ctx, m, chatID, msgID, botMessage{
			Title: "⬇️ 下载中",
			Tone:  "progress",
			Body: fmt.Sprintf(
				"**%s**\n`%s` **%.0f%%**%s\n状态：%s",
				truncateRunes(t.Title, 48),
				bar,
				t.Progress,
				spd,
				stage,
			),
		})
	}
}

func (bm *botManager) handlePanTasksUpdate(ctx context.Context, tasks []queue.TaskView) {
	bm.mu.Lock()
	if len(bm.trackedPan) == 0 {
		bm.mu.Unlock()
		return
	}
	bm.mu.Unlock()

	for _, t := range tasks {
		bm.mu.Lock()
		tr := bm.trackedPan[t.ID]
		if tr == nil || tr.done {
			bm.mu.Unlock()
			continue
		}
		terminal := t.Status == queue.StatusCompleted || t.Status == queue.StatusFailed
		now := time.Now()
		if !terminal && now.Sub(tr.lastEdit) < botProgressEditInterval {
			bm.mu.Unlock()
			continue
		}
		tr.lastEdit = now
		if terminal {
			tr.done = true
			delete(bm.trackedPan, t.ID)
		}
		m := tr.messenger
		chatID := tr.chatID
		msgID := tr.msgID
		sendFile := tr.sendFile
		bm.mu.Unlock()

		switch t.Status {
		case queue.StatusCompleted:
			fp := t.FilePath
			var size int64 = t.Size
			if st, err := os.Stat(fp); err == nil && !st.IsDir() {
				size = st.Size()
			}
			body := fmt.Sprintf("**%s**\n大小：%s", truncateRunes(t.Name, 56), formatBotBytes(size))
			if fp != "" {
				body += "\n已保存：`" + filepath.Base(fp) + "`"
			}
			bm.deliverOrUpdate(ctx, m, chatID, msgID, botMessage{Title: "✅ 下载完成", Tone: "success", Body: body})
			if sendFile && fp != "" && size > 0 && size <= m.MaxFileSize() {
				go func(filePath, capText string) {
					fctx, fcancel := context.WithTimeout(context.Background(), 2*time.Minute)
					defer fcancel()
					_ = m.SendFile(fctx, chatID, filePath, capText)
				}(fp, truncateRunes(t.Name, 64))
			}
		case queue.StatusFailed:
			bm.deliverOrUpdate(ctx, m, chatID, msgID, botMessage{
				Title: "❌ 下载失败",
				Tone:  "error",
				Body:  fmt.Sprintf("**%s**\n原因：%s", truncateRunes(t.Name, 48), firstNonEmptyStr(t.Error, "下载失败")),
			})
		default:
			pct := 0.0
			if t.Size > 0 {
				pct = float64(t.Downloaded) * 100 / float64(t.Size)
			}
			bm.deliverOrUpdate(ctx, m, chatID, msgID, botMessage{
				Title: "⬇️ 下载中",
				Tone:  "progress",
				Body:  fmt.Sprintf("**%s**\n`%s` **%.0f%%**", truncateRunes(t.Name, 48), renderProgressBar(pct), pct),
			})
		}
	}
}

func (bm *botManager) deliverOrUpdate(ctx context.Context, m botMessenger, chatID, msgID string, msg botMessage) {
	if msgID != "" {
		if err := m.UpdateMessage(ctx, chatID, msgID, msg); err == nil {
			return
		}
	}
	_, _ = m.SendMessage(ctx, chatID, msg)
}

// ---------------------------------------------------------------- Quality Selection & Formatting Helpers

func pickOptionForPreset(opts []sift.QualityOption, preset string) int {
	if len(opts) == 0 {
		return 0
	}
	switch preset {
	case "audio":
		for _, o := range opts {
			if o.Kind == "audio" {
				return o.Index
			}
		}
	case "1080p":
		bestIdx := -1
		bestRes := -1
		for _, o := range opts {
			if o.Kind != "audio" && o.Res > 0 && o.Res <= 1080 && o.Res > bestRes {
				bestRes = o.Res
				bestIdx = o.Index
			}
		}
		if bestIdx >= 0 {
			return bestIdx
		}
	case "720p":
		bestIdx := -1
		bestRes := -1
		for _, o := range opts {
			if o.Kind != "audio" && o.Res > 0 && o.Res <= 720 && o.Res > bestRes {
				bestRes = o.Res
				bestIdx = o.Index
			}
		}
		if bestIdx >= 0 {
			return bestIdx
		}
	}
	return opts[0].Index
}

func selectTopBotOptions(opts []sift.QualityOption, limit int) []sift.QualityOption {
	if len(opts) <= limit {
		return opts
	}
	var out []sift.QualityOption
	var firstAudio *sift.QualityOption
	for i := range opts {
		if opts[i].Kind == "audio" {
			if firstAudio == nil {
				cp := opts[i]
				firstAudio = &cp
			}
			continue
		}
		if len(out) < limit-1 {
			out = append(out, opts[i])
		}
	}
	if firstAudio != nil && len(out) < limit {
		out = append(out, *firstAudio)
	}
	if len(out) == 0 {
		return opts[:limit]
	}
	return out
}

func compactOptionLabel(o sift.QualityOption) string {
	icon := "🎬 "
	if o.Kind == "audio" {
		icon = "🎵 "
	} else if o.Kind == "gallery" {
		icon = "🖼 "
	}
	lbl := firstNonEmptyStr(o.Label, o.Tag, "默认")
	if o.SizeText != "" && !strings.Contains(lbl, o.SizeText) {
		lbl += " · " + o.SizeText
	}
	return icon + truncateRunes(lbl, 28)
}

func renderProgressBar(pct float64) string {
	if pct < 0 {
		pct = 0
	}
	if pct > 100 {
		pct = 100
	}
	filled := int((pct + 5) / 10)
	if filled > 10 {
		filled = 10
	}
	return strings.Repeat("█", filled) + strings.Repeat("░", 10-filled)
}

func formatBotBytes(n int64) string {
	if n <= 0 {
		return "0 B"
	}
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for v := n / unit; v >= unit && exp < 3; v /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "KMGT"[exp])
}

func formatBotDuration(sec float64) string {
	total := int(sec)
	if total <= 0 {
		return ""
	}
	h := total / 3600
	m := (total % 3600) / 60
	s := total % 60
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, m, s)
	}
	return fmt.Sprintf("%02d:%02d", m, s)
}

func truncateRunes(s string, max int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= max {
		return string(r)
	}
	if max <= 1 {
		return string(r[:max])
	}
	return string(r[:max-1]) + "…"
}

func firstNonEmptyStr(vals ...string) string {
	for _, v := range vals {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
}
