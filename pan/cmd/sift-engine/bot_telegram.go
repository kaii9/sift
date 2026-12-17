package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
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
	"time"

	"pandl/internal/sift"
)

const (
	telegramDefaultAPIBase = "https://api.telegram.org"
	telegramMaxFileBytes   = 45 << 20 // Telegram Bot API upload limit is 50 MB; leave headroom
)

var (
	reInlineBold = regexp.MustCompile(`\*\*([^\*\n]+)\*\*`)
	reInlineCode = regexp.MustCompile("`([^`\n]+)`")
)

type telegramBotAdapter struct {
	bm       *botManager
	token    string
	apiBase  string
	proxyURL string
	client   *http.Client
	pollCli  *http.Client
}

func newTelegramBotAdapter(bm *botManager, token, apiBase, proxyURL string) *telegramBotAdapter {
	base := strings.TrimRight(strings.TrimSpace(apiBase), "/")
	if base == "" {
		base = telegramDefaultAPIBase
	}
	makeClient := func(timeout time.Duration) *http.Client {
		tr := http.DefaultTransport.(*http.Transport).Clone()
		if norm := sift.NormalizeGoProxyURL(proxyURL); norm != "" {
			if pu, err := url.Parse(norm); err == nil {
				tr.Proxy = http.ProxyURL(pu)
			}
		}
		return &http.Client{Transport: tr, Timeout: timeout}
	}
	return &telegramBotAdapter{
		bm:       bm,
		token:    strings.TrimSpace(token),
		apiBase:  base,
		proxyURL: proxyURL,
		client:   makeClient(30 * time.Second),
		pollCli:  makeClient(40 * time.Second),
	}
}

func (t *telegramBotAdapter) Platform() string   { return "telegram" }
func (t *telegramBotAdapter) MaxFileSize() int64 { return telegramMaxFileBytes }

type tgUser struct {
	ID        int64  `json:"id"`
	IsBot     bool   `json:"is_bot"`
	FirstName string `json:"first_name"`
	Username  string `json:"username"`
}

type tgChat struct {
	ID   int64  `json:"id"`
	Type string `json:"type"`
}

type tgMessage struct {
	MessageID int64   `json:"message_id"`
	From      *tgUser `json:"from"`
	Chat      tgChat  `json:"chat"`
	Text      string  `json:"text"`
	Caption   string  `json:"caption"`
}

type tgCallbackQuery struct {
	ID      string     `json:"id"`
	From    *tgUser    `json:"from"`
	Message *tgMessage `json:"message"`
	Data    string     `json:"data"`
}

type tgUpdate struct {
	UpdateID      int64            `json:"update_id"`
	Message       *tgMessage       `json:"message"`
	CallbackQuery *tgCallbackQuery `json:"callback_query"`
}

type tgAPIResponse struct {
	OK          bool            `json:"ok"`
	Result      json.RawMessage `json:"result"`
	ErrorCode   int             `json:"error_code"`
	Description string          `json:"description"`
}

func (t *telegramBotAdapter) apiCall(ctx context.Context, cli *http.Client, method string, payload any) (json.RawMessage, error) {
	if cli == nil {
		cli = t.client
	}
	var body io.Reader
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(b)
	}
	endpoint := fmt.Sprintf("%s/bot%s/%s", t.apiBase, t.token, method)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, body)
	if err != nil {
		return nil, err
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := cli.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	var out tgAPIResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("Telegram 响应解析失败（HTTP %d）", resp.StatusCode)
	}
	if !out.OK {
		desc := strings.TrimSpace(out.Description)
		if desc == "" {
			desc = fmt.Sprintf("HTTP %d", resp.StatusCode)
		}
		return nil, fmt.Errorf("Telegram API 错误 (%d)：%s", out.ErrorCode, desc)
	}
	return out.Result, nil
}

func (t *telegramBotAdapter) verifyToken(ctx context.Context) (tgUser, error) {
	res, err := t.apiCall(ctx, t.client, "getMe", nil)
	if err != nil {
		return tgUser{}, err
	}
	var u tgUser
	if err := json.Unmarshal(res, &u); err != nil {
		return tgUser{}, err
	}
	return u, nil
}

