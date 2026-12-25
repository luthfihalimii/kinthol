package main

import (
	"context"
	"flag"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func TestFormatVersion(t *testing.T) {
	tests := []struct {
		name     string
		tag      string
		isExact  bool
		shortSHA string
		expected string
	}{
		{
			name:     "exact tag",
			tag:      "v1.0.0",
			isExact:  true,
			shortSHA: "3262ef1",
			expected: "v1.0.0",
		},
		{
			name:     "commits past tag",
			tag:      "v1.0.0",
			isExact:  false,
			shortSHA: "3262ef1",
			expected: "v1.0.0-dev-3262ef1",
		},
		{
			name:     "no tag with git commit",
			tag:      "",
			isExact:  false,
			shortSHA: "3262ef1",
			expected: "dev-3262ef1",
		},
		{
			name:     "commits past tag without sha",
			tag:      "v1.0.0",
			isExact:  false,
			shortSHA: "",
			expected: "v1.0.0-dev",
		},
		{
			name:     "no git info fallback",
			tag:      "",
			isExact:  false,
			shortSHA: "",
			expected: "dev",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := formatVersion(tt.tag, tt.isExact, tt.shortSHA)
			if got != tt.expected {
				t.Errorf("formatVersion(%q, %v, %q) = %q; want %q", tt.tag, tt.isExact, tt.shortSHA, got, tt.expected)
			}
		})
	}
}

func TestGetVersion(t *testing.T) {
	t.Run("explicit version takes precedence", func(t *testing.T) {
		old := version
		defer func() { version = old }()

		version = "v2.3.4"
		if got := getVersion(); got != "v2.3.4" {
			t.Errorf("expected v2.3.4, got %q", got)
		}
	})

	t.Run("detects git or buildinfo version in repo", func(t *testing.T) {
		old := version
		defer func() { version = old }()

		version = ""
		v := getVersion()
		if v == "" {
			t.Error("expected non-empty version")
		}
	})
}

func TestDetectBuildInfo(t *testing.T) {
	_, sha := detectBuildInfo()
	if sha != "" && len(sha) != 7 {
		t.Errorf("short SHA length = %d, want 7", len(sha))
	}
}

func TestDetectGitInfo(t *testing.T) {
	tag, isExact, sha := detectGitInfo()
	if isExact && tag == "" {
		t.Error("isExact is true but tag is empty")
	}
	if sha != "" && len(sha) != 7 {
		t.Errorf("short SHA length = %d, want 7", len(sha))
	}
}

func TestOnceRestoresSessionAndSkipsServices(t *testing.T) {
	started := make(chan struct{}, 1)
	var logins atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/auth/cas-redirect":
			w.Write([]byte(`<form id="fm1" action="/login"><input name="lt" value="1"></form>`))
		case "/login":
			logins.Add(1)
			http.SetCookie(w, &http.Cookie{Name: "session", Value: "dummy", Path: "/"})
		case "/api/auth/validasi-token":
			if _, err := r.Cookie("session"); err != nil {
				w.WriteHeader(401)
				return
			}
			w.Write([]byte(`{"nomor":7,"nama":"Test","nipnrp":"123"}`))
		case "/api/auth/config":
			w.Write([]byte(`{"tahun_aktif":2026,"semester_aktif":1}`))
		case "/api/kuliah":
			w.Write([]byte("[]"))
		case "/bottest/sendMessage":
			select {
			case started <- struct{}{}:
			default:
			}
			w.Write([]byte("{\"ok\":true,\"result\":{\"message_id\":1}}"))
		case "/bottest/getUpdates":
			select {
			case <-r.Context().Done():
			case <-time.After(time.Second):
			}
		case "/api/notifikasi/mahasiswa-belum-baca":
			w.Write([]byte("{\"jumlah\":0}"))
		case "/api/jadwal/jadwal-online":
			w.Write([]byte("[]"))
		default:
			t.Errorf("unexpected request: %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	args, flags, logger := os.Args, flag.CommandLine, slog.Default()
	defer func() { os.Args = args; flag.CommandLine = flags; slog.SetDefault(logger) }()
	for _, key := range []string{"TELEGRAM_TOKEN", "TELEGRAM_CHAT_ID", "TELEGRAM_COMMAND_THREAD_ID", "TELEGRAM_NOTIF_THREAD_ID", "TELEGRAM_ALLOWED_USER_IDS"} {
		t.Setenv(key, "")
	}
	t.Setenv("ETHOL_BASE_URL", srv.URL)
	t.Setenv("ETHOL_HEALTH_ADDR", srv.Listener.Addr().String())
	t.Setenv("ETHOL_EMAIL", "student@example.invalid")
	t.Setenv("ETHOL_PASSWORD", "dummy")
	t.Setenv("ETHOL_AUTO_PRESENCE", "true")
	path := filepath.Join(t.TempDir(), "state.json")
	os.Args = []string{"ethold", "--once", "--config=", "--state", path}
	for i := range 3 {
		if i == 2 {
			if err := os.WriteFile(path+".session", []byte("{"), 0600); err != nil {
				t.Fatal(err)
			}
		}
		flag.CommandLine = flag.NewFlagSet("ethold", flag.ContinueOnError)
		if err := run(t.Context(), srv.URL); err != nil {
			t.Fatal(err)
		}
	}
	if logins.Load() != 2 {
		t.Fatalf("login count %d, want initial and recovery only", logins.Load())
	}

	t.Setenv("ETHOL_HEALTH_ADDR", "127.0.0.1:0")
	t.Setenv("TELEGRAM_TOKEN", "test")
	t.Setenv("TELEGRAM_CHAT_ID", "123")
	for _, auto := range []string{"false", "true"} {
		t.Setenv("ETHOL_AUTO_PRESENCE", auto)
		os.Args = []string{"ethold", "--config=", "--state", path}
		flag.CommandLine = flag.NewFlagSet("ethold", flag.ContinueOnError)
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		done := make(chan error, 1)
		go func() { done <- run(ctx, srv.URL) }()
		select {
		case <-started:
			cancel()
		case err := <-done:
			cancel()
			t.Fatalf("stopped before startup: %v", err)
		case <-ctx.Done():
			cancel()
			t.Fatal("startup timeout")
		}
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("shutdown timeout")
		}
	}
}
