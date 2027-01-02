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
	"slices"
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
	"github.com/zachthieme/home-dashboard/internal/updates"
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
	// Updates: the metrics, and each repo's latest release, or sooner
	// after a read of it failed.
	updatesEvery  = 5 * time.Minute
	releasesEvery = time.Hour
	releasesRetry = 5 * time.Minute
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
	updateSet, err := readUpdatesSetup(os.Getenv)
	if err != nil {
		return err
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
			wg.Go(func() { pollTray(ctx, nb, tray, srv) })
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
				found, err := gh.Markdown(ctx, runbookRepo, env("RUNBOOKS_PATH", "runbooks"), "CHANGELOG.md")
				if err == nil {
					srv.SetRunbooks(found) // on a failure, keep what was read last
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
	startUpdates(ctx, &wg, updateSet, hist, gh, srv)
	if u := env("ALERTMANAGER_URL", ""); u != "" {
		srv.WatchAlerts(env("ALERTS_LINK", ""))
		am := alerts.New(u)
		wake := newPollWaker()
		wg.Go(func() { pollAlerts(ctx, am, srv, wake) })
		// The topic Alertmanager and UniFi notify: a new message means the
		// firing list has likely changed, so it's read again at once.
		if t := env("NTFY_TOPIC_URL", ""); t != "" {
			srv.WatchFeed()
			wg.Go(func() {
				ntfy.New(t).Run(ctx, 12*time.Hour, srv.SetFeed, func(e ntfy.Event) {
					srv.AddEvent(time.Now(), e)
					wake.poke()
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
	failArgs  []any         // added to failing, before the error
	again     string        // logged when they work again
	againArgs []any         // added to again
	wake      pollWaker     // if not nil, a poke reads again early, after pollSettle
	log       *slog.Logger  // nil is slog.Default()
}

// pollSettle is how long a woken pollLoop waits before it reads, so the source
// has caught up with the notification. A poke never restarts a pause that has
// begun, so a steady stream of them can't hold reads off.
const pollSettle = 2 * time.Second

// A pollWaker asks a pollLoop to read again early. Make one with newPollWaker.
type pollWaker chan struct{}

func newPollWaker() pollWaker { return make(pollWaker, 1) }

// poke wakes the loop, or does nothing if a wake-up is already waiting: it
// never waits for the loop. Every poke is followed by a read at least
// pollSettle later, unless the loop is stopping.
func (w pollWaker) poke() {
	select {
	case w <- struct{}{}:
	default:
	}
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
			log.Warn(p.failing, append(slices.Clone(p.failArgs), "err", err)...)
		case err == nil && failing:
			log.Info(p.again, p.againArgs...)
		}
		failing = err != nil
		next := tick.C
		if wait > 0 {
			next = time.After(wait)
		}
		select {
		case <-ctx.Done():
			return
		case <-next:
		case <-p.wake:
			select {
			case <-ctx.Done():
				return
			case <-time.After(pollSettle):
			}
			// A poke during the pause stays waiting, so it gets a read
			// after its own pause, once this one is done.
		}
	}
}

// poll calls read, which stores what it finds, every so often until ctx ends.
func poll(ctx context.Context, what string, every time.Duration, read func() error) {
	pollLoop{every: every, failing: "can't read " + what, again: "reading " + what + " again"}.run(ctx, read)
}

// pollGitHub calls read, which stores what it finds from GitHub, until ctx ends.
func pollGitHub(ctx context.Context, what string, read func() error) {
	pollLoop{
		every:     githubEvery,
		failing:   "can't read from GitHub",
		again:     "reading from GitHub again",
		againArgs: []any{"what", what},
	}.run(ctx, read)
}

// pollUnifi reads the console until ctx ends: its health, then its devices.
func pollUnifi(ctx context.Context, c *unifi.Client, srv *web.Server) {
	p := pollLoop{every: unifiEvery, failing: "UniFi is not answering", again: "UniFi is answering again"}
	p.run(ctx, func() error {
		h, err := c.Health(ctx)
		if ctx.Err() != nil {
			return err
		}
		srv.SetGateway(time.Now(), h, err)
		if err != nil {
			srv.SetDevices(nil, err) // not asked for
			return err
		}
		devices, err := c.Devices(ctx)
		if ctx.Err() != nil {
			return err
		}
		srv.SetDevices(devices, err)
		return err
	})
}

// pollCluster reads the cluster's health until ctx ends, and what its metrics
// say if hist isn't nil. Without metrics the page still shows what's up.
// While something is down, it reads again sooner, to show it recovering.
func pollCluster(ctx context.Context, c *kube.Client, hist *history.Client, apps []fleet.App, srv *web.Server) {
	metricsFailing := false // warned once, apart from the cluster's own failures
	p := pollLoop{every: kubeEvery, failing: "the cluster is not answering", again: "the cluster is answering again"}
	p.runPaced(ctx, func() (time.Duration, error) {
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
			return 0, err
		}
		view := fleet.Build(h, m, apps)
		srv.SetCluster(time.Now(), h, view, err)
		if err != nil || !view.Settled(h) {
			return kubeRecheck, err
		}
		return kubeEvery, nil // counted from the end of this read, like the recheck
	})
}

// pollTray reads from NetBox where the machines sit in tray until ctx ends.
func pollTray(ctx context.Context, nb *netbox.Client, tray string, srv *web.Server) {
	poll(ctx, "NetBox", trayEvery, func() error {
		slots, err := nb.Slots(ctx, tray)
		if ctx.Err() == nil {
			srv.SetTray(time.Now(), slots, err)
		}
		return err
	})
}

// pollAlerts reads what Alertmanager has firing until ctx ends, and again soon
// after wake is poked.
func pollAlerts(ctx context.Context, c *alerts.Client, srv *web.Server, wake pollWaker) {
	p := pollLoop{every: alertsEvery, failing: "Alertmanager is not answering", again: "Alertmanager is answering again", wake: wake}
	p.run(ctx, func() error {
		found, err := c.Firing(ctx)
		if ctx.Err() == nil {
			srv.SetAlerts(time.Now(), found, err)
		}
		return err
	})
}

// updatesSetup is what UPDATES and UPDATES_RELEASES ask for.
type updatesSetup struct {
	on       bool              // updates are read and shown
	releases []updates.Release // where the releases of apps in updates_running are
}

// readUpdatesSetup reads the settings for updates from getenv. UPDATES_RELEASES
// has to make sense even when UPDATES is off. Updates need METRICS_URL: without
// it, they're off, with a warning.
func readUpdatesSetup(getenv func(string) string) (updatesSetup, error) {
	releases, err := updates.ParseReleases(getenv("UPDATES_RELEASES"))
	if err != nil {
		return updatesSetup{}, fmt.Errorf("read UPDATES_RELEASES: %w", err)
	}
	set := updatesSetup{on: strings.TrimSpace(getenv("UPDATES")) == "true", releases: releases}
	if set.on && strings.TrimSpace(getenv("METRICS_URL")) == "" {
		slog.Warn("UPDATES is true, but METRICS_URL is not set: no updates")
		set.on = false
	}
	return set, nil
}

// releaseReader reads a repo's latest release, as github.Client does.
type releaseReader interface {
	LatestRelease(ctx context.Context, repo string) (string, error)
}

// startUpdates, if set.on, tells srv that updates are shown, and starts
// reading them in wg until ctx ends: the metrics from m, and each repo's
// latest release from gh, each repo in its own loop.
func startUpdates(ctx context.Context, wg *sync.WaitGroup, set updatesSetup, m updates.Metrics, gh releaseReader, srv *web.Server) {
	if !set.on {
		return
	}
	tr := updates.NewTracker(set.releases)
	srv.WatchUpdates(tr.View)
	wg.Go(func() { pollUpdateMetrics(ctx, m, tr) })
	for _, repo := range tr.Repos() {
		wg.Go(func() { pollRelease(ctx, gh, repo, tr) })
	}
}

// pollUpdateMetrics reads updates_ready, updates_check_ok and updates_running
// until ctx ends. updates_check_ok not being 1 is logged as a failed read.
func pollUpdateMetrics(ctx context.Context, m updates.Metrics, tr *updates.Tracker) {
	poll(ctx, "the updates from the metrics", updatesEvery, func() error {
		r, err := updates.ReadMetrics(ctx, m)
		if ctx.Err() != nil {
			return err
		}
		return tr.SetMetrics(time.Now(), r, err)
	})
}

// pollRelease reads repo's latest release until ctx ends: every hour, or
// sooner after a read that failed, until one works.
func pollRelease(ctx context.Context, gh releaseReader, repo string, tr *updates.Tracker) {
	p := pollLoop{
		every:     releasesEvery,
		failing:   "can't read the latest release from GitHub",
		failArgs:  []any{"repo", repo},
		again:     "reading the latest release from GitHub again",
		againArgs: []any{"repo", repo},
	}
	p.runPaced(ctx, func() (time.Duration, error) {
		tag, err := gh.LatestRelease(ctx, repo)
		if ctx.Err() != nil {
			return 0, err
		}
		if err := tr.SetRelease(repo, tag, err); err != nil {
			return releasesRetry, err
		}
		return 0, nil
	})
}
