package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/zachthieme/home-dashboard/internal/alerts"
	"github.com/zachthieme/home-dashboard/internal/fleet"
	"github.com/zachthieme/home-dashboard/internal/github"
	"github.com/zachthieme/home-dashboard/internal/history"
	"github.com/zachthieme/home-dashboard/internal/kube"
	"github.com/zachthieme/home-dashboard/internal/netbox"
	"github.com/zachthieme/home-dashboard/internal/store"
	"github.com/zachthieme/home-dashboard/internal/unifi"
	"github.com/zachthieme/home-dashboard/internal/updates"
	"github.com/zachthieme/home-dashboard/internal/web"
)

// pollLogs keeps what a poll loop logs, as "LEVEL message", so a test can
// check that only the changes were logged.
type pollLogs struct {
	mu    sync.Mutex
	lines []string
}

func (l *pollLogs) Enabled(context.Context, slog.Level) bool { return true }
func (l *pollLogs) WithAttrs([]slog.Attr) slog.Handler       { return l }
func (l *pollLogs) WithGroup(string) slog.Handler            { return l }
func (l *pollLogs) Handle(_ context.Context, r slog.Record) error {
	line := r.Level.String() + " " + r.Message
	r.Attrs(func(a slog.Attr) bool {
		line += fmt.Sprintf(" %s=%v", a.Key, a.Value)
		return true
	})
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = append(l.lines, line)
	return nil
}

func (l *pollLogs) got() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.lines)
}

func testPollLoop(logs *pollLogs) pollLoop {
	return pollLoop{
		every:   time.Minute,
		failing: "the thing is not answering",
		again:   "the thing is answering again",
		log:     slog.New(logs),
	}
}

func TestPollLoopLogsOnlyWhenFailingStartsOrStops(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		down := errors.New("down")
		results := []error{down, down, down, nil, nil, down, down}
		var reads []time.Duration
		start := time.Now()
		done := make(chan struct{})
		logs := &pollLogs{}
		go func() {
			defer close(done)
			testPollLoop(logs).run(ctx, func() error {
				reads = append(reads, time.Since(start))
				if len(reads) > len(results) {
					cancel()
					return nil
				}
				return results[len(reads)-1]
			})
		}()
		<-done

		want := []string{
			"WARN the thing is not answering err=down",
			"INFO the thing is answering again",
			"WARN the thing is not answering err=down",
		}
		if got := logs.got(); !slices.Equal(got, want) {
			t.Errorf("logged %q, want %q", got, want)
		}
		wantReads := []time.Duration{0, time.Minute, 2 * time.Minute, 3 * time.Minute, 4 * time.Minute, 5 * time.Minute, 6 * time.Minute, 7 * time.Minute}
		if !slices.Equal(reads, wantReads) {
			t.Errorf("read at %v, want %v", reads, wantReads)
		}
	})
}

func TestPollLoopStopsWhenItsContextEnds(t *testing.T) {
	t.Run("while waiting", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			logs := &pollLogs{}
			reads := 0
			done := make(chan struct{})
			go func() {
				defer close(done)
				testPollLoop(logs).run(ctx, func() error { reads++; return nil })
			}()
			time.Sleep(30 * time.Second) // halfway to the next read
			cancel()
			synctest.Wait()
			select {
			case <-done:
			default:
				t.Fatal("still running after its context ended")
			}
			if reads != 1 {
				t.Errorf("read %d times, want 1", reads)
			}
		})
	})
	t.Run("during a read", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			logs := &pollLogs{}
			testPollLoop(logs).run(ctx, func() error {
				cancel()
				return context.Canceled // what a client returns when its request is cut short
			})
			if got := logs.got(); len(got) != 0 {
				t.Errorf("logged %q for a read cut short by shutdown", got)
			}
		})
	})
	t.Run("during a read, after failing", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			logs := &pollLogs{}
			reads := 0
			testPollLoop(logs).run(ctx, func() error {
				reads++
				if reads == 2 {
					cancel() // a cut-short read isn't a recovery either
					return nil
				}
				return errors.New("down")
			})
			want := []string{"WARN the thing is not answering err=down"}
			if got := logs.got(); !slices.Equal(got, want) {
				t.Errorf("logged %q, want %q", got, want)
			}
		})
	})
}

func TestPollLoopWaitsAsLongAsTheSourceAsks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		// Each read takes 5 seconds. The first two ask for the next one 30
		// seconds after they finish; then the source goes back to the regular
		// minute, counted from the start of a read.
		waits := []time.Duration{30 * time.Second, 30 * time.Second, 0, 0}
		var reads []time.Duration
		start := time.Now()
		testPollLoop(&pollLogs{}).runPaced(ctx, func() (time.Duration, error) {
			reads = append(reads, time.Since(start))
			time.Sleep(5 * time.Second)
			if len(reads) > len(waits) {
				cancel()
				return 0, nil
			}
			return waits[len(reads)-1], nil
		})
		want := []time.Duration{0, 35 * time.Second, 70 * time.Second, 130 * time.Second, 190 * time.Second}
		if !slices.Equal(reads, want) {
			t.Errorf("read at %v, want %v", reads, want)
		}
	})
}

func TestPollLoopReadsEarlyWhenWoken(t *testing.T) {
	t.Run("while waiting", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			p := testPollLoop(&pollLogs{})
			p.wake = newPollWaker()
			var reads []time.Duration
			start := time.Now()
			go p.run(ctx, func() error {
				reads = append(reads, time.Since(start))
				return nil
			})
			time.Sleep(10 * time.Second)
			p.wake.poke()
			time.Sleep(10 * time.Second)
			cancel()
			synctest.Wait()
			want := []time.Duration{0, 12 * time.Second} // after the 2-second pause
			if !slices.Equal(reads, want) {
				t.Errorf("read at %v, want %v", reads, want)
			}
		})
	})
	t.Run("during the pause", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			p := testPollLoop(&pollLogs{})
			p.wake = newPollWaker()
			var reads []time.Duration
			start := time.Now()
			go p.run(ctx, func() error {
				reads = append(reads, time.Since(start))
				time.Sleep(time.Second) // each read takes a second
				return nil
			})
			time.Sleep(10 * time.Second)
			p.wake.poke()
			time.Sleep(1500 * time.Millisecond) // half a second before the read
			p.wake.poke()
			time.Sleep(20 * time.Second)
			cancel()
			synctest.Wait()
			// The second notification gets its own 2-second pause, counted
			// from the end of the read that follows the first.
			want := []time.Duration{0, 12 * time.Second, 15 * time.Second}
			if !slices.Equal(reads, want) {
				t.Errorf("read at %v, want %v", reads, want)
			}
		})
	})
	t.Run("a burst during a read", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			p := testPollLoop(&pollLogs{})
			p.wake = newPollWaker()
			var reads []time.Duration
			start := time.Now()
			reading := make(chan struct{})
			finish := make(chan struct{})
			go p.run(ctx, func() error {
				reads = append(reads, time.Since(start))
				if len(reads) == 1 {
					close(reading)
					<-finish
				}
				return nil
			})
			<-reading
			for range 10 {
				p.wake.poke() // mustn't wait for the loop
			}
			close(finish)
			time.Sleep(30 * time.Second)
			for range 10 {
				p.wake.poke() // nor while it waits
			}
			time.Sleep(time.Minute)
			cancel()
			synctest.Wait()
			// A read for each burst, once it has settled; the regular one
			// still comes a minute after the first. The burst during the read
			// is one wake-up. The one during the wait can be two, if the loop
			// takes the first poke before the rest arrive: then the rest get
			// a read after their own pause.
			want := []time.Duration{0, 2 * time.Second, 32 * time.Second, time.Minute}
			wantExtra := []time.Duration{0, 2 * time.Second, 32 * time.Second, 34 * time.Second, time.Minute}
			if !slices.Equal(reads, want) && !slices.Equal(reads, wantExtra) {
				t.Errorf("read at %v, want %v or %v", reads, want, wantExtra)
			}
		})
	})
	t.Run("shutdown during the pause", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			p := testPollLoop(&pollLogs{})
			p.wake = newPollWaker()
			reads := 0
			done := make(chan struct{})
			go func() {
				defer close(done)
				p.run(ctx, func() error { reads++; return nil })
			}()
			synctest.Wait()
			p.wake.poke()
			time.Sleep(time.Second)
			cancel()
			synctest.Wait()
			select {
			case <-done:
			default:
				t.Fatal("still running after its context ended")
			}
			if reads != 1 {
				t.Errorf("read %d times, want 1", reads)
			}
		})
	})
}

