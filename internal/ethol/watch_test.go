package ethol

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestTaskStages(t *testing.T) {
	for _, tc := range []struct{ hours, want int }{{-1, 0}, {0, 0}, {1, 1}, {2, 24}, {24, 24}, {25, 72}, {72, 72}, {73, 168}, {168, 168}, {169, 0}} {
		got, ok := taskStage(time.Duration(tc.hours)*time.Hour, ReminderSettings{Stages: true})
		if got != tc.want || ok != (tc.want != 0) {
			t.Fatal(tc, got, ok)
		}
	}
}

func TestChangeAlerts(t *testing.T) {
	srv, s := setupMockScannerWith10Courses(t)
	defer srv.Close()
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "settings")
	newEngine := func() *ReminderEngine {
		re := NewReminderEngine(s.auth, s.courses, s.academic, s.notifier)
		re.SetSettingsPath(path)
		s.SetReminderEngine(re)
		return re
	}
	re := newEngine()
	for _, arg := range []string{"stages on", "updates on", "minimum 75", "minimum 101", "digest off", "daily off", "class off", "task off"} {
		s.HandleTelegramCommand(ctx, "/settings", arg)
	}
	if re.CheckOnce(ctx) != 0 || len(re.watch.Sources) < 3 {
		t.Fatal(re.watch)
	}
	re = newEngine()
	if !re.Settings().Stages || !re.Settings().Updates || re.Settings().Minimum != 75 {
		t.Fatal(re.Settings())
	}
	if re.CheckOnce(ctx) != 0 {
		t.Fatal("replayed baseline")
	}
	next := map[string]string{"changed": "New <class>"}
	re.notifier = NewTelegramNotifier(srv.Client(), srv.URL+"/missing", "token", "123")
	// A canceled delivery must retain the previous snapshot.
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if re.publishChanges(canceled, scheduleSource, next) != 0 {
		t.Fatal("counted failed send")
	}
	re.notifier = s.notifier
	if re.publishChanges(ctx, scheduleSource, next) != 1 || newEngine().publishChanges(ctx, scheduleSource, next) != 0 {
		t.Fatal("missing or duplicate change")
	}
	alerts := attendanceWarnings([]CourseAttendance{{Nama: "A", Hadir: 8, Total: 10}, {Nama: "B", Hadir: 9, Total: 10}, {Nama: "C"}, {Nama: "D", Hadir: 6, Total: 10}}, 75)
	if len(alerts) != 2 || alerts["A"] == "" || alerts["D"] == "" {
		t.Fatal(alerts)
	}
}

func TestTaskStageDeliveryAcrossRestart(t *testing.T) {
	srv, s := setupMockScannerWith10Courses(t)
	defer srv.Close()
	path := filepath.Join(t.TempDir(), "settings")
	due := time.Date(2026, 12, 31, 17, 0, 0, 0, WIBLocation)
	courses := []Course{{Nomor: 42}}
	s.academic.taskCache[courseKey{42, 0}] = listEntry[TaskItem]{timestamp: time.Now(), items: []TaskItem{
		{Title: "Quiz", Deadline: due.Format("2006-01-02 15:04")},
		{Title: "Done", Submission: true, Deadline: due.Format("2006-01-02 15:04")},
	}}
	for _, hours := range []int{168, 72, 24, 1} {
		for i := range 2 {
			re := NewReminderEngine(s.auth, s.courses, s.academic, s.notifier)
			re.SetSettingsPath(path)
			if n := re.checkTaskReminders(t.Context(), due.Add(-time.Duration(hours)*time.Hour), courses, ReminderSettings{Stages: true}); n != 1-i {
				t.Fatal(hours, i, n)
			}
		}
	}
}
