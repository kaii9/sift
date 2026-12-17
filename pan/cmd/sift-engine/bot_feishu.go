package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"pandl/internal/sift"
)

const (
	feishuCNBaseURL    = "https://open.feishu.cn"
	larkGlobalBaseURL  = "https://open.larksuite.com"
	feishuMaxFileBytes = 28 << 20 // Feishu im/v1/files limit is 30 MB; keep safety margin

	pbbp2FrameControl = 0
	pbbp2FrameData    = 1
)

var reFeishuAtMention = regexp.MustCompile(`@_user_\d+\s*`)

// ---------------------------------------------------------------- Minimal Wire-Exact pbbp2 Protobuf Codec

// pbbp2Header matches larksuite/oapi-sdk-go/v3/ws.Header (proto2).
type pbbp2Header struct {
	Key   string
	Value string
}

// pbbp2Frame matches larksuite/oapi-sdk-go/v3/ws.Frame (proto2).
type pbbp2Frame struct {
	SeqID           uint64
	LogID           uint64
	Service         int32
	Method          int32
	Headers         []pbbp2Header
	PayloadEncoding string
	PayloadType     string
	Payload         []byte
	LogIDNew        string
}

func (f *pbbp2Frame) headerString(key string) string {
	for _, h := range f.Headers {
		if h.Key == key {
			return h.Value
		}
	}
	return ""
}

func (f *pbbp2Frame) headerInt(key string) int {
	v, _ := strconv.Atoi(f.headerString(key))
	return v
}

func (f *pbbp2Frame) addHeader(key, value string) {
	f.Headers = append(f.Headers, pbbp2Header{Key: key, Value: value})
}

func appendProtoTag(dst []byte, fieldNum uint64, wireType uint64) []byte {
	return binary.AppendUvarint(dst, (fieldNum<<3)|wireType)
}

func appendProtoVarint(dst []byte, fieldNum uint64, v uint64) []byte {
	dst = appendProtoTag(dst, fieldNum, 0)
	return binary.AppendUvarint(dst, v)
}

func appendProtoBytes(dst []byte, fieldNum uint64, b []byte) []byte {
	dst = appendProtoTag(dst, fieldNum, 2)
	dst = binary.AppendUvarint(dst, uint64(len(b)))
	return append(dst, b...)
}

func (h pbbp2Header) marshal() []byte {
	out := make([]byte, 0, len(h.Key)+len(h.Value)+8)
	out = appendProtoBytes(out, 1, []byte(h.Key))
	out = appendProtoBytes(out, 2, []byte(h.Value))
	return out
}

// marshal encodes pbbp2Frame in exact proto2 wire format (always writing required fields 1–4).
func (f *pbbp2Frame) marshal() []byte {
	out := make([]byte, 0, 64+len(f.Payload))
	out = appendProtoVarint(out, 1, f.SeqID)
	out = appendProtoVarint(out, 2, f.LogID)
	out = appendProtoVarint(out, 3, uint64(f.Service))
	out = appendProtoVarint(out, 4, uint64(f.Method))
	for _, h := range f.Headers {
		out = appendProtoBytes(out, 5, h.marshal())
	}
	if f.PayloadEncoding != "" {
		out = appendProtoBytes(out, 6, []byte(f.PayloadEncoding))
	}
	if f.PayloadType != "" {
		out = appendProtoBytes(out, 7, []byte(f.PayloadType))
	}
	if len(f.Payload) > 0 {
		out = appendProtoBytes(out, 8, f.Payload)
	}
	if f.LogIDNew != "" {
		out = appendProtoBytes(out, 9, []byte(f.LogIDNew))
	}
	return out
}

func consumeProtoField(b []byte, wireType uint64) (int, error) {
	switch wireType {
	case 0: // varint
		_, n := binary.Uvarint(b)
		if n <= 0 {
			return 0, errors.New("invalid varint")
		}
		return n, nil
	case 1: // 64-bit
		if len(b) < 8 {
			return 0, io.ErrUnexpectedEOF
		}
		return 8, nil
	case 2: // length-delimited
		l, n := binary.Uvarint(b)
		if n <= 0 || uint64(len(b)-n) < l {
			return 0, io.ErrUnexpectedEOF
		}
		return n + int(l), nil
	case 5: // 32-bit
		if len(b) < 4 {
			return 0, io.ErrUnexpectedEOF
		}
		return 4, nil
	default:
		return 0, fmt.Errorf("unsupported protobuf wire type %d", wireType)
	}
}

