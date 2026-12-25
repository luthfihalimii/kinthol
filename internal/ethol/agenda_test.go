package ethol

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestAgendaWIBAndCalendar(t *testing.T) {
	now := time.Date(2026, 12, 27, 16, 0, 0, 0, time.UTC)
	items := []ScheduleItem{{Hari: "Senin", JamAwal: "08:00", JamAkhir: "10:00", Matakuliah: "A & B\nBEGIN:VEVENT", Ruang: strings.Repeat("室", 30) + ",1;2"}}
	tasks := []TaskItem{{Title: "<quiz>", Deadline: "2026-12-28 00:00"}, {Deadline: "2026-12-27 22:59"}, {Deadline: "2027-01-03 00:00"}}
	if got := agendaEvents("/today", now, items, tasks); len(got) != 0 {
		t.Fatal(got)
	}
	events := agendaEvents("/tomorrow", now, items, tasks)
	if len(events) != 2 || !events[0].end.IsZero() || len(agendaEvents("/week", now, items, tasks)) != 2 || len(agendaEvents("/deadline", now, items, tasks)) != 2 {
		t.Fatal(events)
	}
	text := formatAgenda("/tomorrow", now, events)
	for _, want := range []string{"1 jam lagi", "&lt;quiz&gt;", "A &amp; B"} {
		if !strings.Contains(text, want) {
			t.Fatal(text)
		}
	}
	doc := string(calendarFile(now, events))
	if strings.Count(doc, "\r\nBEGIN:VEVENT\r\n") != 2 || !strings.Contains(doc, "DTSTART:20261228T010000Z") || !strings.Contains(doc, `\,1\;2`) {
		t.Fatal(doc)
	}
	for _, line := range strings.Split(doc, "\r\n") {
		if len(line) > 75 || !utf8.ValidString(line) {
			t.Fatal(line)
		}
	}
}

func TestAgendaCommandsAndDaily(t *testing.T) {
	srv, s := setupMockScannerWith10Courses(t)
	defer srv.Close()
	s.presence = nil
	s.state = nil
	ctx := t.Context()
	for _, cmd := range []string{"/today", "/tomorrow", "/week", "/deadline", "/stats", "/diagnose"} {
		reply := s.HandleTelegramCommand(ctx, cmd, "")
		if reply == "" || strings.Contains(reply, "❌") || strings.Contains(reply, "tidak dikenal") {
			t.Errorf("%s: %s", cmd, reply)
		}
	}
	if reply := s.HandleTelegramCommand(ctx, "/calendar", ""); !strings.Contains(reply, ".ics") {
		t.Fatal(reply)
	}
	path := filepath.Join(t.TempDir(), "settings")
	for i := range 2 {
		re := NewReminderEngine(s.auth, s.courses, s.academic, s.notifier)
		re.SetSettingsPath(path)
		re.now = func() time.Time { return time.Date(2026, 12, 28, 9, 0, 0, 0, WIBLocation) }
		s.SetReminderEngine(re)
		if i == 0 {
			if re.Settings().Daily {
				t.Fatal("unexpected opt-in")
			}
			for _, arg := range []string{"class off", "task off", "digest off", "daily on"} {
				s.HandleTelegramCommand(ctx, "/settings", arg)
			}
		}
		if !re.Settings().Daily || re.CheckOnce(ctx) != 1-i || re.CheckOnce(ctx) != 0 {
			t.Fatalf("daily delivery on run %d", i)
		}
	}
}
