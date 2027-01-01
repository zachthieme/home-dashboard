package web

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/zachthieme/home-dashboard/internal/netbox"
)

// Boards lists the machines that could be installed.
type Boards interface {
	Boards(ctx context.Context) ([]netbox.Board, error)
}

// boardsFor is how long the list of boards is good for. NetBox can take seconds
// to answer, so the page gets the last list at once and a newer one next time.
const boardsFor = time.Minute

// statusWait is how long the page waits for a service that isn't answering.
const statusWait = 3 * time.Second

const maxAnswer = 1 << 20

// setup is the Setup tab: a relay to the network installer and to netbox-sync,
// neither of which the browser can reach. The installer checks the password.
type setup struct {
	installer, scanner string // addresses, or empty
	boards             Boards
	client             *http.Client

	mu      sync.Mutex
	list    []netbox.Board
	listAt  time.Time // when it was last asked for
	err     error     // why the last try failed; list is then the one before
	reading bool
}

// EnableSetup turns on the Setup tab. Either address may be empty.
func (s *Server) EnableSetup(installer, scanner string, boards Boards) {
	s.setup = &setup{installer: strings.TrimRight(installer, "/"), scanner: strings.TrimRight(scanner, "/"), boards: boards,
		client: &http.Client{Timeout: 10 * time.Second}}
	if boards != nil {
		go func() { _, _ = s.setup.fresh(context.Background()) }() // ready for the first visit
	}
}

// fresh asks NetBox for the boards now. Whatever erases a drive uses this one.
func (u *setup) fresh(ctx context.Context) ([]netbox.Board, error) {
	if u.boards == nil {
		return nil, errors.New("NetBox isn't configured")
	}
	u.mu.Lock()
	u.reading = true
	u.mu.Unlock()
	list, err := u.boards.Boards(ctx)
	u.mu.Lock()
	defer u.mu.Unlock()
	u.reading, u.listAt, u.err = false, time.Now(), err
	if err == nil {
		u.list = list
	}
	return list, err
}

// known returns the last list without waiting, and renews it in the background
// when it's old. Only the very first call has to wait.
func (u *setup) known(ctx context.Context) ([]netbox.Board, error) {
	u.mu.Lock()
	list, err, never := u.list, u.err, u.listAt.IsZero()
	old := !u.reading && time.Since(u.listAt) > boardsFor
	if old && !never {
		u.reading = true // one at a time
	}
	u.mu.Unlock()
	if u.boards == nil || never {
		return u.fresh(ctx)
	}
	if old {
		go func() { _, _ = u.fresh(context.WithoutCancel(ctx)) }()
	}
	return list, err
}

