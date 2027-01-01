package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"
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
