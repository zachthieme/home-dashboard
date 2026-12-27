// Package web serves the dashboard page and its data.
package web

import (
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/zachthieme/home-dashboard/internal/store"
	"github.com/zachthieme/home-dashboard/internal/unifi"
)

//go:embed static
var static embed.FS

// Link is a shortcut shown at the top of the page.
type Link struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

// ParseLinks reads one "Name=URL" per line.
func ParseLinks(s string) ([]Link, error) {
	links := []Link{}
	for line := range strings.Lines(s) {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		name, raw, _ := strings.Cut(line, "=")
		u, err := url.Parse(strings.TrimSpace(raw))
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || strings.TrimSpace(name) == "" {
			return nil, fmt.Errorf("link %q must look like Name=http://host", line)
		}
		links = append(links, Link{strings.TrimSpace(name), u.String()})
	}
	return links, nil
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

// Server holds what the page shows.
type Server struct {
	store *store.Store
	links []Link

	mu sync.Mutex
	gw Gateway
}

// New returns a server. gateway says whether a UniFi console is configured.
func New(st *store.Store, links []Link, gateway bool) *Server {
	return &Server{store: st, links: links, gw: Gateway{Configured: gateway}}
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
	gw := s.gw
	s.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	err := json.NewEncoder(w).Encode(struct {
		Now     time.Time     `json:"now"`
		Step    int           `json:"step"` // seconds
		Status  store.Status  `json:"status"`
		Gateway Gateway       `json:"gateway"`
		History store.History `json:"history"`
		Links   []Link        `json:"links"`
	}{now, int(rg.step.Seconds()), s.store.Status(), gw, s.store.History(now, rg.span, rg.step), s.links})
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
