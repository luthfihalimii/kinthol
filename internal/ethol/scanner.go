package ethol

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"sync"
	"sync/atomic"
	"time"
)

type commandState struct {
	mu             sync.Mutex
	lastRelogin    time.Time
	lastRosterTime time.Time
	lastRosterMsg  string
}

type Scanner struct {
	auth             *AuthManager
	courses          *CourseManager
	presence         *PresenceEngine
	academic         *AcademicManager
	state            *StateManager
	notifier         *TelegramNotifier
	concurr          int
	lastMode         string
	startTime        time.Time
	scanMu           sync.Mutex
	statusMu         sync.RWMutex
	lastScanTime     time.Time
	lastScanDur      time.Duration
	lastScanErr      error
	lastAttended     int
	currentPlan      ScanPlan
	paused           atomic.Bool
	minDelay         time.Duration
	maxDelay         time.Duration
	delayMu          sync.RWMutex
	minStagger       time.Duration
	maxStagger       time.Duration
	staggerMu        sync.RWMutex
	cmdState         commandState
	serverDown       atomic.Bool
	authFailed       atomic.Bool
	successfulScans  atomic.Uint64
	failedScans      atomic.Uint64
	partialScans     atomic.Uint64
	successfulSubmit atomic.Uint64
	failedSubmit     atomic.Uint64

	reminders *ReminderEngine
}

func NewScanner(
	auth *AuthManager,
	courses *CourseManager,
	presence *PresenceEngine,
	academic *AcademicManager,
	state *StateManager,
	notifier *TelegramNotifier,
	concurrency int,
) *Scanner {
	if concurrency <= 0 {
		concurrency = 4
	}
	s := &Scanner{
		auth: auth, courses: courses, academic: academic, state: state, presence: presence, notifier: notifier,
		concurr:    concurrency,
		startTime:  time.Now(),
		minDelay:   2 * time.Second,
		maxDelay:   10 * time.Second,
		minStagger: 50 * time.Millisecond,
		maxStagger: 250 * time.Millisecond,
	}
	return s
}

// SetReminderEngine attaches the reminder engine so the /reminder command can
// inspect and update reminder settings.
func (s *Scanner) SetReminderEngine(re *ReminderEngine) {
	s.reminders = re
}

func (s *Scanner) NotifyStartup(ctx context.Context, version string) error {
	if s.notifier == nil {
		return nil
	}
	status := s.Status()
	return s.notifier.NotifyStartup(ctx, StartupInfo{
		Version:      version,
		User:         status.User,
		AutoPresence: s.presence != nil,
		WorkerCount:  status.WorkerCount,
		TotalRecords: status.TotalAttended,
		TodayRecords: status.TodayAttended,
		ScanInterval: status.ScanPlan.Interval,
		InScanWindow: status.ScanPlan.InWindow,
	})
}

func (s *Scanner) PresenceDelay() (time.Duration, time.Duration) {
	s.delayMu.RLock()
	defer s.delayMu.RUnlock()
	return s.minDelay, s.maxDelay
}

func (s *Scanner) calculateDelay() time.Duration {
	s.delayMu.RLock()
	minD, maxD := s.minDelay, s.maxDelay
	s.delayMu.RUnlock()

	if maxD <= 0 {
		return 0
	}
	if maxD <= minD {
		return minD
	}
	diff := maxD - minD
	// ponytail: uniform random jitter; upgrade to configurable distribution if required.
	return minD + time.Duration(rand.Int64N(int64(diff)+1))
}

func (s *Scanner) WorkerStagger() (time.Duration, time.Duration) {
	s.staggerMu.RLock()
	defer s.staggerMu.RUnlock()
	return s.minStagger, s.maxStagger
}

func (s *Scanner) calculateWorkerStagger() time.Duration {
	s.staggerMu.RLock()
	minD, maxD := s.minStagger, s.maxStagger
	s.staggerMu.RUnlock()

	if maxD <= 0 {
		return 0
	}
	if maxD <= minD {
		return minD
	}
	diff := maxD - minD
	// ponytail: uniform random jitter; upgrade to configurable distribution if required.
	return minD + time.Duration(rand.Int64N(int64(diff)+1))
}

