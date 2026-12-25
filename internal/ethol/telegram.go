package ethol

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

type TelegramNotifier struct {
	failedNotifications atomic.Uint64
	client              *http.Client
	pollClient          *http.Client
	baseURL             string
	token               string
	chatID              string
	chatIDInt           int64
	commandThreadID     int64
	notifThreadID       int64
	rateLimiter         *chatRateLimiter
	unauthMu            sync.Mutex
	lastUnauthLog       time.Time
	activeMu            sync.Mutex
	activeMsgID         int64
	extraMsgIDs         []int64
	deleteWg            sync.WaitGroup
	markupMu            sync.RWMutex
	replyMarkup         any
	authMu              sync.RWMutex
	allowedUsers        map[int64]struct{}
	groupDenyAll        bool
	offsetPath          string
}

func NewTelegramNotifier(client *http.Client, baseURL, token, chatID string) *TelegramNotifier {
	if baseURL == "" {
		baseURL = "https://api.telegram.org"
	}
	pollClient := &http.Client{
		Timeout: 45 * time.Second,
	}
	if client != nil {
		pollClient.Transport = client.Transport
	}
	cid, _ := strconv.ParseInt(strings.TrimSpace(chatID), 10, 64)
	return &TelegramNotifier{
		client:       client,
		pollClient:   pollClient,
		baseURL:      strings.TrimRight(baseURL, "/"),
		token:        token,
		chatID:       chatID,
		chatIDInt:    cid,
		rateLimiter:  newChatRateLimiter(3, 1.0),
		allowedUsers: make(map[int64]struct{}),
	}
}

func (tn *TelegramNotifier) SetAllowedUsers(ids []int64) {
	tn.authMu.Lock()
	defer tn.authMu.Unlock()
	tn.allowedUsers = make(map[int64]struct{}, len(ids))
	for _, id := range ids {
		tn.allowedUsers[id] = struct{}{}
	}
	tn.groupDenyAll = tn.chatIDInt < 0 && len(tn.allowedUsers) == 0
}

func (tn *TelegramNotifier) SetUpdateOffsetPath(path string) { tn.offsetPath = path }

func (tn *TelegramNotifier) authorizedUser(id int64) bool {
	tn.authMu.RLock()
	defer tn.authMu.RUnlock()
	if tn.groupDenyAll {
		return false
	}
	if len(tn.allowedUsers) == 0 {
		return true
	}
	_, ok := tn.allowedUsers[id]
	return ok
}

func (tn *TelegramNotifier) SetThreadIDs(commandThreadID, notifThreadID int64) {
	tn.commandThreadID = commandThreadID
	tn.notifThreadID = notifThreadID
}

type InlineButton struct {
	Text string `json:"text"`
	Data string `json:"callback_data"`
}

type tgInlineKeyboardMarkup struct {
	InlineKeyboard [][]InlineButton `json:"inline_keyboard"`
}

type tgSendMessagePayload struct {
	ChatID          string `json:"chat_id"`
	MessageThreadID int64  `json:"message_thread_id,omitempty"`
	Text            string `json:"text"`
	ParseMode       string `json:"parse_mode"`
	ReplyMarkup     any    `json:"reply_markup,omitempty"`
}

func (tn *TelegramNotifier) SetInlineKeyboard(buttons [][]InlineButton) {
	tn.markupMu.Lock()
	defer tn.markupMu.Unlock()
	if len(buttons) == 0 {
		tn.replyMarkup = nil
		return
	}
	tn.replyMarkup = &tgInlineKeyboardMarkup{
		InlineKeyboard: buttons,
	}
}

const maxTelegramMessageLen = 4000

func (tn *TelegramNotifier) sanitizeError(err error) error {
	if err == nil || tn.token == "" {
		return err
	}
	return errors.New(strings.ReplaceAll(err.Error(), tn.token, "[REDACTED]"))
}

// ponytail: splits plain lines by newline boundary. upgrade path: html entity aware tree splitting if rich markup spans lines.
func splitMessage(text string, maxLen int) []string {
	if len(text) <= maxLen {
		return []string{text}
	}

	chunks := make([]string, 0, len(text)/maxLen+1)
	var current strings.Builder
	current.Grow(maxLen)

	rem := text
	for len(rem) > 0 {
		var line string
		if idx := strings.IndexByte(rem, '\n'); idx >= 0 {
			line = rem[:idx]
			rem = rem[idx+1:]
		} else {
			line = rem
			rem = ""
		}

		needed := len(line)
		if current.Len() > 0 {
			needed++ // for '\n'
		}

		if current.Len() > 0 && current.Len()+needed > maxLen {
			chunks = append(chunks, current.String())
			current.Reset()
			current.Grow(maxLen)
		}

		for len(line) > maxLen {
			if current.Len() > 0 {
				chunks = append(chunks, current.String())
				current.Reset()
				current.Grow(maxLen)
			}
			head, tail := splitAtSafeBoundary(line, maxLen)
			chunks = append(chunks, head)
			line = tail
		}

		if current.Len() > 0 {
			current.WriteByte('\n')
		}
		current.WriteString(line)
	}

	if current.Len() > 0 {
		chunks = append(chunks, current.String())
	}
	return chunks
}

