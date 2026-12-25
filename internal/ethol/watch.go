package ethol

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"log/slog"
	"maps"
	"os"
	"slices"
	"strings"
	"time"
)

type watchState struct {
	Period  string
	Sources map[string]map[string]string
}

const scheduleSource = "Perubahan jadwal"
const attendanceSource = "Kehadiran perlu diperhatikan"

func (re *ReminderEngine) checkChanges(ctx context.Context, now time.Time, year, semester int, courses []Course, settings ReminderSettings) int {
	period := fmt.Sprintf("%d-%d", year, semester)
	if re.watch.Period != period {
		re.watch = watchState{period, make(map[string]map[string]string)}
	}
	sent := 0
	if settings.Updates {
		if rows, err := re.academic.GetSchedule(ctx, year, semester); err == nil {
			next := make(map[string]string)
			for _, v := range rows {
				text := fmt.Sprintf("%s · %s %s–%s · %s · %s", v.CourseName(), v.Hari, v.JamAwal, v.JamAkhir, v.Ruang, v.Dosen)
				next[text] = text
			}
			sent += re.publishChanges(ctx, scheduleSource, next)
		} else {
			slog.Warn("Schedule changes unavailable", "error", err)
		}
		if rows, err := re.academic.GetCourseMaterials(ctx, courses); err == nil {
			next := make(map[string]string)
			for _, v := range rows {
				title := v.ItemTitle()
				if title == "" {
					title = "Materi tanpa judul"
				}
				next[fmt.Sprintf("%d:%d:%s:%s", v.KuliahID, v.ID, title, v.CreatedIndonesia)] = v.CourseName + " · " + title
			}
			sent += re.publishChanges(ctx, "Materi baru", next)
		} else {
			slog.Warn("Material changes unavailable", "error", err)
		}
		if rows, err := re.academic.GetAnnouncements(ctx); err == nil {
			next := make(map[string]string)
			for _, v := range rows {
				title := v.Judul
				if title == "" {
					title = stripHTMLTags(v.ItemContent())
				}
				next[fmt.Sprintf("%d:%s:%s", v.ID, v.ItemTime(), title)] = title
			}
			sent += re.publishChanges(ctx, "Pengumuman baru", next)
		} else {
			slog.Warn("Announcement changes unavailable", "error", err)
		}
	}
	if settings.Minimum > 0 && re.auth != nil {
		if user := re.auth.User(); user != nil {
			stats, err := re.academic.getAttendanceStatsAt(ctx, now, year, semester, user.Nomor, courses)
			if err == nil {
				sent += re.publishChanges(ctx, attendanceSource, attendanceWarnings(stats.Breakdown, settings.Minimum))
			} else {
				slog.Warn("Attendance warnings unavailable", "error", err)
			}
		}
	}
	return sent
}

func attendanceWarnings(rows []CourseAttendance, minimum int) map[string]string {
	next := make(map[string]string)
	for _, r := range rows {
		if r.Total <= 0 {
			continue
		}
		pct := 100 * float64(r.Hadir) / float64(r.Total)
		if pct <= float64(minimum+5) && pct < 100 {
			next[r.Nama] = fmt.Sprintf("%s · %d/%d (%.1f%%), batas %d%%", r.Nama, r.Hadir, r.Total, pct, minimum)
		}
	}
	return next
}

func (re *ReminderEngine) publishChanges(ctx context.Context, source string, next map[string]string) int {
	old, known := re.watch.Sources[source]
	if known && maps.Equal(old, next) {
		return 0
	}
	var lines []string
	if known || source == attendanceSource {
		for id, label := range next {
			if previous, ok := old[id]; !ok || previous != label {
				lines = append(lines, "+ "+label)
			}
		}
		if source == scheduleSource {
			for id, label := range old {
				if _, ok := next[id]; !ok {
					lines = append(lines, "− "+label)
				}
			}
		}
	}
	sent := 0
	if len(lines) > 0 {
		slices.Sort(lines)
		msg := "<b>" + source + "</b>\n" + html.EscapeString(strings.Join(lines, "\n"))
		if err := re.notifier.SendMessage(ctx, msg); err != nil {
			slog.Warn("Academic alert failed", "error", err)
			return 0
		}
		sent = 1
	}
	re.watch.Sources[source] = next
	if re.settingsPath != "" {
		data, err := json.Marshal(re.watch)
		if err == nil {
			err = writeFileAtomic(re.settingsPath+".watch", data)
		}
		if err != nil {
			slog.Warn("Saving academic changes failed", "error", err)
		}
	}
	return sent
}

func (re *ReminderEngine) loadWatch(path string) {
	data, err := os.ReadFile(path + ".watch")
	if os.IsNotExist(err) {
		return
	}
	var saved watchState
	if err == nil {
		err = json.Unmarshal(data, &saved)
	}
	if err != nil {
		slog.Warn("Loading academic changes failed", "error", err)
		return
	}
	if saved.Sources != nil {
		re.watch = saved
	}
}
