// Command home-dashboard shows whether the home internet is up, with history.
package main

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/zachthieme/home-dashboard/internal/alerts"
	"github.com/zachthieme/home-dashboard/internal/fleet"
	"github.com/zachthieme/home-dashboard/internal/github"
	"github.com/zachthieme/home-dashboard/internal/history"
	"github.com/zachthieme/home-dashboard/internal/kube"
	"github.com/zachthieme/home-dashboard/internal/netbox"
	"github.com/zachthieme/home-dashboard/internal/ntfy"
	"github.com/zachthieme/home-dashboard/internal/probe"
	"github.com/zachthieme/home-dashboard/internal/store"
	"github.com/zachthieme/home-dashboard/internal/unifi"
	"github.com/zachthieme/home-dashboard/internal/web"
)

//go:embed CHANGELOG.md
var changelog string

const (
	probeEvery   = time.Minute // is the internet up?
	probeTimeout = 3 * time.Second
	unifiEvery   = 5 * time.Minute
	kubeEvery    = 5 * time.Minute
	kubeRecheck  = 30 * time.Second // while something is down, to see it recover
	alertsEvery  = 5 * time.Minute  // the bell; ntfy gets alerts from Alertmanager straight away
	githubEvery  = 5 * time.Minute
	trayEvery    = 5 * time.Minute
	resumeRetry  = 30 * time.Second
)

