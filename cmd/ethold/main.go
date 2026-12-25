package main

import (
	"context"
	"flag"
	"fmt"
	"html"
	"log/slog"
	"os"
	"os/exec"
	"os/signal"
	"runtime/debug"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/repinger/ethold/internal/ethol"
)

var version = ""

func formatVersion(tag string, isExact bool, shortSHA string) string {
	if isExact && tag != "" {
		return tag
	}
	if tag != "" {
		if shortSHA != "" {
			return tag + "-dev-" + shortSHA
		}
		return tag + "-dev"
	}
	if shortSHA != "" {
		return "dev-" + shortSHA
	}
	return "dev"
}

func detectGitInfo() (tag string, isExact bool, shortSHA string) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	if out, err := exec.CommandContext(ctx, "git", "describe", "--tags", "--exact-match").Output(); err == nil {
		t := strings.TrimSpace(string(out))
		if t != "" {
			return t, true, ""
		}
	}
	if out, err := exec.CommandContext(ctx, "git", "describe", "--tags", "--abbrev=0").Output(); err == nil {
		tag = strings.TrimSpace(string(out))
	}
	if out, err := exec.CommandContext(ctx, "git", "rev-parse", "--short", "HEAD").Output(); err == nil {
		shortSHA = strings.TrimSpace(string(out))
	}
	return tag, false, shortSHA
}

func detectBuildInfo() (tag string, shortSHA string) {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "", ""
	}
	if info.Main.Version != "" && info.Main.Version != "(devel)" && !strings.Contains(info.Main.Version, "-") {
		tag = info.Main.Version
	}
	for _, s := range info.Settings {
		if s.Key == "vcs.revision" && len(s.Value) >= 7 {
			shortSHA = s.Value[:7]
			break
		}
	}
	return tag, shortSHA
}

func getVersion() string {
	if version != "" {
		return version
	}
	tag, isExact, sha := detectGitInfo()
	if tag != "" || sha != "" {
		return formatVersion(tag, isExact, sha)
	}
	if t, sha := detectBuildInfo(); t != "" || sha != "" {
		return formatVersion(t, t != "", sha)
	}
	return "dev"
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, "")
	stop()
	if err != nil {
		os.Exit(1)
	}
}

