// Package probe checks the internet by timing TCP connections. A TCP connect
// takes one round trip, like a ping, but needs no extra container privileges.
package probe

import (
	"context"
	"net"
	"sync"
	"time"

	"github.com/zachthieme/home-dashboard/internal/store"
)

// Prober checks a set of host:port targets.
type Prober struct {
	Targets []string
	Gateway string // host:port on the LAN; empty skips the local-fault check
	Timeout time.Duration
}

func (p *Prober) dial(ctx context.Context, addr string) (time.Duration, bool) {
	ctx, cancel := context.WithTimeout(ctx, p.Timeout)
	defer cancel()
	start := time.Now()
	var d net.Dialer
	c, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return 0, false
	}
	took := time.Since(start)
	_ = c.Close()
	return took, true
}

// Check tries every target once, at the same time.
func (p *Prober) Check(ctx context.Context) store.Round {
	r := store.Round{At: time.Now(), Tries: len(p.Targets)}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, t := range p.Targets {
		wg.Go(func() {
			if took, ok := p.dial(ctx, t); ok {
				mu.Lock()
				r.Latencies = append(r.Latencies, took)
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	if len(r.Latencies) == 0 {
		r.GatewayOK = true
		if p.Gateway != "" {
			_, r.GatewayOK = p.dial(ctx, p.Gateway)
		}
	}
	return r
}

// Run checks every interval until ctx ends.
func (p *Prober) Run(ctx context.Context, every time.Duration, record func(store.Round)) {
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		r := p.Check(ctx)
		if ctx.Err() != nil { // failures caused by shutting down aren't outages
			return
		}
		record(r)
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}
