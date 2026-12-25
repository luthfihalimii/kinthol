package ethol

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestHealthServerReportsNotReadyBeforeAuthentication(t *testing.T) {
	var lc net.ListenConfig
	probe, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := probe.Addr().String()
	_ = probe.Close()

	ctx, cancel := context.WithCancel(t.Context())
	var workers sync.WaitGroup
	defer func() { cancel(); workers.Wait() }()
	scanner := NewScanner(nil, nil, nil, nil, nil, nil, 1)
	if err := StartHealthServer(ctx, addr, scanner, &workers); err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Timeout: time.Second}
	var resp *http.Response
	for range 20 {
		req, reqErr := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+addr+"/readyz", nil)
		if reqErr != nil {
			t.Fatal(reqErr)
		}
		resp, err = client.Do(req)
		if err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var status map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&status); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"pending_reads", "pending_submissions", "failed_notifications", "partial_scans"} {
		if status[field] != float64(0) {
			t.Errorf("invalid initial %s: %v", field, status[field])
		}
	}
	if status["ready"] != false || status["last_notification_poll"] == nil {
		t.Error(status)
	}
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("ready status = %d, want %d", resp.StatusCode, http.StatusServiceUnavailable)
	}
}

func TestMetrics(t *testing.T) {
	srv, s := setupMockScannerWith10Courses(t)
	defer srv.Close()
	if _, err := s.ScanOnce(t.Context()); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := s.academic.GetSchedule(t.Context(), 2024, 1); err != nil {
			t.Fatal(err)
		}
	}
	w := httptest.NewRecorder()
	s.metrics(w, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/metrics", nil))
	body := w.Body.String()
	for _, want := range []string{"ethold_scan_success_total 1", "ethold_heap_alloc_bytes ", "ethold_cache_hits_total ", "ethold_http_duration_seconds_sum ", "ethold_pending_submissions 0"} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %s", want)
		}
	}
	for _, private := range []string{"Budi", "3120600001", "http://", "/api/", "token"} {
		if strings.Contains(body, private) {
			t.Fatal("private metric")
		}
	}
}
