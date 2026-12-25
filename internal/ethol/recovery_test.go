package ethol

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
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