func (s *Scanner) calculateScanInterval(base time.Duration) time.Duration {
	return calculateJitter(base, 0.15)
}

func prepareCourseQueue(courses []Course, activeNomor int) []Course {
	queue := make([]Course, len(courses))
	copy(queue, courses)
	if len(queue) <= 1 {
		return queue
	}

	startIdx := 0
	if activeNomor > 0 {
		for i, c := range queue {
			if c.Nomor == activeNomor {
				if i > 0 {
					activeCourse := queue[i]
					copy(queue[1:i+1], queue[0:i])
					queue[0] = activeCourse
				}
				startIdx = 1
				break
			}
		}
	}

	// ponytail: uniform shuffle for remaining courses; preserves active course priority at index 0.
	toShuffle := queue[startIdx:]
	rand.Shuffle(len(toShuffle), func(i, j int) {
		toShuffle[i], toShuffle[j] = toShuffle[j], toShuffle[i]
	})

	return queue
}

func (s *Scanner) ScanOnce(ctx context.Context) (int, error) {
	return s.ScanCourses(ctx, nil)
}

func (s *Scanner) TryScanOnce(ctx context.Context) (int, bool, error) {
	return s.TryScanCourses(ctx, nil)
}

func (s *Scanner) TryScanCourses(ctx context.Context, targetCourses []Course) (int, bool, error) {
	if s.presence == nil {
		return 0, false, errors.New("auto-presence is disabled")
	}

	if !s.scanMu.TryLock() {
		return 0, true, nil
	}
	defer s.scanMu.Unlock()

	attended, err := s.scanLocked(ctx, targetCourses)
	return attended, false, err
}

func (s *Scanner) ScanCourses(ctx context.Context, targetCourses []Course) (int, error) {
	if s.presence == nil {
		return 0, errors.New("auto-presence is disabled")
	}

	s.scanMu.Lock()
	defer s.scanMu.Unlock()

	return s.scanLocked(ctx, targetCourses)
}

