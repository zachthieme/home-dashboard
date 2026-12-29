// Package store keeps a week of one-minute network statistics in memory, with
// an optional snapshot file so a container restart doesn't lose them.
package store

import (
	"encoding/json"
	"fmt"
	"slices"
	"sync"
	"time"
)

// Retention is how much history is kept.
const Retention = 7 * 24 * time.Hour

// failuresForOutage is how many failed rounds in a row count as an outage, so
// one lost round doesn't flip the status.
const failuresForOutage = 2

// resumeWindow is how old a snapshot can be for its up/down state to still hold.
const resumeWindow = 10 * time.Minute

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

// Traffic is the average WAN rate over a past interval, from UniFi's history.
type Traffic struct {
	Start  time.Time
	Length time.Duration
	Rx, Tx float64
}

// Outage is a period with no internet. End is zero while it is still going on.
type Outage struct {
	Start time.Time `json:"start"`
	End   time.Time `json:"end,omitzero"`
}

type bucket struct {
	LatSum, LatMax float64 // milliseconds
	LatN           int
	Tries, Fails   int
	Rounds, Down   int
	RxSum, TxSum   float64
	NetN           int
	CPUSum, MemSum float64
	GwN            int
}

func (b *bucket) add(o *bucket) {
	b.LatSum += o.LatSum
	b.LatMax = max(b.LatMax, o.LatMax)
	b.LatN += o.LatN
	b.Tries += o.Tries
	b.Fails += o.Fails
	b.Rounds += o.Rounds
	b.Down += o.Down
	b.RxSum += o.RxSum
	b.TxSum += o.TxSum
	b.NetN += o.NetN
	b.CPUSum += o.CPUSum
	b.MemSum += o.MemSum
	b.GwN += o.GwN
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

// Status is the current state.
type Status struct {
	State     State     `json:"state"`
	Since     time.Time `json:"since,omitzero"`
	LastCheck time.Time `json:"lastCheck,omitzero"`
	Latency   *float64  `json:"latency"`
}

// Store is safe for concurrent use.
type Store struct {
	mu        sync.Mutex
	buckets   map[int64]*bucket // keyed by unix minute
	outages   []Outage          // oldest first
	status    Status
	failing   int
	failSince time.Time
}

// New returns an empty store.
func New() *Store {
	return &Store{buckets: map[int64]*bucket{}, status: Status{State: Unknown}}
}

func minute(t time.Time) int64 { return t.Unix() / 60 }

func (s *Store) bucket(m int64) *bucket {
	b := s.buckets[m]
	if b == nil {
		b = &bucket{}
		s.buckets[m] = b
	}
	return b
}

// AddRound records a round of checks and updates the up/down state.
func (s *Store) AddRound(r Round) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.prune(r.At)
	s.status.LastCheck = r.At
	s.status.Latency = nil

	ok := len(r.Latencies) > 0
	if ok || r.GatewayOK { // otherwise the fault is local and says nothing about the internet
		b := s.bucket(minute(r.At))
		b.Rounds++
		b.Tries += r.Tries
		b.Fails += r.Tries - len(r.Latencies)
		if !ok {
			b.Down++
		}
		var sum float64
		for _, l := range r.Latencies {
			ms := float64(l) / float64(time.Millisecond)
			sum += ms
			b.LatMax = max(b.LatMax, ms)
		}
		b.LatSum += sum
		b.LatN += len(r.Latencies)
		if ok {
			avg := sum / float64(len(r.Latencies))
			s.status.Latency = &avg
		}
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
	if s.status.State == st {
		return
	}
	if s.status.State == Down {
		s.outages[len(s.outages)-1].End = at
	}
	if st == Down {
		s.outages = append(s.outages, Outage{Start: at})
	}
	s.status.State, s.status.Since = st, at
}

// AddLoad records a gateway reading.
func (s *Store) AddLoad(at time.Time, l Load) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b := s.bucket(minute(at))
	b.RxSum += l.Rx
	b.TxSum += l.Tx
	b.NetN++
	if l.HasStats {
		b.CPUSum += l.CPU
		b.MemSum += l.Mem
		b.GwN++
	}
}

// Backfill fills minutes that have no traffic data yet. Live readings win.
func (s *Store) Backfill(now time.Time, ts []Traffic) {
	s.mu.Lock()
	defer s.mu.Unlock()
	oldest := minute(now.Add(-Retention))
	for _, t := range ts {
		end := t.Start.Add(t.Length)
		if end.After(now) { // still being counted, so its average would be too low
			continue
		}
		for m := max(minute(t.Start), oldest); m < minute(end); m++ {
			if b := s.bucket(m); b.NetN == 0 {
				b.RxSum, b.TxSum, b.NetN = t.Rx, t.Tx, 1
			}
		}
	}
}

