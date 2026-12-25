package ethol

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/synctest"
	"time"
)

func TestAcademicConcurrentMissAndCancellation(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) == 1 {
			close(started)
		}
		<-release
		fmt.Fprint(w, "[]")
	}))
	defer srv.Close()
	am := NewAcademicManager(srv.Client(), srv.URL, time.Hour)
	fetch := func(ctx context.Context, schema int) error {
		_, err := am.GetPendingTasks(ctx, []Course{{Nomor: 5, JenisSchema: schema}})
		return err
	}
	results := make(chan error, 2)
	go func() { results <- fetch(t.Context(), 1) }()
	<-started
	go func() { results <- fetch(t.Context(), 1) }()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	err := fetch(ctx, 1)
	close(release)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("waiting caller: %v", err)
	}
	for range 2 {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
	if err := fetch(t.Context(), 2); err != nil {
		t.Fatal(err)
	}
	if hits.Load() != 2 {
		t.Fatalf("expected one request per schema, got %d", hits.Load())
	}
}

func TestServiceFailures(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		fmt.Fprint(w, "bad request")
	}))
	defer srv.Close()
	for _, mode := range []string{"bad URL", "HTTP 400", "canceled"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			base := srv.URL
			if mode == "bad URL" {
				base = "://invalid"
			}
			if mode == "canceled" {
				cancel()
			}
			client := srv.Client()
			am := NewAcademicManager(client, base, time.Minute)
			tn := NewTelegramNotifier(client, base, "private-token", "123")
			pe := NewPresenceEngine(client, base)
			auth := NewAuthManager(client, base, "user", "test")
			c := Course{Nomor: 1}
			expect := func(err error) {
				t.Helper()
				if err == nil {
					t.Error("unexpected success")
				}
			}
			_, err := auth.Login(ctx)
			expect(err)
			_, err = auth.fetchUserInfo(ctx)
			expect(err)
			_, _, err = pe.CheckCourse(ctx, c)
			expect(err)
			_, _, err = pe.Submit(ctx, c, "key", 1)
			expect(err)
			_, _, _, err = am.GetAttendanceRoster(ctx, c, "key")
			expect(err)
			_, err = am.fetchStudentHistory(ctx, c, 1)
			expect(err)
			_, err = am.fetchLecturerHistory(ctx, c, 2025, 1)
			expect(err)
			if _, _, ok := am.fetchBerandaStats(ctx, 2025, 1); ok {
				t.Error("accepted invalid attendance")
			}
			_, err = am.FormatAttendanceCSV(ctx, NowWIB(), 2025, 1, 1, []Course{c})
			expect(err)
			_, err = am.FormatAttendanceStatsText(ctx, NowWIB(), 2025, 1, 1, []Course{c})
			expect(err)
			_, err = am.FormatTasksText(ctx, []Course{c})
			expect(err)
			_, err = am.FormatMaterialsText(ctx, []Course{c})
			expect(err)
			_, err = am.FormatExamsText(ctx, 2025, 1)
			expect(err)
			_, err = am.FormatAnnouncementsText(ctx)
			expect(err)
			_, err = am.FormatScheduleText(ctx, NowWIB(), 2025, 1)
			expect(err)
			expect(am.InitNotificationBaseline(ctx))
			expect(am.PollNotifications(ctx, nil, nil, nil))
			expect(am.markNotificationRead(ctx, "1"))
			_, err = tn.fetchUpdates(ctx, 0)
			expect(err)
			expect(tn.DeleteMessages(ctx, []int64{2}))
			expect(tn.SendChatAction(ctx, "typing", 1))
			expect(tn.SendDocument(ctx, "export.csv", []byte("test"), "report", 2))
			expect(tn.answerCallbackQuery(ctx, "a", "hello"))
			expect(tn.EditMessageText(ctx, 1, "text", nil))
			expect(tn.NotifyStartup(ctx, StartupInfo{}))
			expect(tn.NotifyAuthFailure(ctx, errors.New("unauthorized")))
			expect(tn.NotifyServerError(ctx, errors.New("unavailable")))
			expect(tn.NotifyServerRecovery(ctx))
			s := NewScanner(auth, nil, pe, am, nil, tn, 0)
			if got := s.Status().FailedNotifications; got != 4 {
				t.Errorf("failed notifications %d", got)
			}
		})
	}
}

