package ethol

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type attendanceCacheEntry struct {
	stats     *AttendanceStats
	timestamp time.Time
}

type listEntry[T any] struct {
	items     []T
	timestamp time.Time
}

type circuit struct {
	failures int
	retryAt  time.Time
}

type AcademicManager struct {
	OnPollHealth           func(context.Context, string) error
	circuits               map[string]circuit
	hits, misses           atomic.Uint64
	attendanceVersion      uint64
	lastPoll, pendingReads atomic.Int64
	loading                map[string]chan struct{}
	mu                     sync.RWMutex
	client                 *http.Client
	baseURL                string
	ttl                    time.Duration
	scheduleCache          map[string]listEntry[ScheduleItem]
	taskCache              map[courseKey]listEntry[TaskItem]
	materialCache          map[courseKey]listEntry[MaterialItem]
	videoCache             map[courseKey]listEntry[VideoItem]
	attendanceCache        map[string]attendanceCacheEntry
	examCache              map[string]listEntry[ExamItem]
	announcementCache      map[int]listEntry[AnnouncementItem]
	notifMu                sync.Mutex
	notifPath              string
	pendingRead            map[string]bool
	processedNotifIDs      map[string]struct{}
	processedNotifQueue    []string
	notifHead              int
	notifBaselineDone      bool
}

const (
	maxNotifHistory        = 1000
	maxAcademicConcurrency = 6
)

func NewAcademicManager(client *http.Client, baseURL string, ttl time.Duration) *AcademicManager {
	if client == nil {
		client = http.DefaultClient
	}
	if ttl <= 0 {
		ttl = 10 * time.Minute
	}
	return &AcademicManager{
		client:            client,
		baseURL:           strings.TrimRight(baseURL, "/"),
		ttl:               ttl,
		loading:           make(map[string]chan struct{}),
		announcementCache: make(map[int]listEntry[AnnouncementItem]),
		scheduleCache:     make(map[string]listEntry[ScheduleItem]),
		taskCache:         make(map[courseKey]listEntry[TaskItem]),
		materialCache:     make(map[courseKey]listEntry[MaterialItem]),
		videoCache:        make(map[courseKey]listEntry[VideoItem]),
		attendanceCache:   make(map[string]attendanceCacheEntry),
		examCache:         make(map[string]listEntry[ExamItem]),
		processedNotifIDs: make(map[string]struct{}),
	}
}

func (am *AcademicManager) InvalidateAttendanceCache() {
	am.mu.Lock()
	defer am.mu.Unlock()
	am.attendanceVersion++
	clear(am.attendanceCache)
}

func (am *AcademicManager) SweepExpired() {
	am.mu.Lock()
	defer am.mu.Unlock()
	am.sweepExpiredLocked(time.Now())
}

func (am *AcademicManager) sweepExpiredLocked(now time.Time) {
	sweepLists(am.scheduleCache, now, am.ttl)
	sweepLists(am.taskCache, now, am.ttl)
	sweepLists(am.materialCache, now, am.ttl)
	sweepLists(am.videoCache, now, am.ttl)
	sweepLists(am.examCache, now, am.ttl)
	sweepLists(am.announcementCache, now, am.ttl)
	for k, e := range am.attendanceCache {
		if now.Sub(e.timestamp) >= am.ttl {
			delete(am.attendanceCache, k)
		}
	}
}

func sweepLists[K comparable, T any](cache map[K]listEntry[T], now time.Time, ttl time.Duration) {
	for k, e := range cache {
		if now.Sub(e.timestamp) >= ttl {
			delete(cache, k)
		}
	}
}

func freshCount[K comparable, T any](cache map[K]listEntry[T], now time.Time, ttl time.Duration) int {
	n := 0
	for _, e := range cache {
		if now.Sub(e.timestamp) < ttl {
			n++
		}
	}
	return n
}

type AcademicCacheStats struct {
	SchedulesCount     int
	TasksCount         int
	MaterialsCount     int
	VideosCount        int
	AttendanceCount    int
	ExamsCount         int
	AnnouncementsCount int
	ProcessedNotifs    int
}

func (am *AcademicManager) CacheStats() AcademicCacheStats {
	am.mu.RLock()
	defer am.mu.RUnlock()
	now := time.Now()

	attCount := 0
	for _, e := range am.attendanceCache {
		if now.Sub(e.timestamp) < am.ttl {
			attCount++
		}
	}

	annCount := 0
	if !am.announcementCache[0].timestamp.IsZero() && now.Sub(am.announcementCache[0].timestamp) < am.ttl {
		annCount = len(am.announcementCache[0].items)
	}
	return AcademicCacheStats{
		SchedulesCount:     freshCount(am.scheduleCache, now, am.ttl),
		TasksCount:         freshCount(am.taskCache, now, am.ttl),
		MaterialsCount:     freshCount(am.materialCache, now, am.ttl),
		VideosCount:        freshCount(am.videoCache, now, am.ttl),
		AttendanceCount:    attCount,
		ExamsCount:         freshCount(am.examCache, now, am.ttl),
		AnnouncementsCount: annCount,
		ProcessedNotifs:    len(am.processedNotifIDs),
	}
}