// The tests below run each function that uses pollLoop with its real client,
// against a fake server. The servers start outside the synctest bubble, with
// keep-alives off: the bubble's clock stands still while a connection is open.

// A fakeSource is a source's server. It answers each path as set, and notes
// what it was asked for.
type fakeSource struct {
	*httptest.Server
	t    *testing.T // the test outside the bubble, which a held request fails
	trim string     // cut from the front of each path it notes

	mu      sync.Mutex
	answers map[string]sourceAnswer
	asked   []string
	queries []url.Values // each request's query, in the order of asked
	// held gets a path when a request for it arrives that is held open until
	// it's cut short, or until giveUp is closed, which fails the test. It's
	// made outside the bubble, as the server is.
	held chan string
	// giveUp is closed heldWait after the server starts, in real time, by a
	// timer made outside the bubble: the bubble's clock stands still while a
	// test waits for a held request, or while a request is held open. When
	// it's closed, a held request that hasn't been cut short is let go.
	giveUp chan struct{}

	// Used only by the test's own goroutine, in the bubble.
	seen   int
	visits []sourceVisit
}

type sourceAnswer struct {
	status int
	body   string
	hold   bool // hold the request open until it's cut short, or giveUp is closed
}

func ok(body string) sourceAnswer { return sourceAnswer{status: http.StatusOK, body: body} }

var (
	broken = sourceAnswer{status: http.StatusInternalServerError, body: `{"status":"error","error":"broken"}`}
	held   = sourceAnswer{hold: true}
)

// A sourceVisit is what a source was asked for at one moment.
type sourceVisit struct {
	at    time.Duration // from the start of the test
	paths []string
}

func (v sourceVisit) String() string { return fmt.Sprintf("%v %s", v.at, strings.Join(v.paths, " ")) }

// startFakeSource starts a fake server, outside any bubble. UniFi's client
// only takes https.
func startFakeSource(t *testing.T, https bool, trim string) *fakeSource {
	t.Helper()
	f := &fakeSource{t: t, trim: trim, answers: map[string]sourceAnswer{}, held: make(chan string, 16), giveUp: make(chan struct{})}
	giveUp := time.AfterFunc(heldWait, func() { close(f.giveUp) })
	t.Cleanup(func() { giveUp.Stop() })
	f.Server = httptest.NewUnstartedServer(http.HandlerFunc(f.serve))
	f.Config.SetKeepAlivesEnabled(false)
	f.Config.ErrorLog = log.New(io.Discard, "", 0) // not into the logs a test checks
	if https {
		f.StartTLS()
	} else {
		f.Start()
	}
	t.Cleanup(f.Close)
	return f
}

func (f *fakeSource) serve(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, f.trim)
	f.mu.Lock()
	f.asked = append(f.asked, path)
	f.queries = append(f.queries, r.URL.Query())
	a, found := f.answers[path+"?query="+r.URL.Query().Get("query")]
	if !found {
		a, found = f.answers[path]
	}
	f.mu.Unlock()
	switch {
	case !found:
		http.Error(w, "no answer set for "+path, http.StatusNotFound)
	case a.hold:
		f.held <- path
		select {
		case <-r.Context().Done():
		case <-f.giveUp:
			// Errorf, not Fatalf: this isn't the test's own goroutine.
			if r.Context().Err() == nil {
				f.t.Errorf("the read of %s wasn't cut short within %v of real time", path, heldWait)
			}
		}
	default:
		w.WriteHeader(a.status)
		_, _ = io.WriteString(w, a.body)
	}
}

// heldWait is how long a test waits, in real time from when its fake source
// starts, for requests to be held open and then cut short: long enough for a
// busy machine, and short enough that a request that never comes, or a held
// one that's never cut short and so is let go, fails the test, in place of
// hanging it until Go's own timeout.
const heldWait = 20 * time.Second

// awaitHeld waits for n requests to f to be held open. If they don't all come
// within heldWait, it fails the test, saying what wasn't asked for. A test
// that uses it must stop its loop in a defer, or synctest reports a deadlock
// in place of the message.
func (f *fakeSource) awaitHeld(t *testing.T, n int, what string) {
	t.Helper()
	for i := range n {
		select {
		case <-f.held:
		case <-f.giveUp:
			t.Fatalf("never asked for %s: %d of %d requests held open within %v of real time", what, i, n, heldWait)
		}
	}
}

// set answers path so from now on. A path followed by "?query=" and a
// query answers only requests with that query parameter.
func (f *fakeSource) set(path string, a sourceAnswer) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.answers[path] = a
}

// note records what f has been asked for since it was last noted, as asked at.
func (f *fakeSource) note(at time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.asked) > f.seen {
		f.visits = append(f.visits, sourceVisit{at, slices.Clone(f.asked[f.seen:])})
		f.seen = len(f.asked)
	}
}

// queriesOf is the query of each request f has had for path.
func (f *fakeSource) queriesOf(path string) []url.Values {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []url.Values
	for i, p := range f.asked {
		if p == path {
			out = append(out, f.queries[i])
		}
	}
	return out
}

// visited is what f was asked for, and when, as "5m0s /a /b".
func (f *fakeSource) visited() []string {
	var out []string
	for _, v := range f.visits {
		out = append(out, v.String())
	}
	return out
}

// readsOf is when f was asked for path.
func (f *fakeSource) readsOf(path string) []time.Duration {
	var out []time.Duration
	for _, v := range f.visits {
		if slices.Contains(v.paths, path) {
			out = append(out, v.at)
		}
	}
	return out
}

// A sourceClock moves a bubble's clock on a second at a time, noting when
// each fake source is asked for something. Reads take no time on it, unless a
// test slows them by whole seconds, so they land on whole seconds.
type sourceClock struct {
	start time.Time
	fakes []*fakeSource
}

func startSourceClock(fakes ...*fakeSource) *sourceClock {
	c := &sourceClock{start: time.Now(), fakes: fakes}
	c.until(0)
	return c
}

// until moves the clock on to d from the start, once every read due by then
// is done.
func (c *sourceClock) until(d time.Duration) {
	for {
		synctest.Wait()
		now := time.Since(c.start)
		for _, f := range c.fakes {
			f.note(now)
		}
		if now >= d {
			return
		}
		time.Sleep(time.Second)
	}
}

// sleepUntil moves the clock on to d from the start without waiting for the
// reads, for a test that holds a request open: synctest.Wait would wait for it.
func (c *sourceClock) sleepUntil(d time.Duration) {
	time.Sleep(time.Until(c.start.Add(d)))
}

// sourceLogs keeps what the default logger is given, as "LEVEL message", with
// each attribute's key=value, or only the key for an error, whose text names
// a fake server's port.
type sourceLogs struct {
	mu    sync.Mutex
	lines []string
}

func (l *sourceLogs) Enabled(_ context.Context, level slog.Level) bool {
	return level >= slog.LevelInfo
}
func (l *sourceLogs) WithAttrs([]slog.Attr) slog.Handler { return l }
func (l *sourceLogs) WithGroup(string) slog.Handler      { return l }
func (l *sourceLogs) Handle(_ context.Context, r slog.Record) error {
	line := r.Level.String() + " " + r.Message
	r.Attrs(func(a slog.Attr) bool {
		if a.Key == "err" {
			line += " err"
		} else {
			line += fmt.Sprintf(" %s=%v", a.Key, a.Value)
		}
		return true
	})
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = append(l.lines, line)
	return nil
}

func (l *sourceLogs) got() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.lines)
}

