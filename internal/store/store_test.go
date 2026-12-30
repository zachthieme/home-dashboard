package store

import (
	"testing"
	"time"
)

var t0 = time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)

func good(at time.Time) Round {
	return Round{At: at, Latencies: []time.Duration{20 * time.Millisecond, 40 * time.Millisecond}, Tries: 3}
}
func bad(at time.Time) Round   { return Round{At: at, Tries: 3, GatewayOK: true} }
func local(at time.Time) Round { return Round{At: at, Tries: 3} }

func at(i int) time.Time { return t0.Add(time.Duration(i) * 10 * time.Second) }

func TestState(t *testing.T) {
	type mk func(time.Time) Round
	tests := []struct {
		name   string
		rounds []mk
		want   State
		since  int // round index
	}{
		{"up", []mk{good, good}, Up, 0},
		{"one lost round is ignored", []mk{good, bad, good}, Up, 0},
		{"outage starts at the first failure", []mk{good, bad, bad}, Down, 1},
		{"recovery", []mk{good, bad, bad, good}, Up, 3},
		{"local fault is not an outage", []mk{good, local, local}, Unknown, 2},
		{"local fault ends an outage", []mk{bad, bad, local}, Unknown, 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := New()
			for i, r := range tt.rounds {
				s.AddRound(r(at(i)))
			}
			st := s.Status()
			if st.State != tt.want || !st.Since.Equal(at(tt.since)) {
				t.Errorf("got %s since %s", st.State, st.Since)
			}
		})
	}
}

func TestCounters(t *testing.T) {
	s := New()
	for i, r := range []func(time.Time) Round{good, bad, local, good} {
		s.AddRound(r(at(i)))
	}
	c := s.Counters()
	if c.RoundsUp != 2 || c.RoundsDown != 1 || c.RoundsLocal != 1 {
		t.Errorf("rounds: %+v", c)
	}
	if c.Checks != 9 || c.Failures != 5 { // the local round counts for neither
		t.Errorf("checks %d, failures %d", c.Checks, c.Failures)
	}
	if c.LatencyCount != 4 || c.LastMax == nil || *c.LastMax != 0.04 || *c.LastLatency != 0.03 || *c.LastLoss != 1.0/3 {
		t.Errorf("latency: %+v", c)
	}
	if l := s.Status().Latency; l == nil || *l != 30 {
		t.Errorf("status latency %v", l)
	}
}

func TestResume(t *testing.T) {
	s := New()
	s.AddRound(good(at(0)))
	s.Resume(Up, t0.Add(-time.Hour))
	if got := s.Status().Since; !got.Equal(t0.Add(-time.Hour)) {
		t.Errorf("up before the restart: since %s", got)
	}
	s.Resume(Down, t0.Add(-2*time.Hour))
	if got := s.Status(); got.State != Up || !got.Since.Equal(t0.Add(-time.Hour)) {
		t.Errorf("a different past state was taken: %+v", got)
	}
}