// splitAtSafeBoundary cuts s at or before maxLen without splitting an HTML tag,
// an HTML entity, or a UTF-8 rune. Both returned parts stay valid for Telegram.
func splitAtSafeBoundary(s string, maxLen int) (string, string) {
	cut := maxLen
	if cut >= len(s) {
		return s, ""
	}
	if lt := strings.LastIndexByte(s[:cut], '<'); lt >= 0 {
		if gt := strings.LastIndexByte(s[:cut], '>'); gt < lt {
			cut = lt
		}
	}
	if amp := strings.LastIndexByte(s[:cut], '&'); amp >= 0 {
		if semi := strings.LastIndexByte(s[:cut], ';'); semi < amp {
			cut = amp
		}
	}
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	if cut <= 0 {
		cut = maxLen
	}
	return s[:cut], s[cut:]
}

func (tn *TelegramNotifier) SendMessage(ctx context.Context, text string) error {
	_, err := tn.SendMessageIDs(ctx, text)
	if err != nil {
		tn.failedNotifications.Add(1)
	}
	return err
}

func (tn *TelegramNotifier) SendMessageToThread(ctx context.Context, text string, threadID int64) error {
	_, err := tn.SendMessageIDsToThread(ctx, text, threadID)
	return err
}

func (tn *TelegramNotifier) SendMessageIDs(ctx context.Context, text string) ([]int64, error) {
	return tn.SendMessageIDsWithMarkupToThread(ctx, text, nil, tn.notifThreadID)
}

func (tn *TelegramNotifier) SendMessageIDsToThread(ctx context.Context, text string, threadID int64) ([]int64, error) {
	return tn.SendMessageIDsWithMarkupToThread(ctx, text, nil, threadID)
}

func (tn *TelegramNotifier) SendMessageIDsWithMarkupToThread(ctx context.Context, text string, markup any, threadID int64) ([]int64, error) {
	if tn.token == "" || tn.chatID == "" {
		slog.Debug("Telegram notification skipped: token or chat_id empty")
		return nil, nil
	}

	chunks := splitMessage(text, maxTelegramMessageLen)
	var msgIDs []int64
	for i, chunk := range chunks {
		if i > 0 {
			timer := time.NewTimer(100 * time.Millisecond)
			select {
			case <-ctx.Done():
				timer.Stop()
				return msgIDs, ctx.Err()
			case <-timer.C:
			}
		}
		var msgMarkup any
		if i == len(chunks)-1 {
			msgMarkup = markup
		}
		msgID, err := tn.sendSingleMessage(ctx, chunk, msgMarkup, threadID)
		if err != nil {
			return msgIDs, err
		}
		if msgID > 0 {
			msgIDs = append(msgIDs, msgID)
		}
	}
	return msgIDs, nil
}

type tgErrorParameters struct {
	RetryAfter int `json:"retry_after"`
}

type tgErrorBody struct {
	Ok          bool              `json:"ok"`
	Description string            `json:"description"`
	Parameters  tgErrorParameters `json:"parameters"`
}

type tgSendResponse struct {
	Ok     bool `json:"ok"`
	Result *struct {
		MessageID int64 `json:"message_id"`
	} `json:"result"`
}

func extractRetryAfter(body []byte) int {
	var eb tgErrorBody
	if err := json.Unmarshal(body, &eb); err == nil && eb.Parameters.RetryAfter > 0 {
		return eb.Parameters.RetryAfter
	}
	return 0
}