func env(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func main() {
	if err := run(); err != nil {
		slog.Error("stopped", "err", err)
		os.Exit(1)
	}
}

func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	links, err := web.ParseLinks(os.Getenv("LINKS"))
	if err != nil {
		return fmt.Errorf("read LINKS: %w", err)
	}
	repos, err := github.ParseRepos(os.Getenv("GITHUB_REPOS"))
	if err != nil {
		return fmt.Errorf("read GITHUB_REPOS: %w", err)
	}
	apps, err := fleet.ParseApps(os.Getenv("APPS"))
	if err != nil {
		return fmt.Errorf("read APPS: %w", err)
	}
	login := env("GITHUB_USER", "")
	st := store.New()

	var console *unifi.Client
	if key := env("UNIFI_API_KEY", ""); key != "" {
		pin := env("UNIFI_CERT_SHA256", "")
		console, err = unifi.New(env("UNIFI_URL", "https://10.0.0.1"), env("UNIFI_SITE", "default"), key, pin)
		if err != nil {
			return err
		}
		if pin == "" {
			slog.Warn("UNIFI_CERT_SHA256 is not set, so the console's certificate isn't checked")
		}
	} else {
		slog.Warn("UNIFI_API_KEY is not set: showing checks only, without traffic or gateway load")
	}

	var cluster *kube.Client
	if u := env("KUBE_URL", ""); u != "" {
		cluster = kube.New(u)
	} else if cluster, err = kube.InCluster(); err != nil {
		slog.Warn("cluster health is off", "err", err)
	}

	// The charts' history is the metrics this process publishes, as kept by
	// VictoriaMetrics.
	var hist *history.Client
	var historian web.Historian
	if u := env("METRICS_URL", ""); u != "" {
		hist = history.New(u)
		historian = hist
	} else {
		slog.Warn("METRICS_URL is not set: no charts")
	}

	srv := web.New(st, historian, links, console != nil, cluster != nil, repos, login)
	var nb *netbox.Client
	if u := env("NETBOX_URL", ""); u != "" {
		nb = netbox.New(u, env("NETBOX_HOST", ""), env("NETBOX_TOKEN", ""))
	}
	if installer, scanner := env("NETINSTALL_URL", ""), env("NETBOX_SYNC_URL", ""); installer != "" || scanner != "" {
		if nb != nil {
			srv.EnableSetup(installer, scanner, nb)
		} else {
			srv.EnableSetup(installer, scanner, nil)
		}
	}
	// Runbooks come from GitHub when RUNBOOKS_REPO is set ("owner/name", the
	// runbooks/ folder and CHANGELOG.md at the top), else from RUNBOOKS_DIR. With
	// both, the folder is shown until GitHub has been read.
	runbookRepo := env("RUNBOOKS_REPO", "")
	if dir := env("RUNBOOKS_DIR", ""); dir != "" || runbookRepo != "" {
		srv.EnableRunbooks(dir, env("RUNBOOKS_URL", ""))
		srv.SetChangelog(changelog)
	}
	prober := &probe.Prober{
		Targets: strings.Fields(env("PROBE_TARGETS", "1.1.1.1:443 8.8.8.8:443 9.9.9.9:443")),
		Gateway: env("GATEWAY_ADDR", "10.0.0.1:443"),
		Timeout: probeTimeout,
	}

	var wg sync.WaitGroup
	wg.Go(func() { prober.Run(ctx, probeEvery, st.AddRound) })
	if hist != nil {
		wg.Go(func() { resume(ctx, hist, st) })
	}
	if console != nil {
		wg.Go(func() { pollUnifi(ctx, console, srv) })
	}
	if cluster != nil {
		wg.Go(func() { pollCluster(ctx, cluster, hist, apps, srv) })
		if nb != nil {
			tray := env("NETBOX_TRAY", "Pi tray")
			srv.WatchTray()
			wg.Go(func() {
				poll(ctx, "NetBox", trayEvery, func() error {
					slots, err := nb.Slots(ctx, tray)
					if ctx.Err() == nil {
						srv.SetTray(time.Now(), slots, err)
					}
					return err
				})
			})
		}
	}
	gh := github.New(env("GITHUB_API_URL", "https://api.github.com"), env("GITHUB_TOKEN", ""))
	for _, repo := range repos {
		wg.Go(func() {
			pollGitHub(ctx, repo, func() error {
				found, err := gh.Issues(ctx, repo)
				srv.SetIssues(time.Now(), repo, found, err)
				return err
			})
		})
	}
	if runbookRepo != "" {
		wg.Go(func() {
			pollGitHub(ctx, "runbooks", func() error {
				files, err := gh.Markdown(ctx, runbookRepo, env("RUNBOOKS_PATH", "runbooks"), "CHANGELOG.md")
				if err == nil {
					srv.SetRunbooks(files) // on a failure, keep what was read last
				}
				return err
			})
		})
	}
	if login != "" {
		wg.Go(func() {
			pollGitHub(ctx, "contributions", func() error {
				found, err := gh.Contributions(ctx, login)
				srv.SetContributions(time.Now(), found, err)
				return err
			})
		})
	}
	if u := env("ALERTMANAGER_URL", ""); u != "" {
		srv.WatchAlerts(env("ALERTS_LINK", ""))
		am := alerts.New(u)
		poke := make(chan struct{}, 1)
		wg.Go(func() { pollAlerts(ctx, am, srv, poke) })
		// The topic Alertmanager and UniFi notify: a new message means the
		// firing list has likely changed, so it's read again at once.
		if t := env("NTFY_TOPIC_URL", ""); t != "" {
			srv.WatchFeed()
			wg.Go(func() {
				ntfy.New(t).Run(ctx, 12*time.Hour, srv.SetFeed, func(e ntfy.Event) {
					srv.AddEvent(time.Now(), e)
					select {
					case poke <- struct{}{}:
					default:
					}
				})
			})
		}
	}

	// Requests end with ctx, so open /api/stream connections don't hold up shutdown.
	hs := &http.Server{Addr: env("LISTEN", ":8080"), Handler: srv.Handler(), ReadHeaderTimeout: 5 * time.Second,
		BaseContext: func(net.Listener) context.Context { return ctx }}
	failed := make(chan error, 1)
	go func() { failed <- hs.ListenAndServe() }()
	slog.Info("listening", "addr", hs.Addr)

	select {
	case err = <-failed:
		stop()
	case <-ctx.Done():
		shut, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		err = hs.Shutdown(shut)
	}
	wg.Wait()
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// resume reads back how long the current state has lasted, from before this
// process started. It waits for the first checks, so the two can be compared.
func resume(ctx context.Context, h *history.Client, st *store.Store) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(resumeRetry):
		}
		state, since, err := h.State(ctx, time.Now())
		if err == nil {
			st.Resume(state, since)
			slog.Info("state read back from the metrics", "state", state, "since", since)
			return
		}
		slog.Warn("can't read the past state from the metrics yet", "err", err)
	}
}

// A pollLoop reads one source until its context ends: once at the start, then
// every so often. It logs when reads start failing and when they work again,
// not on every read.
type pollLoop struct {
	every     time.Duration // from the start of one read to the start of the next
	failing   string        // warned, with the error, when reads start failing
	again     string        // logged when they work again
	againArgs []any         // added to again
	log       *slog.Logger  // nil is slog.Default()
}

// run calls read, which stores what it finds, until ctx ends. A read that
// ctx ends during logs nothing.
func (p pollLoop) run(ctx context.Context, read func() error) {
	p.runPaced(ctx, func() (time.Duration, error) { return 0, read() })
}

