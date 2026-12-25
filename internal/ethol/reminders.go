package ethol

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"log/slog"
	"os"
	"strings"
	"sync"
	"time"
)

const (
	reminderRetention = 48 * time.Hour
	reminderInterval  = 5 * time.Minute

	digestTaskHorizon = 7 * 24 * time.Hour
)

// ReminderEngine sends proactive class-start and task-deadline notifications.
type ReminderEngine struct {
	academic     *AcademicManager
	courses      *CourseManager
	auth         *AuthManager
	notifier     *TelegramNotifier
	mu           sync.Mutex
	sent         map[string]time.Time
	now          func() time.Time
	settingsMu   sync.RWMutex
	settings     ReminderSettings
	settingsPath string
	sentPath     string
	watch        watchState
	checkMu      sync.Mutex
}

func NewReminderEngine(auth *AuthManager, courses *CourseManager, academic *AcademicManager, notifier *TelegramNotifier) *ReminderEngine {
	return &ReminderEngine{
		academic: academic,
		courses:  courses,
		auth:     auth,
		notifier: notifier,
		sent:     make(map[string]time.Time),
		now:      NowWIB,
		settings: DefaultReminderSettings(),
	}
}

// SetSettingsPath loads persisted reminder settings from path when present.
func (re *ReminderEngine) SetSettingsPath(path string) {
	re.settingsMu.Lock()
	defer re.settingsMu.Unlock()
	re.mu.Lock()
	defer re.mu.Unlock()
	re.settingsPath = path
	if settings, err := LoadReminderSettings(path); err == nil {
		re.settings = settings
	} else if !os.IsNotExist(err) {
		slog.Warn("Invalid reminder settings", "error", err)
	}
	if path == "" {
		return
	}
	re.loadWatch(path)
	re.sentPath = path + ".sent"
	data, err := os.ReadFile(re.sentPath)
	if os.IsNotExist(err) {
		return
	}
	var sent map[string]time.Time
	if err == nil {
		err = json.Unmarshal(data, &sent)
	}
	if err != nil {
		slog.Warn("Failed to restore reminder history", "error", err)
	} else if sent != nil {
		re.sent = sent
	}
}

func (re *ReminderEngine) Settings() ReminderSettings {
	re.settingsMu.RLock()
	defer re.settingsMu.RUnlock()
	return re.settings
}

// UpdateSettings applies mut to the current settings and persists the result.
func (re *ReminderEngine) UpdateSettings(mut func(*ReminderSettings)) error {
	re.settingsMu.Lock()
	defer re.settingsMu.Unlock()
	snapshot := re.settings
	mut(&snapshot)
	snapshot = snapshot.normalized()
	if err := snapshot.Save(re.settingsPath); err != nil {
		return err
	}
	re.settings = snapshot
	return nil
}

func (re *ReminderEngine) Run(ctx context.Context, interval time.Duration) {
	if re.notifier == nil || re.academic == nil || re.courses == nil {
		return
	}
	if interval <= 0 {
		interval = reminderInterval
	}
	re.CheckOnce(ctx)
	for {
		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
			re.CheckOnce(ctx)
		}
	}
}

// CheckOnce sends any due reminders and returns how many were sent.
func (re *ReminderEngine) CheckOnce(ctx context.Context) int {
	if !re.checkMu.TryLock() {
		return 0
	}
	defer re.checkMu.Unlock()
	if re.academic == nil || re.courses == nil || re.notifier == nil {
		return 0
	}
	if re.auth != nil {
		if err := re.auth.EnsureSession(ctx); err != nil {
			slog.Warn("Reminder check skipped: session unavailable", "error", err)
			return 0
		}
	}

	var session sessionRefresher
	if re.auth != nil {
		session = re.auth
	}
	courses, err := withAuthRetry(ctx, session, func() ([]Course, error) { return re.courses.GetCourses(ctx) })
	if err != nil {
		slog.Warn("Reminder check skipped: courses unavailable", "error", err)
		return 0
	}
	tahun, semester, err := re.courses.ActivePeriod(ctx)
	if err != nil {
		slog.Warn("Reminder check skipped: active period unavailable", "error", err)
		return 0
	}
	settings := re.Settings()
	if !settings.Enabled {
		return 0
	}

	now := re.now()
	re.cleanup(now)
	sent := 0
	if settings.ClassReminder {
		sent += re.checkClassReminders(ctx, now, tahun, semester, courses, time.Duration(settings.ClassLeadMin)*time.Minute)
	}
	if settings.TaskReminder {
		sent += re.checkTaskReminders(ctx, now, courses, settings)
	}
	if settings.Daily && now.In(WIBLocation).Hour() >= settings.DigestHour {
		key := "daily:" + TodayDate(now)
		if !re.wasSent(key) {
			events, err := re.academic.agenda(ctx, "/today", now, tahun, semester, courses)
			if err == nil {
				err = re.notifier.SendMessage(ctx, formatAgenda("/today", now, events))
			}
			if err != nil {
				slog.Warn("Daily agenda failed", "error", err)
			} else {
				re.markSent(key, now)
				sent++
			}
		}
	}
	if settings.Updates || settings.Minimum > 0 {
		sent += re.checkChanges(ctx, now, tahun, semester, courses, settings)
	}
	if settings.Digest {
		sent += re.maybeWeeklyDigest(ctx, now, tahun, semester, courses, settings)
	}
	return sent
}

