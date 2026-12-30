package history

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/zachthieme/home-dashboard/internal/store"
)

var now = time.Unix(1_800_000_000, 0) // a whole minute

// server answers like VictoriaMetrics: every chart gets the value 5 at each
// step; home_internet_up follows ups (unix second -> 0 or 1).
func server(t *testing.T, ups map[int64]float64) (*Client, *[]string) {
	t.Helper()
	var asked []string
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		mu.Lock()
		asked = append(asked, q.Get("query"))
		mu.Unlock()
		type res struct {
			Metric map[string]string `json:"metric"`
			Values [][2]any          `json:"values,omitempty"`
			Value  []any             `json:"value,omitempty"`
		}
		var out []res
		switch {
		case r.URL.Path == "/api/v1/query":
			out = []res{{Value: []any{float64(now.Unix()), "99.5"}}}
		case strings.Contains(q.Get("query"), "home_internet_up"):
			var vals [][2]any
			for ts, v := range ups {
				vals = append(vals, [2]any{float64(ts), strconv.FormatFloat(v, 'f', -1, 64)})
			}
			out = []res{{Values: vals}}
		default:
			start, _ := strconv.ParseInt(q.Get("start"), 10, 64)
			end, _ := strconv.ParseInt(q.Get("end"), 10, 64)
			step, _ := strconv.ParseInt(strings.TrimSuffix(q.Get("step"), "s"), 10, 64)
			var vals [][2]any
			for ts := start; ts <= end; ts += step {
				vals = append(vals, [2]any{float64(ts), "5"})
			}
			out = []res{{Values: vals}}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "success", "data": map[string]any{"result": out}})
	}))
	t.Cleanup(srv.Close)
	return New(srv.URL), &asked
}

func TestHistory(t *testing.T) {
	ups := map[int64]float64{}
	for ts := now.Add(-time.Hour).Unix(); ts <= now.Unix(); ts += 60 {
		ups[ts] = 1
	}
	for ts := now.Add(-30 * time.Minute).Unix(); ts < now.Add(-20*time.Minute).Unix(); ts += 60 {
		ups[ts] = 0
	}
	c, asked := server(t, ups)
	h, err := c.History(t.Context(), now, time.Hour, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if len(h.Points) != 60 || h.Points[59].T != now.Unix() || h.Points[0].T != now.Add(-59*time.Minute).Unix() {
		t.Fatalf("points: %d, first %d, last %d", len(h.Points), h.Points[0].T, h.Points[len(h.Points)-1].T)
	}
	if p := h.Points[10]; p.Latency == nil || *p.Latency != 5 || p.Rx == nil || p.CPU == nil {
		t.Errorf("point: %+v", p)
	}
	if h.Uptime == nil || *h.Uptime != 99.5 || h.Loss == nil {
		t.Errorf("uptime %v, loss %v", h.Uptime, h.Loss)
	}
	if len(h.Outages) != 1 || !h.Outages[0].Start.Equal(now.Add(-30*time.Minute)) || !h.Outages[0].End.Equal(now.Add(-20*time.Minute)) {
		t.Errorf("outages: %+v", h.Outages)
	}
	if !strings.Contains(strings.Join(*asked, "\n"), "avg_over_time(home_probe_latency_last_seconds[60s])") {
		t.Errorf("queries: %q", *asked)
	}
}

func TestOutages(t *testing.T) {
	at := func(m int) time.Time { return now.Add(time.Duration(m) * time.Minute) }
	ups := func(pairs ...any) []up {
		var out []up
		for i := 0; i < len(pairs); i += 2 {
			out = append(out, up{at(pairs[i].(int)), pairs[i+1].(bool)})
		}
		return out
	}
	tests := []struct {
		name string
		in   []up
		want string
	}{
		{"none", ups(-3, true, -2, true), ""},
		{"ongoing", ups(-3, true, -2, false, -1, false), "-2–"},
		{"ended", ups(-5, true, -4, false, -3, true), "-4–-3"},
		{"stale down: ends where the values stop", ups(-30, false, -29, false), "-30–-28"},
		{"gap inside: two outages", ups(-40, false, -20, false, -19, true), "-20–-19 -40–-39"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var parts []string
			for _, o := range outages(tt.in, now) {
				end := ""
				if !o.End.IsZero() {
					end = fmt.Sprint(int(o.End.Sub(now).Round(time.Minute).Minutes()))
				}
				parts = append(parts, fmt.Sprintf("%d–%s", int(o.Start.Sub(now).Minutes()), end))
			}
			if got := strings.Join(parts, " "); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestState(t *testing.T) {
	ups := map[int64]float64{}
	for m := -10; m <= 0; m++ {
		v := 1.0
		if m < -4 {
			v = 0
		}
		ups[now.Add(time.Duration(m)*time.Minute).Unix()] = v
	}
	c, _ := server(t, ups)
	st, since, err := c.State(t.Context(), now)
	if err != nil || st != store.Up || !since.Equal(now.Add(-4*time.Minute)) {
		t.Errorf("got %s since %s, %v", st, since, err)
	}
	c, _ = server(t, map[int64]float64{now.Add(-time.Hour).Unix(): 1})
	if st, _, _ := c.State(t.Context(), now); st != store.Unknown {
		t.Errorf("an hour-old value must not count: %s", st)
	}
}

func TestError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"status":"error","error":"bad query"}`))
	}))
	t.Cleanup(srv.Close)
	if h, err := New(srv.URL).History(t.Context(), now, time.Hour, time.Minute); err == nil || !strings.Contains(err.Error(), "bad query") || len(h.Points) != 0 {
		t.Errorf("got %d points, %v", len(h.Points), err)
	}
}
