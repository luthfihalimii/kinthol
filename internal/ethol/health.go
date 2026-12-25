package ethol

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"runtime"
	"strings"
	"sync"
	"time"
)

func StartHealthServer(ctx context.Context, addr string, scanner *Scanner, workers *sync.WaitGroup) error {
	if addr == "" {
		return nil
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/metrics", scanner.metrics)
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok\n"))
	})
	mux.HandleFunc("/readyz", func(w http.ResponseWriter, _ *http.Request) {
		status := scanner.Status()
		ready := !status.StartTime.IsZero() && status.User != nil
		if ready && scanner.presence != nil && !status.Paused {
			ready = status.LastScanErr == nil && time.Since(status.LastScanTime) < 30*time.Minute
		}
		w.Header().Set("Content-Type", "application/json")
		if !ready {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"partial_scans": status.PartialScans, "last_notification_poll": status.LastPoll,
			"failed_notifications": status.FailedNotifications, "pending_submissions": status.PendingSubmissions, "pending_reads": status.PendingReads,
			"ready": ready, "last_scan": status.LastScanTime,
			"successful_scans": status.SuccessfulScans, "failed_scans": status.FailedScans,
			"successful_submits": status.SuccessfulSubmit, "failed_submits": status.FailedSubmit,
		})
	})
	server := &http.Server{Addr: addr, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	var lc net.ListenConfig
	listener, err := lc.Listen(ctx, "tcp", addr)
	if err != nil {
		return err
	}
	workers.Go(func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdownCtx); err != nil {
			slog.Warn("Health shutdown failed", "error", err)
			_ = server.Close()
		}
	})
	workers.Go(func() {
		if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("Health server failed", "error", err)
		}
	})
	return nil
}

func (s *Scanner) metrics(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	st := s.Status()
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	var b strings.Builder
	metric := func(name, kind string, value any) {
		fmt.Fprintf(&b, "# TYPE ethold_%s %s\nethold_%s %v\n", name, kind, name, value)
	}
	metric("goroutines", "gauge", st.Goroutines)
	metric("heap_alloc_bytes", "gauge", mem.HeapAlloc)
	metric("gc_cycles_total", "counter", mem.NumGC)
	metric("scan_success_total", "counter", st.SuccessfulScans)
	metric("scan_failure_total", "counter", st.FailedScans)
	metric("scan_partial_total", "counter", st.PartialScans)
	metric("submission_success_total", "counter", st.SuccessfulSubmit)
	metric("submission_failure_total", "counter", st.FailedSubmit)
	metric("notification_failure_total", "counter", st.FailedNotifications)
	metric("pending_submissions", "gauge", st.PendingSubmissions)
	metric("pending_reads", "gauge", st.PendingReads)
	metric("last_poll_timestamp_seconds", "gauge", max(int64(0), st.LastPoll.Unix()))
	metric("last_scan_duration_seconds", "gauge", st.LastScanDuration.Seconds())
	if am := s.academic; am != nil {
		metric("cache_hits_total", "counter", am.hits.Load())
		metric("cache_misses_total", "counter", am.misses.Load())
		if tr, ok := am.client.Transport.(*headerTransport); ok {
			metric("http_requests_total", "counter", tr.requests.Load())
			metric("http_failures_total", "counter", tr.failures.Load())
			metric("http_duration_seconds_sum", "counter", float64(tr.elapsed.Load())/float64(time.Second))
		}
	}
	_, _ = io.WriteString(w, b.String())
}
