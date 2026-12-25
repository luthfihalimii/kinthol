package ethol

import (
	"context"
	"fmt"
	"html"
	"strings"
	"time"
)

func (s *Scanner) academicCommand(ctx context.Context, cmd string) string {
	if s.academic == nil || s.courses == nil {
		return "❌ Fitur akademik tidak tersedia."
	}
	switch cmd {
	case "/presensi_kelas":
		if s.presence == nil {
			return "❌ Fitur presensi kelas tidak tersedia."
		}
		s.cmdState.mu.Lock()
		if !s.cmdState.lastRosterTime.IsZero() {
			if time.Since(s.cmdState.lastRosterTime) < 20*time.Second && s.cmdState.lastRosterMsg != "" {
				cachedMsg := s.cmdState.lastRosterMsg
				s.cmdState.mu.Unlock()
				return cachedMsg
			}
			s.cmdState.lastRosterMsg = ""
		}
		s.cmdState.mu.Unlock()

		loadRoster := func() (string, error) {
			courses, err := s.courses.GetCourses(ctx)
			if err != nil {
				return "", err
			}
			var activeReports []string
			for _, c := range courses {
				key, open, checkErr := s.presence.CheckCourse(ctx, c)
				if checkErr != nil {
					return "", checkErr
				}
				if open && key != "" {
					attendees, absentees, total, rErr := s.academic.GetAttendanceRoster(ctx, c, key)
					if rErr != nil {
						return "", rErr
					}
					activeReports = append(activeReports, FormatRosterText(c, key, attendees, absentees, total))
				}
			}
			if len(activeReports) == 0 {
				return "ℹ️ <b>Presensi Kelas:</b>\nTidak ada sesi presensi yang sedang aktif saat ini.", nil
			}
			return strings.Join(activeReports, "\n\n───────────────\n\n"), nil
		}
		msg, err := withAuthRetry(ctx, s.auth, loadRoster)
		if err != nil {
			return fmt.Sprintf("❌ <b>Gagal Mengambil Presensi Kelas:</b> %s", html.EscapeString(errorText(err)))
		}
		s.cmdState.mu.Lock()
		s.cmdState.lastRosterTime = time.Now()
		s.cmdState.lastRosterMsg = msg
		s.cmdState.mu.Unlock()
		return msg

	case "/rekap", "/export":
		if cmd == "/export" && s.notifier == nil {
			return "❌ Telegram tidak dikonfigurasi."
		}
		csvText, err := withAuthRetry(ctx, s.auth, func() (string, error) {
			user := s.auth.User()
			if user == nil {
				if err := s.auth.EnsureSession(ctx); err != nil {
					return "", err
				}
				user = s.auth.User()
			}
			studentID := 0
			if user != nil {
				studentID = user.Nomor
			}
			courses, err := s.courses.GetCourses(ctx)
			if err != nil {
				return "", err
			}
			tahun, semester, err := s.courses.ActivePeriod(ctx)
			if err != nil {
				return "", err
			}
			if cmd == "/export" {
				return s.academic.FormatAttendanceCSV(ctx, NowWIB(), tahun, semester, studentID, courses)
			}
			return s.academic.FormatAttendanceStatsText(ctx, NowWIB(), tahun, semester, studentID, courses)
		})
		if err != nil {
			return fmt.Sprintf("❌ <b>Gagal Mengambil Rekap:</b> %s", html.EscapeString(errorText(err)))
		}
		if cmd == "/rekap" {
			return csvText
		}
		filename := fmt.Sprintf("rekap_presensi_%s.csv", NowWIB().Format("2006-01-02"))
		if err := s.notifier.SendDocument(ctx, filename, []byte(csvText), "📊 Rekap presensi semester aktif", s.notifier.commandThreadID); err != nil {
			return fmt.Sprintf("❌ <b>Gagal Mengirim CSV:</b> %s", html.EscapeString(errorText(err)))
		}
		return "✅ <b>Rekap presensi dikirim sebagai CSV.</b>"

	}
	msg, err := withAuthRetry(ctx, s.auth, func() (string, error) {
		switch cmd {
		case "/pengumuman":
			return s.academic.FormatAnnouncementsText(ctx)
		case "/jadwal", "/ujian":
			year, semester, err := s.courses.ActivePeriod(ctx)
			if err != nil {
				return "", err
			}
			if cmd == "/jadwal" {
				return s.academic.FormatScheduleText(ctx, NowWIB(), year, semester)
			}
			return s.academic.FormatExamsText(ctx, year, semester)
		default:
			courses, err := s.courses.GetCourses(ctx)
			if err != nil {
				return "", err
			}
			if cmd == "/tugas" {
				return s.academic.FormatTasksText(ctx, courses)
			}
			return s.academic.FormatMaterialsText(ctx, courses)
		}
	})
	if err != nil {
		return fmt.Sprintf("❌ <b>Gagal mengambil data %s.</b> %s", cmd[1:], html.EscapeString(errorText(err)))
	}
	return msg
}