// captureSourceLogs replaces the default logger until the test ends. Tests
// that use it can't run in parallel.
func captureSourceLogs(t *testing.T) *sourceLogs {
	t.Helper()
	l := &sourceLogs{}
	old := slog.Default()
	slog.SetDefault(slog.New(l))
	t.Cleanup(func() { slog.SetDefault(old) })
	return l
}

func checkLogs(t *testing.T, logs *sourceLogs, want ...string) {
	t.Helper()
	if got := logs.got(); !slices.Equal(got, want) {
		t.Errorf("logged %q, want %q", got, want)
	}
}

// startPolling runs poll in the bubble until the returned stop is called,
// which returns once poll has.
func startPolling(poll func(ctx context.Context)) (stop func()) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		poll(ctx)
	}()
	return func() {
		cancel()
		<-done
	}
}

// What the page is given, read the way the page reads it.

func shownData(t *testing.T, srv *web.Server) (gw web.Gateway, cluster web.Cluster) {
	t.Helper()
	var got struct {
		Gateway web.Gateway `json:"gateway"`
		Cluster web.Cluster `json:"cluster"`
	}
	shownJSON(t, srv, "/api/data?range=1h", &got)
	return got.Gateway, got.Cluster
}

func shownAlerts(t *testing.T, srv *web.Server) web.Alerts {
	t.Helper()
	var got struct {
		Alerts web.Alerts `json:"alerts"`
	}
	shownJSON(t, srv, "/api/header", &got)
	return got.Alerts
}

func shownJSON(t *testing.T, srv *web.Server, target string, into any) {
	t.Helper()
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("%s answered %d: %s", target, rec.Code, rec.Body)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), into); err != nil {
		t.Fatalf("%s: %v", target, err)
	}
}

func shownMetrics(t *testing.T, srv *web.Server) string {
	t.Helper()
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	return rec.Body.String()
}

// UniFi.

const (
	unifiHealthPath  = "/stat/health"
	unifiDevicesPath = "/stat/device"
)

// unifiHealth is a health answer with rx bytes a second, so a test can tell
// one reading from another.
func unifiHealth(rx int) sourceAnswer {
	return ok(fmt.Sprintf(`{"data":[{"subsystem":"wan","rx_bytes-r":%d,"tx_bytes-r":50,"gw_system-stats":{"cpu":"12","mem":"34"}},{"subsystem":"lan","num_user":3}]}`, rx))
}

// unifiDevices is a devices answer with one switch, with that name.
func unifiDevices(name string) sourceAnswer {
	return ok(fmt.Sprintf(`{"data":[{"name":%q,"mac":"aa:bb","type":"usw","model":"USW","version":"7","state":1,"uptime":60,"adopted":true}]}`, name))
}

func startFakeUnifi(t *testing.T) *fakeSource {
	t.Helper()
	return startFakeSource(t, true, "/proxy/network/api/s/default")
}

// startPollUnifi starts pollUnifi, in the bubble, on f.
func startPollUnifi(t *testing.T, f *fakeSource) (*web.Server, func()) {
	t.Helper()
	c, err := unifi.New(f.URL, "default", "key", "")
	if err != nil {
		t.Fatal(err)
	}
	srv := web.New(store.New(), nil, nil, true, false, nil, "")
	return srv, startPolling(func(ctx context.Context) { pollUnifi(ctx, c, srv) })
}

func checkGateway(t *testing.T, srv *web.Server, wantOK bool, wantRx float64, wantUpdated time.Duration, start time.Time) {
	t.Helper()
	gw, _ := shownData(t, srv)
	if gw.OK != wantOK || gw.Rx != wantRx || !gw.Updated.Equal(start.Add(wantUpdated)) {
		t.Errorf("gateway is ok=%v rx=%v updated %v after the start, want ok=%v rx=%v updated %v after",
			gw.OK, gw.Rx, gw.Updated.Sub(start), wantOK, wantRx, wantUpdated)
	}
}

// checkDevices checks which switch /metrics names, or that it has no device
// metrics for "".
func checkDevices(t *testing.T, srv *web.Server, want string) {
	t.Helper()
	m := shownMetrics(t, srv)
	var got []string
	for line := range strings.Lines(m) {
		if rest, found := strings.CutPrefix(line, `unifi_device_connected{name="`); found {
			name, _, _ := strings.Cut(rest, `"`)
			got = append(got, name)
		}
	}
	switch {
	case want == "" && strings.Contains(m, "unifi_device"):
		t.Errorf("/metrics has device metrics, want none:\n%s", m)
	case want != "" && !slices.Equal(got, []string{want}):
		t.Errorf("/metrics has devices %q, want [%q]", got, want)
	}
}

func TestPollUnifiReadsHealthThenDevicesEveryFiveMinutes(t *testing.T) {
	f := startFakeUnifi(t)
	synctest.Test(t, func(t *testing.T) {
		logs := captureSourceLogs(t)
		f.set(unifiHealthPath, unifiHealth(100))
		f.set(unifiDevicesPath, unifiDevices("first"))
		srv, stop := startPollUnifi(t, f)
		defer stop()
		c := startSourceClock(f)
		checkGateway(t, srv, true, 800, 0, c.start)
		checkDevices(t, srv, "first")

		f.set(unifiHealthPath, unifiHealth(200))
		f.set(unifiDevicesPath, unifiDevices("second"))
		c.until(10 * time.Minute)
		want := []string{"0s /stat/health /stat/device", "5m0s /stat/health /stat/device", "10m0s /stat/health /stat/device"}
		if got := f.visited(); !slices.Equal(got, want) {
			t.Errorf("asked for %q, want %q", got, want)
		}
		checkGateway(t, srv, true, 1600, 10*time.Minute, c.start)
		checkDevices(t, srv, "second")
		checkLogs(t, logs)
	})
}

func TestPollUnifiWhenHealthFails(t *testing.T) {
	f := startFakeUnifi(t)
	synctest.Test(t, func(t *testing.T) {
		logs := captureSourceLogs(t)
		f.set(unifiHealthPath, unifiHealth(100))
		f.set(unifiDevicesPath, unifiDevices("first"))
		srv, stop := startPollUnifi(t, f)
		defer stop()
		c := startSourceClock(f) // a read that worked, so the failure shows

		f.set(unifiHealthPath, broken)
		c.until(10 * time.Minute)
		want := []string{"0s /stat/health /stat/device", "5m0s /stat/health", "10m0s /stat/health"}
		if got := f.visited(); !slices.Equal(got, want) {
			t.Errorf("asked for %q, want %q: devices aren't asked for once health fails", got, want)
		}
		checkGateway(t, srv, false, 800, 0, c.start) // the old numbers, marked as stale
		checkDevices(t, srv, "")
		checkLogs(t, logs, "WARN UniFi is not answering err")

		f.set(unifiHealthPath, unifiHealth(200))
		c.until(15 * time.Minute)
		checkGateway(t, srv, true, 1600, 15*time.Minute, c.start)
		checkDevices(t, srv, "first")
		checkLogs(t, logs, "WARN UniFi is not answering err", "INFO UniFi is answering again")
	})
}

func TestPollUnifiWhenOnlyDevicesFail(t *testing.T) {
	f := startFakeUnifi(t)
	synctest.Test(t, func(t *testing.T) {
		logs := captureSourceLogs(t)
		f.set(unifiHealthPath, unifiHealth(100))
		f.set(unifiDevicesPath, unifiDevices("first"))
		srv, stop := startPollUnifi(t, f)
		defer stop()
		c := startSourceClock(f)

		f.set(unifiHealthPath, unifiHealth(200))
		f.set(unifiDevicesPath, broken)
		c.until(10 * time.Minute)
		want := []string{"0s /stat/health /stat/device", "5m0s /stat/health /stat/device", "10m0s /stat/health /stat/device"}
		if got := f.visited(); !slices.Equal(got, want) {
			t.Errorf("asked for %q, want %q", got, want)
		}
		checkGateway(t, srv, true, 1600, 10*time.Minute, c.start)
		checkDevices(t, srv, "")
		checkLogs(t, logs, "WARN UniFi is not answering err")

		f.set(unifiDevicesPath, unifiDevices("second"))
		c.until(15 * time.Minute)
		checkDevices(t, srv, "second")
		checkLogs(t, logs, "WARN UniFi is not answering err", "INFO UniFi is answering again")
	})
}

