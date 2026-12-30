// Package store tracks whether the internet is up, from rounds of checks, and
// counts what the checks found. The counts are published as metrics; the
// history the charts show is kept by VictoriaMetrics, not here.
package store

import (
	"sync"
	"time"
)

// failuresForOutage is how many failed rounds in a row count as an outage, so
// one lost round doesn't flip the status.
const failuresForOutage = 2

// State is the internet's status as the dashboard sees it.
type State string

// The possible states. Unknown means no check has finished yet, or the gateway
// can't be reached either, so the problem is on this side of it.
const (
	Unknown State = "unknown"
	Up      State = "up"
	Down    State = "down"
)

// Round is the outcome of checking every target once.
type Round struct {
	At        time.Time
	Latencies []time.Duration // one per target that answered
	Tries     int
	GatewayOK bool // only meaningful when no target answered
}

// Load is one reading of the gateway. Rates are bits per second.
type Load struct {
	Rx, Tx   float64
	CPU, Mem float64 // percent
	HasStats bool    // CPU and Mem are present
}

// Outage is a period with no internet. End is zero while it is still going on.
type Outage struct {
	Start time.Time `json:"start"`
	End   time.Time `json:"end,omitzero"`
}

// Point is one plotted step. A nil field means there is no data for it.
type Point struct {
	T          int64    `json:"t"` // unix seconds
	Latency    *float64 `json:"latency"`
	LatencyMax *float64 `json:"latencyMax"`
	Loss       *float64 `json:"loss"` // percent of failed checks
	Rx         *float64 `json:"rx"`
	Tx         *float64 `json:"tx"`
	CPU        *float64 `json:"cpu"`
	Mem        *float64 `json:"mem"`
}

// History is everything the charts need for one time range.
type History struct {
	Points  []Point  `json:"points"`
	Uptime  *float64 `json:"uptime"` // percent of check rounds that reached the internet
	Loss    *float64 `json:"loss"`
	Outages []Outage `json:"outages"` // newest first
}

// Empty is a history with nothing in it, for when none can be read.
func Empty() History { return History{Points: []Point{}, Outages: []Outage{}} }

// Status is the current state.
type Status struct {
	State     State     `json:"state"`
	Since     time.Time `json:"since,omitzero"`
	LastCheck time.Time `json:"lastCheck,omitzero"`
	Latency   *float64  `json:"latency"` // milliseconds
}

// Counters are running totals since the process started, for metrics.
type Counters struct {
	RoundsUp, RoundsDown, RoundsLocal uint64  // local: neither the internet nor the gateway answered
	Checks, Failures                  uint64  // rounds that weren't local
	LatencySum                        float64 // seconds
	LatencyCount                      uint64
	// The last round that wasn't a local fault: its average and slowest answer
	// (nil when nothing answered), in seconds, and the share of checks lost.
	LastLatency, LastMax *float64
	LastLoss             *float64
}

// Store is safe for concurrent use.
type Store struct {
	mu        sync.Mutex
	status    Status
	failing   int
	failSince time.Time
	c         Counters
}

// New returns an empty store.
func New() *Store {
	return &Store{status: Status{State: Unknown}}
}

// AddRound records a round of checks and updates the up/down state.
func (s *Store) AddRound(r Round) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.status.LastCheck = r.At
	s.status.Latency = nil

	ok := len(r.Latencies) > 0
	switch {
	case ok:
		s.c.RoundsUp++
	case r.GatewayOK:
		s.c.RoundsDown++
	default:
		s.c.RoundsLocal++
	}
	if ok || r.GatewayOK { // otherwise the fault is local and says nothing about the internet
		s.c.Checks += uint64(r.Tries)
		s.c.Failures += uint64(r.Tries - len(r.Latencies))
		loss := float64(r.Tries-len(r.Latencies)) / float64(max(r.Tries, 1))
		s.c.LastLoss, s.c.LastLatency, s.c.LastMax = &loss, nil, nil
	}
	if ok {
		var sum, slowest float64
		for _, l := range r.Latencies {
			sum += l.Seconds()
			slowest = max(slowest, l.Seconds())
		}
		s.c.LatencySum += sum
		s.c.LatencyCount += uint64(len(r.Latencies))
		avg := sum / float64(len(r.Latencies))
		ms := avg * 1000
		s.c.LastLatency, s.c.LastMax = &avg, &slowest
		s.status.Latency = &ms
	}

	if ok {
		s.failing = 0
		s.setState(Up, r.At)
		return
	}
	if s.failing == 0 {
		s.failSince = r.At
	}
	s.failing++
	if s.failing < failuresForOutage {
		return
	}
	if r.GatewayOK {
		s.setState(Down, s.failSince)
	} else {
		s.setState(Unknown, r.At)
	}
}

func (s *Store) setState(st State, at time.Time) {
	if s.status.State != st {
		s.status.State, s.status.Since = st, at
	}
}

// Resume takes the current state's start from before this process started, as
// read back from the metrics, when it agrees with what the checks found since.
func (s *Store) Resume(st State, since time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if st != Unknown && !since.IsZero() && s.status.State == st && since.Before(s.status.Since) {
		s.status.Since = since
	}
}

// Status returns the current state.
func (s *Store) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.status
}

// Counters returns the running totals.
func (s *Store) Counters() Counters {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.c
}