func unmarshalPbbp2Header(b []byte) (pbbp2Header, error) {
	var h pbbp2Header
	for len(b) > 0 {
		tag, n := binary.Uvarint(b)
		if n <= 0 {
			return h, errors.New("invalid header tag")
		}
		b = b[n:]
		fieldNum := tag >> 3
		wireType := tag & 7
		if wireType == 2 && (fieldNum == 1 || fieldNum == 2) {
			l, m := binary.Uvarint(b)
			if m <= 0 || uint64(len(b)-m) < l {
				return h, io.ErrUnexpectedEOF
			}
			val := string(b[m : m+int(l)])
			b = b[m+int(l):]
			if fieldNum == 1 {
				h.Key = val
			} else {
				h.Value = val
			}
			continue
		}
		skip, err := consumeProtoField(b, wireType)
		if err != nil {
			return h, err
		}
		b = b[skip:]
	}
	return h, nil
}

func unmarshalPbbp2Frame(b []byte) (pbbp2Frame, error) {
	var f pbbp2Frame
	for len(b) > 0 {
		tag, n := binary.Uvarint(b)
		if n <= 0 {
			return f, errors.New("invalid frame tag")
		}
		b = b[n:]
		fieldNum := tag >> 3
		wireType := tag & 7
		switch {
		case wireType == 0 && (fieldNum >= 1 && fieldNum <= 4):
			v, m := binary.Uvarint(b)
			if m <= 0 {
				return f, errors.New("invalid frame varint")
			}
			b = b[m:]
			switch fieldNum {
			case 1:
				f.SeqID = v
			case 2:
				f.LogID = v
			case 3:
				f.Service = int32(v)
			case 4:
				f.Method = int32(v)
			}
		case wireType == 2 && (fieldNum >= 5 && fieldNum <= 9):
			l, m := binary.Uvarint(b)
			if m <= 0 || uint64(len(b)-m) < l {
				return f, io.ErrUnexpectedEOF
			}
			chunk := b[m : m+int(l)]
			b = b[m+int(l):]
			switch fieldNum {
			case 5:
				hdr, err := unmarshalPbbp2Header(chunk)
				if err != nil {
					return f, err
				}
				f.Headers = append(f.Headers, hdr)
			case 6:
				f.PayloadEncoding = string(chunk)
			case 7:
				f.PayloadType = string(chunk)
			case 8:
				cp := make([]byte, len(chunk))
				copy(cp, chunk)
				f.Payload = cp
			case 9:
				f.LogIDNew = string(chunk)
			}
		default:
			skip, err := consumeProtoField(b, wireType)
			if err != nil {
				return f, err
			}
			b = b[skip:]
		}
	}
	return f, nil
}

// ---------------------------------------------------------------- Feishu / Lark Long-Connection Adapter

type feishuClientConfig struct {
	ReconnectCount    int `json:"ReconnectCount,omitempty"`
	ReconnectInterval int `json:"ReconnectInterval,omitempty"`
	ReconnectNonce    int `json:"ReconnectNonce,omitempty"`
	PingInterval      int `json:"PingInterval,omitempty"`
}

type feishuChunkEntry struct {
	parts   [][]byte
	expires time.Time
}

type feishuBotAdapter struct {
	bm        *botManager
	baseURL   string
	appID     string
	appSecret string
	client    *http.Client
	dialer    *websocket.Dialer

	tokMu  sync.Mutex
	tokVal string
	tokExp time.Time

	chunkMu sync.Mutex
	chunks  map[string]*feishuChunkEntry
}

