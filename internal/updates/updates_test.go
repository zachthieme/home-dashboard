package updates

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/zachthieme/home-dashboard/internal/history"
)

func TestParseReleases(t *testing.T) {
	got, err := ParseReleases(" Talos=siderolabs/talos , Home Assistant = home-assistant/core,")
	if err != nil {
		t.Fatal(err)
	}
	want := []Release{{"Talos", "siderolabs/talos"}, {"Home Assistant", "home-assistant/core"}}
	if !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	if got, err := ParseReleases(""); err != nil || len(got) != 0 {
		t.Errorf("unset: got %v, %v, want none", got, err)
	}
	for _, bad := range []string{
		"Talos",             // no repo
		"Talos=",            // empty repo
		"=siderolabs/talos", // no name
		"Talos=siderolabs",  // not owner/name
		"Talos=siderolabs/talos,,Omni=siderolabs/omni", // an empty entry, not at the end
		"Talos=siderolabs/talos,Talos=siderolabs/omni", // the same app twice
	} {
		if _, err := ParseReleases(bad); err == nil {
			t.Errorf("%q: no error", bad)
		}
	}
}

var t0 = time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)

// shown is the view as one line each for what's shown, so a test can compare
// it with a literal: "Name 1.0 → 2.0" for a row, "Name ?" for an app that
// couldn't be checked.
func shown(v View) []string {
	out := []string{}
	for _, r := range v.Ready {
		out = append(out, r.App+" "+r.Current+" → "+r.Latest)
	}
	for _, a := range v.Unchecked {
		out = append(out, a+" ?")
	}
	return out
}

func checkShown(t *testing.T, v View, want ...string) {
	t.Helper()
	if want == nil {
		want = []string{}
	}
	if got := shown(v); !slices.Equal(got, want) {
		t.Errorf("shown %q, want %q", got, want)
	}
}

func ready(app, current, latest string) Ready {
	return Ready{App: app, Current: current, Latest: latest}
}
func running(app, version string) Running { return Running{App: app, Version: version} }

func TestNoUpdates(t *testing.T) {
	tr := NewTracker(nil)
	if err := tr.SetMetrics(t0, Reading{CheckOK: true}, nil); err != nil {
		t.Fatal(err)
	}
	v := tr.View()
	if !v.On || !v.Tried || !v.MetricsOK || !v.CheckOK || !v.MetricsRead.Equal(t0) || !v.Checked.Equal(t0) {
		t.Errorf("view %+v, want on, tried, and read and checked at t0", v)
	}
	checkShown(t, v)
}

func TestSeveralRowsForOneAppShowTheLowestCurrentAndTheHighestLatest(t *testing.T) {
	tr := NewTracker(nil)
	_ = tr.SetMetrics(t0, Reading{CheckOK: true, Ready: []Ready{
		ready("zigbee", "1.9.0", "1.10.0"),
		ready("Nextcloud", "13.3.2", "13.4.0"),
		ready("Nextcloud", "13.10.0", "13.4.1"),
		ready("Nextcloud", "13.4", "13.3.9"),
	}}, nil)
	checkShown(t, tr.View(), "Nextcloud 13.3.2 → 13.4.1", "zigbee 1.9.0 → 1.10.0")
}

var talos = []Release{{"Talos", "siderolabs/talos"}}

// talosTracker is a tracker for Talos whose release has been read as tag.
func talosTracker(t *testing.T, tag string, running ...Running) *Tracker {
	t.Helper()
	tr := NewTracker(talos)
	if err := tr.SetRelease("siderolabs/talos", tag, nil); err != nil {
		t.Fatal(err)
	}
	if err := tr.SetMetrics(t0, Reading{CheckOK: true, Running: running}, nil); err != nil {
		t.Fatal(err)
	}
	return tr
}

func TestVersionsAreComparedAsNumbersWithMissingPartsAsZero(t *testing.T) {
	for _, c := range []struct {
		running, release string
		want             []string
	}{
		{"1.9", "v1.10", []string{"Talos 1.9 → 1.10"}},
		{"1.9.0", "1.10", []string{"Talos 1.9.0 → 1.10"}},
		{"1.10", "v1.10.0", nil},
		{"1.10.0", "1.10", nil},
		{"1.10.1", "1.10", nil}, // running one newer than the release
		{"1.010", "1.10", nil},
	} {
		t.Run(c.running+" and "+c.release, func(t *testing.T) {
			checkShown(t, talosTracker(t, c.release, running("Talos", c.running)).View(), c.want...)
		})
	}
	tr := NewTracker(nil)
	_ = tr.SetMetrics(t0, Reading{CheckOK: true, Ready: []Ready{ready("a", "1.10", "1.10.0"), ready("b", "1.9", "1.10")}}, nil)
	checkShown(t, tr.View(), "a 1.10 → 1.10.0", "b 1.9 → 1.10") // updates_ready is shown as it says
}