func parseCount(v any) int {
	if v == nil {
		return 0
	}
	switch val := v.(type) {
	case int:
		return val
	case float64:
		return int(val)
	case string:
		n, _ := strconv.Atoi(strings.TrimSpace(val))
		return n
	default:
		return 0
	}
}

func decodeList[T any](r io.Reader, items *[]T) error {
	limited := io.LimitedReader{R: r, N: 512*1024 + 1}
	d := json.NewDecoder(&limited)
	if err := d.Decode(items); err != nil {
		return err
	}
	if *items == nil || d.Decode(&struct{}{}) != io.EOF || limited.N == 0 {
		return errors.New("invalid or oversized list")
	}
	return nil
}

func cachedList[K comparable, T any](ctx context.Context, am *AcademicManager, cache map[K]listEntry[T], key K, endpoint, label string, compare func(T, T) int) ([]T, error) {
	for {
		am.mu.Lock()
		if e, ok := cache[key]; ok && time.Since(e.timestamp) < am.ttl {
			am.mu.Unlock()
			am.hits.Add(1)
			return e.items, nil
		}
		if c := am.circuits[endpoint]; time.Now().Before(c.retryAt) {
			am.mu.Unlock()
			return nil, fmt.Errorf("%s temporarily unavailable", label)
		}
		if done, busy := am.loading[endpoint]; busy {
			if done == nil {
				done = make(chan struct{})
				am.loading[endpoint] = done
			}
			am.mu.Unlock()
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-done:
				continue
			}
		}
		am.misses.Add(1)
		am.loading[endpoint] = nil
		am.mu.Unlock()

		items, err := fetchList[T](ctx, am.client, endpoint, label)
		if err == nil && compare != nil {
			slices.SortStableFunc(items, compare)
		}
		am.mu.Lock()
		if err == nil {
			now := time.Now()
			am.sweepExpiredLocked(now)
			cache[key] = listEntry[T]{items: items, timestamp: now}
			delete(am.circuits, endpoint)
		} else if ctx.Err() == nil && !errors.Is(err, ErrUnauthorized) {
			if am.circuits == nil {
				am.circuits = make(map[string]circuit)
			}
			c := am.circuits[endpoint]
			c.failures++
			if c.failures >= 3 {
				c.retryAt = time.Now().Add(time.Minute)
			}
			am.circuits[endpoint] = c
		}
		if done := am.loading[endpoint]; done != nil {
			close(done)
		}
		delete(am.loading, endpoint)
		am.mu.Unlock()
		return items, err
	}
}

func fetchList[T any](ctx context.Context, client *http.Client, endpoint, label string) ([]T, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("create %s req: %w", label, err)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch %s: %w", label, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, ErrUnauthorized
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fetch %s: HTTP %d", label, resp.StatusCode)
	}
	var items []T
	if err := decodeList(resp.Body, &items); err != nil {
		return nil, fmt.Errorf("decode %s: %w", label, err)
	}
	for i := range items {
		valid := true
		switch item := any(&items[i]).(type) {
		case *ScheduleItem:
			valid = item.Hari != "" && item.JamAwal != "" && item.JamAkhir != ""
		case *TaskItem:
			valid = item.Title != "" || item.Judul != ""
		case *MaterialItem:
			valid = item.ItemTitle() != "" || item.Path != ""
		case *AnnouncementItem:
			valid = item.Judul != "" || item.ItemContent() != ""
		case *NotificationItem:
			valid = item.IDNotifikasi != ""
		}
		if !valid {
			return nil, fmt.Errorf("unexpected %s response schema at item %d", label, i)
		}
	}
	return items, nil
}

func listSize[T any](lists [][]T) int {
	n := 0
	for _, items := range lists {
		n += len(items)
	}
	return n
}

type courseKey struct{ number, schema int }

func courseLists[T any](ctx context.Context, am *AcademicManager, courses []Course, cache map[courseKey]listEntry[T], fetch func(context.Context, Course) ([]T, error)) ([][]T, error) {
	results := make([][]T, len(courses))
	var wg sync.WaitGroup
	var errOnce sync.Once
	var firstErr error

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	sem := make(chan struct{}, maxAcademicConcurrency)
courseLoop:
	for i, c := range courses {
		am.mu.RLock()
		entry, cached := cache[courseKey{c.Nomor, c.JenisSchema}]
		am.mu.RUnlock()

		if cached && time.Since(entry.timestamp) < am.ttl {
			am.hits.Add(1)
			results[i] = entry.items
			continue
		}

		select {
		case <-ctx.Done():
			break courseLoop
		case sem <- struct{}{}:
		}

		wg.Add(1)
		go func(idx int, crs Course) {
			defer func() {
				<-sem
				wg.Done()
			}()
			items, err := fetch(ctx, crs)
			if err != nil {
				errOnce.Do(func() {
					firstErr = err
					cancel()
				})
				return
			}
			results[idx] = items
		}(i, c)
	}
	wg.Wait()

	if firstErr == nil {
		firstErr = ctx.Err()
	}
	if firstErr != nil {
		return nil, firstErr
	}
	return results, nil
}