// maybeWeeklyDigest sends a summary once on the configured day, from the
// configured hour onward.
func (re *ReminderEngine) maybeWeeklyDigest(ctx context.Context, now time.Time, tahun, semester int, courses []Course, settings ReminderSettings) int {
	nowWIB := now.In(WIBLocation)
	if int(nowWIB.Weekday()) != settings.DigestDay || nowWIB.Hour() < settings.DigestHour {
		return 0
	}
	key := "digest:" + TodayDate(nowWIB)
	if re.wasSent(key) {
		return 0
	}
	text, err := re.buildDigest(ctx, now, tahun, semester, courses)
	if err != nil {
		slog.Warn("Weekly digest skipped", "error", err)
		return 0
	}
	if err := re.notifier.SendMessage(ctx, text); err != nil {
		slog.Warn("Failed to send weekly digest", "error", err)
		return 0
	}
	re.markSent(key, now)
	return 1
}

func (re *ReminderEngine) buildDigest(ctx context.Context, now time.Time, tahun, semester int, courses []Course) (string, error) {
	studentID := 0
	if re.auth != nil {
		if user := re.auth.User(); user != nil {
			studentID = user.Nomor
		}
	}

	stats, err := re.academic.getAttendanceStatsAt(ctx, now, tahun, semester, studentID, courses)
	if err != nil {
		return "", err
	}

	var sb strings.Builder
	sb.WriteString("📊 <b>DIGEST MINGGUAN</b>\n\n")
	sb.WriteString(fmt.Sprintf("📈 <b>Kehadiran Semester:</b> %.1f%% (%d/%d sesi)\n",
		stats.Percentage, stats.TotalMhsSemester, stats.TotalDosenSemester))

	if tasks, tErr := re.academic.GetPendingTasks(ctx, courses); tErr != nil {
		return "", tErr
	} else {
		upcoming := make([]TaskItem, 0, len(tasks))
		for _, t := range tasks {
			dl, ok := parseTaskDeadline(t.Deadline)
			if !ok {
				continue
			}
			if until := dl.Sub(now); until > 0 && until <= digestTaskHorizon {
				upcoming = append(upcoming, t)
			}
		}
		sb.WriteString("\n📝 <b>Tugas 7 Hari ke Depan:</b>\n")
		if len(upcoming) == 0 {
			sb.WriteString("✅ Tidak ada tugas mendesak.\n")
		} else {
			limit := len(upcoming)
			if limit > 5 {
				limit = 5
			}
			for i := 0; i < limit; i++ {
				t := upcoming[i]
				sb.WriteString(fmt.Sprintf("• <b>%s</b> (%s) — %s\n",
					html.EscapeString(t.Title), html.EscapeString(t.CourseName), html.EscapeString(t.Deadline)))
			}
			if len(upcoming) > limit {
				sb.WriteString(fmt.Sprintf("<i>... dan %d tugas lainnya</i>\n", len(upcoming)-limit))
			}
		}
	}

	if items, sErr := re.academic.GetSchedule(ctx, tahun, semester); sErr != nil {
		return "", sErr
	} else {
		nowWIB := now.In(WIBLocation)
		dayVal := int(nowWIB.Weekday())
		if dayVal == 0 {
			dayVal = 7
		}
		var today []ScheduleItem
		for _, item := range items {
			if item.DayValue() == dayVal {
				today = append(today, item)
			}
		}
		sb.WriteString("\n📅 <b>Jadwal Hari Ini:</b>\n")
		if len(today) == 0 {
			sb.WriteString("Tidak ada kelas hari ini.\n")
		} else {
			for _, item := range today {
				sb.WriteString(fmt.Sprintf("• %s - %s <b>%s</b>\n",
					html.EscapeString(item.JamAwal), html.EscapeString(item.JamAkhir), html.EscapeString(item.CourseName())))
			}
		}
	}

	return strings.TrimSpace(sb.String()), nil
}