func TestReminderCommandsAndDigest(t *testing.T) {
	srv, s := setupMockScannerWith10Courses(t)
	defer srv.Close()
	ctx := t.Context()
	r := NewReminderEngine(s.auth, s.courses, s.academic, s.notifier)
	s.SetReminderEngine(r)
	path := filepath.Join(t.TempDir(), "settings")
	r.SetSettingsPath(path)
	for _, args := range []string{"show", "off", "on", "class off", "task on", "digest ya", "day 7", "day 1", "hour 7", "window 36", "lead 10", "day senin"} {
		if reply := s.HandleTelegramCommand(ctx, "/reminder", args); !strings.Contains(reply, "PENGATURAN") {
			t.Errorf("%q: %s", args, reply)
		}
	}
	before := r.Settings()
	for _, args := range []string{"day 9", "day nope", "hour 24", "lead 0", "window -1", "foo", "task maybe"} {
		if reply := s.handleReminderCommand(args); strings.Contains(reply, "PENGATURAN") || r.Settings() != before {
			t.Errorf("accepted %q", args)
		}
	}
	now := time.Date(2026, 9, 7, 9, 0, 0, 0, WIBLocation)
	r.now = func() time.Time { return now }
	if sent := r.CheckOnce(ctx); sent != 1 {
		t.Fatalf("digest count %d", sent)
	}
	if sent := r.CheckOnce(ctx); sent != 0 {
		t.Fatal("duplicate digest")
	}
	reloaded := NewReminderEngine(s.auth, s.courses, s.academic, s.notifier)
	reloaded.SetSettingsPath(path)
	reloaded.now = r.now
	if reloaded.Settings() != before || reloaded.CheckOnce(ctx) != 0 {
		t.Fatal("digest history lost after restart")
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	reloaded.Run(canceled, 0)
	r.SetSettingsPath(filepath.Join(path, "not-a-directory"))
	if reply := s.handleReminderCommand("off"); !strings.Contains(reply, "Gagal") || r.Settings() != before {
		t.Fatal("settings changed after failed save")
	}
}

func TestRunAndPendingCleanup(t *testing.T) {
	srv, s := setupMockScannerWith10Courses(t)
	defer srv.Close()
	for _, p := range []PendingSubmission{{Key: "expired", FirstSeen: 1}, {Key: "limit", Attempts: pendingMaxAttempts}, {Key: "done"}} {
		if err := s.state.AddPending(p); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.state.AddRecord(PresenceRecord{Key: "done"}); err != nil {
		t.Fatal(err)
	}
	if s.Status().PendingSubmissions != 3 {
		t.Fatal("pending count")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- s.Run(ctx) }()
	for s.Status().SuccessfulScans == 0 && ctx.Err() == nil {
		time.Sleep(time.Millisecond)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if st := s.Status(); st.SuccessfulScans == 0 || st.PendingSubmissions != 0 {
		t.Fatalf("scans=%d pending=%d error=%v", st.SuccessfulScans, st.PendingSubmissions, st.LastScanErr)
	}
	if err := s.Run(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestInvalidPersistentFiles(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state")
	for _, body := range []string{"{\"records\":{\"\":{\"key\":\"\"}}}", "{\"attended_keys\":[\"\"]}", "{\"pending\":[{\"key\":\"a\",\"attempts\":-1}]}"} {
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := NewStateManager(path); err == nil {
			t.Error("accepted corrupt state")
		}
	}
	if err := os.WriteFile(path, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	am := NewAcademicManager(http.DefaultClient, "", time.Minute)
	if err := am.LoadNotificationHistory(path); err == nil {
		t.Fatal("accepted corrupt notifications")
	}
	tn := NewTelegramNotifier(http.DefaultClient, "", "", "")
	tn.SetUpdateOffsetPath(path)
	if tn.loadUpdateOffset() != 0 {
		t.Error("accepted corrupt offset")
	}
	if err := tn.saveUpdateOffset(70); err != nil || tn.loadUpdateOffset() != 70 {
		t.Fatal("offset roundtrip", err)
	}
}

func FuzzClock(f *testing.F) {
	for _, s := range []string{"08:59", "18.30", "24:00", "00:60", "x:0", "1:x", ":", ""} {
		f.Add(s)
	}
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, WIBLocation)
	f.Fuzz(func(t *testing.T, s string) {
		got, err := parseClockToTime(s, base)
		if err == nil && (got.Before(base) || !got.Before(base.Add(24*time.Hour))) {
			t.Fatalf("clock %q changes date", s)
		}
	})
}

func TestMalformedUpstreams(t *testing.T) {
	for _, status := range []int{200, 401, 503} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(r.URL.Path, "belum-baca") {
					fmt.Fprint(w, "{\"jumlah\":1}")
					return
				}
				w.WriteHeader(status)
				if status == 200 {
					fmt.Fprint(w, "{")
				}
			}))
			defer srv.Close()
			ctx := t.Context()
			am := NewAcademicManager(srv.Client(), srv.URL, time.Minute)
			_, err := am.fetchUnreadNotifications(ctx)
			if err == nil || errors.Is(err, ErrUnauthorized) != (status == 401) {
				t.Error("unexpected notification error", err)
			}
			tn := NewTelegramNotifier(srv.Client(), srv.URL, "test", "123")
			if _, err = tn.fetchUpdates(ctx, 0); err == nil {
				t.Error("accepted invalid updates")
			}
			if status == 503 {
				return
			}
			c := Course{Nomor: 1}
			if _, _, _, err = am.GetAttendanceRoster(ctx, c, "key"); err == nil {
				t.Error("accepted invalid roster")
			}
			if _, err = am.fetchLecturerHistory(ctx, c, 2026, 1); err == nil {
				t.Error("accepted invalid history")
			}
			if _, err = am.fetchStudentHistory(ctx, c, 1); err == nil {
				t.Error("accepted invalid student history")
			}
			pe := NewPresenceEngine(srv.Client(), srv.URL)
			if _, _, err = pe.CheckCourse(ctx, c); err == nil {
				t.Error("accepted invalid response")
			}
			if _, _, err = pe.Submit(ctx, c, "key", 1); err == nil {
				t.Error("accepted invalid submission")
			}
		})
	}
}

