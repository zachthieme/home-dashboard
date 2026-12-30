package alerts

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestFiring(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v2/alerts" || r.URL.Query().Get("silenced") != "false" || r.URL.Query().Get("inhibited") != "false" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`[
 {"labels":{"alertname":"Watchdog","severity":"none"},"startsAt":"2026-12-29T20:00:00Z"},
 {"labels":{"alertname":"InfoInhibitor","severity":"none"},"startsAt":"2026-12-29T20:00:00Z"},
 {"labels":{"alertname":"KubePodCrashLooping","severity":"warning","namespace":"netbox","pod":"netbox-1"},"annotations":{"summary":"Pod is crash looping."},"startsAt":"2026-12-29T20:05:00Z"},
 {"labels":{"alertname":"NodeFilesystemAlmostOutOfSpace","severity":"critical","instance":"10.0.40.11:9100"},"annotations":{"description":"Only 3% left."},"startsAt":"2026-12-29T20:10:00Z"},
 {"labels":{"alertname":"KubeNodeNotReady","severity":"warning","node":"talos-1hi-31r"},"startsAt":"2026-12-29T20:01:00Z"}
]`))
	}))
	defer srv.Close()
	got, err := New(srv.URL + "/").Firing(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []struct{ name, where, summary string }{
		{"NodeFilesystemAlmostOutOfSpace", "10.0.40.11:9100", "Only 3% left."},
		{"KubeNodeNotReady", "talos-1hi-31r", ""},
		{"KubePodCrashLooping", "netbox/netbox-1", "Pod is crash looping."},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d alerts: %+v", len(got), got)
	}
	for i, w := range want {
		if got[i].Name != w.name || got[i].Where != w.where || got[i].Summary != w.summary {
			t.Errorf("%d: got %+v, want %+v", i, got[i], w)
		}
	}
}

func TestFiringRefused(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) }))
	defer srv.Close()
	if _, err := New(srv.URL).Firing(context.Background()); err == nil {
		t.Error("no error for a 503")
	}
}
