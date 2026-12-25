package ethol

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

func (tn *TelegramNotifier) loadUpdateOffset() int64 {
	if tn.offsetPath == "" {
		return 0
	}
	data, err := os.ReadFile(tn.offsetPath)
	if err != nil {
		if !os.IsNotExist(err) {
			slog.Warn("Cannot read Telegram offset", "error", err)
		}
		return 0
	}
	offset, err := strconv.ParseInt(strings.TrimSpace(string(data)), 10, 64)
	if err != nil || offset < 0 {
		slog.Warn("Invalid Telegram offset")
		return 0
	}
	return offset
}

func (tn *TelegramNotifier) saveUpdateOffset(offset int64) error {
	if tn.offsetPath == "" {
		return nil
	}
	return writeFileAtomic(tn.offsetPath, []byte(strconv.FormatInt(offset, 10)+"\n"))
}

func (tn *TelegramNotifier) fetchUpdates(ctx context.Context, offset int64) ([]tgUpdate, error) {
	if tn.token == "" || tn.chatID == "" {
		return nil, nil
	}

	endpoint := fmt.Sprintf("%s/bot%s/getUpdates?offset=%d&timeout=20", tn.baseURL, tn.token, offset)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, tn.sanitizeError(fmt.Errorf("create getUpdates req: %w", err))
	}

	resp, err := telegramRequest(tn.pollClient, req)
	if err != nil {
		return nil, tn.sanitizeError(fmt.Errorf("getUpdates request: %w", err))
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		errText := strings.TrimSpace(string(respBody))
		if errText != "" {
			return nil, tn.sanitizeError(fmt.Errorf("getUpdates http %d: %s", resp.StatusCode, errText))
		}
		return nil, fmt.Errorf("getUpdates http %d", resp.StatusCode)
	}

	var updatesResp tgUpdatesResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&updatesResp); err != nil {
		return nil, tn.sanitizeError(fmt.Errorf("decode getUpdates: %w", err))
	}
	if !updatesResp.Ok {
		return nil, fmt.Errorf("getUpdates rejected by Telegram")
	}
	return updatesResp.Result, nil
}