func TestAVersionThatIsntNumbersMeansTheAppCouldntBeChecked(t *testing.T) {
	tr := NewTracker([]Release{{"Omni", "siderolabs/omni"}, {"Talos", "siderolabs/talos"}})
	_ = tr.SetRelease("siderolabs/omni", "v1.2.0", nil)
	_ = tr.SetRelease("siderolabs/talos", "v1.11.0", nil)
	_ = tr.SetMetrics(t0, Reading{CheckOK: true,
		Ready:   []Ready{ready("b", "1.0", "2.0"), ready("b", "1.0", "2.0-rc1"), ready("a", "1.0", "1.1"), ready("C", "", "1.1")},
		Running: []Running{running("Omni", "1.1.0"), running("Talos", "1.10.0"), running("Talos", "v1.10.0")},
	}, nil)
	checkShown(t, tr.View(), "a 1.0 → 1.1", "Omni 1.1.0 → 1.2.0", "b ?", "C ?", "Talos ?")
}

func TestAnAppInBothMetricsIsShownAsUpdatesReadySays(t *testing.T) {
	tr := talosTracker(t, "v1.12.0", running("Talos", "1.10.0"))
	_ = tr.SetMetrics(t0, Reading{CheckOK: true, Ready: []Ready{ready("Talos", "1.10.0", "1.11.0")}, Running: []Running{running("Talos", "1.10.0")}}, nil)
	checkShown(t, tr.View(), "Talos 1.10.0 → 1.11.0")
	// Even when updates_ready's version isn't numbers, the other side isn't used
	// or said to be unchecked for it.
	_ = tr.SetMetrics(t0, Reading{CheckOK: true, Ready: []Ready{ready("Talos", "1.10.0", "next")}}, nil)
	checkShown(t, tr.View(), "Talos ?")
}

func TestOfTwoRunningVersionsTheLowestCounts(t *testing.T) {
	tr := talosTracker(t, "v1.11.0", running("Talos", "1.11.0"), running("Talos", "1.10.2"), running("Talos", "1.11.0"))
	checkShown(t, tr.View(), "Talos 1.10.2 → 1.11.0")
}

func TestAppsMissingFromEitherSide(t *testing.T) {
	// Talos has no updates_running series; Omni isn't in UPDATES_RELEASES.
	checkShown(t, talosTracker(t, "v1.11.0", running("Omni", "1.0.0")).View(), "Talos ?")
	// Talos has no updates_running series, but is in updates_ready.
	tr := talosTracker(t, "v1.11.0")
	_ = tr.SetMetrics(t0, Reading{CheckOK: true, Ready: []Ready{ready("Talos", "1.10.0", "1.11.0")}}, nil)
	checkShown(t, tr.View(), "Talos 1.10.0 → 1.11.0")
}

func TestTheRowsAreSortedByNameIgnoringCase(t *testing.T) {
	tr := NewTracker([]Release{{"beta", "o/beta"}, {"Alpha", "o/alpha"}})
	_ = tr.SetRelease("o/beta", "1", errors.New("down"))
	_ = tr.SetRelease("o/alpha", "1", errors.New("down"))
	_ = tr.SetMetrics(t0, Reading{CheckOK: true, Ready: []Ready{ready("zed", "1", "2"), ready("Bob", "1", "2"), ready("alice", "1", "2")},
		Running: []Running{running("beta", "1"), running("Alpha", "1")}}, nil)
	checkShown(t, tr.View(), "alice 1 → 2", "Bob 1 → 2", "zed 1 → 2", "Alpha ?", "beta ?")
}

func TestItIsTriedOnceTheMetricsAndEveryRepoHaveBeenTried(t *testing.T) {
	down := errors.New("down")
	tr := NewTracker([]Release{{"Talos", "siderolabs/talos"}, {"Omni", "siderolabs/omni"}, {"Talosctl", "siderolabs/talos"}})
	if got := tr.Repos(); !slices.Equal(got, []string{"siderolabs/talos", "siderolabs/omni"}) {
		t.Errorf("repos %q, want each once", got)
	}
	steps := []func(){
		func() { _ = tr.SetMetrics(t0, Reading{}, down) },
		func() { _ = tr.SetRelease("siderolabs/talos", "", down) },
		func() { _ = tr.SetRelease("siderolabs/omni", "1.0", nil) },
	}
	for _, step := range steps {
		if tr.View().Tried {
			t.Fatal("tried before every source was")
		}
		step()
	}
	if !tr.View().Tried {
		t.Error("not tried after every source was")
	}
}