// call asks one of the services and returns its status and JSON answer.
func (u *setup) call(ctx context.Context, method, url string, body any) (int, json.RawMessage, error) {
	b, err := json.Marshal(body)
	if err != nil {
		return 0, nil, fmt.Errorf("encode request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, bytes.NewReader(b))
	if err != nil {
		return 0, nil, fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := u.client.Do(req)
	if err != nil {
		return 0, nil, fmt.Errorf("call %s: %w", req.URL.Host, err)
	}
	defer func() { _ = res.Body.Close() }()
	got, err := io.ReadAll(io.LimitReader(res.Body, maxAnswer))
	if err != nil || !json.Valid(got) {
		return 0, nil, fmt.Errorf("%s gave no usable answer (%s)", req.URL.Host, res.Status)
	}
	return res.StatusCode, got, nil
}

func reply(w http.ResponseWriter, code int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	if err := json.NewEncoder(w).Encode(body); err != nil {
		slog.Debug("send setup answer", "err", err)
	}
}

func problem(w http.ResponseWriter, code int, text string) {
	reply(w, code, map[string]string{"error": text})
}

// setupBoard is a board and whether it's off limits.
type setupBoard struct {
	netbox.Board
	InCluster bool `json:"inCluster"`
}

func (s *Server) setupStatus(w http.ResponseWriter, r *http.Request) {
	u := s.setup
	var out struct {
		Installer struct {
			Configured bool            `json:"configured"`
			OK         bool            `json:"ok"`
			Status     json.RawMessage `json:"status,omitempty"`
		} `json:"installer"`
		Scanner struct {
			Configured bool            `json:"configured"`
			OK         bool            `json:"ok"`
			Status     json.RawMessage `json:"status,omitempty"`
		} `json:"scanner"`
		Boards    []setupBoard `json:"boards"`
		BoardsOK  bool         `json:"boardsOk"`
		ClusterOK bool         `json:"clusterOk"` // false: inCluster can't be trusted
		NetBox    string       `json:"netbox,omitempty"`
		Runbooks  bool         `json:"runbooks"`
	}
	out.Runbooks = s.runbooks != ""
	out.Boards = []setupBoard{}
	out.NetBox = s.linkTo("NetBox")
	quick, cancel := context.WithTimeout(r.Context(), statusWait)
	defer cancel()
	var wg sync.WaitGroup
	if u.installer != "" {
		out.Installer.Configured = true
		wg.Go(func() {
			code, got, err := u.call(quick, http.MethodGet, u.installer+"/status", nil)
			out.Installer.OK, out.Installer.Status = err == nil && code == http.StatusOK, got
		})
	}
	if u.scanner != "" {
		out.Scanner.Configured = true
		wg.Go(func() {
			code, got, err := u.call(quick, http.MethodGet, u.scanner+"/status", nil)
			out.Scanner.OK, out.Scanner.Status = err == nil && code == http.StatusOK, got
		})
	}
	wg.Go(func() {
		read := u.known
		if r.URL.Query().Has("fresh") {
			read = u.fresh
		}
		boards, err := read(r.Context())
		out.BoardsOK = err == nil
		nodes, ok := s.nodes()
		out.ClusterOK = ok
		for _, b := range boards {
			out.Boards = append(out.Boards, setupBoard{b, slices.Contains(nodes, b.Name)})
		}
	})
	wg.Wait()
	reply(w, http.StatusOK, out)
}

// linkTo returns the address of the named link in the top bar, or "".
func (s *Server) linkTo(name string) string {
	for _, g := range s.links {
		for _, l := range g.Links {
			if strings.EqualFold(l.Name, name) {
				return l.URL
			}
		}
	}
	return ""
}

// nodes lists the cluster's nodes, and whether that list is current.
func (s *Server) nodes() ([]string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	names := make([]string, 0, len(s.cluster.Nodes))
	for _, n := range s.cluster.Nodes {
		names = append(names, n.Name)
	}
	return names, s.cluster.OK && len(names) > 0
}

func (s *Server) setupStart(w http.ResponseWriter, r *http.Request) {
	u := s.setup
	var q struct {
		Name     string `json:"name"`
		Mode     string `json:"mode"`
		Image    string `json:"image"`
		Disk     string `json:"disk"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 8192)).Decode(&q); err != nil {
		problem(w, http.StatusBadRequest, "The request couldn't be read.")
		return
	}
	boards, err := u.fresh(r.Context())
	if err != nil {
		problem(w, http.StatusBadGateway, "NetBox isn't answering, so the Pi's address isn't known.")
		return
	}
	i := slices.IndexFunc(boards, func(b netbox.Board) bool { return b.Name == q.Name })
	if i < 0 {
		problem(w, http.StatusNotFound, "NetBox has no Raspberry Pi called "+q.Name+" with a MAC address on eth0.")
		return
	}
	nodes, ok := s.nodes()
	switch {
	case !ok: // it might be a node: better not
		problem(w, http.StatusConflict, "The cluster isn't answering, so it isn't clear whether this Pi is part of it.")
		return
	case slices.Contains(nodes, q.Name):
		problem(w, http.StatusConflict, q.Name+" is in the cluster. Remove it there first.")
		return
	}
	if q.Disk == "" {
		q.Disk = "auto"
	}
	u.relay(w, r, u.installer, "/start", map[string]string{"mac": boards[i].MAC, "name": q.Name, "mode": q.Mode, "image": q.Image, "disk": q.Disk, "password": q.Password})
}

func (s *Server) setupStop(w http.ResponseWriter, r *http.Request) {
	var q struct {
		Password string `json:"password"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 8192)).Decode(&q); err != nil {
		problem(w, http.StatusBadRequest, "The request couldn't be read.")
		return
	}
	s.setup.relay(w, r, s.setup.installer, "/stop", map[string]string{"password": q.Password})
}

func (s *Server) setupScan(w http.ResponseWriter, r *http.Request) {
	s.setup.relay(w, r, s.setup.scanner, "/scan", nil)
}

func (u *setup) relay(w http.ResponseWriter, r *http.Request, base, path string, body any) {
	if base == "" {
		problem(w, http.StatusNotFound, "That isn't set up.")
		return
	}
	code, got, err := u.call(r.Context(), http.MethodPost, base+path, body)
	if err != nil {
		slog.Warn("setup request failed", "path", path, "err", err)
		problem(w, http.StatusBadGateway, "It isn't answering.")
		return
	}
	reply(w, code, got)
}

// setupRoutes adds the tab's requests. Another site's page can't send the ones
// that change something.
func (s *Server) setupRoutes(mux *http.ServeMux) {
	if s.setup == nil {
		return
	}
	guard := http.NewCrossOriginProtection()
	mux.HandleFunc("GET /api/setup", s.setupStatus)
	mux.Handle("POST /api/setup/start", guard.Handler(http.HandlerFunc(s.setupStart)))
	mux.Handle("POST /api/setup/stop", guard.Handler(http.HandlerFunc(s.setupStop)))
	mux.Handle("POST /api/setup/scan", guard.Handler(http.HandlerFunc(s.setupScan)))
}
