package ethol

import (
	"context"
	"errors"
	"runtime"
	"time"
)

var errPartialScan = errors.New("sebagian operasi gagal")

type ScannerStatus struct {
	StartTime                         time.Time
	PartialScans, FailedNotifications uint64
	LastPoll                          time.Time
	PendingSubmissions                int
	PendingReads                      int64
	LastScanTime                      time.Time
	LastScanDuration                  time.Duration
	LastScanErr                       error
	LastAttended                      int
	ScanPlan                          ScanPlan
	TotalAttended                     int
	TodayAttended                     int
	Paused                            bool
	WorkerCount                       int
	MinDelay                          time.Duration
	MaxDelay                          time.Duration
	MinStagger                        time.Duration
	MaxStagger                        time.Duration
	User                              *UserInfo
	ActiveCourse                      string
	CourseCount                       int
	Goroutines                        int
	SuccessfulScans                   uint64
	FailedScans                       uint64
	SuccessfulSubmit                  uint64
	FailedSubmit                      uint64
}

func (s *Scanner) Status() ScannerStatus {
	s.statusMu.RLock()
	lastScanTime := s.lastScanTime
	lastScanDur := s.lastScanDur
	lastScanErr := s.lastScanErr
	lastAttended := s.lastAttended
	plan := s.currentPlan
	s.statusMu.RUnlock()

	if plan.Interval == 0 {
		plan = NextScanPlan(NowWIB(), nil)
	}

	minD, maxD := s.PresenceDelay()
	minS, maxS := s.WorkerStagger()

	totalAttended := 0
	todayAttended, pending := 0, 0
	if s.state != nil {
		totalAttended, todayAttended, pending = s.state.counts(TodayDate(NowWIB()))
	}

	var user *UserInfo
	if s.auth != nil {
		user = s.auth.User()
	}

	courseCount := 0
	activeCourse := "Tidak ada"
	if s.courses != nil {
		courseCount = s.courses.CachedCount()
		if s.academic != nil {
			if y, sem, ok := s.courses.CachedActivePeriod(); ok {
				cachedCourses := s.courses.CachedCourses()
				if active := s.academic.CachedActiveCourse(NowWIB(), y, sem, cachedCourses); active != nil {
					activeCourse = active.CourseName()
				}
			}
		}
	}

	status := ScannerStatus{
		PartialScans:       s.partialScans.Load(),
		PendingSubmissions: pending,
		StartTime:          s.startTime,
		LastScanTime:       lastScanTime,
		LastScanDuration:   lastScanDur,
		LastScanErr:        lastScanErr,
		LastAttended:       lastAttended,
		ScanPlan:           plan,
		TotalAttended:      totalAttended,
		TodayAttended:      todayAttended,
		Paused:             s.paused.Load(),
		WorkerCount:        s.concurr,
		MinDelay:           minD,
		MaxDelay:           maxD,
		MinStagger:         minS,
		MaxStagger:         maxS,
		User:               user,
		ActiveCourse:       activeCourse,
		CourseCount:        courseCount,
		Goroutines:         runtime.NumGoroutine(),
		SuccessfulScans:    s.successfulScans.Load(),
		FailedScans:        s.failedScans.Load(),
		SuccessfulSubmit:   s.successfulSubmit.Load(),
		FailedSubmit:       s.failedSubmit.Load(),
	}
	if s.notifier != nil {
		status.FailedNotifications = s.notifier.failedNotifications.Load()
	}
	if s.academic != nil {
		if ts := s.academic.lastPoll.Load(); ts != 0 {
			status.LastPoll = time.Unix(ts, 0).UTC()
		}
		status.PendingReads = s.academic.pendingReads.Load()
	}
	return status
}

func (s *Scanner) scanLocked(ctx context.Context, targetCourses []Course) (int, error) {
	scanStart := time.Now()
	attended, err := s.scanCoursesInternal(ctx, targetCourses)
	scanDur := time.Since(scanStart)

	s.statusMu.Lock()
	s.lastScanTime = scanStart
	s.lastScanDur = scanDur
	s.lastScanErr = err
	s.lastAttended = attended
	s.statusMu.Unlock()
	if err == nil {
		s.successfulScans.Add(1)
	} else {
		s.failedScans.Add(1)
		if errors.Is(err, errPartialScan) {
			s.partialScans.Add(1)
		}
	}

	return attended, err
}
