package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/zachthieme/home-dashboard/internal/alerts"
	"github.com/zachthieme/home-dashboard/internal/fleet"
	"github.com/zachthieme/home-dashboard/internal/github"
	"github.com/zachthieme/home-dashboard/internal/kube"
	"github.com/zachthieme/home-dashboard/internal/netbox"
	"github.com/zachthieme/home-dashboard/internal/store"
	"github.com/zachthieme/home-dashboard/internal/unifi"
	"github.com/zachthieme/home-dashboard/internal/updates"
)

func TestParseLinks(t *testing.T) {
	got, err := ParseLinks("\nOld=http://10.0.40.14:30081\n[Network]\n NAS = https://nas/?a=b | storage \n[ Consoles ]\nKVM=https://kv\n")
	want := []LinkGroup{
		{"Links", []Link{{"Old", "http://10.0.40.14:30081", ""}}},
		{"Network", []Link{{"NAS", "https://nas/?a=b", "storage"}}},
		{"Consoles", []Link{{"KVM", "https://kv", ""}}},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, %v", got, err)
	}
	for _, s := range []string{"NAS", "NAS=nas.local", "X=javascript:alert(1)", "=http://a", "[Network", "[]"} {
		if _, err := ParseLinks(s); err == nil {
			t.Errorf("accepted %q", s)
		}
	}
}

func TestRoutes(t *testing.T) {
	s := New(store.New(), &fakeHistory{}, []LinkGroup{}, true, true, []string{"me/lab"}, "me")
	s.SetGateway(time.Now(), unifi.Health{Load: store.Load{Rx: 5}}, nil)
	s.SetGateway(time.Now(), unifi.Health{}, errors.New("gone"))
	s.WatchTray()
	s.SetTray(time.Now(), []netbox.Slot{{Number: 7, Device: "a"}}, nil)
	s.SetCluster(time.Now(), kube.Health{Pods: 5}, fleet.View{MetricsOK: true}, nil)
	s.SetTray(time.Now(), nil, netbox.ErrRefused)
	s.SetCluster(time.Now(), kube.Health{}, fleet.View{}, errors.New("gone"))
	s.SetIssues(time.Now(), "me/lab", github.Issues{Open: []github.Issue{{Number: 7}}}, nil)
	s.SetIssues(time.Now(), "me/lab", github.Issues{}, fmt.Errorf("list: %w", github.ErrRefused))
	s.WatchAlerts("http://grafana/alerting")
	s.SetAlerts(time.Now(), []alerts.Alert{{Name: "KubeNodeNotReady"}}, nil)
	s.SetAlerts(time.Now(), nil, errors.New("gone"))
	h := s.Handler()
	for path, want := range map[string]int{
		"/": 200, "/app.js": 200, "/header.js": 200, "/api/header": 200, "/fonts/schibsted-grotesk.woff2": 200, "/healthz": 200, "/nope": 404,
		"/api/data?range=1h": 200, "/api/data?range=7d": 200, "/api/data?range=9y": 400,
	} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if w.Code != want {
			t.Errorf("%s: got %d, want %d", path, w.Code, want)
		}
		if path == "/api/data?range=1h" {
			var d struct {
				Gateway Gateway
				Cluster Cluster
				Repos   []Repo
			}
			if err := json.Unmarshal(w.Body.Bytes(), &d); err != nil || d.Gateway.OK || d.Gateway.Rx != 5 || d.Cluster.OK || d.Cluster.Pods != 5 || !d.Cluster.MetricsOK || !d.Cluster.Tray.Refused || len(d.Cluster.Tray.Slots) != 1 {
				t.Errorf("a failed poll must keep old numbers but mark them: %+v, %v", d, err)
			}
			if len(d.Repos) != 1 || d.Repos[0].OK || !d.Repos[0].Refused || len(d.Repos[0].Open) != 1 {
				t.Errorf("a failed read must keep the old issues but mark them: %+v", d.Repos)
			}
		}
		if path == "/api/header" {
			var d struct {
				Links           []LinkGroup
				Alerts          Alerts
				Setup, Runbooks bool
			}
			if err := json.Unmarshal(w.Body.Bytes(), &d); err != nil || d.Links == nil || d.Setup || d.Runbooks {
				t.Errorf("header: %+v, %v", d, err)
			}
			if a := d.Alerts; !a.Configured || a.OK || len(a.Firing) != 1 || a.Link != "http://grafana/alerting" {
				t.Errorf("a failed read must keep the old alerts but mark them: %+v", a)
			}
		}
	}
}