func TestTelegramCallbackLifecycle(t *testing.T) {
	var fail atomic.Bool
	var acks atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "answerCallbackQuery") {
			acks.Add(1)
			fmt.Fprint(w, "{\"ok\":true}")
			return
		}
		if fail.Load() {
			w.WriteHeader(400)
			return
		}
		fmt.Fprint(w, "{\"ok\":true,\"result\":{\"message_id\":77}}")
	}))
	defer srv.Close()
	tn := NewTelegramNotifier(srv.Client(), srv.URL, "test", "123")
	tn.SetAllowedUsers([]int64{123})
	tn.SetThreadIDs(11, 12)
	defer tn.deleteWg.Wait()
	calls := 0
	handle := func(context.Context, string, string) string {
		calls++
		return strings.Repeat("a", maxTelegramMessageLen+5)
	}
	cb := &tgCallbackQuery{ID: "one", From: tgUser{ID: 123}, Data: "not a command"}
	process := func() { tn.processUpdate(t.Context(), tgUpdate{CallbackQuery: cb}, handle) }
	process()
	cb.Data = "/help"
	cb.From.ID = 999
	process()
	cb.From.ID = 123
	cb.Message = &tgMessage{MessageID: 12, Chat: tgChat{ID: 123}, MessageThreadID: 11}
	tn.activeMsgID = 8
	process()
	if calls != 1 || tn.activeMsgID != 12 || len(tn.extraMsgIDs) != 1 {
		t.Fatalf("callback calls=%d active=%d extra=%v", calls, tn.activeMsgID, tn.extraMsgIDs)
	}
	fail.Store(true)
	cb.Message.MessageID = 13
	process()
	if calls != 2 || len(tn.extraMsgIDs) == 0 {
		t.Error("failed edit lost cleanup queue")
	}
	tn.rateLimiter = newChatRateLimiter(1, 0)
	tn.rateLimiter.Allow(time.Now(), time.Second)
	process()
	process()
	if calls != 2 || acks.Load() < 4 {
		t.Errorf("calls=%d acknowledgements=%d", calls, acks.Load())
	}
}

