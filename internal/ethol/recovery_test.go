package ethol

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestSchemaCircuitRecovery(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/video" {
			w.Write([]byte(`[{"judul":"Video A"}]`))
			return
		}
		if calls.Add(1) <= 3 {
			w.Write([]byte(`[{"renamed":"field"}]`))
			return
		}
		w.Write([]byte(`[{"judul":"Recovered"}]`))
	}))
	defer srv.Close()
	am := NewAcademicManager(srv.Client(), srv.URL, time.Minute)
	courses := []Course{{Nomor: 1}}
	for range 4 {
		msg, err := am.FormatMaterialsText(t.Context(), courses)
		if err != nil || !strings.Contains(msg, "Video A") || !strings.Contains(msg, "belum dapat") {
			t.Fatal(msg, err)
		}
	}
	if calls.Load() != 3 {
		t.Fatal(calls.Load())
	}
	for url, c := range am.circuits {
		c.retryAt = time.Now().Add(-time.Second)
		am.circuits[url] = c
	}
	msg, err := am.FormatMaterialsText(t.Context(), courses)
	if err != nil || !strings.Contains(msg, "Recovered") || len(am.circuits) != 0 {
		t.Fatal(msg, err)
	}
}

func TestPollHealthTransitions(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
		defer cancel()
		calls := 0
		client := &http.Client{Transport: &testRoundTripper{fn: func(*http.Request) (*http.Response, error) {
			calls++
			status := http.StatusServiceUnavailable
			if calls >= 5 {
				status = http.StatusOK
			}
			return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(`{"jumlah":0}`))}, nil
		}}}
		am := NewAcademicManager(client, "https://mock.invalid", time.Minute)
		var messages []string
		am.OnPollHealth = func(_ context.Context, msg string) error {
			messages = append(messages, msg)
			if len(messages) == 2 {
				cancel()
			}
			return nil
		}
		start := time.Now()
		am.StartNotificationPoller(ctx, time.Second, nil, nil, nil, nil)
		if calls != 5 || len(messages) != 2 || !strings.Contains(messages[0], "gagal") || !strings.Contains(messages[1], "pulih") || time.Since(start) < 90*time.Second {
			t.Fatal(calls, messages, time.Since(start))
		}
	})
}