func (s *Scanner) scanCoursesInternal(ctx context.Context, targetCourses []Course) (int, error) {
	if err := s.auth.EnsureSession(ctx); err != nil {
		return 0, fmt.Errorf("ensure session: %w", err)
	}

	var courses []Course
	if len(targetCourses) > 0 {
		courses = targetCourses
	} else {
		var err error
		courses, err = s.courses.GetCourses(ctx)
		if err != nil {
			return 0, fmt.Errorf("get courses: %w", err)
		}
	}
	if len(courses) == 0 {
		slog.Debug("No courses to scan")
		return 0, nil
	}

	activeNomor := 0
	if s.academic != nil {
		tahun, semester, _ := s.courses.ActivePeriod(ctx)
		if active := s.academic.GetActiveCourse(ctx, NowWIB(), tahun, semester, courses); active != nil {
			activeNomor = active.Nomor
		}
	}
	courseQueue := prepareCourseQueue(courses, activeNomor)

	results := s.checkCourses(ctx, courseQueue)
	if err := ctx.Err(); err != nil {
		return 0, err
	}

	attendedCount := 0
	todayStr := TodayDate(NowWIB())

	var failures []error
	var pending []PendingSubmission
	if s.state != nil {
		pending = s.state.Pending()
	}
	handled := make(map[string]bool, len(pending))
	for _, p := range pending {
		handled[p.Key] = true
	}
	failedChecks := 0
	for res := range results {
		if res.err != nil {
			failedChecks++
			failures = append(failures, res.err)
			slog.Warn("Failed checking course presence", "course", res.course.CourseName(), "error", res.err)
			continue
		}
		if !res.open || res.key == "" || handled[res.key] {
			continue
		}
		handled[res.key] = true

		todayKey := todayStr + "_" + res.key
		if s.state.Has(res.key) || s.state.Has(todayKey) {
			slog.Debug("Active presence already recorded", "course", res.course.CourseName())
			continue
		}

		slog.Info("Open presence discovered!", "course", res.course.CourseName())

		if delay := s.calculateDelay(); delay > 0 {
			slog.Info("Delaying presence submission...", "course", res.course.CourseName(), "delay", delay)
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return attendedCount, ctx.Err()
			case <-timer.C:
			}
		}

		user := s.auth.User()
		studentID := 0
		if user != nil {
			studentID = user.Nomor
		}

		sub, submitErr := withAuthRetry(ctx, s.auth, func() (submitResult, error) {
			msg, isSuccess, err := s.presence.Submit(ctx, res.course, res.key, studentID)
			return submitResult{msg: msg, isSuccess: isSuccess}, err
		})
		msg, isSuccess := sub.msg, sub.isSuccess

		if submitErr != nil {
			s.failedSubmit.Add(1)
			slog.Error("Failed to submit presence", "course", res.course.CourseName(), "error", submitErr)
			failures = append(failures, submitErr, s.enqueuePending(res.course, res.key))
			continue
		}

		if isSuccess {
			s.successfulSubmit.Add(1)
			if err := s.recordPresenceSuccess(ctx, res.course, res.key, msg); err != nil {
				failures = append(failures, err)
			} else {
				attendedCount++
			}
		} else {
			slog.Warn("Presence response status not recognized as success", "course", res.course.CourseName())
			s.failedSubmit.Add(1)
			failures = append(failures, errors.New("presensi belum terkonfirmasi"), s.enqueuePending(res.course, res.key))
		}
	}

	retried, retryErr := s.retryPending(ctx, pending)
	attendedCount += retried
	if retryErr != nil {
		failures = append(failures, retryErr)
	}

	if s.academic != nil {
		s.academic.SweepExpired()
	}

	s.cmdState.mu.Lock()
	if !s.cmdState.lastRosterTime.IsZero() && time.Since(s.cmdState.lastRosterTime) >= 20*time.Second {
		s.cmdState.lastRosterMsg = ""
	}
	s.cmdState.mu.Unlock()

	if len(failures) > 0 {
		kind := errPartialScan
		if failedChecks == len(courseQueue) {
			kind = errors.New("semua pemeriksaan gagal")
		}
		return attendedCount, fmt.Errorf("%w: %w", kind, errors.Join(failures...))
	}
	return attendedCount, ctx.Err()
}

// recordPresenceSuccess persists a recorded presence and notifies the user.
func (s *Scanner) recordPresenceSuccess(ctx context.Context, c Course, key, msg string) error {
	if s.state == nil {
		return errors.New("missing state store")
	}
	slog.Info("Presence recorded successfully", "course", c.CourseName())

	timeStr := NowWIB().Format("15:04")
	rec := PresenceRecord{
		Key:        TodayDate(NowWIB()) + "_" + key,
		CourseName: c.CourseName(),
		Dosen:      c.Dosen,
		Time:       timeStr,
	}
	rawRec := PresenceRecord{
		Key:        key,
		CourseName: c.CourseName(),
		Dosen:      c.Dosen,
		Time:       timeStr,
	}
	if err := s.state.AddRecord(rawRec, rec); err != nil {
		slog.Error("Failed to persist presence state", "course", c.CourseName(), "error", err)
		return err
	}
	if s.academic != nil {
		s.academic.InvalidateAttendanceCache()
	}

	respText := msg
	if s.academic != nil {
		if attendees, _, total, rErr := s.academic.GetAttendanceRoster(ctx, c, key); rErr == nil && len(attendees) > 0 {
			if total > 0 {
				respText = fmt.Sprintf("%s (%d/%d hadir)", msg, len(attendees), total)
			} else {
				respText = fmt.Sprintf("%s (%d hadir)", msg, len(attendees))
			}
		}
	}
	if s.notifier != nil {
		_ = s.notifier.NotifyPresenceSuccess(ctx, c.CourseName(), c.Dosen, key, respText)
	}
	return nil
}

func (s *Scanner) scanPlanSchedule(ctx context.Context, tahun, semester int) ([]ScheduleItem, bool) {
	items, err := withAuthRetry(ctx, s.auth, func() ([]ScheduleItem, error) {
		return s.academic.GetSchedule(ctx, tahun, semester)
	})
	if err != nil {
		// Unknown windows: use the background interval so a broken schedule
		// endpoint cannot trigger full-course scans every active cycle.
		slog.Warn("Failed to get schedule for scan plan, falling back to background interval", "error", err)
		return nil, false
	}
	return items, true
}

