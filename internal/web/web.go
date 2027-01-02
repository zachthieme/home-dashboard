// Package web serves the dashboard page and its data.
package web

import (
	"context"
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
	"github.com/zachthieme/home-dashboard/internal/fleet"
	"github.com/zachthieme/home-dashboard/internal/github"
	"github.com/zachthieme/home-dashboard/internal/kube"
	"github.com/zachthieme/home-dashboard/internal/netbox"
	"github.com/zachthieme/home-dashboard/internal/ntfy"
	"github.com/zachthieme/home-dashboard/internal/store"
	"github.com/zachthieme/home-dashboard/internal/unifi"
	"github.com/zachthieme/home-dashboard/internal/updates"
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
	fleet.View
	Tray Tray `json:"tray"`
}

// Tray is where each machine sits, as NetBox has it.
type Tray struct {
	Configured bool          `json:"configured"`
	OK         bool          `json:"ok"`
	Refused    bool          `json:"refused"`
	Updated    time.Time     `json:"updated,omitzero"`
	Slots      []netbox.Slot `json:"slots"`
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
	// Feed is the ntfy topic the alerts and UniFi alarms go to: "" when it
	// isn't followed, "ok" while the stream is open, "down" while it isn't.
	Feed   string       `json:"feed,omitempty"`
	Recent []ntfy.Event `json:"recent"` // newest first, the last keepEvents
}

// keepEvents is how far back the bell lists notifications, and maxEvents how
// many at most.
const (
	keepEvents = 12 * time.Hour
	maxEvents  = 50
)

// Activity is someone's contribution graph.
type Activity struct {
	Login   string    `json:"login"` // empty when none is configured
	OK      bool      `json:"ok"`
	Refused bool      `json:"refused"`
	Updated time.Time `json:"updated,omitzero"`
	github.Contributions
}

// Historian reads the charts' data back from where the metrics are kept.
type Historian interface {
	History(ctx context.Context, now time.Time, span, step time.Duration) (store.History, error)
}

// cacheFor is how long a range's history is reused: the page asks every 10 s,
// and the metrics change every 30 s.
const cacheFor = 15 * time.Second

type cached struct {
	at time.Time
	h  store.History
	ok bool
}

// Server holds what the page shows.
type Server struct {
	store   *store.Store
	history Historian // nil: no charts
	links   []LinkGroup
	setup   *setup // nil: no Setup tab

	runbooksOn              bool                // there's a Runbooks page
	runbooks, runbookSource string              // folder (may be empty) and the runbooks' web address
	changelog               string              // the dashboard's own
	updates                 func() updates.View // nil: updates are off

	mu       sync.Mutex
	fetched  github.MarkdownFiles // runbooks read from GitHub, and where each is; nil Files: use the folder
	gw       Gateway
	devices  []unifi.Device
	devOK    bool
	cluster  Cluster
	repos    []Repo
	act      Activity
	alerts   Alerts
	cache    map[string]cached
	histFail bool
	watchers map[chan struct{}]struct{} // open /api/stream connections
}

// New returns a server. hist is where the charts come from, if anywhere;
// gateway and cluster say whether a UniFi console and a Kubernetes cluster are
// configured; repos are the ones to show issues of, and login is whose
// contributions to show, if anyone's.
func New(st *store.Store, hist Historian, links []LinkGroup, gateway, cluster bool, repos []string, login string) *Server {
	s := &Server{store: st, history: hist, links: links, gw: Gateway{Configured: gateway}, cluster: Cluster{Configured: cluster},
		repos: []Repo{}, act: Activity{Login: login}, cache: map[string]cached{}, watchers: map[chan struct{}]struct{}{}}
	for _, r := range repos {
		s.repos = append(s.repos, Repo{Name: r})
	}
	return s
}

// WatchAlerts says that alerts are read, and where to see them in full.
func (s *Server) WatchAlerts(link string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.alerts = Alerts{Configured: true, Link: link, Firing: []alerts.Alert{}, Recent: []ntfy.Event{}}
}