func (t *telegramBotAdapter) run(ctx context.Context) {
	backoff := 2 * time.Second
	var botName, botUser string

	// Step 1: verify token via getMe with retry on transient network error
	for {
		if ctx.Err() != nil {
			return
		}
		u, err := t.verifyToken(ctx)
		if err == nil {
			botName = u.FirstName
			botUser = u.Username
			t.bm.setAdapterState("telegram", "connected", true, botName, botUser, "")
			break
		}
		if ctx.Err() != nil {
			return
		}
		t.bm.setAdapterState("telegram", "error", false, "", "", err.Error())
		if strings.Contains(err.Error(), "(401)") || strings.Contains(strings.ToLower(err.Error()), "unauthorized") {
			// Invalid token: stop retrying until user updates config
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
			if backoff < 30*time.Second {
				backoff *= 2
			}
		}
	}

	// Step 2: Long Polling loop
	var offset int64
	backoff = 2 * time.Second
	for {
		if ctx.Err() != nil {
			return
		}
		res, err := t.apiCall(ctx, t.pollCli, "getUpdates", map[string]any{
			"offset":          offset,
			"timeout":         25,
			"allowed_updates": []string{"message", "callback_query"},
		})
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			t.bm.setAdapterState("telegram", "error", false, botName, botUser, err.Error())
			select {
			case <-ctx.Done():
				return
			case <-time.After(backoff):
				if backoff < 30*time.Second {
					backoff *= 2
				}
			}
			continue
		}
		if backoff != 2*time.Second {
			backoff = 2 * time.Second
			t.bm.setAdapterState("telegram", "connected", true, botName, botUser, "")
		}

		var updates []tgUpdate
		if err := json.Unmarshal(res, &updates); err != nil {
			continue
		}
		for _, upd := range updates {
			if upd.UpdateID >= offset {
				offset = upd.UpdateID + 1
			}
			t.dispatchUpdate(ctx, upd)
		}
	}
}

func (t *telegramBotAdapter) dispatchUpdate(ctx context.Context, upd tgUpdate) {
	if upd.Message != nil {
		msg := upd.Message
		text := firstNonEmptyStr(msg.Text, msg.Caption)
		if text == "" {
			return
		}
		senderID := ""
		if msg.From != nil && msg.From.ID != 0 {
			senderID = strconv.FormatInt(msg.From.ID, 10)
		}
		chatID := strconv.FormatInt(msg.Chat.ID, 10)
		dedupKey := fmt.Sprintf("msg:%d:%d", msg.Chat.ID, msg.MessageID)
		go t.bm.handleIncomingMessage(ctx, t, senderID, chatID, dedupKey, text)
		return
	}
	if upd.CallbackQuery != nil {
		cb := upd.CallbackQuery
		go func() {
			senderID := ""
			if cb.From != nil && cb.From.ID != 0 {
				senderID = strconv.FormatInt(cb.From.ID, 10)
			}
			chatID := ""
			msgID := ""
			if cb.Message != nil {
				chatID = strconv.FormatInt(cb.Message.Chat.ID, 10)
				msgID = strconv.FormatInt(cb.Message.MessageID, 10)
			}
			replyMsg, handled := t.bm.handleActionCallback(ctx, t, senderID, chatID, msgID, cb.Data)
			ackText := ""
			if !handled && replyMsg.Title != "" {
				ackText = replyMsg.Title
			}
			_, _ = t.apiCall(ctx, t.client, "answerCallbackQuery", map[string]any{
				"callback_query_id": cb.ID,
				"text":              ackText,
			})
			if handled && chatID != "" && msgID != "" {
				_ = t.UpdateMessage(ctx, chatID, msgID, replyMsg)
			}
		}()
	}
}

func formatTelegramHTML(msg botMessage) string {
	var b strings.Builder
	if msg.Title != "" {
		b.WriteString("<b>")
		b.WriteString(html.EscapeString(msg.Title))
		b.WriteString("</b>")
		if msg.Body != "" {
			b.WriteString("\n\n")
		}
	}
	if msg.Body != "" {
		escaped := html.EscapeString(msg.Body)
		escaped = reInlineCode.ReplaceAllString(escaped, "<code>$1</code>")
		escaped = reInlineBold.ReplaceAllString(escaped, "<b>$1</b>")
		b.WriteString(escaped)
	}
	return b.String()
}

