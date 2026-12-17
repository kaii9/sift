package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

type fakeMessenger struct {
	platform string
	mu       sync.Mutex
	sent     []botMessage
	updated  []botMessage
}

func (f *fakeMessenger) Platform() string   { return f.platform }
func (f *fakeMessenger) MaxFileSize() int64 { return 20 << 20 }
func (f *fakeMessenger) SendMessage(_ context.Context, _ string, msg botMessage) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, msg)
	return "m1", nil
}
func (f *fakeMessenger) UpdateMessage(_ context.Context, _, _ string, msg botMessage) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.updated = append(f.updated, msg)
	return nil
}
func (f *fakeMessenger) SendFile(_ context.Context, _, _, _ string) error { return nil }

func TestBotPbbp2ProtobufRoundtripAndChunkReassembly(t *testing.T) {
	orig := &pbbp2Frame{
		SeqID:   42,
		LogID:   9876543210,
		Service: 7,
		Method:  pbbp2FrameData,
		Headers: []pbbp2Header{
			{Key: "type", Value: "event"},
			{Key: "message_id", Value: "msg_123"},
			{Key: "sum", Value: "1"},
			{Key: "seq", Value: "0"},
		},
		PayloadEncoding: "utf-8",
		PayloadType:     "application/json",
		Payload:         []byte(`{"hello":"feishu"}`),
		LogIDNew:        "log-new-1",
	}
	wire := orig.marshal()
	dec, err := unmarshalPbbp2Frame(wire)
	if err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}
	if dec.SeqID != orig.SeqID || dec.LogID != orig.LogID || dec.Service != orig.Service || dec.Method != orig.Method {
		t.Fatalf("scalar mismatch: got %+v want %+v", dec, orig)
	}
	if dec.headerString("type") != "event" || dec.headerString("message_id") != "msg_123" || dec.headerInt("sum") != 1 {
		t.Fatalf("header mismatch: %+v", dec.Headers)
	}
	if string(dec.Payload) != string(orig.Payload) || dec.LogIDNew != orig.LogIDNew {
		t.Fatalf("payload mismatch: %q vs %q", dec.Payload, orig.Payload)
	}

	// Required zero fields in Ping frame must still encode tags 1..4 cleanly
	ping := &pbbp2Frame{Service: 0, Method: pbbp2FrameControl, Headers: []pbbp2Header{{Key: "type", Value: "ping"}}}
	pdec, err := unmarshalPbbp2Frame(ping.marshal())
	if err != nil || pdec.Method != pbbp2FrameControl || pdec.headerString("type") != "ping" {
		t.Fatalf("ping roundtrip failed: err=%v dec=%+v", err, pdec)
	}

	// Chunk reassembly out-of-order
	fa := newFeishuBotAdapter(nil, "feishu", "id", "sec", "http://127.0.0.1", "")
	if got := fa.combineChunks("c1", 3, 2, []byte("CCC")); got != nil {
		t.Fatalf("expected nil before all chunks arrive, got %q", got)
	}
	if got := fa.combineChunks("c1", 3, 0, []byte("AAA")); got != nil {
		t.Fatalf("expected nil before chunk 1 arrives, got %q", got)
	}
	if got := fa.combineChunks("c1", 3, 1, []byte("BBB")); string(got) != "AAABBBCCC" {
		t.Fatalf("expected AAABBBCCC, got %q", got)
	}
}