// WatchUpdates says that updates are read, and view is what they show. The
// top bar asks it each time it loads, so a change in updates tells no open
// page.
func (s *Server) WatchUpdates(view func() updates.View) {
	s.updates = view
}

// WatchFeed says that the ntfy topic is followed.
func (s *Server) WatchFeed() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.alerts.Configured, s.alerts.Feed = true, "down"
	if s.alerts.Recent == nil {
		s.alerts.Recent = []ntfy.Event{}
	}
}

// SetFeed records whether the ntfy stream is open.
func (s *Server) SetFeed(ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.alerts.Feed = map[bool]string{true: "ok", false: "down"}[ok]
}

// AddEvent records a notification from the ntfy topic and tells open pages.
func (s *Server) AddEvent(now time.Time, e ntfy.Event) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if slices.ContainsFunc(s.alerts.Recent, func(x ntfy.Event) bool { return x.ID == e.ID }) {
		return // seen before a reconnect
	}
	r := append([]ntfy.Event{e}, s.alerts.Recent...)
	slices.SortStableFunc(r, func(a, b ntfy.Event) int { return b.Time.Compare(a.Time) })
	r = slices.DeleteFunc(r, func(x ntfy.Event) bool { return now.Sub(x.Time) > keepEvents })
	s.alerts.Recent = r[:min(len(r), maxEvents)]
	s.notifyLocked()
}

// notifyLocked tells every open page to load again. s.mu must be held.
func (s *Server) notifyLocked() {
	for c := range s.watchers {
		select {
		case c <- struct{}{}:
		default: // one is already waiting
		}
	}
}

// SetAlerts records what is firing, or that reading it failed.
func (s *Server) SetAlerts(at time.Time, firing []alerts.Alert, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil {
		s.alerts.OK = false // keep the old list; the page says how old it is
		return
	}
	changed := !slices.EqualFunc(firing, s.alerts.Firing, func(a, b alerts.Alert) bool { return a.Name == b.Name && a.Where == b.Where && a.Since.Equal(b.Since) })
	s.alerts.OK, s.alerts.Updated, s.alerts.Firing = true, at, firing
	if changed {
		s.notifyLocked()
	}
}

// stream tells the page, as server-sent events, whenever alerts change, so
// the bell doesn't wait for the page's next load.
func (s *Server) stream(w http.ResponseWriter, r *http.Request) {
	fl, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	c := make(chan struct{}, 1)
	s.mu.Lock()
	s.watchers[c] = struct{}{}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.watchers, c)
		s.mu.Unlock()
	}()
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = fmt.Fprint(w, "retry: 5000\n\n")
	fl.Flush()
	ping := time.NewTicker(25 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-c:
			_, _ = fmt.Fprint(w, "data: alerts\n\n")
		case <-ping.C:
			_, _ = fmt.Fprint(w, ": ping\n\n")
		}
		fl.Flush()
	}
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
func (s *Server) SetCluster(at time.Time, h kube.Health, v fleet.View, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil {
		s.cluster.OK = false // keep the old numbers; the page marks them as stale
		return
	}
	s.cluster = Cluster{Configured: true, OK: true, Updated: at, Health: h, View: v, Tray: s.cluster.Tray}
}

// WatchTray says that NetBox is asked where the machines sit.
func (s *Server) WatchTray() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cluster.Tray = Tray{Configured: true, Slots: []netbox.Slot{}}
}

