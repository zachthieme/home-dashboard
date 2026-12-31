// Package history reads the charts' data back from VictoriaMetrics (or any
// server with the Prometheus query API), which keeps the metrics this
// dashboard publishes.
package history

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/zachthieme/home-dashboard/internal/store"
)

const maxResponse = 16 << 20

// sample is how often the up/down series has a value: the dashboard checks the
// internet once a minute, and it's collected as often.
const sample = time.Minute

// gap is how long the up/down series can go without values before an outage
// in it is taken to have ended (the dashboard wasn't running to see the rest).
const gap = 5 * time.Minute

// Client queries one server.
type Client struct {
	base string
	http *http.Client
}

// New returns a client for an address such as http://vmsingle:8428.
func New(base string) *Client {
	return &Client{base: strings.TrimRight(base, "/"), http: &http.Client{Timeout: 20 * time.Second}}
}

type series struct {
	Metric map[string]string `json:"metric"`
	Values [][2]any          `json:"values"` // matrix
	Value  [2]any            `json:"value"`  // vector
}

func (c *Client) get(ctx context.Context, path string, q url.Values) ([]series, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+path+"?"+q.Encode(), nil)
	if err != nil {
		return nil, fmt.Errorf("build query: %w", err)
	}
	res, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("query metrics: %w", err)
	}
	defer func() { _ = res.Body.Close() }()
	var out struct {
		Status string `json:"status"`
		Error  string `json:"error"`
		Data   struct {
			Result []series `json:"result"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, maxResponse)).Decode(&out); err != nil {
		return nil, fmt.Errorf("decode metrics (%s): %w", res.Status, err)
	}
	if out.Status != "success" {
		return nil, fmt.Errorf("query metrics: %s %s", res.Status, out.Error)
	}
	return out.Data.Result, nil
}

func value(p [2]any) (time.Time, float64, bool) {
	ts, ok1 := p[0].(float64)
	s, ok2 := p[1].(string)
	if !ok1 || !ok2 {
		return time.Time{}, 0, false
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return time.Time{}, 0, false
	}
	return time.Unix(int64(ts), 0), v, true
}

// Range returns one series' values by time over [start, end].
func (c *Client) Range(ctx context.Context, query string, start, end time.Time, step time.Duration) (map[int64]float64, error) {
	res, err := c.get(ctx, "/api/v1/query_range", url.Values{
		"query": {query}, "start": {strconv.FormatInt(start.Unix(), 10)},
		"end": {strconv.FormatInt(end.Unix(), 10)}, "step": {strconv.Itoa(int(step.Seconds())) + "s"},
	})
	if err != nil {
		return nil, err
	}
	out := map[int64]float64{}
	if len(res) > 0 { // queries here aggregate to one series
		for _, p := range res[0].Values {
			if t, v, ok := value(p); ok {
				out[t.Unix()] = v
			}
		}
	}
	return out, nil
}

// Instant returns one value now, if there is one.
func (c *Client) Instant(ctx context.Context, query string, at time.Time) (*float64, error) {
	res, err := c.get(ctx, "/api/v1/query", url.Values{"query": {query}, "time": {strconv.FormatInt(at.Unix(), 10)}})
	if err != nil || len(res) == 0 {
		return nil, err
	}
	if _, v, ok := value(res[0].Value); ok {
		return &v, nil
	}
	return nil, nil
}

// Sample is one series' value now, with its labels.
type Sample struct {
	Labels map[string]string
	Value  float64
}

// Vector returns every series a query finds now.
func (c *Client) Vector(ctx context.Context, query string) ([]Sample, error) {
	res, err := c.get(ctx, "/api/v1/query", url.Values{"query": {query}})
	if err != nil {
		return nil, err
	}
	out := make([]Sample, 0, len(res))
	for _, r := range res {
		if _, v, ok := value(r.Value); ok {
			out = append(out, Sample{r.Metric, v})
		}
	}
	return out, nil
}

func dur(d time.Duration) string { return strconv.Itoa(int(d.Seconds())) + "s" }

// The charts' queries, over each round's own result. %s is the step.
var charts = map[string]string{
	"latency":    `1000 * avg(avg_over_time(home_probe_latency_last_seconds[%s]))`,
	"latencyMax": `1000 * max(max_over_time(home_probe_latency_max_seconds[%s]))`,
	"loss":       `100 * avg(avg_over_time(home_probe_loss_ratio[%s]))`,
	"rx":         `avg(avg_over_time(unifi_wan_rx_bits_per_second[%s]))`,
	"tx":         `avg(avg_over_time(unifi_wan_tx_bits_per_second[%s]))`,
	"cpu":        `avg(avg_over_time(unifi_gateway_cpu_percent[%s]))`,
	"mem":        `avg(avg_over_time(unifi_gateway_memory_percent[%s]))`,
}

func chart(name string, step time.Duration) string {
	q := charts[name]
	return strings.ReplaceAll(q, "%s", dur(step))
}

// History returns the last span in steps. Each point's time is the start of
// its step, as the page expects; the newest step is still filling.
func (c *Client) History(ctx context.Context, now time.Time, span, step time.Duration) (store.History, error) {
	h := store.Empty()
	sec := int64(step.Seconds())
	last := now.Unix() / sec * sec
	first := last - int64(span.Seconds()) + sec

	var (
		mu   sync.Mutex
		errs []error
		vals = map[string]map[int64]float64{}
		wg   sync.WaitGroup
	)
	fail := func(err error) {
		mu.Lock()
		errs = append(errs, err)
		mu.Unlock()
	}
	for name := range charts {
		wg.Go(func() {
			// A value at t covers the step before t, so ask for the ends of the steps.
			v, err := c.Range(ctx, chart(name, step), time.Unix(first+sec, 0), time.Unix(last+sec, 0), step)
			if err != nil {
				fail(err)
				return
			}
			mu.Lock()
			vals[name] = v
			mu.Unlock()
		})
	}
	wg.Go(func() {
		rounds := `sum(increase(home_probe_rounds_total{result="up"}[%[1]s])) / sum(increase(home_probe_rounds_total{result=~"up|down"}[%[1]s]))`
		v, err := c.Instant(ctx, "100 * "+fmt.Sprintf(rounds, dur(span)), now)
		if err != nil {
			fail(err)
		}
		mu.Lock()
		h.Uptime = v
		mu.Unlock()
	})
	wg.Go(func() {
		v, err := c.Instant(ctx, fmt.Sprintf(`100 * sum(increase(home_probe_check_failures_total[%[1]s])) / sum(increase(home_probe_checks_total[%[1]s]))`, dur(span)), now)
		if err != nil {
			fail(err)
		}
		mu.Lock()
		h.Loss = v
		mu.Unlock()
	})
	wg.Go(func() {
		ups, err := c.ups(ctx, now.Add(-span), now)
		if err != nil {
			fail(err)
			return
		}
		mu.Lock()
		h.Outages = outages(ups, now)
		mu.Unlock()
	})
	wg.Wait()
	if len(errs) > 0 {
		return store.Empty(), errors.Join(errs...)
	}

	pick := func(name string, t int64) *float64 {
		if v, ok := vals[name][t+sec]; ok {
			return &v
		}
		return nil
	}
	for t := first; t <= last; t += sec {
		h.Points = append(h.Points, store.Point{
			T: t, Latency: pick("latency", t), LatencyMax: pick("latencyMax", t), Loss: pick("loss", t),
			Rx: pick("rx", t), Tx: pick("tx", t), CPU: pick("cpu", t), Mem: pick("mem", t),
		})
	}
	return h, nil
}

type up struct {
	at time.Time
	up bool
}

// ups returns the up/down series in time order: one value per scrape.
func (c *Client) ups(ctx context.Context, from, to time.Time) ([]up, error) {
	v, err := c.Range(ctx, `max(home_internet_up)`, from, to, sample)
	if err != nil {
		return nil, err
	}
	out := make([]up, 0, len(v))
	for t, x := range v {
		out = append(out, up{time.Unix(t, 0), x > 0})
	}
	slices.SortFunc(out, func(a, b up) int { return a.at.Compare(b.at) })
	return out, nil
}

// outages finds the down stretches, newest first. A stretch still down at the
// last value, and that value recent, is still going on.
func outages(ups []up, now time.Time) []store.Outage {
	out := []store.Outage{}
	var cur *store.Outage
	var lastDown time.Time
	for _, u := range ups {
		if cur != nil && u.at.Sub(lastDown) > gap { // no values for a while: end it where they stopped
			cur.End = lastDown.Add(sample)
			out = append(out, *cur)
			cur = nil
		}
		switch {
		case !u.up && cur == nil:
			cur = &store.Outage{Start: u.at}
			lastDown = u.at
		case !u.up:
			lastDown = u.at
		case cur != nil:
			cur.End = u.at
			out = append(out, *cur)
			cur = nil
		}
	}
	if cur != nil {
		if now.Sub(lastDown) > gap {
			cur.End = lastDown.Add(sample)
		}
		out = append(out, *cur)
	}
	slices.Reverse(out)
	return out
}

// State returns the last recorded state and when it began, from the past week.
// It is Unknown when nothing was recorded in the last few minutes.
func (c *Client) State(ctx context.Context, now time.Time) (store.State, time.Time, error) {
	ups, err := c.ups(ctx, now.Add(-7*24*time.Hour), now)
	if err != nil || len(ups) == 0 || now.Sub(ups[len(ups)-1].at) > gap {
		return store.Unknown, time.Time{}, err
	}
	i := len(ups) - 1
	for i > 0 && ups[i-1].up == ups[i].up && ups[i].at.Sub(ups[i-1].at) <= gap {
		i--
	}
	st := store.Down
	if ups[i].up {
		st = store.Up
	}
	return st, ups[i].at, nil
}
