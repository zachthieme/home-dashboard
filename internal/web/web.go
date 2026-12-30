// Package web serves the dashboard page and its data.
package web

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/zachthieme/home-dashboard/internal/alerts"
	"github.com/zachthieme/home-dashboard/internal/github"
	"github.com/zachthieme/home-dashboard/internal/kube"
	"github.com/zachthieme/home-dashboard/internal/store"
	"github.com/zachthieme/home-dashboard/internal/unifi"
)

//go:embed static
var static embed.FS

// Link is a shortcut to another service.
type Link struct {
	Name string `json:"name"`
	URL  string `json:"url"`
	Note string `json:"note,omitempty"`
}

// LinkGroup is one menu at the top of the page.
type LinkGroup struct {
	Name  string `json:"name"`
	Links []Link `json:"links"`
}

// ParseLinks reads one "Name=URL | note" per line, where the note is optional.
// A "[Group]" line starts a new menu.
func ParseLinks(s string) ([]LinkGroup, error) {
	groups := []LinkGroup{}
	for line := range strings.Lines(s) {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "[") {
			name := strings.TrimSpace(strings.TrimSuffix(line[1:], "]"))
			if !strings.HasSuffix(line, "]") || name == "" {
				return nil, fmt.Errorf("link group %q must look like [Name]", line)
			}
			groups = append(groups, LinkGroup{Name: name, Links: []Link{}})
			continue
		}
		link, note, _ := strings.Cut(line, " | ")
		name, raw, _ := strings.Cut(link, "=")
		u, err := url.Parse(strings.TrimSpace(raw))
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || strings.TrimSpace(name) == "" {
			return nil, fmt.Errorf("link %q must look like Name=http://host", line)
		}
		if len(groups) == 0 {
			groups = append(groups, LinkGroup{Name: "Links"})
		}
		g := &groups[len(groups)-1]
		g.Links = append(g.Links, Link{strings.TrimSpace(name), u.String(), strings.TrimSpace(note)})
	}
	return groups, nil
}

// Gateway is the UniFi part of the page.
type Gateway struct {
	Configured bool             `json:"configured"`
	OK         bool             `json:"ok"`
	Updated    time.Time        `json:"updated,omitzero"`
	Rx         float64          `json:"rx"`
	Tx         float64          `json:"tx"`
	CPU        *float64         `json:"cpu"`
	Mem        *float64         `json:"mem"`
	Clients    int              `json:"clients"`
	SpeedTest  *unifi.SpeedTest `json:"speedTest"`
}

// Cluster is the Kubernetes part of the page.
type Cluster struct {
	Configured bool      `json:"configured"`
	OK         bool      `json:"ok"`
	Updated    time.Time `json:"updated,omitzero"`
	kube.Health
}

// Repo is one repository's open issues.
type Repo struct {
	Name    string    `json:"name"` // "owner/name"
	OK      bool      `json:"ok"`
	Refused bool      `json:"refused"` // the token can't see it
	Updated time.Time `json:"updated,omitzero"`
	github.Issues
}

// Alerts is what Alertmanager has firing.
type Alerts struct {
	Configured bool           `json:"configured"`
	OK         bool           `json:"ok"`
	Updated    time.Time      `json:"updated,omitzero"`
	Link       string         `json:"link,omitempty"` // where to see them in full
	Firing     []alerts.Alert `json:"firing"`
}

// Activity is someone's contribution graph.
type Activity struct {
	Login   string    `json:"login"` // empty when none is configured
	OK      bool      `json:"ok"`
	Refused bool      `json:"refused"`
	Updated time.Time `json:"updated,omitzero"`
	github.Contributions
}

// Server holds what the page shows.
type Server struct {
	store *store.Store
	links []LinkGroup

	mu      sync.Mutex
	gw      Gateway
	cluster Cluster
	repos   []Repo
	act     Activity
	alerts  Alerts
}

// New returns a server. gateway and cluster say whether a UniFi console and a
// Kubernetes cluster are configured; repos are the ones to show issues of,
// and login is whose contributions to show, if anyone's.
func New(st *store.Store, links []LinkGroup, gateway, cluster bool, repos []string, login string) *Server {
	s := &Server{store: st, links: links, gw: Gateway{Configured: gateway}, cluster: Cluster{Configured: cluster}, repos: []Repo{}, act: Activity{Login: login}}
	for _, r := range repos {
		s.repos = append(s.repos, Repo{Name: r})
	}
	return s
}