func (s *Store) prune(now time.Time) {
	cut := now.Add(-Retention)
	for m := range s.buckets {
		if m < minute(cut) {
			delete(s.buckets, m)
		}
	}
	for len(s.outages) > 0 && !s.outages[0].End.IsZero() && s.outages[0].End.Before(cut) {
		s.outages = s.outages[1:]
	}
}

// Status returns the current state.
func (s *Store) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.status
}

func ratio(sum float64, n int) *float64 {
	if n == 0 {
		return nil
	}
	v := sum / float64(n)
	return &v
}

// History returns the last span, averaged into steps of the given length.
func (s *Store) History(now time.Time, span, step time.Duration) History {
	s.mu.Lock()
	defer s.mu.Unlock()
	h := History{Points: []Point{}, Outages: []Outage{}}
	n := int64(step / time.Minute)
	last := minute(now) / n * n
	var total bucket
	for m := last - int64(span/time.Minute) + n; m <= last; m += n {
		var sum bucket
		for i := m; i < m+n; i++ {
			if b := s.buckets[i]; b != nil {
				sum.add(b)
			}
		}
		total.add(&sum)
		p := Point{
			T:       m * 60,
			Latency: ratio(sum.LatSum, sum.LatN),
			Loss:    ratio(100*float64(sum.Fails), sum.Tries),
			Rx:      ratio(sum.RxSum, sum.NetN),
			Tx:      ratio(sum.TxSum, sum.NetN),
			CPU:     ratio(sum.CPUSum, sum.GwN),
			Mem:     ratio(sum.MemSum, sum.GwN),
		}
		if sum.LatN > 0 {
			p.LatencyMax = &sum.LatMax
		}
		h.Points = append(h.Points, p)
	}
	h.Uptime = ratio(100*float64(total.Rounds-total.Down), total.Rounds)
	h.Loss = ratio(100*float64(total.Fails), total.Tries)
	from := now.Add(-span)
	for i := len(s.outages) - 1; i >= 0; i-- {
		if o := s.outages[i]; o.End.IsZero() || o.End.After(from) {
			h.Outages = append(h.Outages, o)
		}
	}
	return h
}

type snapshot struct {
	SavedAt time.Time
	Buckets map[int64]*bucket
	Outages []Outage
	Status  Status
}

// Encode returns a snapshot of everything.
func (s *Store) Encode(now time.Time) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, err := json.Marshal(snapshot{now, s.buckets, s.outages, s.status})
	if err != nil {
		return nil, fmt.Errorf("encode snapshot: %w", err)
	}
	return data, nil
}

// Decode adds a snapshot to what has been recorded since the start, which may
// be a while if the snapshot couldn't be read at first. It returns how many
// minutes the snapshot held.
func (s *Store) Decode(data []byte, now time.Time) (int, error) {
	var snap snapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return 0, fmt.Errorf("decode snapshot: %w", err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for m, b := range snap.Buckets {
		if b != nil {
			s.bucket(m).add(b)
		}
	}

	past, live := snap.Outages, s.outages
	pastOpen := len(past) > 0 && past[len(past)-1].End.IsZero()
	if now.Sub(snap.SavedAt) < resumeWindow {
		switch {
		case s.status.LastCheck.IsZero():
			s.status = snap.Status
		case s.status.State == Unknown && s.failing < failuresForOutage: // too early to tell
			s.status.State, s.status.Since = snap.Status.State, snap.Status.Since
		case s.status.State == Up && snap.Status.State == Up && len(live) == 0:
			s.status.Since = snap.Status.Since
		case s.status.State == Down && pastOpen && len(live) == 1: // the same outage
			s.status.Since = past[len(past)-1].Start
			live[0].Start = s.status.Since
			past, pastOpen = past[:len(past)-1], false
		}
	}
	// An outage only stays open if its Down state was resumed with it.
	if pastOpen && (len(live) > 0 || s.status.State != Down) {
		past[len(past)-1].End = snap.SavedAt
	}
	s.outages = slices.Concat(past, live)
	if n := len(s.outages); s.status.State == Down && (n == 0 || !s.outages[n-1].End.IsZero()) {
		s.status = Status{State: Unknown, LastCheck: s.status.LastCheck}
	}
	s.prune(now)
	return len(snap.Buckets), nil
}