func (s *Scanner) computeScanPlan(ctx context.Context, now time.Time) ScanPlan {
	if s.academic == nil || s.courses == nil {
		return NextScanPlan(now, nil)
	}

	type period struct {
		tahun, semester int
	}
	p, err := withAuthRetry(ctx, s.auth, func() (period, error) {
		tahun, semester, err := s.courses.ActivePeriod(ctx)
		return period{tahun, semester}, err
	})
	if err != nil {
		slog.Warn("Failed to get active period for scan plan", "error", err)
		return NextScanPlan(now, nil)
	}

	items, ok := s.scanPlanSchedule(ctx, p.tahun, p.semester)
	if !ok {
		return ScanPlan{
			Interval: BackgroundInterval,
			Courses:  nil,
			InWindow: false,
		}
	}

	courses, err := withAuthRetry(ctx, s.auth, func() ([]Course, error) {
		return s.courses.GetCourses(ctx)
	})
	if err != nil {
		slog.Warn("Failed to get courses for scan plan", "error", err)
		return NextScanPlan(now, nil)
	}

	windows := ComputeScanWindows(items, courses, now)
	return NextScanPlan(now, windows)
}

func (s *Scanner) Run(ctx context.Context) error {
	if s.presence == nil {
		slog.Info("Auto-presence daemon loop disabled")
		<-ctx.Done()
		return nil
	}

	slog.Info("Starting auto-presence daemon loop")

	for {
		select {
		case <-ctx.Done():
			slog.Info("Auto-presence daemon loop stopped")
			return nil
		default:
		}

		now := NowWIB()
		plan := s.computeScanPlan(ctx, now)

		s.statusMu.Lock()
		s.currentPlan = plan
		s.statusMu.Unlock()

		modeName := "BACKGROUND"
		if plan.InWindow {
			modeName = "AKTIF"
		}
		if modeName != s.lastMode {
			slog.Info("Operational mode changed", "mode", modeName, "interval", plan.Interval, "courses", len(plan.Courses))
			s.lastMode = modeName
		}
		devLog("Scan plan evaluated", "in_window", plan.InWindow, "interval", plan.Interval, "courses", len(plan.Courses))

		if s.paused.Load() {
			slog.Debug("Auto-presence scanner is paused, skipping cycle")
		} else {
			scanStart := time.Now()
			attended, err := s.ScanCourses(ctx, plan.Courses)
			if err != nil {
				slog.Error("Scan cycle error", "error", err)
				s.handleScanError(ctx, err)
			} else {
				s.handleScanSuccess(ctx)
				if attended > 0 {
					slog.Info("Scan cycle completed", "attended", attended, "duration", time.Since(scanStart))
				}
			}
		}

		waitInterval := plan.Interval
		if plan.InWindow || plan.Interval >= BackgroundInterval {
			waitInterval = s.calculateScanInterval(plan.Interval)
		}

		timer := time.NewTimer(waitInterval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil
		case <-timer.C:
		}
	}
}

func (s *Scanner) handleScanError(ctx context.Context, err error) {
	if s.notifier == nil || err == nil {
		return
	}
	if isAuthFailure(err) {
		if !s.authFailed.Swap(true) {
			_ = s.notifier.NotifyAuthFailure(ctx, err)
		}
		return
	}
	if !s.serverDown.Swap(true) {
		_ = s.notifier.NotifyServerError(ctx, err)
	}
}

func (s *Scanner) handleScanSuccess(ctx context.Context) {
	s.authFailed.Store(false)
	if s.serverDown.Swap(false) && s.notifier != nil {
		_ = s.notifier.NotifyServerRecovery(ctx)
	}
}

// isAuthFailure reports whether err stems from expired or invalid credentials.
// Auth endpoints wrap their failures in ErrUnauthorized (see unauthorizedStatus),
// so detection relies on errors.Is rather than string matching.
func isAuthFailure(err error) bool {
	return errors.Is(err, ErrUnauthorized)
}