// SetTray records where the machines sit, or that reading it failed.
func (s *Server) SetTray(at time.Time, slots []netbox.Slot, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := &s.cluster.Tray
	if err != nil { // keep the last layout: machines rarely move
		t.OK, t.Refused = false, errors.Is(err, netbox.ErrRefused)
		return
	}
	*t = Tray{Configured: true, OK: true, Updated: at, Slots: slots}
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

// SetDevices records the UniFi devices, or that reading them failed.
func (s *Server) SetDevices(devices []unifi.Device, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil {
		s.devOK = false // no device metrics while they can't be read
		return
	}
	s.devices, s.devOK = devices, true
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

// historyFor returns a range's history, reused for a few seconds. When it
// can't be read, the charts are empty and the page says so.
func (s *Server) historyFor(ctx context.Context, key string, now time.Time, span, step time.Duration) (store.History, bool) {
	if s.history == nil {
		return store.Empty(), false
	}
	s.mu.Lock()
	c, hit := s.cache[key]
	s.mu.Unlock()
	if hit && now.Sub(c.at) < cacheFor {
		return c.h, c.ok
	}
	h, err := s.history.History(ctx, now, span, step)
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case err != nil && !s.histFail: // log the change, not every request
		slog.Warn("can't read the history from the metrics", "err", err)
	case err == nil && s.histFail:
		slog.Info("reading the history again")
	}
	s.histFail = err != nil
	s.cache[key] = cached{now, h, err == nil}
	return h, err == nil
}

func (s *Server) data(w http.ResponseWriter, r *http.Request) {
	key := r.URL.Query().Get("range")
	rg, ok := ranges[key]
	if !ok {
		http.Error(w, "range must be 1h, 6h, 24h or 7d", http.StatusBadRequest)
		return
	}
	now := time.Now()
	hist, histOK := s.historyFor(r.Context(), key, now, rg.span, rg.step)
	s.mu.Lock()
	gw, cluster, repos, act := s.gw, s.cluster, slices.Clone(s.repos), s.act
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
		HistConf bool          `json:"historyConfigured"` // false: there's nowhere to read the history from
		HistOK   bool          `json:"historyOk"`         // false: the charts are empty, because there's nowhere to read the history from or it can't be read
		Links    []LinkGroup   `json:"links"`
		Repos    []Repo        `json:"repos"`
		Activity Activity      `json:"activity"`
	}{now, int(rg.step.Seconds()), s.store.Status(), gw, cluster, hist, s.history != nil, histOK, s.links, repos, act})
	if err != nil {
		slog.Debug("send data", "err", err)
	}
}

// header is what the bar at the top of every page shows.
func (s *Server) header(w http.ResponseWriter, _ *http.Request) {
	now := time.Now()
	s.mu.Lock()
	al := s.alerts
	// Leave out notifications that have grown too old since the last one
	// arrived. A new slice, so the stored list, and any other request's copy
	// of it, stay as they are.
	al.Recent = make([]ntfy.Event, 0, len(s.alerts.Recent))
	for _, e := range s.alerts.Recent {
		if now.Sub(e.Time) <= keepEvents {
			al.Recent = append(al.Recent, e)
		}
	}
	s.mu.Unlock()
	var up any = struct {
		On bool `json:"on"`
	}{false}
	if s.updates != nil {
		up = s.updates()
	}
	w.Header().Set("Cache-Control", "no-store")
	reply(w, http.StatusOK, struct {
		Now      time.Time   `json:"now"`
		Links    []LinkGroup `json:"links"`
		Alerts   Alerts      `json:"alerts"`
		Updates  any         `json:"updates"`  // an updates.View, or only on: false
		Setup    bool        `json:"setup"`    // there's a Setup tab
		Runbooks bool        `json:"runbooks"` // there's a Runbooks page
	}{now, s.links, al, up, s.setup != nil, s.runbooksOn})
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
	mux.HandleFunc("GET /api/header", s.header)
	mux.HandleFunc("GET /api/stream", s.stream)
	mux.HandleFunc("GET /metrics", s.metrics)
	s.setupRoutes(mux)
	if s.runbooksOn {
		mux.HandleFunc("GET /api/runbooks", s.runbookList)
	}
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok\n")) })
	mux.Handle("GET /", http.FileServerFS(files))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		mux.ServeHTTP(w, r)
	})
}
