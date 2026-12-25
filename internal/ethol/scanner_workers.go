package ethol

import (
	"context"
	"sync"
	"time"
)

type checkResult struct {
	course Course
	key    string
	open   bool
	err    error
}

func (s *Scanner) checkCourses(ctx context.Context, courseQueue []Course) <-chan checkResult {
	jobs := make(chan Course, len(courseQueue))
	results := make(chan checkResult, len(courseQueue))

	var wg sync.WaitGroup
	workers := s.concurr
	if workers > len(courseQueue) {
		workers = len(courseQueue)
	}
	devLog("Dispatching scan workers", "courses", len(courseQueue), "workers", workers)

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for c := range jobs {
				if stagger := s.calculateWorkerStagger(); stagger > 0 {
					timer := time.NewTimer(stagger)
					select {
					case <-ctx.Done():
						timer.Stop()
						return
					case <-timer.C:
					}
				}
				res, err := withAuthRetry(ctx, s.auth, func() (checkResult, error) {
					key, open, err := s.presence.CheckCourse(ctx, c)
					return checkResult{course: c, key: key, open: open}, err
				})
				res.err = err
				results <- res
			}
		}()
	}

	for _, c := range courseQueue {
		jobs <- c
	}
	close(jobs)

	wg.Wait()
	close(results)

	return results
}
