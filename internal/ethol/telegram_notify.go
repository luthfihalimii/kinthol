package ethol

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"strconv"
	"strings"
	"time"
)

func (tn *TelegramNotifier) NotifyPresenceSuccess(ctx context.Context, mkName, dosen, key, respMsg string) error {
	waktuStr := NowWIB().Format("02-01-2006 15:04:05 WIB")
	msg := fmt.Sprintf(
		"🎉 <b>PRESENSI BERHASIL DICATAT!</b>\n\n"+
			"📚 <b>Mata Kuliah:</b> %s\n"+
			"👨‍🏫 <b>Dosen:</b> %s\n"+
			"🔑 <b>Key:</b> <code>%s</code>\n"+
			"🕒 <b>Waktu:</b> %s\n"+
			"💬 <b>Respon:</b> %s",
		html.EscapeString(mkName),
		html.EscapeString(dosen),
		html.EscapeString(key),
		waktuStr,
		html.EscapeString(respMsg),
	)

	// Fire with a 10s context timeout
	c, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	if err := tn.SendMessage(c, msg); err != nil {
		slog.Error("Failed to send Telegram notification", "error", err)
		return err
	}
	return nil
}

func (tn *TelegramNotifier) NotifyServerError(ctx context.Context, err error) error {
	waktuStr := NowWIB().Format("02-01-2006 15:04:05 WIB")
	msg := fmt.Sprintf(
		"⚠️ <b>GANGGUAN SERVER ETHOL</b>\n\n"+
			"🕒 <b>Waktu:</b> %s\n"+
			"❌ <b>Kendala:</b> %s\n\n"+
			"<i>Bot menunda pengecekan dan akan mencoba kembali secara otomatis.</i>",
		waktuStr,
		html.EscapeString(errorText(err)),
	)

	c, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	if sendErr := tn.SendMessage(c, msg); sendErr != nil {
		slog.Error("Failed to send Telegram server error notification", "error", sendErr)
		return sendErr
	}
	return nil
}

func (tn *TelegramNotifier) NotifyServerRecovery(ctx context.Context) error {
	waktuStr := NowWIB().Format("02-01-2006 15:04:05 WIB")
	msg := fmt.Sprintf(
		"✅ <b>LAYANAN ETHOL PULIH</b>\n\n"+
			"🕒 <b>Waktu:</b> %s\n"+
			"ℹ️ Layanan ETHOL dan CAS SSO dapat diakses kembali secara normal.",
		waktuStr,
	)

	c, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	if sendErr := tn.SendMessage(c, msg); sendErr != nil {
		slog.Error("Failed to send Telegram recovery notification", "error", sendErr)
		return sendErr
	}
	return nil
}

func (tn *TelegramNotifier) NotifyAuthFailure(ctx context.Context, err error) error {
	waktuStr := NowWIB().Format("02-01-2006 15:04:05 WIB")
	msg := fmt.Sprintf(
		"🚨 <b>GAGAL AUTENTIKASI</b>\n\n"+
			"🕒 <b>Waktu:</b> %s\n"+
			"❌ <b>Kendala:</b> %s\n\n"+
			"<i>Sesi kedaluwarsa atau kredensial tidak valid. Silakan periksa kredensial di .env atau lakukan /relogin.</i>",
		waktuStr,
		html.EscapeString(errorText(err)),
	)

	c, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	if sendErr := tn.SendMessage(c, msg); sendErr != nil {
		slog.Error("Failed to send Telegram auth failure notification", "error", sendErr)
		return sendErr
	}
	return nil
}

type StartupInfo struct {
	Version      string
	User         *UserInfo
	AutoPresence bool
	WorkerCount  int
	TotalRecords int
	TodayRecords int
	ScanInterval time.Duration
	InScanWindow bool
}

func (tn *TelegramNotifier) NotifyStartup(ctx context.Context, info StartupInfo) error {
	waktuStr := NowWIB().Format("02-01-2006 15:04:05 WIB")

	userStr := "Tidak diketahui"
	if info.User != nil {
		userStr = fmt.Sprintf("%s (%s)", html.EscapeString(info.User.Nama), html.EscapeString(info.User.NipNrp))
	}

	verStr := info.Version
	if verStr == "" {
		verStr = "dev"
	}

	var sb strings.Builder
	sb.WriteString("🚀 <b>ETHOLD BOT AKTIF</b>\n\n")
	sb.WriteString(fmt.Sprintf("👤 <b>Pengguna:</b> %s\n", userStr))
	sb.WriteString(fmt.Sprintf("🏷️ <b>Versi:</b> <code>%s</code>\n", html.EscapeString(verStr)))
	sb.WriteString(fmt.Sprintf("🕒 <b>Waktu Mulai:</b> %s\n", waktuStr))

	setupTag := "[Direct Chat]"
	if tn.commandThreadID != 0 || tn.notifThreadID != 0 {
		setupTag = "[Forum Topics]"
	}

	if info.AutoPresence {
		sb.WriteString(fmt.Sprintf("⚙️ <b>Mode:</b> Auto-Presence (%d workers) %s\n", info.WorkerCount, setupTag))
		if info.ScanInterval > 0 {
			scanMode := "Background Sweep"
			if info.InScanWindow {
				scanMode = "Active Session"
			}
			sb.WriteString(fmt.Sprintf("⚡ <b>Interval Scan:</b> %v (%s)\n", info.ScanInterval, scanMode))
		}
		sb.WriteString(fmt.Sprintf("💾 <b>Presensi Tersimpan:</b> %d entri (%d hari ini)\n", info.TotalRecords, info.TodayRecords))
	} else {
		sb.WriteString(fmt.Sprintf("⚙️ <b>Mode:</b> Akademik Saja (Presensi Manual) %s\n", setupTag))
	}

	sb.WriteString("\n<i>Bot siap menerima perintah dan memantau aktivitas ETHOL.</i>")

	c, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	if sendErr := tn.SendMessage(c, sb.String()); sendErr != nil {
		slog.Error("Failed to send Telegram startup notification", "error", sendErr)
		return sendErr
	}
	return nil
}