func newFeishuBotAdapter(bm *botManager, domain, appID, appSecret, overrideBaseURL, proxyURL string) *feishuBotAdapter {
	base := strings.TrimRight(strings.TrimSpace(overrideBaseURL), "/")
	if base == "" {
		if domain == "lark" {
			base = larkGlobalBaseURL
		} else {
			base = feishuCNBaseURL
		}
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	dialer := *websocket.DefaultDialer
	dialer.HandshakeTimeout = 15 * time.Second
	if norm := sift.NormalizeGoProxyURL(proxyURL); norm != "" {
		if pu, err := url.Parse(norm); err == nil {
			tr.Proxy = http.ProxyURL(pu)
			dialer.Proxy = http.ProxyURL(pu)
		}
	}
	return &feishuBotAdapter{
		bm:        bm,
		baseURL:   base,
		appID:     strings.TrimSpace(appID),
		appSecret: strings.TrimSpace(appSecret),
		client:    &http.Client{Transport: tr, Timeout: 25 * time.Second},
		dialer:    &dialer,
		chunks:    map[string]*feishuChunkEntry{},
	}
}

func (f *feishuBotAdapter) Platform() string   { return "feishu" }
func (f *feishuBotAdapter) MaxFileSize() int64 { return feishuMaxFileBytes }

func (f *feishuBotAdapter) getTenantToken(ctx context.Context) (string, error) {
	f.tokMu.Lock()
	if f.tokVal != "" && time.Now().Add(5*time.Minute).Before(f.tokExp) {
		tok := f.tokVal
		f.tokMu.Unlock()
		return tok, nil
	}
	f.tokMu.Unlock()

	body, _ := json.Marshal(map[string]string{
		"app_id":     f.appID,
		"app_secret": f.appSecret,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, f.baseURL+"/open-apis/auth/v3/tenant_access_token/internal", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	resp, err := f.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}
	var res struct {
		Code              int    `json:"code"`
		Msg               string `json:"msg"`
		TenantAccessToken string `json:"tenant_access_token"`
		Expire            int    `json:"expire"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return "", fmt.Errorf("飞书鉴权响应异常（HTTP %d）", resp.StatusCode)
	}
	if res.Code != 0 || res.TenantAccessToken == "" {
		return "", fmt.Errorf("飞书鉴权失败 (%d)：%s", res.Code, firstNonEmptyStr(res.Msg, "请检查 App ID / App Secret"))
	}
	ttl := time.Duration(res.Expire) * time.Second
	if ttl <= 0 {
		ttl = 2 * time.Hour
	}
	f.tokMu.Lock()
	f.tokVal = res.TenantAccessToken
	f.tokExp = time.Now().Add(ttl)
	f.tokMu.Unlock()
	return res.TenantAccessToken, nil
}

func (f *feishuBotAdapter) verifyCredentials(ctx context.Context) (string, error) {
	tok, err := f.getTenantToken(ctx)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, f.baseURL+"/open-apis/bot/v3/info", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err := f.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var info struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
		Bot  struct {
			AppName string `json:"app_name"`
		} `json:"bot"`
	}
	if err := json.Unmarshal(raw, &info); err == nil && info.Code == 0 && info.Bot.AppName != "" {
		return info.Bot.AppName, nil
	}
	// Token succeeded even if bot/v3/info scope isn't granted yet; fallback to appID label.
	return f.appID, nil
}

func (f *feishuBotAdapter) fetchWSEndpoint(ctx context.Context) (wsURL string, conf feishuClientConfig, fatal bool, err error) {
	body, _ := json.Marshal(map[string]string{
		"AppID":     f.appID,
		"AppSecret": f.appSecret,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, f.baseURL+"/callback/ws/endpoint", bytes.NewReader(body))
	if err != nil {
		return "", conf, false, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("locale", "zh")
	resp, err := f.client.Do(req)
	if err != nil {
		return "", conf, false, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", conf, false, err
	}
	var out struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
		Data *struct {
			URL          string              `json:"URL"`
			ClientConfig *feishuClientConfig `json:"ClientConfig"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return "", conf, false, fmt.Errorf("飞书长连接协商失败（HTTP %d）", resp.StatusCode)
	}
	if out.Code != 0 {
		msg := firstNonEmptyStr(out.Msg, fmt.Sprintf("错误码 %d", out.Code))
		// Auth/forbidden/exceed-limit errors should be surfaced clearly.
		isFatal := out.Code == 403 || out.Code == 514 || out.Code == 1000040350
		return "", conf, isFatal, fmt.Errorf("飞书长连接协商失败 (%d)：%s", out.Code, msg)
	}
	if out.Data == nil || out.Data.URL == "" {
		return "", conf, false, errors.New("飞书未返回长连接地址，请确认应用已开启机器人能力")
	}
	if out.Data.ClientConfig != nil {
		conf = *out.Data.ClientConfig
	}
	return out.Data.URL, conf, false, nil
}

func (f *feishuBotAdapter) run(ctx context.Context) {
	botName, err := f.verifyCredentials(ctx)
	if err != nil {
		if ctx.Err() == nil {
			f.bm.setAdapterState("feishu", "error", false, "", "", err.Error())
		}
		return
	}

	backoff := 3 * time.Second
	for {
		if ctx.Err() != nil {
			return
		}
		wsURL, conf, fatal, err := f.fetchWSEndpoint(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			f.bm.setAdapterState("feishu", "error", false, botName, "", err.Error())
			if fatal {
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(backoff):
				if backoff < 60*time.Second {
					backoff *= 2
				}
			}
			continue
		}

		err = f.serveOneConnection(ctx, wsURL, conf, botName)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			f.bm.setAdapterState("feishu", "error", false, botName, "", "长连接已断开，正在自动重连："+err.Error())
		}
		waitDur := backoff
		if conf.ReconnectInterval > 0 {
			waitDur = time.Duration(conf.ReconnectInterval) * time.Second
			if waitDur > 60*time.Second {
				waitDur = 60 * time.Second
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(waitDur):
			if backoff < 30*time.Second {
				backoff *= 2
			}
		}
	}
}

func (f *feishuBotAdapter) serveOneConnection(ctx context.Context, wsURL string, initConf feishuClientConfig, botName string) error {
	parsedURL, err := url.Parse(wsURL)
	if err != nil {
		return err
	}
	var serviceID int32
	if sid, serr := strconv.ParseInt(parsedURL.Query().Get("service_id"), 10, 32); serr == nil {
		serviceID = int32(sid)
	}

	conn, resp, err := f.dialer.DialContext(ctx, wsURL, nil)
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		return err
	}

	var writeMu sync.Mutex
	var cfgMu sync.Mutex
	pingInterval := 120 * time.Second
	if initConf.PingInterval > 0 {
		pingInterval = time.Duration(initConf.PingInterval) * time.Second
	}
	getPingInterval := func() time.Duration {
		cfgMu.Lock()
		defer cfgMu.Unlock()
		return pingInterval
	}
	setPingInterval := func(sec int) {
		if sec <= 0 {
			return
		}
		cfgMu.Lock()
		pingInterval = time.Duration(sec) * time.Second
		cfgMu.Unlock()
	}

	writeBinary := func(data []byte) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
		return conn.WriteMessage(websocket.BinaryMessage, data)
	}

	connCtx, cancelConn := context.WithCancel(ctx)
	defer cancelConn()
	defer conn.Close()

	// Close socket promptly on context cancellation so ReadMessage unblocks immediately.
	go func() {
		<-connCtx.Done()
		_ = conn.Close()
	}()

	f.bm.setAdapterState("feishu", "connected", true, botName, "", "")

	// Periodic pbbp2 Ping loop
	go func() {
		for {
			ping := &pbbp2Frame{
				Service: serviceID,
				Method:  pbbp2FrameControl,
				Headers: []pbbp2Header{{Key: "type", Value: "ping"}},
			}
			if err := writeBinary(ping.marshal()); err != nil {
				cancelConn()
				return
			}
			select {
			case <-connCtx.Done():
				return
			case <-time.After(getPingInterval()):
			}
		}
	}()

	for {
		_ = conn.SetReadDeadline(time.Now().Add(2*getPingInterval() + 10*time.Second))
		msgType, raw, err := conn.ReadMessage()
		if err != nil {
			return err
		}
		if msgType != websocket.BinaryMessage {
			continue
		}
		frame, err := unmarshalPbbp2Frame(raw)
		if err != nil {
			continue
		}
		switch frame.Method {
		case pbbp2FrameControl:
			if frame.headerString("type") == "pong" && len(frame.Payload) > 0 {
				var conf feishuClientConfig
				if json.Unmarshal(frame.Payload, &conf) == nil && conf.PingInterval > 0 {
					setPingInterval(conf.PingInterval)
				}
			}
		case pbbp2FrameData:
			go f.handleDataFrame(connCtx, frame, writeBinary)
		}
	}
}

