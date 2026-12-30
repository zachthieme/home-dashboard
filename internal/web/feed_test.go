package web

import (
	"bufio"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/zachthieme/home-dashboard/internal/alerts"
	"github.com/zachthieme/home-dashboard/internal/ntfy"
	"github.com/zachthieme/home-dashboard/internal/store"
)

func TestAddEvent(t *testing.T) {
	s := New(store.New(), nil, nil, false, false, nil, "")
	s.WatchAlerts("")
	s.WatchFeed()
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	s.AddEvent(now, ntfy.Event{ID: "old", Time: now.Add(-13 * time.Hour)})
	s.AddEvent(now, ntfy.Event{ID: "b", Time: now.Add(-2 * time.Hour)})
	s.AddEvent(now, ntfy.Event{ID: "a", Time: now.Add(-time.Hour)})
	s.AddEvent(now, ntfy.Event{ID: "b", Time: now.Add(-2 * time.Hour)}) // again, after a reconnect
	var ids []string
	for _, e := range s.alerts.Recent {
		ids = append(ids, e.ID)
	}
	if strings.Join(ids, " ") != "a b" {
		t.Fatalf("recent = %v, want newest first, no duplicates, nothing past 12 h", ids)
	}
	if s.alerts.Feed != "down" {
		t.Fatalf("feed = %q before the stream opens", s.alerts.Feed)
	}
	s.SetFeed(true)
	if s.alerts.Feed != "ok" {
		t.Fatalf("feed = %q", s.alerts.Feed)
	}
	for i := range maxEvents + 5 {
		s.AddEvent(now, ntfy.Event{ID: string(rune('A' + i)), Time: now})
	}
	if len(s.alerts.Recent) != maxEvents {
		t.Fatalf("kept %d, want %d", len(s.alerts.Recent), maxEvents)
	}
}

func TestStream(t *testing.T) {
	s := New(store.New(), nil, nil, false, false, nil, "")
	s.WatchAlerts("")
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/api/stream", http.NoBody)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if ct := res.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("content type %q", ct)
	}
	lines := bufio.NewScanner(res.Body)
	next := func() string {
		for lines.Scan() {
			if l := lines.Text(); strings.HasPrefix(l, "data:") {
				return l
			}
		}
		return ""
	}
	for { // wait until the handler has registered
		s.mu.Lock()
		n := len(s.watchers)
		s.mu.Unlock()
		if n == 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	firing := []alerts.Alert{{Name: "X", Since: time.Unix(1, 0)}}
	s.SetAlerts(time.Now(), firing, nil)
	if l := next(); l != "data: alerts" {
		t.Fatalf("got %q after a new alert", l)
	}
	s.SetAlerts(time.Now(), firing, nil) // the same list: no message
	s.AddEvent(time.Now(), ntfy.Event{ID: "n", Time: time.Now()})
	if l := next(); l != "data: alerts" {
		t.Fatalf("got %q after a notification", l)
	}
}