func TestAcademicRenderingAndExport(t *testing.T) {
	srv, s := setupMockScannerWith10Courses(t)
	defer srv.Close()
	ctx := t.Context()
	if reply := s.HandleTelegramCommand(ctx, "/export", ""); !strings.Contains(reply, "CSV") {
		t.Error(reply)
	}
	s.notifier = nil
	if reply := s.HandleTelegramCommand(ctx, "/export", ""); !strings.Contains(reply, "tidak dikonfigurasi") {
		t.Error(reply)
	}
	s.presence = nil
	if reply := s.HandleTelegramCommand(ctx, "/presensi_kelas", ""); !strings.Contains(reply, "tidak tersedia") {
		t.Error(reply)
	}
	roster := []RosterItem{{NRP: "123"}, {Nama: "<student>"}}
	text := FormatRosterText(Course{}, "k", roster, roster, 4)
	if strings.Count(text, "&lt;student&gt;") != 2 || strings.Count(text, "123") != 2 {
		t.Error(text)
	}
	for i, name := range []string{"Senin", "Selasa", "Rabu", "Kamis", "Jumat", "Sabtu", "Ahad", "invalid"} {
		item := ScheduleItem{Hari: name, Matakuliah: map[string]any{"matakuliah": "A"}}
		if item.DayValue() != i+1 || item.CourseName() != "A" {
			t.Error(name)
		}
	}
	if (ScheduleItem{Kuliah: 3}).CourseName() != "Kuliah #3" {
		t.Error("lost course number")
	}
}

func TestExamFallbackOrder(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "[{\"matakuliah\":\"Z\"},{\"matakuliah\":\"A\"},{\"ujian\":{\"mulai\":\"09:00\"}},{\"ujian\":{\"mulai\":\"08:00\"}},{}]")
	}))
	defer srv.Close()
	am := NewAcademicManager(srv.Client(), srv.URL, time.Hour)
	exams, err := am.GetExams(t.Context(), 2026, 1, 1)
	if err != nil || len(exams) != 5 || exams[0].Ujian.Mulai != "08:00" || exams[4].CourseName() != "Z" {
		t.Fatal(exams, err)
	}
	if text := formatExamsText(exams, nil); !strings.Contains(text, "Mata Kuliah") || !strings.Contains(text, "09:00") {
		t.Error(text)
	}
}

func TestDigestTaskLimitAndSchedule(t *testing.T) {
	srv, s := setupMockScannerWith10Courses(t)
	defer srv.Close()
	ctx := t.Context()
	courses, err := s.courses.GetCourses(ctx)
	if err != nil {
		t.Fatal(err)
	}
	r := NewReminderEngine(s.auth, s.courses, s.academic, s.notifier)
	now := time.Date(2026, 9, 7, 7, 0, 0, 0, WIBLocation)
	for i, c := range courses {
		deadline := "2026-09-08 10:00"
		if i == 0 {
			deadline = "unknown"
		}
		s.academic.taskCache[courseKey{c.Nomor, c.JenisSchema}] = listEntry[TaskItem]{items: []TaskItem{{Title: "<A>", Deadline: deadline}}, timestamp: time.Now()}
	}
	digest, err := r.buildDigest(ctx, now, 2024, 1, courses)
	if err != nil || strings.Count(digest, "&lt;A&gt;") != 5 || !strings.Contains(digest, "lainnya") {
		t.Fatal(digest, err)
	}
	if n := r.maybeWeeklyDigest(ctx, now, 2024, 1, courses, ReminderSettings{DigestDay: 2}); n != 0 {
		t.Fatal("digest sent on wrong weekday")
	}
}