func (f *feishuBotAdapter) combineChunks(msgID string, sum, seq int, payload []byte) []byte {
	if sum <= 1 || seq < 0 || seq >= sum || msgID == "" {
		return payload
	}
	now := time.Now()
	f.chunkMu.Lock()
	defer f.chunkMu.Unlock()
	for k, v := range f.chunks {
		if now.After(v.expires) {
			delete(f.chunks, k)
		}
	}
	entry := f.chunks[msgID]
	if entry == nil || len(entry.parts) != sum {
		entry = &feishuChunkEntry{parts: make([][]byte, sum), expires: now.Add(10 * time.Second)}
		f.chunks[msgID] = entry
	}
	entry.parts[seq] = payload
	entry.expires = now.Add(10 * time.Second)
	total := 0
	for _, p := range entry.parts {
		if len(p) == 0 {
			return nil
		}
		total += len(p)
	}
	out := make([]byte, 0, total)
	for _, p := range entry.parts {
		out = append(out, p...)
	}
	delete(f.chunks, msgID)
	return out
}

func (f *feishuBotAdapter) handleDataFrame(ctx context.Context, frame pbbp2Frame, writeBinary func([]byte) error) {
	started := time.Now()
	msgType := frame.headerString("type")
	msgID := frame.headerString("message_id")
	sum := frame.headerInt("sum")
	seq := frame.headerInt("seq")

	payload := frame.Payload
	if sum > 1 {
		payload = f.combineChunks(msgID, sum, seq, payload)
		if payload == nil {
			return
		}
	}

	var respData []byte
	if msgType == "event" || msgType == "card" {
		respData = f.dispatchEventJSON(ctx, payload)
	}

	// Send immediate ACK frame back to Feishu within 3s SLA
	ack := struct {
		Code    int               `json:"code"`
		Headers map[string]string `json:"headers,omitempty"`
		Data    []byte            `json:"data,omitempty"`
	}{
		Code: http.StatusOK,
		Data: respData,
	}
	ackBytes, err := json.Marshal(ack)
	if err != nil {
		return
	}
	frame.addHeader("biz_rt", strconv.FormatInt(time.Since(started).Milliseconds(), 10))
	frame.Payload = ackBytes
	if err := writeBinary(frame.marshal()); err != nil {
		log.Printf("[bot:feishu] write ack failed: %v", err)
	}
}

