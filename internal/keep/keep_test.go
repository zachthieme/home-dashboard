package keep

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/zachthieme/home-dashboard/internal/store"
)

type memory struct {
	mu    sync.Mutex
	data  []byte
	fails int // loads that fail before one works
	saves int
}

func (m *memory) Load(context.Context) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fails > 0 {
		m.fails--
		return nil, errors.New("unreachable")
	}
	return m.data, nil
}

func (m *memory) Save(ctx context.Context, data []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	m.data, m.saves = data, m.saves+1
	return nil
}

func snapshot(t *testing.T, rounds int) []byte {
	t.Helper()
	s := store.New()
	for i := range rounds {
		s.AddRound(store.Round{At: time.Now().Add(-time.Duration(i+5) * time.Minute), Latencies: []time.Duration{time.Millisecond}, Tries: 1})
	}
	data, err := s.Encode(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func minutes(t *testing.T, data []byte) int {
	t.Helper()
	n, err := store.New().Decode(data, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// run starts a keeper on a store that already has one live minute, and stops it
// after d.
func run(t *testing.T, d time.Duration, copies ...Copy) {
	t.Helper()
	s := store.New()
	s.AddRound(store.Round{At: time.Now(), Latencies: []time.Duration{time.Millisecond}, Tries: 1})
	ctx, cancel := context.WithTimeout(t.Context(), d)
	defer cancel()
	(&Keeper{Store: s, Copies: copies, Every: time.Hour, Retry: time.Millisecond}).Run(ctx)
}

func TestKeepsAndExtendsHistory(t *testing.T) {
	m := &memory{data: snapshot(t, 20), fails: 3}
	run(t, 100*time.Millisecond, m)
	if n := minutes(t, m.data); n != 21 || m.saves != 2 {
		t.Errorf("%d minutes after %d saves, want 21 after 2 (start and stop)", n, m.saves)
	}
}

func TestNeverSavesWithoutLoading(t *testing.T) {
	for name, m := range map[string]*memory{
		"unreachable": {data: snapshot(t, 20), fails: 1 << 30},
		"damaged":     {data: []byte("{not json")},
	} {
		before, file := string(m.data), File(filepath.Join(t.TempDir(), "history.json"))
		run(t, 50*time.Millisecond, m, file)
		if m.saves != 0 || string(m.data) != before {
			t.Errorf("%s: overwrote a copy it couldn't load", name)
		}
	}
}

func TestMovesFromFileToEmptyCopy(t *testing.T) {
	m, file := &memory{}, File(filepath.Join(t.TempDir(), "data", "history.json"))
	if err := file.Save(t.Context(), snapshot(t, 20)); err != nil {
		t.Fatal(err)
	}
	run(t, 50*time.Millisecond, m, file)
	if n := minutes(t, m.data); n != 21 {
		t.Errorf("%d minutes in the new copy, want 21", n)
	}
}