func run(parent context.Context, telegramURL string) error {
	configPath := flag.String("config", ".env", "Path to .env config file")
	statePath := flag.String("state", "attended_keys.json", "Path to state file")
	backup := flag.String("backup", "", "Write offline state backup to a new file")
	restore := flag.String("restore", "", "Restore offline backup into a new state directory")
	once := flag.Bool("once", false, "Run single scan pass and exit")
	concurrency := flag.Int("concurrency", 4, "Concurrent workers for course checking")
	jsonLog := flag.Bool("log-json", false, "Write structured JSON logs")
	verbose := flag.Bool("verbose", false, "Enable debug logging")
	showVersion := flag.Bool("version", false, "Print program version and exit")
	username := flag.String("username", "", "ETHOL CAS username or NRP")
	telegramToken := flag.String("telegram-token", "", "Telegram bot token")
	telegramChatID := flag.String("telegram-chat-id", "", "Telegram chat ID")
	telegramCommandThreadID := flag.Int64("telegram-command-thread-id", 0, "Telegram command topic thread ID (forum supergroups)")
	telegramNotifThreadID := flag.Int64("telegram-notif-thread-id", 0, "Telegram notification topic thread ID (forum supergroups)")
	flag.Parse()

	if *showVersion {
		fmt.Printf("Version %s\n", getVersion())
		return nil
	}

	if *backup != "" || *restore != "" {
		var err error
		if *once || (*backup != "" && *restore != "") {
			err = fmt.Errorf("choose only one of -backup, -restore or -once")
		} else if *backup != "" {
			err = ethol.BackupState(*statePath, *backup)
		} else {
			err = ethol.RestoreState(*statePath, *restore)
		}
		if err != nil {
			slog.Error("Offline operation failed", "error", err)
		}
		return err
	}
	logLevel := ethol.DefaultLogLevel(*verbose)
	var handler slog.Handler = ethol.NewPrettyHandler(os.Stdout, &ethol.PrettyHandlerOptions{Level: logLevel})
	if *jsonLog {
		handler = ethol.NewJSONHandler(os.Stdout, logLevel)
	}
	slog.SetDefault(slog.New(handler))
	slog.Info("Starting ethold", "version", getVersion())

	cfg, err := ethol.LoadConfig(*configPath, ethol.Config{
		Username:                *username,
		TelegramToken:           *telegramToken,
		TelegramChatID:          *telegramChatID,
		TelegramCommandThreadID: *telegramCommandThreadID,
		TelegramNotifThreadID:   *telegramNotifThreadID,
	})
	if err != nil {
		slog.Error("Failed to load configuration", "path", *configPath, "error", err)
		return err
	}

	if *once && !cfg.AutoPresence {
		slog.Info("Auto-presence is disabled, nothing to scan")
		return nil
	}
	client, err := ethol.NewHTTPClient()
	if err != nil {
		slog.Error("Failed to create HTTP client", "error", err)
		return err
	}

	ctx, cancel := context.WithCancel(parent)
	defer cancel()

	baseURL := cfg.BaseURL
	auth := ethol.NewAuthManager(client, baseURL, cfg.Username, cfg.Password)
	courses := ethol.NewCourseManager(client, baseURL, 10*time.Minute)
	academic := ethol.NewAcademicManager(client, baseURL, 10*time.Minute)
	notifier := ethol.NewTelegramNotifier(client, telegramURL, cfg.TelegramToken, cfg.TelegramChatID)
	notifier.SetThreadIDs(cfg.TelegramCommandThreadID, cfg.TelegramNotifThreadID)
	notifier.SetAllowedUsers(cfg.TelegramAllowedUserIDs)
	notifier.SetUpdateOffsetPath(*statePath + ".telegram-offset")

	var (
		state    *ethol.StateManager
		presence *ethol.PresenceEngine
	)
	if cfg.AutoPresence {
		state, err = ethol.NewExclusiveStateManager(*statePath)
		if err != nil {
			slog.Error("Failed to initialize state manager", "path", *statePath, "error", err)
			return err
		}
		presence = ethol.NewPresenceEngine(client, baseURL)
		defer func() { _ = state.Close() }()
	} else {
		slog.Info("Auto-presence disabled, running in academic-only mode")
	}

	// Reuse the persisted CAS session when possible, otherwise log in fresh.
	sessionPath := *statePath + ".session"
	err = auth.LoadSession(sessionPath)
	if err == nil {
		_, err = auth.RestoreSession(ctx)
	}
	if err != nil {
		slog.Info("Starting a fresh CAS session")
		if _, err = auth.Relogin(ctx); err != nil {
			slog.Error("Initial CAS SSO login failed", "error", err)
			return err
		}
	}

	scanner := ethol.NewScanner(auth, courses, presence, academic, state, notifier, *concurrency)
	if *once {
		slog.Info("Running in single-pass scan mode")
		attended, err := scanner.ScanOnce(ctx)
		if err != nil {
			slog.Error("Scan failed", "error", err)
			return err
		}
		slog.Info("Scan completed", "attended", attended)
		return nil
	}

	var workers sync.WaitGroup
	defer func() { cancel(); workers.Wait() }()
	if err := ethol.StartHealthServer(ctx, cfg.HealthAddr, scanner, &workers); err != nil {
		return err
	}

	if cfg.Google != nil {
		workers.Go(func() { scanner.RunCalendar(ctx, cfg.Google) })
	}
	if cfg.TelegramToken != "" && cfg.TelegramChatID != "" {
		rows := [][]ethol.InlineButton{{{Text: "📅 Jadwal", Data: "/jadwal"}, {Text: "📝 Tugas", Data: "/tugas"}}}
		if cfg.AutoPresence {
			rows = append(rows, []ethol.InlineButton{{Text: "👥 Presensi Kelas", Data: "/presensi_kelas"}, {Text: "📊 Rekap", Data: "/rekap"}}, []ethol.InlineButton{{Text: "⚡ Scan Presensi", Data: "/check"}, {Text: "📌 Hari Ini", Data: "/today"}})
		} else {
			rows = append(rows, []ethol.InlineButton{{Text: "📊 Rekap", Data: "/rekap"}, {Text: "⏰ Reminder", Data: "/reminder"}}, []ethol.InlineButton{{Text: "📚 Materi", Data: "/materi"}, {Text: "📢 Pengumuman", Data: "/pengumuman"}})
		}
		rows = append(rows, []ethol.InlineButton{{Text: "Agenda 7 hari", Data: "/week"}, {Text: "Pengaturan", Data: "/settings"}})
		notifier.SetInlineKeyboard(append(rows, []ethol.InlineButton{{Text: "ℹ️ Status", Data: "/status"}, {Text: "❓ Bantuan", Data: "/help"}}))
		reminders := ethol.NewReminderEngine(auth, courses, academic, notifier)
		reminders.SetSettingsPath(*statePath + ".reminders.json")
		scanner.SetReminderEngine(reminders)
		if err := academic.LoadNotificationHistory(*statePath + ".notifications.json"); err != nil {
			slog.Error("Cannot load notification history", "error", err)
			return err
		}
		academic.OnPollHealth = notifier.SendMessage
		workers.Go(func() { notifier.StartCommandPoller(ctx, scanner.HandleTelegramCommand) })
		workers.Go(func() {
			academic.StartNotificationPoller(ctx, 30*time.Second, func(ctx context.Context) error { auth.MarkSessionExpired(); return auth.EnsureSession(ctx) }, nil, func(ctx context.Context, ket string) error {
				return notifier.SendMessage(ctx, fmt.Sprintf("📝 <b>NOTIFIKASI TUGAS BARU:</b>\n%s", html.EscapeString(ket)))
			}, func(ctx context.Context, kode, ket string) error {
				title := "NOTIFIKASI ETHOL"
				if k := strings.TrimSpace(kode); k != "" {
					title = fmt.Sprintf("NOTIFIKASI %s", html.EscapeString(k))
				}
				return notifier.SendMessage(ctx, fmt.Sprintf("🔔 <b>%s:</b>\n%s", title, html.EscapeString(ket)))
			})
		})
		workers.Go(func() { reminders.Run(ctx, 5*time.Minute) })
		workers.Go(func() {
			if err := scanner.NotifyStartup(ctx, getVersion()); err != nil {
				slog.Warn("Failed to send Telegram startup notification", "error", err)
			}
		})
	}

	if !cfg.AutoPresence {
		slog.Info("Academic daemon running (auto-presence disabled)")
		<-ctx.Done()
		slog.Info("Daemon stopped")
		return nil
	}

	slog.Info("Starting auto-presence daemon", "concurrency", *concurrency)
	if err := scanner.Run(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "Daemon stopped with error: %v\n", err)
		return err
	}
	return nil
}