func (f *feishuBotAdapter) dispatchEventJSON(ctx context.Context, payload []byte) []byte {
	var env struct {
		Schema string `json:"schema"`
		Header struct {
			EventID   string `json:"event_id"`
			EventType string `json:"event_type"`
		} `json:"header"`
		Event json.RawMessage `json:"event"`
	}
	if err := json.Unmarshal(payload, &env); err != nil {
		return nil
	}

	switch env.Header.EventType {
	case "im.message.receive_v1":
		var ev struct {
			Sender struct {
				SenderType string `json:"sender_type"`
				SenderID   struct {
					OpenID string `json:"open_id"`
					UserID string `json:"user_id"`
				} `json:"sender_id"`
			} `json:"sender"`
			Message struct {
				MessageID   string `json:"message_id"`
				ChatID      string `json:"chat_id"`
				MessageType string `json:"message_type"`
				Content     string `json:"content"`
			} `json:"message"`
		}
		if err := json.Unmarshal(env.Event, &ev); err != nil {
			return nil
		}
		if ev.Sender.SenderType == "app" {
			return nil
		}
		text := extractFeishuMessageText(ev.Message.MessageType, ev.Message.Content)
		if text == "" {
			return nil
		}
		senderID := firstNonEmptyStr(ev.Sender.SenderID.OpenID, ev.Sender.SenderID.UserID)
		dedupKey := firstNonEmptyStr(env.Header.EventID, ev.Message.MessageID)
		go f.bm.handleIncomingMessage(ctx, f, senderID, ev.Message.ChatID, dedupKey, text)
		return nil

	case "card.action.trigger":
		var ev struct {
			Operator struct {
				OpenID string `json:"open_id"`
				UserID string `json:"user_id"`
			} `json:"operator"`
			Action struct {
				Value map[string]any `json:"value"`
			} `json:"action"`
			Context struct {
				OpenMessageID string `json:"open_message_id"`
				OpenChatID    string `json:"open_chat_id"`
			} `json:"context"`
		}
		if err := json.Unmarshal(env.Event, &ev); err != nil {
			return nil
		}
		actionData, _ := ev.Action.Value["sift_action"].(string)
		if actionData == "" {
			return nil
		}
		senderID := firstNonEmptyStr(ev.Operator.OpenID, ev.Operator.UserID)
		replyMsg, handled := f.bm.handleActionCallback(ctx, f, senderID, ev.Context.OpenChatID, ev.Context.OpenMessageID, actionData)
		if !handled {
			out, _ := json.Marshal(map[string]any{
				"toast": map[string]any{"type": "warning", "content": firstNonEmptyStr(replyMsg.Body, "当前账号无权限")},
			})
			return out
		}
		out, _ := json.Marshal(map[string]any{
			"toast": map[string]any{"type": "info", "content": replyMsg.Title},
			"card": map[string]any{
				"type": "raw",
				"data": buildFeishuCardObject(replyMsg),
			},
		})
		return out
	}
	return nil
}

