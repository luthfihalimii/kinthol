package ethol

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestGoogleSync(t *testing.T) {
	now := time.Date(2026, 12, 28, 7, 0, 0, 0, WIBLocation)
	g := GoogleCalendar{id: "test@group.calendar.google.com", clientID: "test", secret: "private", refresh: "refresh"}
	var saved []googleEvent
	var deletes, posts int
	var fail bool
	client := &http.Client{Transport: &testRoundTripper{fn: func(r *http.Request) (*http.Response, error) {
		status := 200
		body := "{}"
		switch {
		case r.URL.Host == "oauth2.googleapis.com":
			if r.Header.Get("Authorization") != "" || r.FormValue("refresh_token") != "refresh" {
				t.Fatal("bad refresh")
			}
			body = `{"access_token":"access"}`
		case r.URL.Host != "www.googleapis.com" || r.Header.Get("Authorization") != "Bearer access":
			t.Fatal("unexpected request")
		case r.Method == "GET":
			if r.URL.Query().Get("privateExtendedProperty") != "ethold=agenda-v1" {
				t.Fatal("unfiltered")
			}
			if r.URL.Query().Get("pageToken") == "" {
				body = `{"items":[],"nextPageToken":"2"}`
			} else {
				data, err := json.Marshal(map[string]any{"items": append([]googleEvent{{ID: "personal", Start: googleTime{now.Add(time.Hour)}}}, saved...)})
				if err != nil {
					t.Fatal(err)
				}
				body = string(data)
			}
		case r.Method == "POST":
			if fail {
				status = 503
				body = "private"
				break
			}
			var e googleEvent
			if err := json.NewDecoder(r.Body).Decode(&e); err != nil {
				t.Fatal(err)
			}
			e.ID = "managed"
			saved = append(saved, e)
			posts++
		case r.Method == "DELETE":
			if !strings.HasSuffix(r.URL.Path, "/managed") {
				t.Fatal("unrelated delete")
			}
			deletes++
		default:
			t.Fatal(r.Method)
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
	}}}
	agenda := []agendaEvent{{title: "quiz", start: now.Add(time.Hour)}}
	for range 2 {
		if err := g.syncEvents(t.Context(), client, now, agenda); err != nil {
			t.Fatal(err)
		}
	}
	if posts != 1 || deletes != 0 || saved[0].End.DateTime.Sub(saved[0].Start.DateTime) != time.Minute {
		t.Fatal(posts, deletes)
	}
	fail = true
	agenda[0].title = "rescheduled"
	if err := g.syncEvents(t.Context(), client, now, agenda); err == nil || strings.Contains(err.Error(), "private") || deletes != 0 {
		t.Fatal(err)
	}
	fail = false
	if err := g.syncEvents(t.Context(), client, now, agenda); err != nil || deletes != 1 || posts != 2 {
		t.Fatal(err, posts, deletes)
	}
}

func TestGoogleConfig(t *testing.T) {
	t.Setenv("ETHOL_EMAIL", "test")
	t.Setenv("ETHOL_PASSWORD", "test")
	t.Setenv("GOOGLE_CALENDAR_ID", "primary")
	if _, err := LoadConfig(""); err == nil {
		t.Fatal("allowed primary")
	}
	t.Setenv("GOOGLE_CALENDAR_ID", "test@group.calendar.google.com")
	t.Setenv("GOOGLE_REFRESH_TOKEN", "")
	if _, err := LoadConfig(""); err == nil {
		t.Fatal("missing OAuth")
	}
	for _, key := range []string{"GOOGLE_CLIENT_ID", "GOOGLE_CLIENT_SECRET", "GOOGLE_REFRESH_TOKEN"} {
		t.Setenv(key, "fixture")
	}
	if cfg, err := LoadConfig(""); err != nil || cfg.Google == nil {
		t.Fatal(err)
	}
}