func (tn *TelegramNotifier) sendSingleMessage(ctx context.Context, text string, markup any, threadID int64) (int64, error) {
	payload := tgSendMessagePayload{
		ChatID:          tn.chatID,
		MessageThreadID: threadID,
		Text:            text,
		ParseMode:       "HTML",
		ReplyMarkup:     markup,
	}

	data, err := json.Marshal(payload)
	if err != nil {
		return 0, fmt.Errorf("marshal telegram payload: %w", err)
	}

	endpoint := fmt.Sprintf("%s/bot%s/sendMessage", tn.baseURL, tn.token)

	client := tn.client
	if client == nil {
		client = http.DefaultClient
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(data))
	if err != nil {
		return 0, tn.sanitizeError(fmt.Errorf("create telegram req: %w", err))
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := telegramRequest(client, req)
	if err != nil {
		return 0, tn.sanitizeError(fmt.Errorf("send telegram request: %w", err))
	}

	respBody, readErr := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	resp.Body.Close()
	if readErr != nil {
		return 0, tn.sanitizeError(readErr)
	}
	if resp.StatusCode == http.StatusOK {
		var sr tgSendResponse
		if err := json.Unmarshal(respBody, &sr); err != nil {
			return 0, tn.sanitizeError(fmt.Errorf("decode sendMessage response: %w", err))
		}
		if !sr.Ok {
			return 0, errors.New("telegram rejected message")
		}
		if sr.Result != nil {
			return sr.Result.MessageID, nil
		}
		return 0, nil
	}

	errText := strings.TrimSpace(string(respBody))
	if errText != "" {
		return 0, tn.sanitizeError(fmt.Errorf("telegram api error: HTTP %d: %s", resp.StatusCode, errText))
	}
	return 0, fmt.Errorf("telegram api error: HTTP %d", resp.StatusCode)
}

type tgEditMessagePayload struct {
	ChatID      string `json:"chat_id"`
	MessageID   int64  `json:"message_id"`
	Text        string `json:"text"`
	ParseMode   string `json:"parse_mode"`
	ReplyMarkup any    `json:"reply_markup,omitempty"`
}

func (tn *TelegramNotifier) EditMessageText(ctx context.Context, messageID int64, text string, markup any) error {
	if tn.token == "" || tn.chatID == "" || messageID <= 0 {
		return nil
	}

	payload := tgEditMessagePayload{
		ChatID:      tn.chatID,
		MessageID:   messageID,
		Text:        text,
		ParseMode:   "HTML",
		ReplyMarkup: markup,
	}

	data, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("marshal editMessageText payload: %w", err)
	}

	endpoint := fmt.Sprintf("%s/bot%s/editMessageText", tn.baseURL, tn.token)

	client := tn.client
	if client == nil {
		client = http.DefaultClient
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(data))
	if err != nil {
		return tn.sanitizeError(fmt.Errorf("create editMessageText req: %w", err))
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := telegramRequest(client, req)
	if err != nil {
		return tn.sanitizeError(fmt.Errorf("send editMessageText request: %w", err))
	}

	respBody, readErr := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	resp.Body.Close()
	if readErr != nil {
		return tn.sanitizeError(readErr)
	}

	if resp.StatusCode == http.StatusOK {
		var result tgErrorBody
		if json.Unmarshal(respBody, &result) != nil || !result.Ok {
			return errors.New("telegram rejected edit")
		}
		return nil
	}

	errText := strings.TrimSpace(string(respBody))
	if strings.Contains(errText, "message is not modified") {
		return nil
	}

	if errText != "" {
		return tn.sanitizeError(fmt.Errorf("telegram editMessageText api error: HTTP %d: %s", resp.StatusCode, errText))
	}
	return fmt.Errorf("telegram editMessageText api error: HTTP %d", resp.StatusCode)
}

// Retry a throttled request or gateway failure once, without replaying earlier chunks.
func telegramRequest(client *http.Client, req *http.Request) (*http.Response, error) {
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	throttled := resp.StatusCode == http.StatusTooManyRequests
	if !throttled && resp.StatusCode != http.StatusBadGateway && resp.StatusCode != http.StatusServiceUnavailable && resp.StatusCode != http.StatusGatewayTimeout {
		return resp, err
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4096))
	_ = resp.Body.Close()
	if err != nil {
		return nil, err
	}
	seconds := 1
	if throttled {
		seconds = max(seconds, extractRetryAfter(body))
	}
	if seconds > 60 {
		return nil, errors.New("telegram retry exceeds one minute")
	}
	select {
	case <-req.Context().Done():
		return nil, req.Context().Err()
	case <-time.After(time.Duration(seconds) * time.Second):
	}
	retry := req.Clone(req.Context())
	if req.Body != nil {
		if req.GetBody == nil {
			return nil, errors.New("cannot replay throttled request")
		}
		retry.Body, err = req.GetBody()
		if err != nil {
			return nil, err
		}
	}
	return client.Do(retry)
}