func TestBotConfigEncryptionAndWhitelistFailClosed(t *testing.T) {
	srv, hub, _, _ := newTestRemoteEnv(t, "bot-test-token-0123456789")
	bm := newBotManager(srv, hub)
	t.Cleanup(bm.Stop)

	secretTG := "123456789:AAH_super_secret_telegram_token_xyz"
	secretFS := "super_secret_feishu_app_secret_987654"
	st, err := bm.Configure(map[string]any{
		"qualityPreset":        "1080p",
		"telegramToken":        secretTG,
		"telegramEnabled":      false,
		"feishuAppId":          "cli_a1b2c3",
		"feishuAppSecret":      secretFS,
		"feishuEnabled":        false,
		"feishuDomain":         "feishu",
		"telegramAutoDownload": true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !st.Telegram.HasSecret || !st.Feishu.HasSecret || st.QualityPreset != "1080p" {
		t.Fatalf("unexpected bot status: %+v", st)
	}
	// Secrets must NEVER be written in plaintext to disk
	rawDisk, err := os.ReadFile(bm.configPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(rawDisk), secretTG) || strings.Contains(string(rawDisk), secretFS) {
		t.Fatal("bot secrets leaked in plaintext on disk!")
	}

	// Reload from encrypted store and confirm secret preserved when updating other fields
	bm2 := newBotManager(srv, hub)
	t.Cleanup(bm2.Stop)
	st2, err := bm2.Configure(map[string]any{"telegramAllowedUsers": ""})
	if err != nil || !st2.Telegram.HasSecret || !st2.Feishu.HasSecret {
		t.Fatalf("secret lost across reload/partial update: err=%v st=%+v", err, st2)
	}

	// Empty whitelist must fail-closed (refuse download, guide user to bind ID, and record lastSeenUserId)
	fm := &fakeMessenger{platform: "feishu"}
	bm2.handleIncomingMessage(context.Background(), fm, "ou_owner_001", "oc_chat_1", "ev1", "https://www.bilibili.com/video/BV1xx411c7mD")
	if len(fm.sent) != 1 || !strings.Contains(fm.sent[0].Body, "ou_owner_001") {
		t.Fatalf("expected bind-whitelist reply containing sender ID, got %+v", fm.sent)
	}
	if got := bm2.Status().Feishu.LastSeenUserID; got != "ou_owner_001" {
		t.Fatalf("expected lastSeenUserId=ou_owner_001, got %q", got)
	}

	// Bind whitelist -> unauthorized user silently ignored; authorized user gets /help and dedup works
	_, _ = bm2.Configure(map[string]any{"feishuAllowedUsers": "ou_owner_001"})
	fm.sent = nil
	bm2.handleIncomingMessage(context.Background(), fm, "ou_intruder", "oc_chat_2", "ev2", "/help")
	if len(fm.sent) != 0 {
		t.Fatalf("unauthorized user should receive no reply, got %+v", fm.sent)
	}
	bm2.handleIncomingMessage(context.Background(), fm, "ou_owner_001", "oc_chat_1", "ev3", "/help")
	bm2.handleIncomingMessage(context.Background(), fm, "ou_owner_001", "oc_chat_1", "ev3", "/help") // duplicate event ID
	if len(fm.sent) != 1 || !strings.Contains(fm.sent[0].Title, "Sift") {
		t.Fatalf("expected exactly 1 /help reply after dedup, got %+v", fm.sent)
	}

	// Rich-text Feishu post extraction & @mention stripping
	if txt := extractFeishuMessageText("text", `{"text":"@_user_1 https://example.com/v1"}`); txt != "https://example.com/v1" {
		t.Fatalf("unexpected cleaned Feishu text: %q", txt)
	}
	postJSON := `{"title":"Share","content":[[{"tag":"text","text":"look "},{"tag":"a","text":"video","href":"https://youtu.be/abc123"}]]}`
	if txt := extractFeishuMessageText("post", postJSON); !strings.Contains(txt, "https://youtu.be/abc123") {
		t.Fatalf("expected href extracted from Feishu post, got %q", txt)
	}
}

func TestBotTelegramLongPollingAndCallbackEndToEnd(t *testing.T) {
	srv, hub, _, _ := newTestRemoteEnv(t, "bot-tg-token-0123456789")
	bm := newBotManager(srv, hub)
	t.Cleanup(bm.Stop)
	_, _ = bm.Configure(map[string]any{"telegramAllowedUsers": "778899"})

	var mu sync.Mutex
	sentTexts := []string{}
	editedTexts := []string{}
	answeredCB := false
	pollCount := 0

	tgServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/getMe"):
			writeJSON(w, http.StatusOK, map[string]any{
				"ok":     true,
				"result": map[string]any{"id": 1001, "is_bot": true, "first_name": "SiftBot", "username": "sift_test_bot"},
			})
		case strings.HasSuffix(r.URL.Path, "/getUpdates"):
			mu.Lock()
			pollCount++
			n := pollCount
			mu.Unlock()
			if n == 1 {
				writeJSON(w, http.StatusOK, map[string]any{
					"ok": true,
					"result": []any{
						map[string]any{
							"update_id": 10,
							"message": map[string]any{
								"message_id": 55,
								"from":       map[string]any{"id": 778899, "first_name": "Owner"},
								"chat":       map[string]any{"id": 778899, "type": "private"},
								"text":       "/whoami",
							},
						},
						map[string]any{
							"update_id": 11,
							"callback_query": map[string]any{
								"id":   "cb-1",
								"from": map[string]any{"id": 778899},
								"message": map[string]any{
									"message_id": 56,
									"chat":       map[string]any{"id": 778899, "type": "private"},
								},
								"data": "cancel:vid123",
							},
						},
					},
				})
				return
			}
			// Subsequent poll waits briefly for context cancel
			select {
			case <-r.Context().Done():
			case <-time.After(200 * time.Millisecond):
				writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": []any{}})
			}
		case strings.HasSuffix(r.URL.Path, "/sendMessage"):
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			sentTexts = append(sentTexts, strField(body, "text"))
			mu.Unlock()
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": map[string]any{"message_id": 99}})
		case strings.HasSuffix(r.URL.Path, "/editMessageText"):
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			editedTexts = append(editedTexts, strField(body, "text"))
			mu.Unlock()
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": map[string]any{"message_id": 56}})
		case strings.HasSuffix(r.URL.Path, "/answerCallbackQuery"):
			mu.Lock()
			answeredCB = true
			mu.Unlock()
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": true})
		default:
			http.NotFound(w, r)
		}
	}))
	defer tgServer.Close()

	adapter := newTelegramBotAdapter(bm, "fake-tg-token", tgServer.URL, "")
	ctx, cancel := context.WithCancel(context.Background())
	bm.mu.Lock()
	bm.tg.cancel = cancel
	bm.mu.Unlock()
	done := make(chan struct{})
	go func() {
		defer close(done)
		adapter.run(ctx)
	}()

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		ok := len(sentTexts) >= 1 && len(editedTexts) >= 1 && answeredCB
		mu.Unlock()
		if ok {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	cancel()
	<-done

	mu.Lock()
	defer mu.Unlock()
	if len(sentTexts) == 0 || !strings.Contains(sentTexts[0], "778899") {
		t.Fatalf("expected /whoami reply with 778899, got %v", sentTexts)
	}
	if !answeredCB || len(editedTexts) == 0 || !strings.Contains(editedTexts[0], "已取消") {
		t.Fatalf("expected callback_query ack + cancel edit, got ack=%v edits=%v", answeredCB, editedTexts)
	}
}