func buildTelegramKeyboard(buttons []botButton) map[string]any {
	if len(buttons) == 0 {
		return nil
	}
	rows := make([][]map[string]string, 0, len(buttons))
	for _, btn := range buttons {
		rows = append(rows, []map[string]string{
			{
				"text":          btn.Label,
				"callback_data": btn.Data,
			},
		})
	}
	return map[string]any{"inline_keyboard": rows}
}

func (t *telegramBotAdapter) SendMessage(ctx context.Context, chatID string, msg botMessage) (string, error) {
	payload := map[string]any{
		"chat_id":                  chatID,
		"text":                     formatTelegramHTML(msg),
		"parse_mode":               "HTML",
		"disable_web_page_preview": true,
	}
	if kb := buildTelegramKeyboard(msg.Buttons); kb != nil {
		payload["reply_markup"] = kb
	}
	res, err := t.apiCall(ctx, t.client, "sendMessage", payload)
	if err != nil {
		return "", err
	}
	var sent struct {
		MessageID int64 `json:"message_id"`
	}
	_ = json.Unmarshal(res, &sent)
	if sent.MessageID == 0 {
		return "", nil
	}
	return strconv.FormatInt(sent.MessageID, 10), nil
}

func (t *telegramBotAdapter) UpdateMessage(ctx context.Context, chatID, msgID string, msg botMessage) error {
	mid, err := strconv.ParseInt(msgID, 10, 64)
	if err != nil {
		return err
	}
	payload := map[string]any{
		"chat_id":                  chatID,
		"message_id":               mid,
		"text":                     formatTelegramHTML(msg),
		"parse_mode":               "HTML",
		"disable_web_page_preview": true,
	}
	if kb := buildTelegramKeyboard(msg.Buttons); kb != nil {
		payload["reply_markup"] = kb
	}
	_, err = t.apiCall(ctx, t.client, "editMessageText", payload)
	if err != nil && strings.Contains(strings.ToLower(err.Error()), "message is not modified") {
		return nil
	}
	return err
}

func (t *telegramBotAdapter) SendFile(ctx context.Context, chatID, filePath, caption string) error {
	f, err := os.Open(filePath)
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	if st.Size() > telegramMaxFileBytes {
		return errors.New("文件超过 Telegram Bot 上传上限")
	}

	ext := strings.ToLower(filepath.Ext(filePath))
	method := "sendDocument"
	field := "document"
	switch ext {
	case ".mp4", ".mov", ".m4v":
		method = "sendVideo"
		field = "video"
	case ".mp3", ".m4a", ".flac", ".ogg":
		method = "sendAudio"
		field = "audio"
	case ".jpg", ".jpeg", ".png", ".webp":
		method = "sendPhoto"
		field = "photo"
	}

	pr, pw := io.Pipe()
	mw := multipart.NewWriter(pw)
	go func() {
		defer pw.Close()
		_ = mw.WriteField("chat_id", chatID)
		if caption != "" {
			_ = mw.WriteField("caption", caption)
		}
		part, perr := mw.CreateFormFile(field, filepath.Base(filePath))
		if perr != nil {
			_ = pw.CloseWithError(perr)
			return
		}
		if _, cerr := io.Copy(part, f); cerr != nil {
			_ = pw.CloseWithError(cerr)
			return
		}
		_ = mw.Close()
	}()

	endpoint := fmt.Sprintf("%s/bot%s/%s", t.apiBase, t.token, method)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, pr)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	uploadCli := &http.Client{Transport: t.client.Transport, Timeout: 2 * time.Minute}
	resp, err := uploadCli.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var out tgAPIResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		return fmt.Errorf("上传文件响应异常（HTTP %d）", resp.StatusCode)
	}
	if !out.OK {
		log.Printf("[bot:telegram] %s failed: %s", method, out.Description)
		return errors.New(out.Description)
	}
	return nil
}