func TestWhenTheMetricsCantBeRead(t *testing.T) {
	down := errors.New("down")
	t.Run("before a good read", func(t *testing.T) {
		tr := NewTracker(talos)
		if err := tr.SetMetrics(t0, Reading{}, down); !errors.Is(err, down) {
			t.Errorf("returned %v, want the read's error", err)
		}
		_ = tr.SetRelease("siderolabs/talos", "v2.0", nil)
		v := tr.View()
		if !v.Tried || v.MetricsOK || !v.MetricsRead.IsZero() {
			t.Errorf("view %+v, want tried, the metrics failing and never read", v)
		}
		checkShown(t, v) // no line per app
	})
	t.Run("after a good read", func(t *testing.T) {
		tr := talosTracker(t, "v1.11.0", running("Talos", "1.10.0"))
		_ = tr.SetMetrics(t0, Reading{CheckOK: true, Ready: []Ready{ready("Omni", "1.0", "1.1")}, Running: []Running{running("Talos", "1.10.0")}}, nil)
		_ = tr.SetMetrics(t0.Add(time.Hour), Reading{}, down)
		v := tr.View()
		if v.MetricsOK || !v.MetricsRead.Equal(t0) || !v.CheckOK || !v.Checked.Equal(t0) {
			t.Errorf("view %+v, want the metrics failing, last read at t0", v)
		}
		checkShown(t, v, "Omni 1.0 → 1.1", "Talos 1.10.0 → 1.11.0")
		// Releases are still read, and change the list.
		_ = tr.SetRelease("siderolabs/talos", "v1.12.0", nil)
		checkShown(t, tr.View(), "Omni 1.0 → 1.1", "Talos 1.10.0 → 1.12.0")
		_ = tr.SetMetrics(t0.Add(2*time.Hour), Reading{CheckOK: true}, nil)
		v = tr.View()
		if !v.MetricsOK || !v.MetricsRead.Equal(t0.Add(2*time.Hour)) {
			t.Errorf("view %+v, want the metrics read again", v)
		}
		checkShown(t, v, "Talos ?")
	})
}

func TestWhenTheCheckIsntWorking(t *testing.T) {
	for _, what := range []string{"0", "missing"} { // ReadMetrics makes both CheckOK false
		t.Run(what+" before a good read", func(t *testing.T) {
			tr := NewTracker(talos)
			_ = tr.SetRelease("siderolabs/talos", "v1.11.0", nil)
			err := tr.SetMetrics(t0, Reading{Ready: []Ready{ready("Omni", "1.0", "1.1")}, Running: []Running{running("Talos", "1.10.0")}}, nil)
			if !errors.Is(err, ErrCheckBroken) {
				t.Errorf("returned %v, want ErrCheckBroken", err)
			}
			v := tr.View()
			if !v.MetricsOK || !v.MetricsRead.Equal(t0) || v.CheckOK || !v.Checked.IsZero() {
				t.Errorf("view %+v, want the metrics read, and the check never working", v)
			}
			checkShown(t, v, "Talos 1.10.0 → 1.11.0") // updates_ready's rows aren't trusted
		})
		t.Run(what+" after a good read, while an app in updates_running changes version", func(t *testing.T) {
			tr := NewTracker(talos)
			_ = tr.SetRelease("siderolabs/talos", "v1.11.0", nil)
			_ = tr.SetMetrics(t0, Reading{CheckOK: true, Ready: []Ready{ready("Omni", "1.0", "1.1"), ready("Talos", "1.9.0", "1.9.1")},
				Running: []Running{running("Talos", "1.9.0")}}, nil)
			err := tr.SetMetrics(t0.Add(time.Hour), Reading{Ready: []Ready{ready("Plex", "1.0", "1.1")}, Running: []Running{running("Talos", "1.11.0")}}, nil)
			if !errors.Is(err, ErrCheckBroken) {
				t.Errorf("returned %v, want ErrCheckBroken", err)
			}
			v := tr.View()
			if !v.MetricsOK || !v.MetricsRead.Equal(t0.Add(time.Hour)) || v.CheckOK || !v.Checked.Equal(t0) {
				t.Errorf("view %+v, want the metrics read, and the check last working at t0", v)
			}
			// updates_ready's rows as they were, Talos's among them, though
			// the new updates_running has it up to date.
			checkShown(t, v, "Omni 1.0 → 1.1", "Talos 1.9.0 → 1.9.1")
			// Nor does updates_running add anything for Talos when its release
			// is newer than what's running.
			_ = tr.SetRelease("siderolabs/talos", "v1.12.0", nil)
			checkShown(t, tr.View(), "Omni 1.0 → 1.1", "Talos 1.9.0 → 1.9.1")
		})
	}
	t.Run("while an app only in updates_running changes version", func(t *testing.T) {
		tr := talosTracker(t, "v1.11.0", running("Talos", "1.10.0"))
		_ = tr.SetMetrics(t0.Add(time.Hour), Reading{Running: []Running{running("Talos", "1.11.0")}}, nil)
		checkShown(t, tr.View()) // still checked: it's up to date
		_ = tr.SetMetrics(t0.Add(2*time.Hour), Reading{Running: []Running{running("Talos", "1.9.0")}}, nil)
		checkShown(t, tr.View(), "Talos 1.9.0 → 1.11.0")
	})
}