func TestPollUnifiStopsWithoutStoringAReadCutShort(t *testing.T) {
	t.Run("during health", func(t *testing.T) {
		f := startFakeUnifi(t)
		synctest.Test(t, func(t *testing.T) {
			logs := captureSourceLogs(t)
			f.set(unifiHealthPath, unifiHealth(100))
			f.set(unifiDevicesPath, unifiDevices("first"))
			srv, stop := startPollUnifi(t, f)
			defer stop()
			c := startSourceClock(f)

			f.set(unifiHealthPath, held)
			c.sleepUntil(5 * time.Minute) // exactly when the next read is due
			f.awaitHeld(t, 1, "UniFi's health")
			stop()
			checkGateway(t, srv, true, 800, 0, c.start)
			checkDevices(t, srv, "first")
			checkLogs(t, logs)
		})
	})
	t.Run("during devices", func(t *testing.T) {
		f := startFakeUnifi(t)
		synctest.Test(t, func(t *testing.T) {
			logs := captureSourceLogs(t)
			f.set(unifiHealthPath, unifiHealth(100))
			f.set(unifiDevicesPath, unifiDevices("first"))
			srv, stop := startPollUnifi(t, f)
			defer stop()
			c := startSourceClock(f)

			f.set(unifiHealthPath, unifiHealth(200))
			f.set(unifiDevicesPath, held)
			c.sleepUntil(5 * time.Minute)
			f.awaitHeld(t, 1, "UniFi's devices")
			stop()
			// Health was stored before devices were asked for.
			checkGateway(t, srv, true, 1600, 5*time.Minute, c.start)
			checkDevices(t, srv, "first")
			checkLogs(t, logs)
		})
	})
}

// The cluster.

const (
	kubeNodesPath = "/api/v1/nodes"
	kubePodsPath  = "/api/v1/pods"
	kubeUsagePath = "/apis/metrics.k8s.io/v1beta1/nodes"
	metricsPath   = "/api/v1/query"
)

// kubeNodes is a cluster with one node, pi1, ready or not.
func kubeNodes(ready bool) sourceAnswer {
	return ok(fmt.Sprintf(`{"items":[{"metadata":{"name":"pi1"},"status":{"conditions":[{"type":"Ready","status":"%s"}]}}]}`, kubeStatus(ready)))
}

// kubePods is one pod of the app Web, ready or not.
func kubePods(ready bool) sourceAnswer {
	return ok(fmt.Sprintf(`{"items":[{"metadata":{"name":"web-5d9-x1","namespace":"web","ownerReferences":[{"kind":"ReplicaSet","name":"web-5d9"}]},
		"spec":{"nodeName":"pi1"},"status":{"phase":"Running","conditions":[{"type":"Ready","status":"%s"}]}}]}`, kubeStatus(ready)))
}

func kubeStatus(ready bool) string {
	if ready {
		return "True"
	}
	return "False"
}

var metricsAnswer = ok(`{"status":"success","data":{"resultType":"vector","result":[]}}`)

// startFakeCluster starts a cluster where everything is up.
func startFakeCluster(t *testing.T) *fakeSource {
	t.Helper()
	f := startFakeSource(t, false, "")
	f.set(kubeNodesPath, kubeNodes(true))
	f.set(kubePodsPath, kubePods(true))
	f.set(kubeUsagePath, ok(`{"items":[]}`))
	return f
}

// startPollCluster starts pollCluster, in the bubble, on the cluster f and the
// metrics m, if m isn't nil, with APPS set to the app Web.
func startPollCluster(t *testing.T, f, m *fakeSource) (*web.Server, func()) {
	t.Helper()
	apps, err := fleet.ParseApps("Web=web/web-")
	if err != nil {
		t.Fatal(err)
	}
	var hist *history.Client
	if m != nil {
		hist = history.New(m.URL)
	}
	c := kube.New(f.URL)
	srv := web.New(store.New(), nil, nil, false, true, nil, "")
	return srv, startPolling(func(ctx context.Context) { pollCluster(ctx, c, hist, apps, srv) })
}

// checkCluster checks what the page has of the cluster: whether it's ok, when
// it was read, whether its metrics were, and whether pi1 and Web are up.
func checkCluster(t *testing.T, srv *web.Server, start time.Time, want clusterShown) {
	t.Helper()
	_, c := shownData(t, srv)
	got := clusterShown{ok: c.OK, updated: never, metricsOK: c.MetricsOK}
	if !c.Updated.IsZero() {
		got.updated = c.Updated.Sub(start)
	}
	if len(c.Nodes) == 1 {
		got.nodeReady = c.Nodes[0].Ready
	}
	if len(c.Apps) == 1 {
		got.app = c.Apps[0].Status
	}
	if got != want {
		t.Errorf("the page has the cluster as %v, want %v", got, want)
	}
}

func (c clusterShown) String() string {
	updated := "never"
	if c.updated != never {
		updated = c.updated.String() + " after the start"
	}
	return fmt.Sprintf("{ok=%v updated %s, metrics ok=%v, pi1 ready=%v, Web %q}", c.ok, updated, c.metricsOK, c.nodeReady, c.app)
}

// never is when the page has something as updated, if it never was.
const never = time.Duration(-1)

type clusterShown struct {
	ok        bool
	updated   time.Duration // after the start, or never
	metricsOK bool
	nodeReady bool
	app       string
}

func TestPollClusterRechecksWhileSomethingIsDown(t *testing.T) {
	for _, tc := range []struct {
		name    string
		path    string
		down    sourceAnswer
		wantLog []string
		// what the page has after the second read, while it's still down
		wantDown clusterShown
	}{
		{
			name:     "a failed read",
			path:     kubeNodesPath,
			down:     broken,
			wantLog:  []string{"WARN the cluster is not answering err", "INFO the cluster is answering again"},
			wantDown: clusterShown{updated: never},
		},
		{
			name:     "a node that isn't ready",
			path:     kubeNodesPath,
			down:     kubeNodes(false),
			wantDown: clusterShown{ok: true, updated: 30 * time.Second, nodeReady: false, app: "up"},
		},
		{
			name:     "an app that isn't fully up",
			path:     kubePodsPath,
			down:     kubePods(false),
			wantDown: clusterShown{ok: true, updated: 30 * time.Second, nodeReady: true, app: "down"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := startFakeCluster(t)
			synctest.Test(t, func(t *testing.T) {
				logs := captureSourceLogs(t)
				f.set(tc.path, tc.down)
				srv, stop := startPollCluster(t, f, nil)
				defer stop()
				c := startSourceClock(f)

				c.until(30 * time.Second)
				checkCluster(t, srv, c.start, tc.wantDown)
				startFakeClusterUp(f)
				c.until(12 * time.Minute)
				// Every 30 seconds while something is down, then every 5
				// minutes once all is well.
				want := []time.Duration{0, 30 * time.Second, time.Minute, 6 * time.Minute, 11 * time.Minute}
				if got := f.readsOf(kubeNodesPath); !slices.Equal(got, want) {
					t.Errorf("read the cluster at %v, want %v", got, want)
				}
				checkCluster(t, srv, c.start, clusterShown{ok: true, updated: 11 * time.Minute, nodeReady: true, app: "up"})
				checkLogs(t, logs, tc.wantLog...)
			})
		})
	}
}

// slowClusterPods makes every request for the cluster's pods take 10 seconds
// on the bubble's clock, until the test ends. The cluster's client uses Go's
// default transport, so the delay goes there. Tests that use it can't run in
// parallel.
func slowClusterPods(t *testing.T) {
	t.Helper()
	old := http.DefaultTransport
	http.DefaultTransport = slowPath{RoundTripper: old, path: kubePodsPath, delay: 10 * time.Second}
	t.Cleanup(func() { http.DefaultTransport = old })
}

// A slowPath waits before each request for path, then sends it.
type slowPath struct {
	http.RoundTripper
	path  string
	delay time.Duration
}

func (s slowPath) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Path == s.path {
		time.Sleep(s.delay)
	}
	return s.RoundTripper.RoundTrip(r)
}