func extractFeishuMessageText(msgType, content string) string {
	switch msgType {
	case "text":
		var body struct {
			Text string `json:"text"`
		}
		if json.Unmarshal([]byte(content), &body) == nil {
			return strings.TrimSpace(reFeishuAtMention.ReplaceAllString(body.Text, ""))
		}
	case "post":
		// Rich-text post: extract all text segments and href links recursively.
		var raw any
		if json.Unmarshal([]byte(content), &raw) == nil {
			var parts []string
			var walk func(v any)
			walk = func(v any) {
				switch node := v.(type) {
				case map[string]any:
					if href, ok := node["href"].(string); ok && strings.TrimSpace(href) != "" {
						parts = append(parts, strings.TrimSpace(href))
					}
					if txt, ok := node["text"].(string); ok && strings.TrimSpace(txt) != "" {
						parts = append(parts, strings.TrimSpace(txt))
					}
					for k, child := range node {
						if k != "href" && k != "text" {
							walk(child)
						}
					}
				case []any:
					for _, child := range node {
						walk(child)
					}
				}
			}
			walk(raw)
			return strings.TrimSpace(reFeishuAtMention.ReplaceAllString(strings.Join(parts, " "), ""))
		}
	}
	return ""
}

func buildFeishuCardObject(msg botMessage) map[string]any {
	tpl := "blue"
	switch msg.Tone {
	case "success":
		tpl = "green"
	case "error":
		tpl = "red"
	case "progress":
		tpl = "wathet"
	}
	elements := []any{
		map[string]any{
			"tag": "div",
			"text": map[string]any{
				"tag":     "lark_md",
				"content": firstNonEmptyStr(msg.Body, " "),
			},
		},
	}
	if len(msg.Buttons) > 0 {
		actions := make([]any, 0, len(msg.Buttons))
		for _, btn := range msg.Buttons {
			btnType := "default"
			if strings.HasPrefix(btn.Data, "dl:") && len(actions) == 0 {
				btnType = "primary"
			}
			actions = append(actions, map[string]any{
				"tag":  "button",
				"type": btnType,
				"text": map[string]any{
					"tag":     "plain_text",
					"content": btn.Label,
				},
				"value": map[string]any{
					"sift_action": btn.Data,
				},
			})
		}
		elements = append(elements, map[string]any{
			"tag":     "action",
			"actions": actions,
		})
	}
	return map[string]any{
		"config": map[string]any{
			"wide_screen_mode": true,
		},
		"header": map[string]any{
			"template": tpl,
			"title": map[string]any{
				"tag":     "plain_text",
				"content": firstNonEmptyStr(msg.Title, "Sift · 析流"),
			},
		},
		"elements": elements,
	}
}

