//go:build dev

package ethol

import (
	"log/slog"
	"net/url"
	"time"
)

const isDevBuild = true

// DefaultLogLevel returns slog.LevelDebug in dev builds.
func DefaultLogLevel(_ bool) slog.Level {
	return slog.LevelDebug
}

func devLog(msg string, args ...any) {
	//nolint:sloglint // dynamic message forwarding in dev logger
	slog.Debug(msg, args...)
}

func devLogHTTP(method, rawURL string, status int, dur time.Duration, err error) {
	rawURL = redactDevURL(rawURL)
	if err != nil {
		slog.Debug("dev: http request error", "method", method, "url", rawURL, "duration", dur, "failed", true)
		return
	}
	slog.Debug("dev: http request", "method", method, "url", rawURL, "status", status, "duration", dur)
}

func devLogTelegramCommand(chatID int64, cmd string, dur time.Duration, replyLen int, err error) {
	if err != nil {
		slog.Debug("dev: telegram command failed", "chat_id", chatID, "cmd", cmd, "duration", dur, "failed", true)
		return
	}
	slog.Debug("dev: telegram command handled", "chat_id", chatID, "cmd", cmd, "duration", dur, "reply_len", replyLen)
}

func redactDevURL(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil || u.Hostname() == "" {
		return "[REDACTED]"
	}
	return u.Hostname()
}