func TestPollClusterCountsItsWaitFromTheEndOfARead(t *testing.T) {
	for _, tc := range []struct {
		name  string
		nodes sourceAnswer
		until time.Duration
		want  []time.Duration // when reads start, each 10 seconds long
	}{
		{"while all is well", kubeNodes(true), 11 * time.Minute, []time.Duration{0, 5*time.Minute + 10*time.Second, 10*time.Minute + 20*time.Second}},
		{"while a node isn't ready", kubeNodes(false), 90 * time.Second, []time.Duration{0, 40 * time.Second, 80 * time.Second}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := startFakeCluster(t)
			synctest.Test(t, func(t *testing.T) {
				captureSourceLogs(t)
				slowClusterPods(t)
				f.set(kubeNodesPath, tc.nodes)
				_, stop := startPollCluster(t, f, nil)
				defer stop()
				c := startSourceClock(f)
				c.until(tc.until)
				if got := f.readsOf(kubeNodesPath); !slices.Equal(got, tc.want) {
					t.Errorf("reads started at %v, want %v", got, tc.want)
				}
				var wantPods []time.Duration
				for _, at := range tc.want {
					wantPods = append(wantPods, at+10*time.Second)
				}
				if got := f.readsOf(kubePodsPath); !slices.Equal(got, wantPods) {
					t.Errorf("asked for the pods at %v, want %v, 10 seconds into each read", got, wantPods)
				}
			})
		})
	}
}

// startFakeClusterUp makes everything in f up again.
func startFakeClusterUp(f *fakeSource) {
	f.set(kubeNodesPath, kubeNodes(true))
	f.set(kubePodsPath, kubePods(true))
}

func TestPollClusterReadsEveryFiveMinutesWhileAllIsWell(t *testing.T) {
	f := startFakeCluster(t)
	synctest.Test(t, func(t *testing.T) {
		logs := captureSourceLogs(t)
		srv, stop := startPollCluster(t, f, nil)
		defer stop()
		c := startSourceClock(f)
		c.until(10 * time.Minute)
		want := []string{
			"0s /api/v1/nodes /api/v1/pods /apis/metrics.k8s.io/v1beta1/nodes",
			"5m0s /api/v1/nodes /api/v1/pods /apis/metrics.k8s.io/v1beta1/nodes",
			"10m0s /api/v1/nodes /api/v1/pods /apis/metrics.k8s.io/v1beta1/nodes",
		}
		if got := f.visited(); !slices.Equal(got, want) {
			t.Errorf("asked for %q, want %q", got, want)
		}
		// Without a metrics client the cluster is still read and stored.
		checkCluster(t, srv, c.start, clusterShown{ok: true, updated: 10 * time.Minute, metricsOK: false, nodeReady: true, app: "up"})
		checkLogs(t, logs)
	})
}

func TestPollClusterMetricsFailingIsNotAClusterFailure(t *testing.T) {
	f := startFakeCluster(t)
	m := startFakeSource(t, false, "")
	synctest.Test(t, func(t *testing.T) {
		logs := captureSourceLogs(t)
		m.set(metricsPath, broken)
		srv, stop := startPollCluster(t, f, m)
		defer stop()
		c := startSourceClock(f, m)
		checkCluster(t, srv, c.start, clusterShown{ok: true, updated: 0, metricsOK: false, nodeReady: true, app: "up"})
		checkLogs(t, logs, "WARN can't read the machines' metrics err")

		c.until(5 * time.Minute) // still failing: not logged again
		checkCluster(t, srv, c.start, clusterShown{ok: true, updated: 5 * time.Minute, metricsOK: false, nodeReady: true, app: "up"})
		checkLogs(t, logs, "WARN can't read the machines' metrics err")

		m.set(metricsPath, metricsAnswer)
		c.until(10 * time.Minute) // working again: not logged
		checkCluster(t, srv, c.start, clusterShown{ok: true, updated: 10 * time.Minute, metricsOK: true, nodeReady: true, app: "up"})
		checkLogs(t, logs, "WARN can't read the machines' metrics err")

		m.set(metricsPath, broken)
		c.until(15 * time.Minute) // failing after working: logged again
		checkCluster(t, srv, c.start, clusterShown{ok: true, updated: 15 * time.Minute, metricsOK: false, nodeReady: true, app: "up"})
		checkLogs(t, logs, "WARN can't read the machines' metrics err", "WARN can't read the machines' metrics err")

		// Each read asks for the machines' metrics, 9 queries at once, and
		// a failure doesn't shorten the wait.
		want := []time.Duration{0, 5 * time.Minute, 10 * time.Minute, 15 * time.Minute}
		if got := f.readsOf(kubeNodesPath); !slices.Equal(got, want) {
			t.Errorf("read the cluster at %v, want %v", got, want)
		}
		for _, v := range m.visits {
			if len(v.paths) != 9 {
				t.Errorf("at %v asked for %d metrics, want 9", v.at, len(v.paths))
			}
		}
		if got := m.readsOf(metricsPath); !slices.Equal(got, want) {
			t.Errorf("read the metrics at %v, want %v", got, want)
		}
	})
}

func TestPollClusterStopsWithoutStoringAReadCutShort(t *testing.T) {
	for _, tc := range []struct {
		name     string
		what     string                             // what's held open
		inFlight int                                // requests held open when it's cut short
		hold     func(f, m *fakeSource) *fakeSource // returns the one holding them
	}{
		{"during health", "the cluster's health", 1, func(f, _ *fakeSource) *fakeSource {
			f.set(kubeNodesPath, held)
			return f
		}},
		{"during metrics", "the machines' metrics", 9, func(f, m *fakeSource) *fakeSource {
			f.set(kubeNodesPath, kubeNodes(false)) // read, but not stored
			m.set(metricsPath, held)
			return m
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := startFakeCluster(t)
			m := startFakeSource(t, false, "")
			m.set(metricsPath, metricsAnswer)
			synctest.Test(t, func(t *testing.T) {
				logs := captureSourceLogs(t)
				srv, stop := startPollCluster(t, f, m)
				defer stop()
				c := startSourceClock(f, m)

				holding := tc.hold(f, m)
				c.sleepUntil(5 * time.Minute)
				holding.awaitHeld(t, tc.inFlight, tc.what)
				stop()
				checkCluster(t, srv, c.start, clusterShown{ok: true, updated: 0, metricsOK: true, nodeReady: true, app: "up"})
				checkLogs(t, logs)
			})
		})
	}
}

// Alerts.

const alertsPath = "/api/v2/alerts"

// firing is an Alertmanager answer with one alert, with that name.
func firing(name string) sourceAnswer {
	return ok(fmt.Sprintf(`[{"labels":{"alertname":%q,"severity":"warning"},"startsAt":"2000-01-01T00:00:00Z"}]`, name))
}

// startPollAlerts starts pollAlerts, in the bubble, on f. The page is told
// that alerts are read, as run tells it.
func startPollAlerts(f *fakeSource) (*web.Server, pollWaker, func()) {
	c := alerts.New(f.URL)
	srv := web.New(store.New(), nil, nil, false, false, nil, "")
	srv.WatchAlerts("")
	wake := newPollWaker()
	return srv, wake, startPolling(func(ctx context.Context) { pollAlerts(ctx, c, srv, wake) })
}

func checkAlerts(t *testing.T, srv *web.Server, start time.Time, wantOK bool, wantFiring string, wantUpdated time.Duration) {
	t.Helper()
	a := shownAlerts(t, srv)
	var names []string
	for _, f := range a.Firing {
		names = append(names, f.Name)
	}
	if a.OK != wantOK || !slices.Equal(names, []string{wantFiring}) || !a.Updated.Equal(start.Add(wantUpdated)) {
		t.Errorf("the page has alerts ok=%v firing %q updated %v after the start, want ok=%v firing [%q] updated %v after",
			a.OK, names, a.Updated.Sub(start), wantOK, wantFiring, wantUpdated)
	}
}