func TestBotFeishuWebSocketLongConnectionEndToEnd(t *testing.T) {
	srv, hub, _, _ := newTestRemoteEnv(t, "bot-fs-token-0123456789")
	bm := newBotManager(srv, hub)
	t.Cleanup(bm.Stop)
	_, _ = bm.Configure(map[string]any{"feishuAllowedUsers": "ou_kai_888"})

	var mu sync.Mutex
	gotPing := false
	gotEventAck := false
	gotCardAck := false
	sentCards := []string{}
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}

	var fsServer *httptest.Server
	fsServer = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/open-apis/auth/v3/tenant_access_token/internal":
			writeJSON(w, http.StatusOK, map[string]any{"code": 0, "tenant_access_token": "t-demo-token", "expire": 7200})
		case "/open-apis/bot/v3/info":
			writeJSON(w, http.StatusOK, map[string]any{"code": 0, "bot": map[string]any{"app_name": "Sift飞书助手"}})
		case "/callback/ws/endpoint":
			wsURL := "ws" + strings.TrimPrefix(fsServer.URL, "http") + "/ws?service_id=42&device_id=dev1"
			writeJSON(w, http.StatusOK, map[string]any{
				"code": 0,
				"data": map[string]any{
					"URL":          wsURL,
					"ClientConfig": map[string]any{"PingInterval": 60, "ReconnectInterval": 5},
				},
			})
		case "/open-apis/im/v1/messages":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			sentCards = append(sentCards, strField(body, "content"))
			mu.Unlock()
			writeJSON(w, http.StatusOK, map[string]any{"code": 0, "data": map[string]any{"message_id": "om_card_1"}})
		case "/ws":
			conn, err := upgrader.Upgrade(w, r, nil)
			if err != nil {
				return
			}
			defer conn.Close()

			// 1. Expect Ping frame from client
			_, raw, err := conn.ReadMessage()
			if err != nil {
				return
			}
			pf, err := unmarshalPbbp2Frame(raw)
			if err == nil && pf.Method == pbbp2FrameControl && pf.headerString("type") == "ping" && pf.Service == 42 {
				mu.Lock()
				gotPing = true
				mu.Unlock()
				pong := &pbbp2Frame{
					Service: 42,
					Method:  pbbp2FrameControl,
					Headers: []pbbp2Header{{Key: "type", Value: "pong"}},
					Payload: []byte(`{"PingInterval":90}`),
				}
				_ = conn.WriteMessage(websocket.BinaryMessage, pong.marshal())
			}

			// 2. Push im.message.receive_v1 event frame (/help)
			evPayload, _ := json.Marshal(map[string]any{
				"schema": "2.0",
				"header": map[string]any{"event_id": "ev_fs_1", "event_type": "im.message.receive_v1"},
				"event": map[string]any{
					"sender":  map[string]any{"sender_type": "user", "sender_id": map[string]any{"open_id": "ou_kai_888"}},
					"message": map[string]any{"message_id": "om_in_1", "chat_id": "oc_1", "message_type": "text", "content": `{"text":"/help"}`},
				},
			})
			evFrame := &pbbp2Frame{
				SeqID:   1,
				LogID:   100,
				Service: 42,
				Method:  pbbp2FrameData,
				Headers: []pbbp2Header{{Key: "type", Value: "event"}, {Key: "message_id", Value: "m1"}, {Key: "sum", Value: "1"}, {Key: "seq", Value: "0"}},
				Payload: evPayload,
			}
			_ = conn.WriteMessage(websocket.BinaryMessage, evFrame.marshal())

			_, ackRaw, err := conn.ReadMessage()
			if err == nil {
				af, uerr := unmarshalPbbp2Frame(ackRaw)
				if uerr == nil && af.SeqID == 1 && strings.Contains(string(af.Payload), `"code":200`) && af.headerString("biz_rt") != "" {
					mu.Lock()
					gotEventAck = true
					mu.Unlock()
				}
			}

			// 3. Push card.action.trigger frame (cancel button) and verify synchronous card response in ACK
			cardPayload, _ := json.Marshal(map[string]any{
				"schema": "2.0",
				"header": map[string]any{"event_id": "ev_card_1", "event_type": "card.action.trigger"},
				"event": map[string]any{
					"operator": map[string]any{"open_id": "ou_kai_888"},
					"action":   map[string]any{"value": map[string]any{"sift_action": "cancel:vid999"}},
					"context":  map[string]any{"open_message_id": "om_card_1", "open_chat_id": "oc_1"},
				},
			})
			cardFrame := &pbbp2Frame{
				SeqID:   2,
				LogID:   101,
				Service: 42,
				Method:  pbbp2FrameData,
				Headers: []pbbp2Header{{Key: "type", Value: "event"}, {Key: "message_id", Value: "m2"}, {Key: "sum", Value: "1"}, {Key: "seq", Value: "0"}},
				Payload: cardPayload,
			}
			_ = conn.WriteMessage(websocket.BinaryMessage, cardFrame.marshal())

			_, cardAckRaw, err := conn.ReadMessage()
			if err == nil {
				cf, uerr := unmarshalPbbp2Frame(cardAckRaw)
				var ackObj struct {
					Code int    `json:"code"`
					Data []byte `json:"data"`
				}
				if uerr == nil && cf.SeqID == 2 && json.Unmarshal(cf.Payload, &ackObj) == nil &&
					ackObj.Code == 200 && strings.Contains(string(ackObj.Data), "已取消") {
					mu.Lock()
					gotCardAck = true
					mu.Unlock()
				}
			}
			time.Sleep(300 * time.Millisecond)
		default:
			http.NotFound(w, r)
		}
	}))
	defer fsServer.Close()

	adapter := newFeishuBotAdapter(bm, "feishu", "cli_test", "sec_test", fsServer.URL, "")
	ctx, cancel := context.WithCancel(context.Background())
	bm.mu.Lock()
	bm.fs.cancel = cancel
	bm.mu.Unlock()
	done := make(chan struct{})
	go func() {
		defer close(done)
		adapter.run(ctx)
	}()

	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		ok := gotPing && gotEventAck && gotCardAck && len(sentCards) >= 1
		mu.Unlock()
		if ok {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	cancel()
	<-done

	mu.Lock()
	defer mu.Unlock()
	if !gotPing || !gotEventAck || !gotCardAck {
		t.Fatalf("feishu WS flow incomplete: ping=%v eventAck=%v cardAck=%v", gotPing, gotEventAck, gotCardAck)
	}
	if len(sentCards) == 0 || !strings.Contains(sentCards[0], "Sift") {
		t.Fatalf("expected Interactive Card reply for /help, got %v", sentCards)
	}
}
