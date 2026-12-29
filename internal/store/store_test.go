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

func TestState(t *testing.T) {
	type mk func(time.Time) Round
	tests := []struct {
		name    string
		rounds  []mk
		want    State
		since   int // round index
		outages int
	}{
		{"up", []mk{good, good}, Up, 0, 0},
		{"one lost round is ignored", []mk{good, bad, good}, Up, 0, 0},
		{"outage starts at the first failure", []mk{good, bad, bad}, Down, 1, 1},
		{"recovery", []mk{good, bad, bad, good}, Up, 3, 1},
		{"local fault is not an outage", []mk{good, local, local}, Unknown, 2, 0},
		{"local fault closes an outage", []mk{bad, bad, local}, Unknown, 2, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := New()
			at := func(i int) time.Time { return t0.Add(time.Duration(i) * 10 * time.Second) }
			for i, r := range tt.rounds {
				s.AddRound(r(at(i)))
			}
			st := s.Status()
			if st.State != tt.want || !st.Since.Equal(at(tt.since)) {
				t.Errorf("got %s since %s", st.State, st.Since)
			}
			h := s.History(at(len(tt.rounds)), time.Hour, time.Minute)
			if len(h.Outages) != tt.outages {
				t.Fatalf("got %d outages, want %d", len(h.Outages), tt.outages)
			}
			if tt.outages == 1 && h.Outages[0].End.IsZero() != (tt.want == Down) {
				t.Errorf("outage end = %v in state %s", h.Outages[0].End, tt.want)
			}
		})
	}
}

func TestHistory(t *testing.T) {
	s := New()
	s.AddRound(good(t0))
	s.AddRound(bad(t0.Add(10 * time.Second)))
	s.AddRound(local(t0.Add(20 * time.Second))) // must not count
	h := s.History(t0.Add(30*time.Second), time.Hour, 5*time.Minute)
	if len(h.Points) != 12 {
		t.Fatalf("got %d points", len(h.Points))
	}
	p := h.Points[11]
	if p.T != t0.Unix() || *p.Latency != 30 || *p.LatencyMax != 40 {
		t.Errorf("last point: %+v", p)
	}
	if *h.Uptime != 50 || int(*p.Loss) != 66 {
		t.Errorf("uptime %v, loss %v", *h.Uptime, *p.Loss)
	}
	if h.Points[0].Latency != nil || p.Rx != nil {
		t.Error("missing data must stay missing, not become zero")
	}
}

func TestBackfill(t *testing.T) {
	s := New()
	s.AddLoad(t0, Load{Rx: 100})
	s.Backfill(t0.Add(7*time.Minute), []Traffic{
		{Start: t0, Length: 5 * time.Minute, Rx: 50},
		{Start: t0, Length: 5 * time.Minute, Rx: 1},                      // coarser data comes later and loses
		{Start: t0.Add(5 * time.Minute), Length: 5 * time.Minute, Rx: 9}, // unfinished
	})
	pts := s.History(t0.Add(7*time.Minute), 8*time.Minute, time.Minute).Points
	for i, want := range []float64{100, 50, 50, 50, 50} {
		if pts[i].Rx == nil || *pts[i].Rx != want {
			t.Errorf("minute %d: got %v, want %v", i, pts[i].Rx, want)
		}
	}
	if pts[5].Rx != nil {
		t.Error("unfinished interval was used")
	}
}

func encode(t *testing.T, s *Store, at time.Time) []byte {
	t.Helper()
	data, err := s.Encode(at)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func decode(t *testing.T, s *Store, data []byte, at time.Time) {
	t.Helper()
	if _, err := s.Decode(data, at); err != nil {
		t.Fatal(err)
	}
}

func TestSnapshot(t *testing.T) {
	s := New()
	s.AddRound(bad(t0))
	s.AddRound(bad(t0.Add(10 * time.Second)))
	saved := t0.Add(time.Minute)
	data := encode(t, s, saved)

	soon := New()
	decode(t, soon, data, saved.Add(time.Minute))
	if st := soon.Status(); st.State != Down || !st.Since.Equal(t0) {
		t.Errorf("quick restart lost the state: %+v", st)
	}
	soon.AddRound(good(saved.Add(2 * time.Minute))) // must close the restored outage

	late := New()
	decode(t, late, data, saved.Add(time.Hour))
	h := late.History(saved.Add(time.Hour), 24*time.Hour, 5*time.Minute)
	if late.Status().State != Unknown || len(h.Outages) != 1 || !h.Outages[0].End.Equal(saved) {
		t.Errorf("late restart: %+v %+v", late.Status(), h.Outages)
	}
}

// Checks start before the snapshot is read, so both have to fit together.
func TestSnapshotAfterChecksStarted(t *testing.T) {
	old := New()
	old.AddRound(bad(t0))
	old.AddRound(bad(t0.Add(10 * time.Second)))
	saved := t0.Add(time.Minute)
	data, now := encode(t, old, saved), saved.Add(time.Minute)

	still := New()
	still.AddRound(bad(now))
	still.AddRound(bad(now.Add(10 * time.Second)))
	decode(t, still, data, now.Add(20*time.Second))
	h := still.History(now.Add(time.Minute), time.Hour, time.Minute)
	if st := still.Status(); st.State != Down || !st.Since.Equal(t0) || len(h.Outages) != 1 || !h.Outages[0].Start.Equal(t0) {
		t.Errorf("one outage became two: %+v %+v", st, h.Outages)
	}
	still.AddRound(good(now.Add(time.Minute)))

	back := New()
	back.AddRound(good(now))
	decode(t, back, data, now)
	h = back.History(now, time.Hour, time.Minute)
	if back.Status().State != Up || len(h.Outages) != 1 || h.Outages[0].End.IsZero() {
		t.Errorf("recovered while restarting: %+v %+v", back.Status(), h.Outages)
	}

	first := New()
	first.AddRound(bad(now))
	decode(t, first, data, now)
	first.AddRound(bad(now.Add(10 * time.Second)))
	if h = first.History(now, time.Hour, time.Minute); first.Status().State != Down || len(h.Outages) != 1 {
		t.Errorf("after one failed check: %+v %+v", first.Status(), h.Outages)
	}

	up := New()
	up.AddRound(good(t0))
	same := New()
	same.AddRound(good(t0.Add(20 * time.Second))) // the same minute as the snapshot's
	decode(t, same, encode(t, up, t0.Add(10*time.Second)), t0.Add(30*time.Second))
	if st, b := same.Status(), same.buckets[minute(t0)]; !st.Since.Equal(t0) || b.Rounds != 2 {
		t.Errorf("got %+v and %d rounds, want up since the first start and 2 rounds", st, b.Rounds)
	}
}

func TestPrune(t *testing.T) {
	s := New()
	s.AddRound(good(t0))
	s.AddRound(good(t0.Add(Retention + time.Hour)))
	if len(s.buckets) != 1 {
		t.Errorf("%d buckets kept", len(s.buckets))
	}
}