func TestPollAlertsReadsEveryFiveMinutesAndSoonAfterANotification(t *testing.T) {
	f := startFakeSource(t, false, "")
	synctest.Test(t, func(t *testing.T) {
		logs := captureSourceLogs(t)
		f.set(alertsPath, firing("First"))
		srv, wake, stop := startPollAlerts(f)
		defer stop()
		c := startSourceClock(f)
		checkAlerts(t, srv, c.start, true, "First", 0)

		c.until(10 * time.Second)
		f.set(alertsPath, firing("Second"))
		wake.poke() // as a notification does
		c.until(11 * time.Minute)
		// 2 seconds after the notification, then every 5 minutes from the
		// start, as before it.
		want := []time.Duration{0, 12 * time.Second, 5 * time.Minute, 10 * time.Minute}
		if got := f.readsOf(alertsPath); !slices.Equal(got, want) {
			t.Errorf("read the alerts at %v, want %v", got, want)
		}
		checkAlerts(t, srv, c.start, true, "Second", 10*time.Minute)
		checkLogs(t, logs)
	})
}

func TestPollAlertsLogsWhenAlertmanagerStopsAndStartsAnswering(t *testing.T) {
	f := startFakeSource(t, false, "")
	synctest.Test(t, func(t *testing.T) {
		logs := captureSourceLogs(t)
		f.set(alertsPath, firing("First"))
		srv, _, stop := startPollAlerts(f)
		defer stop()
		c := startSourceClock(f)

		f.set(alertsPath, broken)
		c.until(10 * time.Minute)
		checkAlerts(t, srv, c.start, false, "First", 0) // the old list, marked as stale
		checkLogs(t, logs, "WARN Alertmanager is not answering err")

		f.set(alertsPath, firing("Second"))
		c.until(20 * time.Minute)
		checkAlerts(t, srv, c.start, true, "Second", 20*time.Minute)
		checkLogs(t, logs, "WARN Alertmanager is not answering err", "INFO Alertmanager is answering again")
	})
}

func TestPollAlertsStopsWithoutStoringAReadCutShort(t *testing.T) {
	f := startFakeSource(t, false, "")
	synctest.Test(t, func(t *testing.T) {
		logs := captureSourceLogs(t)
		f.set(alertsPath, firing("First"))
		srv, _, stop := startPollAlerts(f)
		defer stop()
		c := startSourceClock(f)

		f.set(alertsPath, held)
		c.sleepUntil(5 * time.Minute)
		f.awaitHeld(t, 1, "Alertmanager's alerts")
		stop()
		checkAlerts(t, srv, c.start, true, "First", 0)
		checkLogs(t, logs)
	})
}

// The tray.

const trayPath = "/api/dcim/device-bays/"

// trayBays is NetBox's answer for a tray with pi1 in its first bay, and
// whatever's given in its second.
func trayBays(second string) sourceAnswer {
	return ok(fmt.Sprintf(`{"results":[{"name":"Bay 1","installed_device":{"name":"pi1"}},{"name":"Bay 2","installed_device":{"name":%q}}]}`, second))
}

// startPollTray starts pollTray, in the bubble, on f and the tray "Pi tray".
// The page is told that the tray is read, as run tells it.
func startPollTray(f *fakeSource) (*web.Server, func()) {
	return startPollTrayNamed(f, "Pi tray")
}

// startPollTrayNamed is startPollTray on the tray with that name.
func startPollTrayNamed(f *fakeSource, tray string) (*web.Server, func()) {
	nb := netbox.New(f.URL, "", "")
	srv := web.New(store.New(), nil, nil, false, true, nil, "")
	srv.WatchTray()
	return srv, startPolling(func(ctx context.Context) { pollTray(ctx, nb, tray, srv) })
}

func checkTray(t *testing.T, srv *web.Server, start time.Time, wantOK bool, wantSecond string, wantUpdated time.Duration) {
	t.Helper()
	_, c := shownData(t, srv)
	tr := c.Tray
	want := []netbox.Slot{{Number: 1, Device: "pi1"}, {Number: 2, Device: wantSecond}}
	if tr.OK != wantOK || !slices.Equal(tr.Slots, want) || !tr.Updated.Equal(start.Add(wantUpdated)) {
		t.Errorf("the page has the tray ok=%v slots %v updated %v after the start, want ok=%v slots %v updated %v after",
			tr.OK, tr.Slots, tr.Updated.Sub(start), wantOK, want, wantUpdated)
	}
}

func TestPollTrayReadsNetBoxEveryFiveMinutes(t *testing.T) {
	f := startFakeSource(t, false, "")
	synctest.Test(t, func(t *testing.T) {
		logs := captureSourceLogs(t)
		f.set(trayPath, trayBays("pi2"))
		srv, stop := startPollTray(f)
		defer stop()
		c := startSourceClock(f)
		checkTray(t, srv, c.start, true, "pi2", 0)

		f.set(trayPath, broken)
		c.until(10 * time.Minute)
		checkTray(t, srv, c.start, false, "pi2", 0) // the last layout, marked as stale
		checkLogs(t, logs, "WARN can't read NetBox err")

		f.set(trayPath, trayBays("pi3"))
		c.until(15 * time.Minute)
		want := []time.Duration{0, 5 * time.Minute, 10 * time.Minute, 15 * time.Minute}
		if got := f.readsOf(trayPath); !slices.Equal(got, want) {
			t.Errorf("read the tray at %v, want %v", got, want)
		}
		checkTray(t, srv, c.start, true, "pi3", 15*time.Minute)
		checkLogs(t, logs, "WARN can't read NetBox err", "INFO reading NetBox again")
	})
}

func TestPollTrayAsksNetBoxForTheTrayItWasGiven(t *testing.T) {
	f := startFakeSource(t, false, "")
	synctest.Test(t, func(t *testing.T) {
		captureSourceLogs(t)
		f.set(trayPath, trayBays("pi2"))
		_, stop := startPollTrayNamed(f, "Rack 2 tray")
		defer stop()
		c := startSourceClock(f)
		c.until(5 * time.Minute)
		queries := f.queriesOf(trayPath)
		if len(queries) != 2 {
			t.Fatalf("asked for the tray %d times, want 2", len(queries))
		}
		for i, q := range queries {
			if got := q["device"]; !slices.Equal(got, []string{"Rack 2 tray"}) {
				t.Errorf("read %d asked NetBox for the devices %q, want [\"Rack 2 tray\"]", i+1, got)
			}
		}
	})
}

func TestPollTrayStopsWithoutStoringAReadCutShort(t *testing.T) {
	f := startFakeSource(t, false, "")
	synctest.Test(t, func(t *testing.T) {
		logs := captureSourceLogs(t)
		f.set(trayPath, trayBays("pi2"))
		srv, stop := startPollTray(f)
		defer stop()
		c := startSourceClock(f)

		f.set(trayPath, held)
		c.sleepUntil(5 * time.Minute)
		f.awaitHeld(t, 1, "NetBox's tray")
		stop()
		checkTray(t, srv, c.start, true, "pi2", 0)
		checkLogs(t, logs)
	})
}

// poll and pollGitHub take the read as a function.

// scriptedReads is a read that returns each of results in turn, then nil,
// noting when it's called.
type scriptedReads struct {
	start   time.Time
	results []error
	at      []time.Duration
}

func (s *scriptedReads) read() error {
	s.at = append(s.at, time.Since(s.start))
	if len(s.results) == 0 {
		return nil
	}
	err := s.results[0]
	s.results = s.results[1:]
	return err
}

func TestPollLogsWhatItCantRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		logs := captureSourceLogs(t)
		down := errors.New("down")
		s := &scriptedReads{start: time.Now(), results: []error{nil, down, down, nil, nil}}
		stop := startPolling(func(ctx context.Context) { poll(ctx, "the thing", 3*time.Minute, s.read) })
		time.Sleep(14 * time.Minute)
		synctest.Wait()
		stop()
		want := []time.Duration{0, 3 * time.Minute, 6 * time.Minute, 9 * time.Minute, 12 * time.Minute}
		if !slices.Equal(s.at, want) {
			t.Errorf("read at %v, want %v", s.at, want)
		}
		checkLogs(t, logs, "WARN can't read the thing err", "INFO reading the thing again")
	})
}