type tgDeleteMessagesPayload struct {
	ChatID     string  `json:"chat_id"`
	MessageIDs []int64 `json:"message_ids"`
}

func (tn *TelegramNotifier) DeleteMessages(ctx context.Context, messageIDs []int64) error {
	if tn.token == "" || tn.chatID == "" || len(messageIDs) == 0 {
		return nil
	}

	client := tn.client
	if client == nil {
		client = http.DefaultClient
	}

	endpoint := fmt.Sprintf("%s/bot%s/deleteMessages", tn.baseURL, tn.token)

	for len(messageIDs) > 0 {
		chunkSize := len(messageIDs)
		if chunkSize > 100 {
			chunkSize = 100
		}
		chunk := messageIDs[:chunkSize]
		messageIDs = messageIDs[chunkSize:]

		payload := tgDeleteMessagesPayload{
			ChatID:     tn.chatID,
			MessageIDs: chunk,
		}
		data, err := json.Marshal(payload)
		if err != nil {
			return fmt.Errorf("marshal deleteMessages payload: %w", err)
		}

		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(data))
		if err != nil {
			return tn.sanitizeError(fmt.Errorf("create deleteMessages req: %w", err))
		}
		req.Header.Set("Content-Type", "application/json")

		resp, err := telegramRequest(client, req)
		if err != nil {
			return tn.sanitizeError(fmt.Errorf("send deleteMessages request: %w", err))
		}
		respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		resp.Body.Close()

		if resp.StatusCode != http.StatusOK {
			errText := strings.TrimSpace(string(respBody))
			if errText != "" {
				return tn.sanitizeError(fmt.Errorf("telegram deleteMessages api error: HTTP %d: %s", resp.StatusCode, errText))
			}
			return fmt.Errorf("telegram deleteMessages api error: HTTP %d", resp.StatusCode)
		}
	}
	return nil
}

type tgSendChatActionPayload struct {
	ChatID          string `json:"chat_id"`
	Action          string `json:"action"`
	MessageThreadID int64  `json:"message_thread_id,omitempty"`
}

func (tn *TelegramNotifier) SendChatAction(ctx context.Context, action string, threadID int64) error {
	if tn.token == "" || tn.chatID == "" {
		return nil
	}
	if action == "" {
		action = "typing"
	}

	payload := tgSendChatActionPayload{
		ChatID:          tn.chatID,
		Action:          action,
		MessageThreadID: threadID,
	}

	data, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("marshal sendChatAction payload: %w", err)
	}

	endpoint := fmt.Sprintf("%s/bot%s/sendChatAction", tn.baseURL, tn.token)

	client := tn.client
	if client == nil {
		client = http.DefaultClient
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(data))
	if err != nil {
		return tn.sanitizeError(fmt.Errorf("create sendChatAction req: %w", err))
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := telegramRequest(client, req)
	if err != nil {
		return tn.sanitizeError(fmt.Errorf("send sendChatAction request: %w", err))
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		errText := strings.TrimSpace(string(respBody))
		if errText != "" {
			return tn.sanitizeError(fmt.Errorf("telegram sendChatAction api error: HTTP %d: %s", resp.StatusCode, errText))
		}
		return fmt.Errorf("telegram sendChatAction api error: HTTP %d", resp.StatusCode)
	}
	return nil
}