func (re *ReminderEngine) checkClassReminders(ctx context.Context, now time.Time, tahun, semester int, courses []Course, lead time.Duration) int {
	items, err := re.academic.GetSchedule(ctx, tahun, semester)
	if err != nil {
		slog.Warn("Reminder check skipped: schedule unavailable", "error", err)
		return 0
	}

	nowWIB := now.In(WIBLocation)
	dayVal := int(nowWIB.Weekday())
	if dayVal == 0 {
		dayVal = 7
	}

	sent := 0
	for _, item := range items {
		day := nowWIB
		switch item.DayValue() {
		case dayVal:
		case dayVal%7 + 1:
			day = nowWIB.AddDate(0, 0, 1)
		default:
			continue
		}
		start, err := parseClockToTime(item.JamAwal, day)
		if err != nil {
			continue
		}
		until := start.Sub(nowWIB)
		if until <= 0 || until > lead {
			continue
		}

		name := item.CourseName()
		if c := matchCourse(item, courses); c != nil {
			name = c.CourseName()
		}
		key := fmt.Sprintf("class:%s:%s:%s", TodayDate(start), item.JamAwal, name)
		if re.wasSent(key) {
			continue
		}

		msg := fmt.Sprintf("⏰ <b>KELAS SEBENTAR LAGI</b>\n\n📚 <b>%s</b>\n🕒 Mulai %s WIB\n⏳ %s lagi",
			html.EscapeString(name), html.EscapeString(item.JamAwal), humanizeDuration(until))
		if item.Ruang != "" {
			msg += fmt.Sprintf("\n📍 %s", html.EscapeString(item.Ruang))
		}
		if item.Dosen != "" {
			msg += fmt.Sprintf("\n👨‍🏫 %s", html.EscapeString(item.Dosen))
		}
		if err := re.notifier.SendMessage(ctx, msg); err != nil {
			slog.Warn("Failed to send class reminder", "error", err)
			continue
		}
		re.markSent(key, now)
		sent++
	}
	return sent
}

func (re *ReminderEngine) checkTaskReminders(ctx context.Context, now time.Time, courses []Course, settings ReminderSettings) int {
	tasks, err := re.academic.GetPendingTasks(ctx, courses)
	if err != nil {
		slog.Warn("Reminder check skipped: tasks unavailable", "error", err)
		return 0
	}

	sent := 0
	for _, task := range tasks {
		deadline, ok := parseTaskDeadline(task.Deadline)
		if !ok {
			continue
		}
		until := deadline.Sub(now)
		window, ok := taskStage(until, settings)
		if !ok {
			continue
		}

		key := fmt.Sprintf("task:%d:%s:%s", task.KuliahID, task.Title, task.Deadline)
		if settings.Stages {
			key += fmt.Sprintf(":%dh", window)
		}
		if re.wasSent(key) {
			continue
		}
		msg := fmt.Sprintf("📝 <b>DEADLINE TUGAS</b>\n\n<b>%s</b>\n📚 %s\n⏰ %s\n⏳ Sisa %s",
			html.EscapeString(task.Title), html.EscapeString(task.CourseName),
			html.EscapeString(task.Deadline), humanizeDuration(until))
		if err := re.notifier.SendMessage(ctx, msg); err != nil {
			slog.Warn("Failed to send task reminder", "error", err)
			continue
		}
		re.markSent(key, now)
		sent++
	}
	return sent
}

func (re *ReminderEngine) wasSent(key string) bool {
	re.mu.Lock()
	defer re.mu.Unlock()
	_, ok := re.sent[key]
	return ok
}

func (re *ReminderEngine) markSent(key string, now time.Time) {
	re.mu.Lock()
	defer re.mu.Unlock()
	re.sent[key] = now
	if re.sentPath == "" {
		return
	}
	data, err := json.Marshal(re.sent)
	if err == nil {
		err = writeFileAtomic(re.sentPath, data)
	}
	if err != nil {
		slog.Warn("Failed to save reminder history", "error", err)
	}
}

func (re *ReminderEngine) cleanup(now time.Time) {
	re.mu.Lock()
	defer re.mu.Unlock()
	for k, t := range re.sent {
		retention := reminderRetention
		if strings.HasPrefix(k, "task:") {
			retention = 336 * time.Hour
		}
		if now.Sub(t) > retention {
			delete(re.sent, k)
		}
	}
}

func humanizeDuration(d time.Duration) string {
	if d < time.Hour {
		return fmt.Sprintf("%d menit", int(d.Minutes()))
	}
	h := int(d.Hours())
	m := int(d.Minutes()) % 60
	if m == 0 {
		return fmt.Sprintf("%d jam", h)
	}
	return fmt.Sprintf("%d jam %d menit", h, m)
}

func taskStage(until time.Duration, settings ReminderSettings) (int, bool) {
	if until <= 0 {
		return 0, false
	}
	if !settings.Stages {
		return settings.TaskWindowHr, until <= time.Duration(settings.TaskWindowHr)*time.Hour
	}
	for _, hours := range []int{1, 24, 72, 168} {
		if until <= time.Duration(hours)*time.Hour {
			return hours, true
		}
	}
	return 0, false
}
