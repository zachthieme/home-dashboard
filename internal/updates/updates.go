// Package updates works out which of the apps the dashboard's owner runs have
// a newer version, from the metrics and from GitHub's releases.
package updates

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/zachthieme/home-dashboard/internal/github"
	"github.com/zachthieme/home-dashboard/internal/history"
)

// Release says where an app's releases are: the GitHub repo whose latest
// release is its newest version.
type Release struct {
	App  string // as the app label of updates_running has it
	Repo string // "owner/name"
}

// ParseReleases reads "App=owner/name" entries separated by commas, such as
// "Talos=siderolabs/talos,Omni=siderolabs/omni". Spaces around entries and a
// trailing comma are ignored.
func ParseReleases(s string) ([]Release, error) {
	out := []Release{}
	if strings.TrimSpace(s) == "" {
		return out, nil
	}
	entries := strings.Split(s, ",")
	if strings.TrimSpace(entries[len(entries)-1]) == "" {
		entries = entries[:len(entries)-1]
	}
	for _, e := range entries {
		name, repo, _ := strings.Cut(e, "=")
		name, repo = strings.TrimSpace(name), strings.TrimSpace(repo)
		if name == "" || !github.IsRepo(repo) {
			return nil, fmt.Errorf("entry %q must look like App=owner/name", strings.TrimSpace(e))
		}
		for _, r := range out {
			if r.App == name {
				return nil, fmt.Errorf("app %q is in it twice", name)
			}
		}
		out = append(out, Release{name, repo})
	}
	return out, nil
}

// Ready is one series of updates_ready: this app has a newer version.
type Ready struct{ App, Current, Latest string }

// Running is one series of updates_running: this version of this app is
// running.
type Running struct{ App, Version string }

// Reading is what one read of the metrics found.
type Reading struct {
	Ready   []Ready
	CheckOK bool // updates_check_ok is 1, so Ready can be trusted
	Running []Running
}

// Row is an app with a newer version.
type Row struct {
	App     string `json:"app"`
	Current string `json:"current"` // what's running
	Latest  string `json:"latest"`
}

// View is what the top bar shows about updates.
type View struct {
	On        bool     `json:"on"`        // the feature is on
	Tried     bool     `json:"tried"`     // the metrics and every repo have been tried once
	Ready     []Row    `json:"ready"`     // sorted by app, ignoring case
	Unchecked []string `json:"unchecked"` // apps that couldn't be checked, sorted the same way
	MetricsOK bool     `json:"metricsOk"` // the last read of the metrics worked
	// MetricsRead is when the metrics were last read; zero if never.
	MetricsRead time.Time `json:"metricsRead,omitzero"`
	CheckOK     bool      `json:"checkOk"` // updates_check_ok was 1 at the last good read
	// Checked is when updates_check_ok was last 1; zero if never.
	Checked time.Time `json:"checked,omitzero"`
}

// ErrCheckBroken means updates_check_ok is 0 or missing, so updates_ready
// can't be trusted.
var ErrCheckBroken = errors.New("updates_check_ok isn't 1")

// ErrNotNumbers means a release's tag isn't a version made of numbers, such
// as a pre-release's.
var ErrNotNumbers = errors.New("the release's version isn't numbers")

// A Tracker keeps the last reads of the metrics and of each repo's latest
// release, and works out the view from them. It's safe to use from several
// goroutines.
type Tracker struct {
	releases []Release

	mu           sync.Mutex
	metricsTried bool
	metricsOK    bool
	metricsRead  time.Time
	checkOK      bool
	checked      time.Time
	ready        []Ready // as they were when updates_check_ok was last 1
	running      []Running
	repos        map[string]*repoRelease // by repo
}

type repoRelease struct {
	tried   bool
	version string // the last known latest release; "" if none
}

// NewTracker returns a tracker for the apps in releases, which nothing has
// been read for yet.
func NewTracker(releases []Release) *Tracker {
	t := &Tracker{releases: releases, repos: map[string]*repoRelease{}}
	for _, r := range releases {
		t.repos[r.Repo] = &repoRelease{}
	}
	return t
}

// Repos lists the repos to read the latest release of, each once.
func (t *Tracker) Repos() []string {
	var out []string
	for _, r := range t.releases {
		if !slices.Contains(out, r.Repo) {
			out = append(out, r.Repo)
		}
	}
	return out
}

// SetMetrics records a read of the metrics, or that it failed. It returns
// err, or ErrCheckBroken if the read worked but updates_check_ok isn't 1.
// While updates_check_ok isn't 1, the rows of updates_ready stay as they were
// when it was.
func (t *Tracker) SetMetrics(at time.Time, r Reading, err error) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.metricsTried, t.metricsOK = true, err == nil
	if err != nil {
		return err
	}
	t.metricsRead, t.checkOK, t.running = at, r.CheckOK, r.Running
	if !r.CheckOK {
		return ErrCheckBroken
	}
	t.checked, t.ready = at, r.Ready
	return nil
}

// SetRelease records a read of repo's latest release, or that it failed. The
// tag may start with a "v". It returns err, or ErrNotNumbers for a tag that
// isn't numbers, which is kept no more than a failed read is.
func (t *Tracker) SetRelease(repo, tag string, err error) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	rr := t.repos[repo]
	if rr == nil {
		return fmt.Errorf("%s isn't in UPDATES_RELEASES", repo)
	}
	rr.tried = true
	if err != nil {
		return err
	}
	v := strings.TrimPrefix(tag, "v")
	if _, ok := parseVersion(v); !ok {
		return fmt.Errorf("%w: %q", ErrNotNumbers, tag)
	}
	rr.version = v
	return nil
}