type fakeHistory struct {
	calls int
	err   error
}

func (f *fakeHistory) History(context.Context, time.Time, time.Duration, time.Duration) (store.History, error) {
	f.calls++
	h := store.Empty()
	h.Points = append(h.Points, store.Point{T: 60})
	return h, f.err
}

func TestHistoryCache(t *testing.T) {
	f := &fakeHistory{}
	s := New(store.New(), f, nil, false, false, nil, "")
	now := time.Now()
	if h, ok := s.historyFor(t.Context(), "1h", now, time.Hour, time.Minute); !ok || len(h.Points) != 1 {
		t.Fatalf("got %+v, %v", h, ok)
	}
	s.historyFor(t.Context(), "1h", now.Add(5*time.Second), time.Hour, time.Minute)
	if f.calls != 1 {
		t.Errorf("asked %d times within the cache time", f.calls)
	}
	f.err = errors.New("gone")
	if _, ok := s.historyFor(t.Context(), "1h", now.Add(time.Minute), time.Hour, time.Minute); ok || f.calls != 2 {
		t.Errorf("a failed read must say so: calls %d", f.calls)
	}
	if h, ok := New(store.New(), nil, nil, false, false, nil, "").historyFor(t.Context(), "1h", now, time.Hour, time.Minute); ok || len(h.Points) != 0 {
		t.Errorf("no history configured: %+v", h)
	}
}

func TestMetrics(t *testing.T) {
	st := store.New()
	st.AddRound(store.Round{At: time.Now(), Latencies: []time.Duration{30 * time.Millisecond}, Tries: 3})
	st.AddRound(store.Round{At: time.Now(), Latencies: []time.Duration{10 * time.Millisecond}, Tries: 3})
	s := New(st, nil, nil, true, false, nil, "")
	s.SetGateway(time.Now(), unifi.Health{Load: store.Load{Rx: 8000, Tx: 4000, CPU: 12.5, Mem: 60, HasStats: true}, Clients: 48}, nil)
	s.SetDevices([]unifi.Device{
		{Name: `AP "Kitchen"`, Type: "uap", Model: "U7LR", Version: "6.7.31", Connected: true, Uptime: time.Hour},
		{Name: "SW-Office", Type: "usw", Connected: false},
	}, nil)
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	body := w.Body.String()
	for _, want := range []string{
		`home_probe_rounds_total{result="up"} 2`,
		"home_probe_checks_total 6", "home_probe_check_failures_total 4",
		"home_probe_latency_seconds_count 2", "home_probe_latency_max_seconds 0.01",
		"home_probe_latency_last_seconds 0.01", "home_probe_loss_ratio 0.6666666666666666",
		"home_internet_up 1", "unifi_up 1", "unifi_wan_rx_bits_per_second 8000", "unifi_gateway_cpu_percent 12.5", "unifi_clients 48",
		`unifi_device_connected{name="AP \"Kitchen\"",type="uap",model="U7LR"} 1`,
		`unifi_device_connected{name="SW-Office",type="usw",model=""} 0`,
		`unifi_device_uptime_seconds{name="AP \"Kitchen\""} 3600`,
	} {
		if !strings.Contains(body, want+"\n") {
			t.Errorf("missing %q in:\n%s", want, body)
		}
	}
	if strings.Contains(body, `unifi_device_uptime_seconds{name="SW-Office"}`) {
		t.Error("a disconnected device has no uptime")
	}

	s.SetGateway(time.Now(), unifi.Health{}, errors.New("gone"))
	s.SetDevices(nil, errors.New("gone"))
	w = httptest.NewRecorder()
	s.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if body := w.Body.String(); !strings.Contains(body, "unifi_up 0\n") || strings.Contains(body, "unifi_wan_rx") || strings.Contains(body, "unifi_device_connected") {
		t.Errorf("a failed UniFi read must drop its values:\n%s", body)
	}
}

