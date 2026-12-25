package ethol

import (
	"context"
	"errors"
	"log/slog"
	"time"
)

const (
	pendingMaxAttempts = 5
	pendingMaxAge      = 30 * time.Minute
)

func (s *Scanner) enqueuePending(c Course, key string) error {
	if s.state == nil || key == "" {
		return errors.New("invalid pending record")
	}
	p := PendingSubmission{
		Key:         key,
		CourseNomor: c.Nomor,
		JenisSchema: c.JenisSchema,
		KuliahAsal:  c.KuliahAsal,
		CourseName:  c.CourseName(),
		Dosen:       c.Dosen,
	}
	return s.state.AddPending(p)
}

// retryPending resubmits queued presence keys that failed earlier, giving up
// after pendingMaxAttempts or pendingMaxAge.
func (s *Scanner) retryPending(ctx context.Context, pend []PendingSubmission) (int, error) {
	if len(pend) == 0 || s.presence == nil {
		return 0, nil
	}

	now := NowWIB()
	studentID := 0
	if user := s.auth.User(); user != nil {
		studentID = user.Nomor
	}

	var failures []error
	retried := 0
	for _, p := range pend {
		if ctx.Err() != nil {
			return retried, ctx.Err()
		}
		if s.state.Has(p.Key) || s.state.Has(TodayDate(now)+"_"+p.Key) {
			if e := s.state.RemovePending(p.Key); e != nil {
				failures = append(failures, e)
			}
			continue
		}
		age := now.Sub(time.Unix(p.FirstSeen, 0).In(WIBLocation))
		if p.Attempts >= pendingMaxAttempts || age > pendingMaxAge {
			slog.Warn("Dropping pending presence submission", "attempts", p.Attempts, "age", age.Round(time.Second))
			if e := s.state.RemovePending(p.Key); e != nil {
				failures = append(failures, e)
			}
			continue
		}

		course := Course{
			Nomor:          p.CourseNomor,
			JenisSchema:    p.JenisSchema,
			KuliahAsal:     p.KuliahAsal,
			NamaMatakuliah: p.CourseName,
			Dosen:          p.Dosen,
		}
		sub, err := withAuthRetry(ctx, s.auth, func() (submitResult, error) {
			msg, isSuccess, err := s.presence.Submit(ctx, course, p.Key, studentID)
			return submitResult{msg: msg, isSuccess: isSuccess}, err
		})
		msg, isSuccess := sub.msg, sub.isSuccess

		if err != nil {
			failures = append(failures, err)
			s.failedSubmit.Add(1)
			slog.Warn("Pending presence retry failed", "error", err)
			p.Attempts++
			if e := s.state.AddPending(p); e != nil {
				failures = append(failures, e)
			}
			continue
		}
		if isSuccess {
			s.successfulSubmit.Add(1)
			if e := s.recordPresenceSuccess(ctx, course, p.Key, msg); e != nil {
				failures = append(failures, e)
				continue
			}
			retried++
			if e := s.state.RemovePending(p.Key); e != nil {
				failures = append(failures, e)
			}
		} else {
			failures = append(failures, errors.New("presensi belum terkonfirmasi"))
			s.failedSubmit.Add(1)
			p.Attempts++
			if e := s.state.AddPending(p); e != nil {
				failures = append(failures, e)
			}
		}
	}
	return retried, errors.Join(failures...)
}

// submitResult carries the two non-error values returned by PresenceEngine.Submit
// through withAuthRetry.
type submitResult struct {
	msg       string
	isSuccess bool
}