// processUpdate handles a single Telegram update: authorization, topic and rate
// filtering, command execution, and reply rendering.
func (tn *TelegramNotifier) processUpdate(ctx context.Context, u tgUpdate, handler func(ctx context.Context, cmd, args string) string) {
	var (
		rawChatID   int64
		rawThreadID int64
		rawText     string
		userMsgID   int64
		callbackID  string
	)

	var senderID int64
	if u.Message != nil {
		rawChatID = u.Message.Chat.ID
		rawThreadID = u.Message.MessageThreadID
		rawText = u.Message.Text
		userMsgID = u.Message.MessageID
		senderID = u.Message.From.ID
	} else if u.CallbackQuery != nil {
		if u.CallbackQuery.Message != nil {
			rawChatID = u.CallbackQuery.Message.Chat.ID
			rawThreadID = u.CallbackQuery.Message.MessageThreadID
		} else {
			rawChatID = u.CallbackQuery.From.ID
		}
		rawText = u.CallbackQuery.Data
		callbackID = u.CallbackQuery.ID
		senderID = u.CallbackQuery.From.ID
	} else {
		return
	}

	if !tn.authorizedUser(senderID) {
		return
	}
	if (tn.chatIDInt != 0 && rawChatID != tn.chatIDInt) || (tn.chatIDInt == 0 && strconv.FormatInt(rawChatID, 10) != tn.chatID) {
		now := time.Now()
		tn.unauthMu.Lock()
		shouldLog := tn.lastUnauthLog.IsZero() || now.Sub(tn.lastUnauthLog) >= 5*time.Second
		if shouldLog {
			tn.lastUnauthLog = now
		}
		tn.unauthMu.Unlock()
		if shouldLog {
			slog.Warn("Ignoring Telegram command from unauthorized chat", "chat_id", rawChatID)
		}
		devLog("Telegram message from unauthorized chat", "chat_id", rawChatID)
		return
	}

	cmd := parseCommand(rawText)
	cmdArgs := parseCommandArgs(rawText, cmd)
	if cmd == "" {
		if callbackID != "" {
			ackCtx, ackCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			tn.acknowledge(ackCtx, callbackID, "")
			ackCancel()
		}
		return
	}

	if tn.notifThreadID != 0 && rawThreadID == tn.notifThreadID {
		slog.Debug("Ignoring Telegram command in notification topic", "cmd", cmd, "thread_id", rawThreadID)
		devLog("Telegram command in notification topic", "cmd", cmd, "thread_id", rawThreadID)
		if callbackID != "" {
			ackCtx, ackCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			tn.acknowledge(ackCtx, callbackID, "⚠️ Perintah tidak dapat digunakan di topik notifikasi.")
			ackCancel()
		}
		return
	}

	if tn.commandThreadID != 0 && rawThreadID != tn.commandThreadID {
		slog.Debug("Ignoring Telegram command outside command topic", "cmd", cmd, "thread_id", rawThreadID, "expected", tn.commandThreadID)
		devLog("Telegram command outside command topic", "cmd", cmd, "thread_id", rawThreadID, "expected", tn.commandThreadID)
		if callbackID != "" {
			ackCtx, ackCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			tn.acknowledge(ackCtx, callbackID, "⚠️ Perintah hanya dapat digunakan di topik perintah.")
			ackCancel()
		}
		return
	}

	if tn.rateLimiter != nil {
		allowed, warnAllowed := tn.rateLimiter.Allow(time.Now(), 5*time.Second)
		if !allowed {
			slog.Warn("Telegram command rate limited", "cmd", cmd)
			devLog("Telegram command rate limited", "chat_id", rawChatID, "cmd", cmd)
			if callbackID != "" {
				ackCtx, ackCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
				if warnAllowed {
					tn.acknowledge(ackCtx, callbackID, "⏳ Terlalu banyak perintah. Harap tunggu.")
				} else {
					tn.acknowledge(ackCtx, callbackID, "")
				}
				ackCancel()
			} else if warnAllowed {
				if err := tn.SendMessageToThread(ctx, "⏳ <b>Terlalu banyak perintah.</b> Harap tunggu beberapa detik.", rawThreadID); err != nil {
					slog.Warn("Telegram rate warning failed", "error", err)
				}
			}
			if userMsgID > 0 {
				tn.deleteWg.Add(1)
				go func(mid int64) {
					defer tn.deleteWg.Done()
					delCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
					defer cancel()
					if err := tn.DeleteMessages(delCtx, []int64{mid}); err != nil {
						slog.Warn("Telegram cleanup failed", "error", err)
					}
				}(userMsgID)
			}
			return
		}
	}

	if callbackID != "" {
		ackCtx, ackCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		tn.acknowledge(ackCtx, callbackID, "")
		ackCancel()
	}

	if userMsgID > 0 {
		tn.deleteWg.Add(1)
		go func(mid int64) {
			defer tn.deleteWg.Done()
			delCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			defer cancel()
			if err := tn.DeleteMessages(delCtx, []int64{mid}); err != nil {
				slog.Warn("Failed to delete Telegram user command message", "msg_id", mid, "error", err)
				devLog("Failed to delete Telegram user command message", "error", err)
			}
		}(userMsgID)
	}

	tn.deleteWg.Add(1)
	go func(threadID int64) {
		defer tn.deleteWg.Done()
		actionCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if err := tn.SendChatAction(actionCtx, "typing", threadID); err != nil {
			slog.Debug("Telegram typing action failed", "error", err)
		}
	}(rawThreadID)

	cmdStart := time.Now()
	cmdCtx, cancel := context.WithTimeout(ctx, 45*time.Second)

	reply := handler(cmdCtx, cmd, cmdArgs)
	cancel()
	var sendErr error
	if reply != "" {
		tn.markupMu.RLock()
		markup := tn.replyMarkup
		tn.markupMu.RUnlock()
		if cmd == "/settings" {
			markup = &tgInlineKeyboardMarkup{InlineKeyboard: [][]InlineButton{
				{{Text: "Aktifkan", Data: "/settings on"}, {Text: "Jeda", Data: "/settings off"}},
				{{Text: "Kelas ✓", Data: "/settings class on"}, {Text: "Kelas ✕", Data: "/settings class off"}},
				{{Text: "Tugas ✓", Data: "/settings task on"}, {Text: "Tugas ✕", Data: "/settings task off"}},
				{{Text: "Bertingkat ✓", Data: "/settings stages on"}, {Text: "Bertingkat ✕", Data: "/settings stages off"}},
				{{Text: "Perubahan ✓", Data: "/settings updates on"}, {Text: "Perubahan ✕", Data: "/settings updates off"}},
				{{Text: "Harian ✓", Data: "/settings daily on"}, {Text: "Harian ✕", Data: "/settings daily off"}},
				{{Text: "Mingguan ✓", Data: "/settings digest on"}, {Text: "Mingguan ✕", Data: "/settings digest off"}},
				{{Text: "Kembali", Data: "/help"}},
			}}
		}

		var toDelete []int64

		targetEditID := int64(0)
		if u.CallbackQuery != nil && u.CallbackQuery.Message != nil {
			targetEditID = u.CallbackQuery.Message.MessageID
		} else {
			tn.activeMu.Lock()
			targetEditID = tn.activeMsgID
			tn.activeMu.Unlock()
		}

		tn.activeMu.Lock()
		if targetEditID > 0 {
			toDelete = append(toDelete, tn.extraMsgIDs...)
			tn.extraMsgIDs = nil
			if tn.activeMsgID > 0 && tn.activeMsgID != targetEditID {
				toDelete = append(toDelete, tn.activeMsgID)
			}
		} else {
			if tn.activeMsgID > 0 {
				toDelete = append(toDelete, tn.activeMsgID)
				tn.activeMsgID = 0
			}
			toDelete = append(toDelete, tn.extraMsgIDs...)
			tn.extraMsgIDs = nil
		}
		tn.activeMu.Unlock()

		chunks := splitMessage(reply, maxTelegramMessageLen)
		edited := false

		if targetEditID > 0 && len(chunks) > 0 {
			editErr := tn.EditMessageText(ctx, targetEditID, chunks[0], markup)
			if editErr == nil {
				edited = true
				tn.activeMu.Lock()
				tn.activeMsgID = targetEditID
				tn.activeMu.Unlock()

				if len(chunks) > 1 {
					for _, chunk := range chunks[1:] {
						mid, err := tn.sendSingleMessage(ctx, chunk, nil, rawThreadID)
						if err != nil {
							sendErr = err
							break
						}
						if mid > 0 {
							tn.activeMu.Lock()
							tn.extraMsgIDs = append(tn.extraMsgIDs, mid)
							tn.activeMu.Unlock()
						}
					}
				}
			} else {
				slog.Warn("Failed to edit Telegram message, falling back to send", "msg_id", targetEditID, "error", editErr)
				toDelete = append(toDelete, targetEditID)
			}
		}

		if !edited {
			var newIDs []int64
			newIDs, sendErr = tn.SendMessageIDsWithMarkupToThread(ctx, reply, markup, rawThreadID)
			if len(newIDs) > 0 {
				tn.activeMu.Lock()
				tn.activeMsgID = newIDs[0]
				if len(newIDs) > 1 {
					tn.extraMsgIDs = append(tn.extraMsgIDs, newIDs[1:]...)
				}
				tn.activeMu.Unlock()
			}
		}

		if sendErr != nil {
			tn.activeMu.Lock()
			for _, id := range toDelete {
				if id != tn.activeMsgID {
					tn.extraMsgIDs = append(tn.extraMsgIDs, id)
				}
			}
			tn.activeMu.Unlock()
			slog.Error("Incomplete Telegram reply", "error", sendErr)
			devLogTelegramCommand(rawChatID, cmd, time.Since(cmdStart), len(reply), sendErr)
			return
		}
		if len(toDelete) > 0 {
			tn.deleteWg.Add(1)
			go func(ids []int64) {
				defer tn.deleteWg.Done()
				delCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
				defer cancel()
				if err := tn.DeleteMessages(delCtx, ids); err != nil {
					slog.Warn("Failed to delete previous Telegram messages", "count", len(ids), "error", err)
					devLog("Failed to delete previous Telegram messages", "error", err)
				}
			}(toDelete)
		}
	}

	devLogTelegramCommand(rawChatID, cmd, time.Since(cmdStart), len(reply), nil)
}