// The bar at the top is one component. A page that leaves it out, or draws its
// own, would have different icons and menus from the others.
func TestEveryPageHasTheSameHeader(t *testing.T) {
	pages, err := fs.Glob(static, "static/*.html")
	if err != nil || len(pages) < 3 {
		t.Fatalf("pages %v, %v", pages, err)
	}
	for _, p := range pages {
		b, _ := static.ReadFile(p)
		_, rest, _ := strings.Cut(string(b), "<body")
		_, rest, _ = strings.Cut(rest, ">\n")
		want := "<div id=\"topbar\" class=\"topbar band\"></div>\n<script src=\"common.js\"></script>\n<script src=\"header.js\"></script>\n"
		if !strings.HasPrefix(rest, want) {
			t.Errorf("%s must start with the shared bar", p)
		}
	}
}

// The page tells charts that aren't set up from charts that can't be read.
func TestDataSaysWhetherHistoryIsConfigured(t *testing.T) {
	for _, c := range []struct {
		name           string
		hist           Historian
		configured, ok bool
	}{
		{"no history source", nil, false, false},
		{"a failing source", &fakeHistory{err: errors.New("gone")}, true, false},
		{"a working source", &fakeHistory{}, true, true},
	} {
		w := httptest.NewRecorder()
		New(store.New(), c.hist, nil, false, false, nil, "").Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/data?range=1h", nil))
		var d struct {
			Configured *bool `json:"historyConfigured"`
			OK         *bool `json:"historyOk"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &d); err != nil || d.Configured == nil || d.OK == nil {
			t.Fatalf("%s: %d %s, %v", c.name, w.Code, w.Body, err)
		}
		if *d.Configured != c.configured || *d.OK != c.ok {
			t.Errorf("%s: historyConfigured %v, historyOk %v; want %v, %v", c.name, *d.Configured, *d.OK, c.configured, c.ok)
		}
	}
}

// The top bar's answer says whether updates are on, and has what they show
// at the moment it's asked for.
func TestHeaderHasUpdates(t *testing.T) {
	read := func(s *Server) (raw map[string]json.RawMessage, u updates.View) {
		t.Helper()
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/header", nil))
		if err := json.Unmarshal(w.Body.Bytes(), &raw); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(raw["updates"], &u); err != nil {
			t.Fatalf("updates: %v in %s", err, w.Body)
		}
		return raw, u
	}
	off := New(store.New(), nil, nil, false, false, nil, "")
	if raw, u := read(off); string(raw["updates"]) != `{"on":false}` || u.On {
		t.Errorf("off: updates is %s, want {\"on\":false}", raw["updates"])
	}

	on := New(store.New(), nil, nil, false, false, nil, "")
	tr := updates.NewTracker(nil)
	on.WatchUpdates(tr.View)
	if _, u := read(on); !u.On || u.Tried {
		t.Errorf("before a read: %+v, want on and not tried", u)
	}
	_ = tr.SetMetrics(time.Now(), updates.Reading{CheckOK: true, Ready: []updates.Ready{{App: "Plex", Current: "1.0", Latest: "1.1"}}}, nil)
	if _, u := read(on); !u.Tried || !reflect.DeepEqual(u.Ready, []updates.Row{{App: "Plex", Current: "1.0", Latest: "1.1"}}) {
		t.Errorf("after a read: %+v", u)
	}
}