func TestSessionValidation(t *testing.T) {
	client, err := NewHTTPClient()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "session")
	urls := []string{":", "https://example.invalid"}
	if err := SaveCookies(client.Jar, path, urls, "user", "test"); err == nil {
		t.Fatal("saved empty session")
	}
	for _, raw := range []string{"{", "{}", "{\"Login\":\"user\",\"NRP\":\"abc\",\"Cookies\":{\"https://example.invalid\":[null]}}"} {
		if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadCookies(client.Jar, path, urls, "user"); err == nil {
			t.Fatalf("accepted %s", raw)
		}
	}
	if _, _, err := extractCASForm(strings.NewReader("<html></html>")); err == nil {
		t.Fatal("accepted missing login form")
	}
}

func FuzzCASForm(f *testing.F) {
	f.Add("<form id='fm1' action='/login'><input name='execution' value='a'>")
	f.Add("invalid")
	f.Fuzz(func(t *testing.T, raw string) {
		_, fields, err := extractCASForm(strings.NewReader(raw))
		if err == nil && fields == nil {
			t.Fatal("missing field map")
		}
	})
}

func TestTelegramPollBackoffAndReset(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		var calls []time.Time
		client := &http.Client{Transport: &testRoundTripper{fn: func(*http.Request) (*http.Response, error) {
			calls = append(calls, time.Now())
			switch len(calls) {
			case 8:
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":true,"result":[]}`))}, nil
			case 10:
				cancel()
			}
			return nil, &net.DNSError{Err: "offline"}
		}}}
		NewTelegramNotifier(client, "https://example.invalid", "token", "1").StartCommandPoller(ctx, nil)
		for i, sec := range []int{3, 6, 12, 24, 48, 60, 60, 0, 3} {
			want := time.Duration(sec) * time.Second
			if got := calls[i+1].Sub(calls[i]); got < want*8/10 || got > want*12/10 {
				t.Fatalf("poll %d delay %v, expected %v with jitter", i, got, want)
			}
		}
	})
}

func TestNotificationPollerRecoversAfterOutage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 4*time.Hour)
		defer cancel()
		start := time.Now()
		calls := 0
		client := &http.Client{Timeout: time.Second, Transport: &testRoundTripper{fn: func(req *http.Request) (*http.Response, error) {
			calls++
			switch calls {
			case 1:
				return nil, &net.DNSError{Err: "offline"}
			case 2:
				return nil, syscall.ENETUNREACH
			case 3:
				<-req.Context().Done()
				return nil, req.Context().Err()
			}
			if time.Since(start) < 3*time.Hour {
				return &http.Response{StatusCode: 503, Body: http.NoBody}, nil
			}
			cancel()
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"jumlah":0}`))}, nil
		}}}
		am := NewAcademicManager(client, "https://example.invalid", time.Minute)
		am.StartNotificationPoller(ctx, 15*time.Minute, nil, nil, nil, nil)
		if !am.notifBaselineDone || am.lastPoll.Load() < start.Add(3*time.Hour).Unix() || calls < 11 {
			t.Fatalf("failed to recover after %d polls", calls)
		}
	})
}

func TestInterruptedStateWritePreservesBackup(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	sm, err := NewStateManager(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = sm.AddRecord(PresenceRecord{Key: "saved"}); err != nil {
		t.Fatal(err)
	}
	if err = sm.AddPending(PendingSubmission{Key: "queued", Attempts: 2}); err != nil {
		t.Fatal(err)
	}
	backup, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, failure := range []error{syscall.ENOSPC, os.ErrPermission} {
		err = writeAtomic(path, func(f *os.File) error {
			if _, e := f.WriteString("{"); e != nil {
				return e
			}
			return failure
		})
		if !errors.Is(err, failure) {
			t.Fatal(err)
		}
		data, e := os.ReadFile(path)
		if e != nil || string(data) != string(backup) {
			t.Fatal("last snapshot changed on failed write", e)
		}
	}
	if err = sm.AddRecord(PresenceRecord{Key: "new"}); err != nil {
		t.Fatal(err)
	}
	if err = writeFileAtomic(path, backup); err != nil {
		t.Fatal(err)
	}
	restored, err := NewStateManager(path)
	if err != nil {
		t.Fatal(err)
	}
	queue := restored.Pending()
	if !restored.Has("saved") || restored.Has("new") || len(queue) != 1 || queue[0].Attempts != 2 || queue[0].Key != "queued" {
		t.Fatal("backup did not restore records and retry queue")
	}
}
