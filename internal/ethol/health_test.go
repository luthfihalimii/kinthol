package ethol

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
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
