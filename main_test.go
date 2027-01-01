package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/zachthieme/home-dashboard/internal/store"
	"github.com/zachthieme/home-dashboard/internal/unifi"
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
	trim string // cut from the front of each path it notes

	mu      sync.Mutex
	answers map[string]sourceAnswer
	asked   []string
	// held gets a path when a request for it arrives that is held open until
	// it's cut short. It's made outside the bubble, as the server is.
	held chan string

	// Used only by the test's own goroutine, in the bubble.
	seen   int
	visits []sourceVisit
}

type sourceAnswer struct {
	status int
	body   string
	hold   bool // hold the request open until it's cut short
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
	f := &fakeSource{trim: trim, answers: map[string]sourceAnswer{}, held: make(chan string, 16)}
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
	a, found := f.answers[path]
	f.mu.Unlock()
	switch {
	case !found:
		http.Error(w, "no answer set for "+path, http.StatusNotFound)
	case a.hold:
		f.held <- path
		<-r.Context().Done()
	default:
		w.WriteHeader(a.status)
		_, _ = io.WriteString(w, a.body)
	}
}

// set answers path so from now on.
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
// each fake source is asked for something. Reads in these tests take no time
// on it, so they land on whole seconds.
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
		if name, found := strings.CutPrefix(line, `unifi_device_connected{name="`); found {
			got = append(got, name[:strings.Index(name, `"`)])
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
			c := startSourceClock(f)

			f.set(unifiHealthPath, held)
			c.sleepUntil(5 * time.Minute) // exactly when the next read is due
			<-f.held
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
			c := startSourceClock(f)

			f.set(unifiHealthPath, unifiHealth(200))
			f.set(unifiDevicesPath, held)
			c.sleepUntil(5 * time.Minute)
			<-f.held
			stop()
			// Health was stored before devices were asked for.
			checkGateway(t, srv, true, 1600, 5*time.Minute, c.start)
			checkDevices(t, srv, "first")
			checkLogs(t, logs)
		})
	})
}
