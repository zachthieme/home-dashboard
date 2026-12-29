// Command home-dashboard shows whether the home internet is up, with history.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/zachthieme/home-dashboard/internal/kube"
	"github.com/zachthieme/home-dashboard/internal/probe"
	"github.com/zachthieme/home-dashboard/internal/store"
	"github.com/zachthieme/home-dashboard/internal/unifi"
	"github.com/zachthieme/home-dashboard/internal/web"
)

const (
	probeEvery   = 10 * time.Second
	probeTimeout = 3 * time.Second
	unifiEvery   = 30 * time.Second
	kubeEvery    = 30 * time.Second
	saveEvery    = 5 * time.Minute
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
	st := store.New()
	snapshot := ""
	if dir := env("DATA_DIR", ""); dir != "" {
		snapshot = filepath.Join(dir, "history.json")
		if err := st.Restore(snapshot, time.Now()); err != nil {
			slog.Warn("starting with empty history", "err", err)
		}
	}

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

	srv := web.New(st, links, console != nil, cluster != nil)
	prober := &probe.Prober{
		Targets: strings.Fields(env("PROBE_TARGETS", "1.1.1.1:443 8.8.8.8:443 9.9.9.9:443")),
		Gateway: env("GATEWAY_ADDR", "10.0.0.1:443"),
		Timeout: probeTimeout,
	}

	var wg sync.WaitGroup
	wg.Go(func() { prober.Run(ctx, probeEvery, st.AddRound) })
	if console != nil {
		wg.Go(func() { pollUnifi(ctx, console, st, srv) })
	}
	if cluster != nil {
		wg.Go(func() { pollCluster(ctx, cluster, srv) })
	}
	if snapshot != "" {
		wg.Go(func() { keepSaved(ctx, st, snapshot) })
	}

	hs := &http.Server{Addr: env("LISTEN", ":8080"), Handler: srv.Handler(), ReadHeaderTimeout: 5 * time.Second}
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

// pollUnifi reads the console until ctx ends. Past traffic is loaded once, and
// retried slowly if the console refuses it.
func pollUnifi(ctx context.Context, c *unifi.Client, st *store.Store, srv *web.Server) {
	tick := time.NewTicker(unifiEvery)
	defer tick.Stop()
	filled, failing := false, false
	var nextFill time.Time
	for {
		h, err := c.Health(ctx)
		if ctx.Err() != nil {
			return
		}
		now := time.Now()
		srv.SetGateway(now, h, err)
		switch {
		case err != nil && !failing: // log the change, not every poll
			slog.Warn("UniFi is not answering", "err", err)
		case err == nil && failing:
			slog.Info("UniFi is answering again")
		}
		failing = err != nil
		if err == nil {
			st.AddLoad(now, h.Load)
			if !filled && now.After(nextFill) {
				past, err := c.Traffic(ctx, now)
				st.Backfill(now, past)
				filled, nextFill = err == nil, now.Add(10*time.Minute)
				slog.Info("loaded past traffic from UniFi", "intervals", len(past), "err", err)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// pollCluster reads the cluster's health until ctx ends.
func pollCluster(ctx context.Context, c *kube.Client, srv *web.Server) {
	tick := time.NewTicker(kubeEvery)
	defer tick.Stop()
	failing := false
	for {
		h, err := c.Health(ctx)
		if ctx.Err() != nil {
			return
		}
		srv.SetCluster(time.Now(), h, err)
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
		case <-tick.C:
		}
	}
}

func keepSaved(ctx context.Context, st *store.Store, path string) {
	tick := time.NewTicker(saveEvery)
	defer tick.Stop()
	for done := false; !done; {
		select {
		case <-ctx.Done():
			done = true // one last save on the way out
		case <-tick.C:
		}
		if err := st.Save(path, time.Now()); err != nil {
			slog.Warn("history not saved", "err", err)
		}
	}
}