func (tn *TelegramNotifier) StartCommandPoller(ctx context.Context, handler func(ctx context.Context, cmd, args string) string) {
	if tn.token == "" || tn.chatID == "" {
		return
	}
	slog.Info("Starting Telegram command poller")
	offset := tn.loadUpdateOffset()
	const initialDelay = 3 * time.Second
	delay := initialDelay

	// Telegram acknowledges earlier updates on the next getUpdates request.
	defer tn.deleteWg.Wait()
	for ctx.Err() == nil {
		updates, err := tn.fetchUpdates(ctx, offset)
		if err == nil {
			for _, u := range updates {
				if ctx.Err() != nil {
					return
				}
				if u.UpdateID < offset {
					continue
				}
				tn.processUpdate(ctx, u, handler)
				if ctx.Err() != nil {
					return
				}
				offset = u.UpdateID + 1
				if err = tn.saveUpdateOffset(offset); err != nil {
					slog.Warn("Failed to persist processed update", "error", err)
					break
				}
			}
		}
		if err != nil && ctx.Err() == nil {
			slog.Warn("Telegram poller error", "error", err)
			select {
			case <-ctx.Done():
				return
			case <-time.After(calculateJitter(delay, 0.20)):
			}
			delay = min(2*delay, time.Minute)
		} else {
			delay = initialDelay
		}
	}
}

func (tn *TelegramNotifier) acknowledge(ctx context.Context, id, text string) {
	if err := tn.answerCallbackQuery(ctx, id, text); err != nil {
		slog.Warn("Telegram callback acknowledgement failed", "error", err)
	}
}