func TestWhenGitHubCantBeRead(t *testing.T) {
	down := errors.New("down")
	for _, c := range []struct {
		what, tag string
		err       error
		want      error
	}{
		{"failing", "", down, down},
		{"a tag that isn't numbers", "v1.14.0-beta.0", nil, ErrNotNumbers},
	} {
		t.Run(c.what+" before a good read", func(t *testing.T) {
			tr := NewTracker(talos)
			if err := tr.SetRelease("siderolabs/talos", c.tag, c.err); !errors.Is(err, c.want) {
				t.Errorf("returned %v, want %v", err, c.want)
			}
			_ = tr.SetMetrics(t0, Reading{CheckOK: true, Ready: []Ready{ready("Omni", "1.0", "1.1")}, Running: []Running{running("Talos", "1.10.0")}}, nil)
			checkShown(t, tr.View(), "Omni 1.0 → 1.1", "Talos ?")
		})
		t.Run(c.what+" after a good read", func(t *testing.T) {
			tr := talosTracker(t, "v1.11.0", running("Talos", "1.10.0"))
			if err := tr.SetRelease("siderolabs/talos", c.tag, c.err); !errors.Is(err, c.want) {
				t.Errorf("returned %v, want %v", err, c.want)
			}
			checkShown(t, tr.View(), "Talos 1.10.0 → 1.11.0") // the last known release
		})
	}
}

// fakeMetrics answers each query with its series, or fails those in down.
type fakeMetrics struct {
	series map[string][]history.Sample
	down   map[string]bool
	asked  []string
}

func (f *fakeMetrics) Vector(_ context.Context, query string) ([]history.Sample, error) {
	f.asked = append(f.asked, query)
	if f.down[query] {
		return nil, errors.New("down")
	}
	return f.series[query], nil
}

func sample(v float64, labels ...string) history.Sample {
	s := history.Sample{Labels: map[string]string{"__name__": "x", "job": "updates"}, Value: v}
	for i := 0; i+1 < len(labels); i += 2 {
		s.Labels[labels[i]] = labels[i+1]
	}
	return s
}

func TestReadMetrics(t *testing.T) {
	f := &fakeMetrics{series: map[string][]history.Sample{
		"updates_ready":    {sample(1, "app", "Plex", "current", "1.0", "latest", "1.1")},
		"updates_check_ok": {sample(1)},
		"updates_running":  {sample(1, "app", "Talos", "version", "1.10.0")},
	}}
	got, err := ReadMetrics(t.Context(), f)
	if err != nil {
		t.Fatal(err)
	}
	if !got.CheckOK || !slices.Equal(got.Ready, []Ready{ready("Plex", "1.0", "1.1")}) || !slices.Equal(got.Running, []Running{running("Talos", "1.10.0")}) {
		t.Errorf("read %+v", got)
	}
	if !slices.Equal(f.asked, []string{"updates_ready", "updates_check_ok", "updates_running"}) {
		t.Errorf("asked %q", f.asked)
	}

	for _, c := range []struct {
		what string
		ok   []history.Sample
		want bool
	}{
		{"missing", nil, false},
		{"0", []history.Sample{sample(0)}, false},
		{"1 from one job and 0 from another", []history.Sample{sample(1), sample(0)}, false},
		{"1 twice", []history.Sample{sample(1), sample(1)}, true},
	} {
		f.series["updates_check_ok"] = c.ok
		if got, err := ReadMetrics(t.Context(), f); err != nil || got.CheckOK != c.want {
			t.Errorf("updates_check_ok %s: check ok %v, %v, want %v", c.what, got.CheckOK, err, c.want)
		}
	}

	// A query that finds nothing isn't a failure; one that fails is.
	empty := &fakeMetrics{}
	if got, err := ReadMetrics(t.Context(), empty); err != nil || len(got.Ready)+len(got.Running) != 0 {
		t.Errorf("nothing there: read %+v, %v, want nothing and no error", got, err)
	}
	for _, q := range []string{"updates_ready", "updates_check_ok", "updates_running"} {
		f.down = map[string]bool{q: true}
		if _, err := ReadMetrics(t.Context(), f); err == nil {
			t.Errorf("%s failing: no error", q)
		}
	}
}