// runPaced is run for a source that picks its own wait: read returns how long
// to wait for the next read, counted from when it returns, or 0 for every.
func (p pollLoop) runPaced(ctx context.Context, read func() (time.Duration, error)) {
	log := p.log
	if log == nil {
		log = slog.Default()
	}
	tick := time.NewTicker(p.every)
	defer tick.Stop()
	failing := false
	var wait time.Duration
	for {
		if wait > 0 {
			tick.Reset(p.every) // back to every, counted from this read
		}
		var err error
		wait, err = read()
		if ctx.Err() != nil {
			return
		}
		switch {
		case err != nil && !failing: // log the change, not every read
			log.Warn(p.failing, "err", err)
		case err == nil && failing:
			log.Info(p.again, p.againArgs...)
		}
		failing = err != nil
		var next <-chan time.Time = tick.C
		if wait > 0 {
			next = time.After(wait)
		}
		select {
		case <-ctx.Done():
			return
		case <-next:
		}
	}
}

// pollUnifi reads the console until ctx ends.
func pollUnifi(ctx context.Context, c *unifi.Client, srv *web.Server) {
	tick := time.NewTicker(unifiEvery)
	defer tick.Stop()
	failing := false
	for {
		h, err := c.Health(ctx)
		if ctx.Err() != nil {
			return
		}
		srv.SetGateway(time.Now(), h, err)
		if err == nil {
			devices, derr := c.Devices(ctx)
			srv.SetDevices(devices, derr)
			err = derr
		} else {
			srv.SetDevices(nil, err)
		}
		switch {
		case err != nil && !failing: // log the change, not every poll
			slog.Warn("UniFi is not answering", "err", err)
		case err == nil && failing:
			slog.Info("UniFi is answering again")
		}
		failing = err != nil
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// poll calls read, which stores what it finds, until ctx ends.
func poll(ctx context.Context, what string, every time.Duration, read func() error) {
	tick := time.NewTicker(every)
	defer tick.Stop()
	failing := false
	for {
		err := read()
		if ctx.Err() != nil {
			return
		}
		switch {
		case err != nil && !failing: // log the change, not every poll
			slog.Warn("can't read "+what, "err", err)
		case err == nil && failing:
			slog.Info("reading " + what + " again")
		}
		failing = err != nil
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// pollCluster reads the cluster's health until ctx ends, and what its metrics
// say if hist isn't nil. Without metrics the page still shows what's up.
func pollCluster(ctx context.Context, c *kube.Client, hist *history.Client, apps []fleet.App, srv *web.Server) {
	metricsFailing := false
	failing := false
	for {
		h, err := c.Health(ctx)
		var m *fleet.Metrics
		if hist != nil && err == nil {
			var merr error
			if m, merr = fleet.Read(ctx, hist); merr != nil && !metricsFailing && ctx.Err() == nil {
				slog.Warn("can't read the machines' metrics", "err", merr)
			}
			metricsFailing = merr != nil
		}
		if ctx.Err() != nil {
			return
		}
		view := fleet.Build(h, m, apps)
		srv.SetCluster(time.Now(), h, view, err)
		wait := kubeEvery
		if err != nil || !view.Settled(h) {
			wait = kubeRecheck
		}
		switch {
		case err != nil && !failing: // log the change, not every poll
			slog.Warn("the cluster is not answering", "err", err)
		case err == nil && failing:
			slog.Info("the cluster is answering again")
		}
		failing = err != nil
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

// pollAlerts reads what Alertmanager has firing until ctx ends.
func pollAlerts(ctx context.Context, c *alerts.Client, srv *web.Server, poke <-chan struct{}) {
	tick := time.NewTicker(alertsEvery)
	defer tick.Stop()
	failing := false
	for {
		found, err := c.Firing(ctx)
		if ctx.Err() != nil {
			return
		}
		srv.SetAlerts(time.Now(), found, err)
		switch {
		case err != nil && !failing: // log the change, not every poll
			slog.Warn("Alertmanager is not answering", "err", err)
		case err == nil && failing:
			slog.Info("Alertmanager is answering again")
		}
		failing = err != nil
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		case <-poke:
			// A burst of notifications comes at once; let it settle, then read.
			select {
			case <-ctx.Done():
				return
			case <-time.After(2 * time.Second):
			}
		}
	}
}

// pollGitHub calls read, which stores what it finds, until ctx ends.
func pollGitHub(ctx context.Context, what string, read func() error) {
	tick := time.NewTicker(githubEvery)
	defer tick.Stop()
	failing := false
	for {
		err := read()
		if ctx.Err() != nil {
			return
		}
		switch {
		case err != nil && !failing: // log the change, not every poll
			slog.Warn("can't read from GitHub", "err", err)
		case err == nil && failing:
			slog.Info("reading from GitHub again", "what", what)
		}
		failing = err != nil
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}