// SendDocument uploads content as a document via sendDocument (multipart).
func (tn *TelegramNotifier) SendDocument(ctx context.Context, filename string, content []byte, caption string, threadID int64) error {
	if tn.token == "" || tn.chatID == "" {
		return nil
	}

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("chat_id", tn.chatID)
	if threadID != 0 {
		_ = mw.WriteField("message_thread_id", strconv.FormatInt(threadID, 10))
	}
	if caption != "" {
		_ = mw.WriteField("caption", caption)
		_ = mw.WriteField("parse_mode", "HTML")
	}
	part, err := mw.CreateFormFile("document", filename)
	if err != nil {
		return fmt.Errorf("create document part: %w", err)
	}
	if _, err := part.Write(content); err != nil {
		return fmt.Errorf("write document content: %w", err)
	}
	if err := mw.Close(); err != nil {
		return fmt.Errorf("close multipart writer: %w", err)
	}

	endpoint := fmt.Sprintf("%s/bot%s/sendDocument", tn.baseURL, tn.token)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, &buf)
	if err != nil {
		return tn.sanitizeError(fmt.Errorf("create sendDocument req: %w", err))
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())

	client := tn.client
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := telegramRequest(client, req)
	if err != nil {
		return tn.sanitizeError(fmt.Errorf("send document request: %w", err))
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		errText := strings.TrimSpace(string(respBody))
		if errText != "" {
			return tn.sanitizeError(fmt.Errorf("telegram sendDocument api error: HTTP %d: %s", resp.StatusCode, errText))
		}
		return fmt.Errorf("telegram sendDocument api error: HTTP %d", resp.StatusCode)
	}
	return nil
}

var commandTextAliases = map[string]string{
	// Keyboard buttons & friendly text
	"tomorrow": "/tomorrow",
	"week":     "/week",
	"deadline": "/deadline",
	"calendar": "/calendar",
	"stats":    "/stats",
	"diagnose": "/diagnose",
	"settings": "/settings",

	"📅 jadwal":         "/jadwal",
	"jadwal":           "/jadwal",
	"schedule":         "/jadwal",
	"📝 tugas":          "/tugas",
	"tugas":            "/tugas",
	"tasks":            "/tugas",
	"task":             "/tugas",
	"👥 presensi kelas": "/presensi_kelas",
	"presensi kelas":   "/presensi_kelas",
	"presensi_kelas":   "/presensi_kelas",
	"roster":           "/presensi_kelas",
	"📊 rekap":          "/rekap",
	"rekap":            "/rekap",
	"rekapitulasi":     "/rekap",
	"⚡ scan presensi":  "/check",
	"scan presensi":    "/check",
	"scan":             "/check",
	"check":            "/check",
	"📌 hari ini":       "/today",
	"hari ini":         "/today",
	"today":            "/today",
	"📚 materi":         "/materi",
	"materi":           "/materi",
	"materials":        "/materi",
	"📢 pengumuman":     "/pengumuman",
	"pengumuman":       "/pengumuman",
	"announcements":    "/pengumuman",
	"announcement":     "/pengumuman",
	"ℹ️ status":        "/status",
	"status":           "/status",
	"❓ bantuan":        "/help",
	"bantuan":          "/help",
	"help":             "/help",
	"start":            "/start",
	// Secondary commands
	"🎓 ujian":       "/ujian",
	"ujian":         "/ujian",
	"exams":         "/ujian",
	"exam":          "/ujian",
	"📤 export":      "/export",
	"export":        "/export",
	"ekspor":        "/export",
	"csv":           "/export",
	"🔔 reminder":    "/reminder",
	"reminder":      "/reminder",
	"pengingat":     "/reminder",
	"📖 mata kuliah": "/courses",
	"mata kuliah":   "/courses",
	"matkul":        "/courses",
	"courses":       "/courses",
	"👤 profil":      "/whoami",
	"profil":        "/whoami",
	"profile":       "/whoami",
	"whoami":        "/whoami",
	"🔄 relogin":     "/relogin",
	"relogin":       "/relogin",
	"⏸️ pause":      "/pause",
	"pause":         "/pause",
	"jeda":          "/pause",
	"▶️ resume":     "/resume",
	"resume":        "/resume",
	"lanjut":        "/resume",
	"🛠️ debug":      "/debug",
	"debug":         "/debug",
	"🏓 ping":        "/ping",
	"ping":          "/ping",
}

type tgAnswerCallbackPayload struct {
	CallbackQueryID string `json:"callback_query_id"`
	Text            string `json:"text,omitempty"`
}

func (tn *TelegramNotifier) answerCallbackQuery(ctx context.Context, queryID, text string) error {
	if tn.token == "" || queryID == "" {
		return nil
	}
	endpoint := fmt.Sprintf("%s/bot%s/answerCallbackQuery", tn.baseURL, tn.token)
	payload := tgAnswerCallbackPayload{
		CallbackQueryID: queryID,
		Text:            text,
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return tn.sanitizeError(err)
	}
	req.Header.Set("Content-Type", "application/json")
	hc := tn.client
	if hc == nil {
		hc = http.DefaultClient
	}
	resp, err := telegramRequest(hc, req)
	if err != nil {
		return tn.sanitizeError(err)
	}
	defer resp.Body.Close()
	var result tgErrorBody
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 64*1024)).Decode(&result) != nil || !result.Ok {
		return fmt.Errorf("callback acknowledgement failed: HTTP %d", resp.StatusCode)
	}
	return nil
}
