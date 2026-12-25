package ethol

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"time"
)

func StartHealthServer(ctx context.Context, addr string, scanner *Scanner, workers *sync.WaitGroup) error {
	if addr == "" {
		return nil
	}
	mux := http.NewServeMux()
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