func TestPollGitHubReadsEveryFiveMinutesAndLogsWhat(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		logs := captureSourceLogs(t)
		down := errors.New("down")
		s := &scriptedReads{start: time.Now(), results: []error{nil, down, down, nil, nil}}
		stop := startPolling(func(ctx context.Context) { pollGitHub(ctx, "runbooks", s.read) })
		time.Sleep(24 * time.Minute)
		synctest.Wait()
		stop()
		want := []time.Duration{0, 5 * time.Minute, 10 * time.Minute, 15 * time.Minute, 20 * time.Minute}
		if !slices.Equal(s.at, want) {
			t.Errorf("read at %v, want %v", s.at, want)
		}
		checkLogs(t, logs, "WARN can't read from GitHub err", "INFO reading from GitHub again what=runbooks")
	})
}

// Updates.

// envOf is a getenv that has only vars.
func envOf(vars map[string]string) func(string) string {
	return func(k string) string { return vars[k] }
}

func TestReadUpdatesSetup(t *testing.T) {
	const metrics = "http://vm:8428"
	for _, c := range []struct {
		name     string
		vars     map[string]string
		wantOn   bool
		wantApps []string
		wantErr  bool
		wantLog  []string
	}{
		{name: "unset", vars: map[string]string{"METRICS_URL": metrics, "UPDATES_RELEASES": "Talos=siderolabs/talos"}, wantApps: []string{"Talos"}},
		{name: "anything but true", vars: map[string]string{"UPDATES": "yes", "METRICS_URL": metrics}},
		{name: "TRUE, not in lower case", vars: map[string]string{"UPDATES": "TRUE", "METRICS_URL": metrics}},
		{name: "true", vars: map[string]string{"UPDATES": " true ", "METRICS_URL": metrics}, wantOn: true},
		{name: "true with releases", vars: map[string]string{"UPDATES": "true", "METRICS_URL": metrics, "UPDATES_RELEASES": "Talos=siderolabs/talos, Omni=siderolabs/omni,"},
			wantOn: true, wantApps: []string{"Talos", "Omni"}},
		{name: "true without METRICS_URL", vars: map[string]string{"UPDATES": "true"},
			wantLog: []string{"WARN UPDATES is true, but METRICS_URL is not set: no updates"}},
		{name: "releases that can't be parsed", vars: map[string]string{"UPDATES": "true", "METRICS_URL": metrics, "UPDATES_RELEASES": "Talos"}, wantErr: true},
		{name: "releases that can't be parsed, while it's off", vars: map[string]string{"UPDATES_RELEASES": "Talos=a/b,Talos=c/d"}, wantErr: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			logs := captureSourceLogs(t)
			set, err := readUpdatesSetup(envOf(c.vars))
			if c.wantErr {
				if err == nil || !strings.Contains(err.Error(), "UPDATES_RELEASES") {
					t.Errorf("error %v, want one that names UPDATES_RELEASES", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var apps []string
			for _, r := range set.releases {
				apps = append(apps, r.App)
			}
			if set.on != c.wantOn || !slices.Equal(apps, c.wantApps) {
				t.Errorf("on %v for %q, want on %v for %q", set.on, apps, c.wantOn, c.wantApps)
			}
			checkLogs(t, logs, c.wantLog...)
		})
	}
}

const (
	queryPath        = "/api/v1/query"
	talosReleasePath = "/repos/siderolabs/talos/releases/latest"
	omniReleasePath  = "/repos/siderolabs/omni/releases/latest"
)

// vector is the metrics server's answer with these series, each written as
// its labels' JSON, with the value 1.
func vector(series ...string) sourceAnswer {
	var rs []string
	for _, s := range series {
		rs = append(rs, fmt.Sprintf(`{"metric":%s,"value":[1,"1"]}`, s))
	}
	return ok(`{"status":"success","data":{"resultType":"vector","result":[` + strings.Join(rs, ",") + `]}}`)
}

var checkZero = ok(`{"status":"success","data":{"resultType":"vector","result":[{"metric":{},"value":[1,"0"]}]}}`)

// setUpdateMetrics answers m's three queries: Plex's row in updates_ready,
// checkOK for updates_check_ok, and that Talos runs talos.
func setUpdateMetrics(m *fakeSource, checkOK sourceAnswer, talos string) {
	m.set(queryPath+"?query=updates_ready", vector(`{"app":"Plex","current":"1.40.0","latest":"1.41.0"}`))
	m.set(queryPath+"?query=updates_check_ok", checkOK)
	m.set(queryPath+"?query=updates_running", vector(fmt.Sprintf(`{"app":"Talos","version":%q}`, talos)))
}

func release(tag string) sourceAnswer { return ok(fmt.Sprintf(`{"tag_name":%q}`, tag)) }

// startUpdatesFrom starts what run starts for updates, in the bubble, with
// these settings and m and g as the metrics server and GitHub.
func startUpdatesFrom(t *testing.T, m, g *fakeSource, vars map[string]string) (*web.Server, func()) {
	t.Helper()
	vars["METRICS_URL"] = m.URL
	set, err := readUpdatesSetup(envOf(vars))
	if err != nil {
		t.Fatal(err)
	}
	srv := web.New(store.New(), nil, nil, false, false, nil, "")
	return srv, startPolling(func(ctx context.Context) {
		var wg sync.WaitGroup
		startUpdates(ctx, &wg, set, history.New(m.URL), github.New(g.URL, ""), srv)
		wg.Wait()
	})
}

func shownUpdates(t *testing.T, srv *web.Server) (u updates.View) {
	t.Helper()
	var got struct {
		Updates updates.View `json:"updates"`
	}
	shownJSON(t, srv, "/api/header", &got)
	return got.Updates
}

// checkUpdates checks the rows and the apps that couldn't be checked, as
// "Plex 1.40.0 → 1.41.0" and "Talos ?".
func checkUpdates(t *testing.T, srv *web.Server, want ...string) {
	t.Helper()
	u := shownUpdates(t, srv)
	var got []string
	for _, r := range u.Ready {
		got = append(got, r.App+" "+r.Current+" → "+r.Latest)
	}
	for _, a := range u.Unchecked {
		got = append(got, a+" ?")
	}
	if !slices.Equal(got, want) {
		t.Errorf("updates show %q, want %q", got, want)
	}
}

func TestUpdatesOffAsksForNothing(t *testing.T) {
	m, g := startFakeSource(t, false, ""), startFakeSource(t, false, "")
	synctest.Test(t, func(t *testing.T) {
		logs := captureSourceLogs(t)
		setUpdateMetrics(m, vector(`{}`), "1.10.0")
		g.set(talosReleasePath, release("v1.11.0"))
		srv, stop := startUpdatesFrom(t, m, g, map[string]string{"UPDATES_RELEASES": "Talos=siderolabs/talos"})
		defer stop()
		c := startSourceClock(m, g)
		c.until(2 * time.Hour)
		if m.visited() != nil || g.visited() != nil {
			t.Errorf("asked the metrics %q and GitHub %q, want nothing", m.visited(), g.visited())
		}
		if u := shownUpdates(t, srv); u.On {
			t.Errorf("the top bar has updates on: %+v", u)
		}
		checkLogs(t, logs)
	})
}

func TestPollUpdatesReadsTheMetricsEveryFiveMinutesAndEachReleaseEveryHour(t *testing.T) {
	m, g := startFakeSource(t, false, ""), startFakeSource(t, false, "")
	synctest.Test(t, func(t *testing.T) {
		logs := captureSourceLogs(t)
		setUpdateMetrics(m, vector(`{}`), "1.10.0")
		g.set(talosReleasePath, release("v1.11.0"))
		g.set(omniReleasePath, release("v1.3.0"))
		srv, stop := startUpdatesFrom(t, m, g, map[string]string{"UPDATES": "true",
			"UPDATES_RELEASES": "Talos=siderolabs/talos,Talosctl=siderolabs/talos,Omni=siderolabs/omni"})
		defer stop()
		c := startSourceClock(m, g)
		checkUpdates(t, srv, "Plex 1.40.0 → 1.41.0", "Talos 1.10.0 → 1.11.0", "Omni ?", "Talosctl ?")

		setUpdateMetrics(m, vector(`{}`), "1.11.0")
		c.until(5 * time.Minute)
		checkUpdates(t, srv, "Plex 1.40.0 → 1.41.0", "Omni ?", "Talosctl ?")
		g.set(talosReleasePath, release("v1.12.0"))
		c.until(time.Hour + 5*time.Minute)
		checkUpdates(t, srv, "Plex 1.40.0 → 1.41.0", "Talos 1.11.0 → 1.12.0", "Omni ?", "Talosctl ?")

		var every5 []time.Duration
		for d := time.Duration(0); d <= 65*time.Minute; d += 5 * time.Minute {
			every5 = append(every5, d)
		}
		asked := map[string]int{}
		for _, q := range m.queriesOf(queryPath) {
			asked[q.Get("query")]++
		}
		n := len(every5)
		if want := map[string]int{"updates_ready": n, "updates_check_ok": n, "updates_running": n}; !maps.Equal(asked, want) {
			t.Errorf("asked the metrics %v, want %v", asked, want)
		}
		if got := m.readsOf(queryPath); !slices.Equal(got, every5) {
			t.Errorf("read the metrics at %v, want %v", got, every5)
		}
		hourly := []time.Duration{0, time.Hour}
		for _, p := range []string{talosReleasePath, omniReleasePath} {
			if got := g.readsOf(p); !slices.Equal(got, hourly) {
				t.Errorf("read %s at %v, want %v", p, got, hourly)
			}
			if got := len(g.queriesOf(p)); got != 2 { // once for both apps that use it
				t.Errorf("asked for %s %d times, want 2", p, got)
			}
		}
		checkLogs(t, logs)
	})
}

func TestPollUpdatesReadsAFailedReleaseAgainAfterFiveMinutes(t *testing.T) {
	m, g := startFakeSource(t, false, ""), startFakeSource(t, false, "")
	synctest.Test(t, func(t *testing.T) {
		logs := captureSourceLogs(t)
		setUpdateMetrics(m, vector(`{}`), "1.10.0")
		g.set(talosReleasePath, broken)
		srv, stop := startUpdatesFrom(t, m, g, map[string]string{"UPDATES": "true", "UPDATES_RELEASES": "Talos=siderolabs/talos"})
		defer stop()
		c := startSourceClock(m, g)
		u := shownUpdates(t, srv)
		if !u.On || !u.Tried {
			t.Errorf("updates %+v, want on and tried once GitHub failed", u)
		}
		checkUpdates(t, srv, "Plex 1.40.0 → 1.41.0", "Talos ?")
		failing := "WARN can't read the latest release from GitHub repo=siderolabs/talos err"
		checkLogs(t, logs, failing)

		c.until(7 * time.Minute)
		g.set(talosReleasePath, release("v1.11.0"))
		c.until(time.Hour + 20*time.Minute)
		checkUpdates(t, srv, "Plex 1.40.0 → 1.41.0", "Talos 1.10.0 → 1.11.0")
		again := "INFO reading the latest release from GitHub again repo=siderolabs/talos"
		checkLogs(t, logs, failing, again)

		// A tag that isn't numbers is a failed read too, and the last
		// release stays.
		g.set(talosReleasePath, release("v1.14.0-beta.0"))
		c.until(2*time.Hour + 20*time.Minute)
		checkUpdates(t, srv, "Plex 1.40.0 → 1.41.0", "Talos 1.10.0 → 1.11.0")
		checkLogs(t, logs, failing, again, failing)

		want := []time.Duration{0, 5 * time.Minute, 10 * time.Minute, time.Hour + 10*time.Minute, 2*time.Hour + 10*time.Minute, 2*time.Hour + 15*time.Minute, 2*time.Hour + 20*time.Minute}
		if got := g.readsOf(talosReleasePath); !slices.Equal(got, want) {
			t.Errorf("read the release at %v, want %v", got, want)
		}
	})
}

func TestPollUpdatesLogsWhenTheMetricsFailAndWhenTheCheckIsntWorking(t *testing.T) {
	m, g := startFakeSource(t, false, ""), startFakeSource(t, false, "")
	synctest.Test(t, func(t *testing.T) {
		logs := captureSourceLogs(t)
		m.set(queryPath, broken)
		g.set(talosReleasePath, release("v1.11.0"))
		srv, stop := startUpdatesFrom(t, m, g, map[string]string{"UPDATES": "true", "UPDATES_RELEASES": "Talos=siderolabs/talos"})
		defer stop()
		c := startSourceClock(m, g)
		if u := shownUpdates(t, srv); !u.Tried || u.MetricsOK || !u.MetricsRead.IsZero() {
			t.Errorf("updates %+v, want tried, with the metrics never read", u)
		}
		checkUpdates(t, srv)
		failing, again := "WARN can't read the updates from the metrics err", "INFO reading the updates from the metrics again"
		checkLogs(t, logs, failing)

		setUpdateMetrics(m, vector(`{}`), "1.10.0")
		c.until(5 * time.Minute)
		checkUpdates(t, srv, "Plex 1.40.0 → 1.41.0", "Talos 1.10.0 → 1.11.0")
		checkLogs(t, logs, failing, again)

		// updates_check_ok 0: Plex's row stays as it was, and Talos is still
		// checked as it changes version.
		setUpdateMetrics(m, checkZero, "1.11.0")
		m.set(queryPath+"?query=updates_ready", vector())
		c.until(10 * time.Minute)
		checkUpdates(t, srv, "Plex 1.40.0 → 1.41.0")
		if u := shownUpdates(t, srv); !u.MetricsOK || u.CheckOK || !u.Checked.Equal(c.start.Add(5*time.Minute)) {
			t.Errorf("updates %+v, want the check not working, last at 5m", u)
		}
		checkLogs(t, logs, failing, again, failing)

		setUpdateMetrics(m, vector(`{}`), "1.11.0")
		c.until(15 * time.Minute)
		checkUpdates(t, srv, "Plex 1.40.0 → 1.41.0")
		checkLogs(t, logs, failing, again, failing, again)

		// Missing, and then the metrics failing: the same.
		m.set(queryPath+"?query=updates_check_ok", vector())
		c.until(20 * time.Minute)
		m.set(queryPath+"?query=updates_check_ok", broken)
		c.until(25 * time.Minute)
		checkLogs(t, logs, failing, again, failing, again, failing)
		if u := shownUpdates(t, srv); u.MetricsOK || !u.MetricsRead.Equal(c.start.Add(20*time.Minute)) || u.CheckOK || !u.Checked.Equal(c.start.Add(15*time.Minute)) {
			t.Errorf("updates %+v, want the metrics failing, last read at 20m, the check last working at 15m", u)
		}
	})
}

func TestPollUpdatesStopsWithoutStoringAReadCutShort(t *testing.T) {
	m, g := startFakeSource(t, false, ""), startFakeSource(t, false, "")
	synctest.Test(t, func(t *testing.T) {
		logs := captureSourceLogs(t)
		setUpdateMetrics(m, vector(`{}`), "1.10.0")
		g.set(talosReleasePath, broken)
		srv, stop := startUpdatesFrom(t, m, g, map[string]string{"UPDATES": "true", "UPDATES_RELEASES": "Talos=siderolabs/talos"})
		defer stop()
		c := startSourceClock(m, g)
		g.set(talosReleasePath, held)
		m.set(queryPath+"?query=updates_ready", held)
		c.sleepUntil(5 * time.Minute)
		m.awaitHeld(t, 1, "the updates from the metrics")
		g.awaitHeld(t, 1, "Talos's latest release")
		stop()
		checkUpdates(t, srv, "Plex 1.40.0 → 1.41.0", "Talos ?")
		if u := shownUpdates(t, srv); !u.MetricsOK || !u.MetricsRead.Equal(c.start) {
			t.Errorf("updates %+v, want the metrics as read at the start", u)
		}
		checkLogs(t, logs, "WARN can't read the latest release from GitHub repo=siderolabs/talos err")
	})
}
