package ethol

import (
	"context"
	"crypto/sha256"
	"fmt"
	"html"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

type agendaEvent struct {
	start, end  time.Time
	title, room string
}

func (am *AcademicManager) agenda(ctx context.Context, cmd string, now time.Time, year, semester int, courses []Course) ([]agendaEvent, error) {
	var items []ScheduleItem
	var err error
	if cmd != "/deadline" {
		items, err = am.GetSchedule(ctx, year, semester)
		if err != nil {
			return nil, err
		}
	}
	tasks, err := am.GetPendingTasks(ctx, courses)
	if err != nil {
		return nil, err
	}
	if cmd == "/calendar" {
		for _, item := range items {
			start, e1 := parseClockToTime(item.JamAwal, now)
			end, e2 := parseClockToTime(item.JamAkhir, now)
			if item.DayValue() > 7 || e1 != nil || e2 != nil || !end.After(start) {
				return nil, fmt.Errorf("invalid class time in ETHOL calendar")
			}
		}
		for _, task := range tasks {
			if _, ok := parseTaskDeadline(task.Deadline); !ok && task.Deadline != "" && task.Deadline != "-" {
				return nil, fmt.Errorf("invalid task deadline in ETHOL calendar")
			}
		}
	}
	return agendaEvents(cmd, now, items, tasks), nil
}

func agendaEvents(cmd string, now time.Time, items []ScheduleItem, tasks []TaskItem) []agendaEvent {
	now = now.In(WIBLocation)
	first := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, WIBLocation)
	days := 1
	switch cmd {
	case "/tomorrow":
		first = first.AddDate(0, 0, 1)
	case "/week", "/calendar":
		days = 7
	case "/deadline":
		days = 0
	}
	var events []agendaEvent
	for i := 0; i < days; i++ {
		day := first.AddDate(0, 0, i)
		for _, item := range items {
			if item.DayValue() != (int(day.Weekday())+6)%7+1 {
				continue
			}
			start, e1 := parseClockToTime(item.JamAwal, day)
			end, e2 := parseClockToTime(item.JamAkhir, day)
			if e1 == nil && e2 == nil && end.After(start) {
				events = append(events, agendaEvent{start, end, item.CourseName(), item.Ruang})
			}
		}
	}
	limit := first.AddDate(0, 0, days)
	for _, task := range tasks {
		due, ok := parseTaskDeadline(task.Deadline)
		if !ok || due.Before(now) || due.Before(first) || (days > 0 && !due.Before(limit)) {
			continue
		}
		events = append(events, agendaEvent{start: due, title: task.Title + " · " + task.CourseName})
	}
	slices.SortStableFunc(events, func(a, b agendaEvent) int { return a.start.Compare(b.start) })
	return events
}

func formatAgenda(cmd string, now time.Time, events []agendaEvent) string {
	heading := map[string]string{"/today": "Agenda hari ini", "/tomorrow": "Agenda besok", "/week": "Agenda 7 hari", "/deadline": "Tenggat mendatang"}[cmd]
	var b strings.Builder
	fmt.Fprintf(&b, "<b>%s</b> · WIB", heading)
	if len(events) == 0 {
		if cmd == "/deadline" {
			return b.String() + "\nTidak ada tenggat mendatang."
		}
		return b.String() + "\nTidak ada kelas atau tenggat yang terjadwal."
	}
	last := ""
	for _, e := range events {
		if day := e.start.Format("02/01/2006"); day != last {
			fmt.Fprintf(&b, "\n\n<b>%s, %s</b>", reminderDayNames[e.start.Weekday()], day)
			last = day
		}
		if e.end.IsZero() {
			fmt.Fprintf(&b, "\n%s · Tugas %s (%s lagi)", e.start.Format("15:04"), html.EscapeString(e.title), humanizeDuration(e.start.Sub(now)))
		} else {
			fmt.Fprintf(&b, "\n%s–%s · %s", e.start.Format("15:04"), e.end.Format("15:04"), html.EscapeString(e.title))
			if e.room != "" {
				fmt.Fprintf(&b, " · %s", html.EscapeString(e.room))
			}
		}
	}
	return b.String()
}

func calendarFile(now time.Time, events []agendaEvent) []byte {
	var b strings.Builder
	escape := strings.NewReplacer("\\", "\\\\", "\r\n", "\\n", "\r", "\\n", "\n", "\\n", ";", "\\;", ",", "\\,")
	line := func(value string) {
		for len(value) > 75 {
			n := 75
			for !utf8.RuneStart(value[n]) {
				n--
			}
			b.WriteString(value[:n] + "\r\n")
			value = " " + value[n:]
		}
		b.WriteString(value + "\r\n")
	}
	const layout = "20060102T150405Z"
	b.WriteString("BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//ETHOLD//Agenda//ID\r\n")
	for _, e := range events {
		title := e.title
		if e.end.IsZero() {
			title = "Tenggat: " + title
		}
		line("BEGIN:VEVENT")
		id := sha256.Sum256([]byte(e.start.UTC().Format(layout) + "|" + title + "|" + e.room))
		line(fmt.Sprintf("UID:%x@ethold", id[:16]))
		line("DTSTAMP:" + now.UTC().Format(layout))
		line("DTSTART:" + e.start.UTC().Format(layout))
		if !e.end.IsZero() {
			line("DTEND:" + e.end.UTC().Format(layout))
		}
		line("SUMMARY:" + escape.Replace(title))
		if e.room != "" {
			line("LOCATION:" + escape.Replace(e.room))
		}
		line("END:VEVENT")
	}
	line("END:VCALENDAR")
	return []byte(b.String())
}

func (s *Scanner) agendaCommand(ctx context.Context, cmd string) string {
	if s.academic == nil || s.courses == nil {
		return "❌ Fitur akademik tidak tersedia."
	}
	now := NowWIB()
	events, err := s.loadAgenda(ctx, cmd, now)
	if err != nil {
		return "❌ Gagal membaca agenda. " + html.EscapeString(errorText(err))
	}
	if cmd != "/calendar" {
		return formatAgenda(cmd, now, events)
	}
	if len(events) == 0 {
		return "Tidak ada agenda untuk diekspor dalam 7 hari ke depan."
	}
	if s.notifier == nil || s.notifier.token == "" || s.notifier.chatID == "" || s.notifier.SendDocument(ctx, "agenda-"+TodayDate(now)+".ics", calendarFile(now, events), "Agenda 7 hari", s.notifier.commandThreadID) != nil {
		return "❌ Gagal mengirim kalender."
	}
	return "Kalender 7 hari dikirim. Impor file .ics ke aplikasi kalender."
}

func (s *Scanner) loadAgenda(ctx context.Context, cmd string, now time.Time) ([]agendaEvent, error) {
	return withAuthRetry(ctx, s.auth, func() ([]agendaEvent, error) {
		courses, err := s.courses.GetCourses(ctx)
		if err != nil {
			return nil, err
		}
		year, semester, err := s.courses.ActivePeriod(ctx)
		if err != nil {
			return nil, err
		}
		return s.academic.agenda(ctx, cmd, now, year, semester, courses)
	})
}
