package web

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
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

// headerRecent asks /api/header for the bell's notifications, keeping the
// JSON's null apart from an empty list.
func headerRecent(t *testing.T, h http.Handler) (ids []string, raw string) {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/header", http.NoBody))
	var d struct {
		Alerts struct {
			Recent json.RawMessage `json:"recent"`
		} `json:"alerts"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&d); err != nil {
		t.Fatal(err)
	}
	var events []ntfy.Event
	if err := json.Unmarshal(d.Alerts.Recent, &events); err != nil {
		t.Fatal(err)
	}
	for _, e := range events {
		ids = append(ids, e.ID)
	}
	return ids, string(d.Alerts.Recent)
}

func TestHeaderLeavesOutNotificationsOlderThan12HoursAfterAQuietSpell(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := New(store.New(), nil, nil, false, false, nil, "")
		s.WatchAlerts("")
		s.WatchFeed()
		h := s.Handler()
		s.AddEvent(time.Now(), ntfy.Event{ID: "a", Time: time.Now()})
		if ids, _ := headerRecent(t, h); strings.Join(ids, " ") != "a" {
			t.Fatalf("recent = %v at first", ids)
		}
		time.Sleep(13 * time.Hour) // nothing new arrives
		if ids, raw := headerRecent(t, h); raw != "[]" {
			t.Fatalf("recent = %s (%v) after 13 quiet hours, want []", raw, ids)
		}
	})
}

func TestHeaderKeepsNewerNotificationsWhenLeavingOutOlderOnes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := New(store.New(), nil, nil, false, false, nil, "")
		s.WatchAlerts("")
		s.WatchFeed()
		h := s.Handler()
		s.AddEvent(time.Now(), ntfy.Event{ID: "old", Time: time.Now()})
		time.Sleep(6 * time.Hour)
		s.AddEvent(time.Now(), ntfy.Event{ID: "new", Time: time.Now()})
		time.Sleep(6 * time.Hour) // "old" is exactly 12 hours old: still listed
		if ids, _ := headerRecent(t, h); strings.Join(ids, " ") != "new old" {
			t.Fatalf("recent = %v at 12 hours, want [new old]", ids)
		}
		time.Sleep(time.Second)
		if ids, _ := headerRecent(t, h); strings.Join(ids, " ") != "new" {
			t.Fatalf("recent = %v just past 12 hours, want [new]", ids)
		}
	})
}

func TestHeaderLeavesOutOldNotificationsWithoutChangingAnotherRequestsList(t *testing.T) {
	s := New(store.New(), nil, nil, false, false, nil, "")
	s.WatchAlerts("")
	s.WatchFeed()
	h := s.Handler()
	// Recorded 7 hours ago, as the newer ones below are: the 13-hour-old ones
	// are still stored, so each request has to leave them out itself.
	then := time.Now().Add(-7 * time.Hour)
	for i := range 5 {
		s.AddEvent(then, ntfy.Event{ID: string(rune('a' + i)), Time: time.Now().Add(-13 * time.Hour)})
		s.AddEvent(then, ntfy.Event{ID: string(rune('f' + i)), Time: time.Now().Add(-time.Hour)})
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 50 {
				ids, _ := headerRecent(t, h)
				if len(ids) < 5 || slices.Contains(ids, "a") {
					t.Errorf("recent = %v, want the newer ones and none of the old", ids)
					return
				}
			}
		})
	}
	wg.Go(func() {
		for i := range 20 {
			s.AddEvent(then, ntfy.Event{ID: string(rune('A' + i)), Time: time.Now()})
		}
	})
	wg.Wait()
}
