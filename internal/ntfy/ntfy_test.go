package ntfy

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestSubscribe(t *testing.T) {
	var gotSince string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/topic/json" {
			http.NotFound(w, r)
			return
		}
		gotSince = r.URL.Query().Get("since")
		_, _ = fmt.Fprintln(w, `{"id":"o","time":1,"event":"open"}`)
		_, _ = fmt.Fprintln(w, `{"id":"a1","time":1798624395,"event":"message","title":"🚨 Alert: X","message":"Status: Firing","tags":["warning"]}`)
		_, _ = fmt.Fprintln(w, `{"id":"k","time":2,"event":"keepalive"}`)
		_, _ = fmt.Fprintln(w, `not json`)
		_, _ = fmt.Fprintln(w, `{"id":"a2","time":1798624400,"event":"message","message":"IPS: threat blocked","priority":4}`)
	}))
	defer srv.Close()
	var got []Event
	connected := false
	err := New(srv.URL+"/topic/").Subscribe(context.Background(), "12h", func() { connected = true }, func(e Event) { got = append(got, e) })
	if err == nil || !strings.Contains(err.Error(), "ended") {
		t.Fatalf("err = %v, want the stream to end", err)
	}
	if !connected || gotSince != "12h" {
		t.Fatalf("connected %v, since %q", connected, gotSince)
	}
	if len(got) != 2 || got[0].ID != "a1" || got[0].Title != "🚨 Alert: X" || got[0].Tags[0] != "warning" ||
		got[1].Priority != 4 || !got[1].Time.Equal(time.Unix(1798624400, 0)) {
		t.Fatalf("got %+v", got)
	}
}

func TestRefused(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "no", http.StatusForbidden) }))
	defer srv.Close()
	err := New(srv.URL+"/t").Subscribe(context.Background(), "1h", func() { t.Fatal("not connected") }, func(Event) {})
	if err == nil || !strings.Contains(err.Error(), "403") {
		t.Fatalf("err = %v", err)
	}
}

func TestRunResumes(t *testing.T) {
	var mu sync.Mutex
	var sinces []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		sinces = append(sinces, r.URL.Query().Get("since"))
		n := len(sinces)
		mu.Unlock()
		_, _ = fmt.Fprintf(w, `{"id":"m%d","time":1,"event":"message","message":"x"}`+"\n", n)
	}))
	defer srv.Close()
	ctx, cancel := context.WithCancel(context.Background())
	got := make(chan string, 4)
	go New(srv.URL+"/t").Run(ctx, 12*time.Hour, func(bool) {}, func(e Event) {
		got <- e.ID
		if e.ID == "m2" {
			cancel()
		}
	})
	if a, b := <-got, <-got; a != "m1" || b != "m2" {
		t.Fatalf("got %s %s", a, b)
	}
	mu.Lock()
	defer mu.Unlock()
	if sinces[0] != "12h0m0s" || sinces[1] != "m1" {
		t.Fatalf("since %v", sinces)
	}
}