func (f *feishuBotAdapter) SendMessage(ctx context.Context, chatID string, msg botMessage) (string, error) {
	tok, err := f.getTenantToken(ctx)
	if err != nil {
		return "", err
	}
	cardJSON, err := json.Marshal(buildFeishuCardObject(msg))
	if err != nil {
		return "", err
	}
	body, _ := json.Marshal(map[string]string{
		"receive_id": chatID,
		"msg_type":   "interactive",
		"content":    string(cardJSON),
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, f.baseURL+"/open-apis/im/v1/messages?receive_id_type=chat_id", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	resp, err := f.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var out struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
		Data struct {
			MessageID string `json:"message_id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return "", err
	}
	if out.Code != 0 {
		return "", fmt.Errorf("飞书发消息失败 (%d)：%s", out.Code, out.Msg)
	}
	return out.Data.MessageID, nil
}

func (f *feishuBotAdapter) UpdateMessage(ctx context.Context, _ string, msgID string, msg botMessage) error {
	if msgID == "" {
		return errors.New("missing message_id")
	}
	tok, err := f.getTenantToken(ctx)
	if err != nil {
		return err
	}
	cardJSON, err := json.Marshal(buildFeishuCardObject(msg))
	if err != nil {
		return err
	}
	body, _ := json.Marshal(map[string]string{
		"content": string(cardJSON),
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPatch, f.baseURL+"/open-apis/im/v1/messages/"+url.PathEscape(msgID), bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	resp, err := f.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var out struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return err
	}
	if out.Code != 0 {
		return fmt.Errorf("飞书更新卡片失败 (%d)：%s", out.Code, out.Msg)
	}
	return nil
}

func (f *feishuBotAdapter) SendFile(ctx context.Context, chatID, filePath, _ string) error {
	tok, err := f.getTenantToken(ctx)
	if err != nil {
		return err
	}
	file, err := os.Open(filePath)
	if err != nil {
		return err
	}
	defer file.Close()
	st, err := file.Stat()
	if err != nil {
		return err
	}
	if st.Size() > feishuMaxFileBytes {
		return errors.New("文件超过飞书上传上限（30 MB）")
	}

	pr, pw := io.Pipe()
	mw := multipart.NewWriter(pw)
	go func() {
		defer pw.Close()
		_ = mw.WriteField("file_type", "stream")
		_ = mw.WriteField("file_name", filepath.Base(filePath))
		part, perr := mw.CreateFormFile("file", filepath.Base(filePath))
		if perr != nil {
			_ = pw.CloseWithError(perr)
			return
		}
		if _, cerr := io.Copy(part, file); cerr != nil {
			_ = pw.CloseWithError(cerr)
			return
		}
		_ = mw.Close()
	}()

	upReq, err := http.NewRequestWithContext(ctx, http.MethodPost, f.baseURL+"/open-apis/im/v1/files", pr)
	if err != nil {
		return err
	}
	upReq.Header.Set("Authorization", "Bearer "+tok)
	upReq.Header.Set("Content-Type", mw.FormDataContentType())
	uploadCli := &http.Client{Transport: f.client.Transport, Timeout: 2 * time.Minute}
	upResp, err := uploadCli.Do(upReq)
	if err != nil {
		return err
	}
	defer upResp.Body.Close()
	upRaw, _ := io.ReadAll(io.LimitReader(upResp.Body, 1<<20))
	var upOut struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
		Data struct {
			FileKey string `json:"file_key"`
		} `json:"data"`
	}
	if err := json.Unmarshal(upRaw, &upOut); err != nil || upOut.Code != 0 || upOut.Data.FileKey == "" {
		return fmt.Errorf("飞书上传文件失败 (%d)：%s", upOut.Code, upOut.Msg)
	}

	contentJSON, _ := json.Marshal(map[string]string{"file_key": upOut.Data.FileKey})
	msgBody, _ := json.Marshal(map[string]string{
		"receive_id": chatID,
		"msg_type":   "file",
		"content":    string(contentJSON),
	})
	msgReq, err := http.NewRequestWithContext(ctx, http.MethodPost, f.baseURL+"/open-apis/im/v1/messages?receive_id_type=chat_id", bytes.NewReader(msgBody))
	if err != nil {
		return err
	}
	msgReq.Header.Set("Authorization", "Bearer "+tok)
	msgReq.Header.Set("Content-Type", "application/json; charset=utf-8")
	msgResp, err := f.client.Do(msgReq)
	if err != nil {
		return err
	}
	defer msgResp.Body.Close()
	msgRaw, _ := io.ReadAll(io.LimitReader(msgResp.Body, 1<<20))
	var msgOut struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
	}
	if err := json.Unmarshal(msgRaw, &msgOut); err != nil || msgOut.Code != 0 {
		return fmt.Errorf("飞书发送文件消息失败 (%d)：%s", msgOut.Code, msgOut.Msg)
	}
	return nil
}
