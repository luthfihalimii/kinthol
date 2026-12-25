package ethol

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type GoogleCalendar struct {
	id, clientID, secret, refresh string
}

type googleTime struct {
	DateTime time.Time `json:"dateTime"`
}
type googleEvent struct {
	ID         string     `json:"id,omitempty"`
	Summary    string     `json:"summary"`
	Location   string     `json:"location,omitempty"`
	Start      googleTime `json:"start"`
	End        googleTime `json:"end"`
	Properties struct {
		Private map[string]string `json:"private"`
	} `json:"extendedProperties"`
}

func (s *Scanner) RunCalendar(ctx context.Context, g *GoogleCalendar) {
	client := &http.Client{Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for ctx.Err() == nil {
		run, cancel := context.WithTimeout(ctx, 2*time.Minute)
		now := NowWIB()
		events, err := s.loadAgenda(run, "/calendar", now)
		if err == nil {
			err = g.syncEvents(run, client, now, events)
		}
		cancel()
		if err != nil && ctx.Err() == nil {
			slog.Warn("Calendar sync failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(30 * time.Minute):
		}
	}
}

func (g *GoogleCalendar) syncEvents(ctx context.Context, client *http.Client, now time.Time, events []agendaEvent) error {
	form := url.Values{"client_id": {g.clientID}, "client_secret": {g.secret}, "refresh_token": {g.refresh}, "grant_type": {"refresh_token"}}
	var token struct {
		Access string `json:"access_token"`
	}
	if err := googleRequest(ctx, client, http.MethodPost, "https://oauth2.googleapis.com/token", "", strings.NewReader(form.Encode()), &token); err != nil {
		return err
	}
	if token.Access == "" {
		return errors.New("failed to authorize Google account")
	}
	endpoint := "https://www.googleapis.com/calendar/v3/calendars/" + url.PathEscape(g.id) + "/events"
	limit := nextMidnight(now.In(WIBLocation)).AddDate(0, 0, 6)
	q := url.Values{"privateExtendedProperty": {"ethold=agenda-v1"}, "timeMin": {now.Format(time.RFC3339)}, "timeMax": {limit.Format(time.RFC3339)}}
	desired := make(map[string]googleEvent)
	for _, e := range events {
		if e.start.Before(now) || !e.start.Before(limit) {
			continue
		}
		if e.end.IsZero() {
			e.end = e.start.Add(time.Minute)
			e.title = "Tenggat: " + e.title
		}
		event := googleEvent{Summary: e.title, Location: e.room, Start: googleTime{e.start}, End: googleTime{e.end}}
		key := event.key()
		event.Properties.Private = map[string]string{"ethold": "agenda-v1", "key": key}
		desired[key] = event
	}
	var obsolete []string
	for {
		var page struct {
			Items []googleEvent `json:"items"`
			Next  string        `json:"nextPageToken"`
		}
		if err := googleRequest(ctx, client, http.MethodGet, endpoint+"?"+q.Encode(), token.Access, nil, &page); err != nil {
			return err
		}
		if page.Items == nil {
			return errors.New("missing Google event list")
		}
		for _, e := range page.Items {
			key := e.Properties.Private["key"]
			// Preserve unrelated events and manual edits, even on the dedicated calendar.
			if e.Properties.Private["ethold"] != "agenda-v1" || key != e.key() || e.Start.DateTime.Before(now) || !e.Start.DateTime.Before(limit) {
				continue
			}
			if _, ok := desired[key]; ok {
				delete(desired, key)
			} else if e.ID != "" && !strings.ContainsAny(e.ID, "./") {
				obsolete = append(obsolete, e.ID)
			}
		}
		if page.Next == "" {
			break
		}
		q.Set("pageToken", page.Next)
	}
	for _, event := range desired {
		data, err := json.Marshal(event)
		if err != nil {
			return err
		}
		if err := googleRequest(ctx, client, http.MethodPost, endpoint, token.Access, bytes.NewReader(data), nil); err != nil {
			return err
		}
	}
	for _, id := range obsolete {
		if err := googleRequest(ctx, client, http.MethodDelete, endpoint+"/"+url.PathEscape(id), token.Access, nil, nil); err != nil {
			return err
		}
	}
	return nil
}

func (e googleEvent) key() string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%d:%d:%q:%q", e.Start.DateTime.Unix(), e.End.DateTime.Unix(), e.Summary, e.Location))))
}

func googleRequest(ctx context.Context, client *http.Client, method, endpoint, token string, body io.Reader, out any) error {
	req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return errors.New("invalid Google request")
	}
	if token == "" {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	} else {
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := client.Do(req)
	if err != nil {
		return errors.New("failed to contact Google")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("calendar request %s: HTTP %d", method, resp.StatusCode)
	}
	if out != nil {
		if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(out); err != nil {
			return errors.New("invalid Google response")
		}
	}
	return nil
}