// WatchAlerts says that alerts are read, and where to see them in full.
func (s *Server) WatchAlerts(link string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.alerts = Alerts{Configured: true, Link: link, Firing: []alerts.Alert{}}
}

// SetAlerts records what is firing, or that reading it failed.
func (s *Server) SetAlerts(at time.Time, firing []alerts.Alert, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil {
		s.alerts.OK = false // keep the old list; the page says how old it is
		return
	}
	s.alerts = Alerts{Configured: true, OK: true, Updated: at, Link: s.alerts.Link, Firing: firing}
}

// SetIssues records a repository's open issues, or that reading them failed.
func (s *Server) SetIssues(at time.Time, repo string, found github.Issues, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.repos {
		r := &s.repos[i]
		switch {
		case r.Name != repo:
		case err != nil: // keep the old list; the page says how old it is
			r.OK, r.Refused = false, errors.Is(err, github.ErrRefused)
		default:
			*r = Repo{Name: repo, OK: true, Updated: at, Issues: found}
		}
	}
}

// SetCluster records a cluster reading, or that one failed.
func (s *Server) SetCluster(at time.Time, h kube.Health, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil {
		s.cluster.OK = false // keep the old numbers; the page marks them as stale
		return
	}
	s.cluster = Cluster{Configured: true, OK: true, Updated: at, Health: h}
}

// SetGateway records a UniFi reading, or that one failed.
func (s *Server) SetGateway(at time.Time, h unifi.Health, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil {
		s.gw.OK = false // keep the old numbers; the page marks them as stale
		return
	}
	s.gw = Gateway{
		Configured: true, OK: true, Updated: at,
		Rx: h.Load.Rx, Tx: h.Load.Tx, Clients: h.Clients, SpeedTest: h.SpeedTest,
	}
	if h.Load.HasStats {
		s.gw.CPU, s.gw.Mem = &h.Load.CPU, &h.Load.Mem
	}
}

// SetContributions records a contribution graph, or that reading it failed.
func (s *Server) SetContributions(at time.Time, found github.Contributions, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil { // keep the old graph; the page says how old it is
		s.act.OK, s.act.Refused = false, errors.Is(err, github.ErrRefused)
		return
	}
	s.act = Activity{Login: s.act.Login, OK: true, Updated: at, Contributions: found}
}

var ranges = map[string]struct{ span, step time.Duration }{
	"1h":  {time.Hour, time.Minute},
	"6h":  {6 * time.Hour, 2 * time.Minute},
	"24h": {24 * time.Hour, 5 * time.Minute},
	"7d":  {7 * 24 * time.Hour, 30 * time.Minute},
}

func (s *Server) data(w http.ResponseWriter, r *http.Request) {
	rg, ok := ranges[r.URL.Query().Get("range")]
	if !ok {
		http.Error(w, "range must be 1h, 6h, 24h or 7d", http.StatusBadRequest)
		return
	}
	now := time.Now()
	s.mu.Lock()
	gw, cluster, repos, act, al := s.gw, s.cluster, slices.Clone(s.repos), s.act, s.alerts
	s.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	err := json.NewEncoder(w).Encode(struct {
		Now      time.Time     `json:"now"`
		Step     int           `json:"step"` // seconds
		Status   store.Status  `json:"status"`
		Gateway  Gateway       `json:"gateway"`
		Cluster  Cluster       `json:"cluster"`
		History  store.History `json:"history"`
		Links    []LinkGroup   `json:"links"`
		Repos    []Repo        `json:"repos"`
		Activity Activity      `json:"activity"`
		Alerts   Alerts        `json:"alerts"`
	}{now, int(rg.step.Seconds()), s.store.Status(), gw, cluster, s.store.History(now, rg.span, rg.step), s.links, repos, act, al})
	if err != nil {
		slog.Debug("send data", "err", err)
	}
}

// Handler returns the routes. /healthz reports on this process only: if it
// followed the internet, Kubernetes would restart the pod in every outage.
func (s *Server) Handler() http.Handler {
	files, err := fs.Sub(static, "static")
	if err != nil {
		panic(err) // the folder is compiled in
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/data", s.data)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok\n")) })
	mux.Handle("GET /", http.FileServerFS(files))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		mux.ServeHTTP(w, r)
	})
}
