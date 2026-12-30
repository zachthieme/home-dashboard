package web

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"github.com/zachthieme/home-dashboard/internal/alerts"
	"github.com/zachthieme/home-dashboard/internal/github"
	"github.com/zachthieme/home-dashboard/internal/kube"
	"github.com/zachthieme/home-dashboard/internal/store"
	"github.com/zachthieme/home-dashboard/internal/unifi"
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
	s := New(store.New(), []LinkGroup{}, true, true, []string{"me/lab"}, "me")
	s.SetGateway(time.Now(), unifi.Health{Load: store.Load{Rx: 5}}, nil)
	s.SetGateway(time.Now(), unifi.Health{}, errors.New("gone"))
	s.SetCluster(time.Now(), kube.Health{Pods: 5}, nil)
	s.SetCluster(time.Now(), kube.Health{}, errors.New("gone"))
	s.SetIssues(time.Now(), "me/lab", github.Issues{Open: []github.Issue{{Number: 7}}}, nil)
	s.SetIssues(time.Now(), "me/lab", github.Issues{}, fmt.Errorf("list: %w", github.ErrRefused))
	s.WatchAlerts("http://grafana/alerting")
	s.SetAlerts(time.Now(), []alerts.Alert{{Name: "KubeNodeNotReady"}}, nil)
	s.SetAlerts(time.Now(), nil, errors.New("gone"))
	h := s.Handler()
	for path, want := range map[string]int{
		"/": 200, "/app.js": 200, "/fonts/schibsted-grotesk.woff2": 200, "/healthz": 200, "/nope": 404,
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
				Alerts  Alerts
			}
			if err := json.Unmarshal(w.Body.Bytes(), &d); err != nil || d.Gateway.OK || d.Gateway.Rx != 5 || d.Cluster.OK || d.Cluster.Pods != 5 {
				t.Errorf("a failed poll must keep old numbers but mark them: %+v, %v", d, err)
			}
			if len(d.Repos) != 1 || d.Repos[0].OK || !d.Repos[0].Refused || len(d.Repos[0].Open) != 1 {
				t.Errorf("a failed read must keep the old issues but mark them: %+v", d.Repos)
			}
			if a := d.Alerts; !a.Configured || a.OK || len(a.Firing) != 1 || a.Link != "http://grafana/alerting" {
				t.Errorf("a failed read must keep the old alerts but mark them: %+v", a)
			}
		}
	}
}