// View works out what the top bar shows.
func (t *Tracker) View() View {
	t.mu.Lock()
	defer t.mu.Unlock()
	v := View{On: true, Tried: t.metricsTried, Ready: []Row{}, Unchecked: []string{},
		MetricsOK: t.metricsOK, MetricsRead: t.metricsRead, CheckOK: t.checkOK, Checked: t.checked}
	for _, r := range t.repos {
		v.Tried = v.Tried && r.tried
	}
	if t.metricsRead.IsZero() {
		return v // nothing to go on, and nothing per app to say
	}

	byApp := map[string][]Ready{}
	for _, r := range t.ready {
		if r.App != "" {
			byApp[r.App] = append(byApp[r.App], r)
		}
	}
	for app, rows := range byApp {
		var current, latest []string
		for _, r := range rows {
			current, latest = append(current, r.Current), append(latest, r.Latest)
		}
		lo, ok1 := lowest(current)
		hi, ok2 := highest(latest)
		if !ok1 || !ok2 {
			v.Unchecked = append(v.Unchecked, app)
			continue
		}
		v.Ready = append(v.Ready, Row{app, lo, hi})
	}

	for _, rel := range t.releases {
		if _, found := byApp[rel.App]; found {
			continue // updates_ready says, even when it's frozen
		}
		var versions []string
		for _, r := range t.running {
			if r.App == rel.App {
				versions = append(versions, r.Version)
			}
		}
		lo, ok := lowest(versions)
		latest := t.repos[rel.Repo].version
		if !ok || latest == "" {
			v.Unchecked = append(v.Unchecked, rel.App)
			continue
		}
		if compareVersions(latest, lo) > 0 {
			v.Ready = append(v.Ready, Row{rel.App, lo, latest})
		}
	}
	slices.SortFunc(v.Ready, func(a, b Row) int { return byName(a.App, b.App) })
	slices.SortFunc(v.Unchecked, byName)
	return v
}

// byName orders app names ignoring case.
func byName(a, b string) int {
	if c := strings.Compare(strings.ToLower(a), strings.ToLower(b)); c != 0 {
		return c
	}
	return strings.Compare(a, b)
}

// parseVersion splits a version such as "1.10.2" into its numbers, each
// without leading zeros. ok is false if any part isn't a number.
func parseVersion(s string) (parts []string, ok bool) {
	for p := range strings.SplitSeq(s, ".") {
		if p == "" || strings.Trim(p, "0123456789") != "" {
			return nil, false
		}
		p = strings.TrimLeft(p, "0")
		if p == "" {
			p = "0"
		}
		parts = append(parts, p)
	}
	return parts, true
}

// compareVersions compares two versions made of numbers, part by part, with
// missing parts as 0: 1.10 is newer than 1.9, and the same as 1.10.0.
func compareVersions(a, b string) int {
	pa, _ := parseVersion(a)
	pb, _ := parseVersion(b)
	for i := range max(len(pa), len(pb)) {
		x, y := "0", "0"
		if i < len(pa) {
			x = pa[i]
		}
		if i < len(pb) {
			y = pb[i]
		}
		if c := cmp.Compare(len(x), len(y)); c != 0 {
			return c
		}
		if c := strings.Compare(x, y); c != 0 {
			return c
		}
	}
	return 0
}

// lowest is the oldest of versions, or ok false if there are none or any
// isn't numbers. Of two that are the same, such as 1.10 and 1.10.0, it's the
// first in string order, so the answer doesn't depend on the order given.
func lowest(versions []string) (string, bool) {
	return pick(versions, -1)
}

// highest is lowest's opposite.
func highest(versions []string) (string, bool) {
	return pick(versions, 1)
}

func pick(versions []string, sign int) (string, bool) {
	if len(versions) == 0 {
		return "", false
	}
	best := ""
	for i, s := range versions {
		if _, ok := parseVersion(s); !ok {
			return "", false
		}
		c := sign * compareVersions(s, best)
		if i == 0 || c > 0 || (c == 0 && s < best) {
			best = s
		}
	}
	return best, true
}

// Metrics reads series from the metrics server, as history.Client does.
type Metrics interface {
	Vector(ctx context.Context, query string) ([]history.Sample, error)
}

// ReadMetrics reads updates_ready, updates_check_ok and updates_running. If
// any of the three queries fails, the whole read has. updates_check_ok is ok
// only if it's there and every series of it is 1.
func ReadMetrics(ctx context.Context, m Metrics) (Reading, error) {
	var r Reading
	ready, err := m.Vector(ctx, "updates_ready")
	if err != nil {
		return Reading{}, fmt.Errorf("read updates_ready: %w", err)
	}
	for _, s := range ready {
		r.Ready = append(r.Ready, Ready{s.Labels["app"], s.Labels["current"], s.Labels["latest"]})
	}
	ok, err := m.Vector(ctx, "updates_check_ok")
	if err != nil {
		return Reading{}, fmt.Errorf("read updates_check_ok: %w", err)
	}
	r.CheckOK = len(ok) > 0 && !slices.ContainsFunc(ok, func(s history.Sample) bool { return s.Value != 1 })
	run, err := m.Vector(ctx, "updates_running")
	if err != nil {
		return Reading{}, fmt.Errorf("read updates_running: %w", err)
	}
	for _, s := range run {
		r.Running = append(r.Running, Running{s.Labels["app"], s.Labels["version"]})
	}
	return r, nil
}
