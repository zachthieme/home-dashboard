// Package alerts reads what is firing from a Prometheus-style Alertmanager.
package alerts

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"
)

const maxResponse = 8 << 20

// Alert is one firing alert.
type Alert struct {
	Name     string    `json:"name"`
	Severity string    `json:"severity"` // critical, warning or info, as the rule says
	Summary  string    `json:"summary"`
	Where    string    `json:"where,omitempty"` // namespace/pod, node or job, whichever the alert has
	Since    time.Time `json:"since"`
}

// Client talks to one Alertmanager.
type Client struct {
	base string
	http *http.Client
}

// New returns a client for an Alertmanager address such as http://alertmanager:9093.
func New(base string) *Client {
	return &Client{base: strings.TrimRight(base, "/"), http: &http.Client{Timeout: 10 * time.Second}}
}

// quiet are alerts that fire on purpose: Watchdog proves the path works, and
// InfoInhibitor only mutes info alerts. Severity "none" marks both.
func quiet(name, severity string) bool {
	return severity == "none" || name == "Watchdog" || name == "InfoInhibitor"
}

var rank = map[string]int{"critical": 0, "warning": 1, "info": 2}

// Firing lists active alerts that aren't silenced or inhibited, worst and
// oldest first.
func (c *Client) Firing(ctx context.Context) ([]Alert, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+"/api/v2/alerts?active=true&silenced=false&inhibited=false", http.NoBody)
	if err != nil {
		return nil, fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	res, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("call Alertmanager: %w", err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("answered %s", res.Status)
	}
	var found []struct {
		Labels      map[string]string `json:"labels"`
		Annotations map[string]string `json:"annotations"`
		StartsAt    time.Time         `json:"startsAt"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, maxResponse)).Decode(&found); err != nil {
		return nil, fmt.Errorf("decode answer: %w", err)
	}
	out := []Alert{}
	for _, f := range found {
		name, sev := f.Labels["alertname"], f.Labels["severity"]
		if quiet(name, sev) {
			continue
		}
		out = append(out, Alert{
			Name: name, Severity: cmp.Or(sev, "warning"), Since: f.StartsAt,
			Summary: cmp.Or(f.Annotations["summary"], f.Annotations["description"], f.Annotations["message"]),
			Where:   where(f.Labels),
		})
	}
	slices.SortStableFunc(out, func(a, b Alert) int {
		ra, oka := rank[a.Severity]
		rb, okb := rank[b.Severity]
		if !oka {
			ra = 1
		}
		if !okb {
			rb = 1
		}
		return cmp.Or(cmp.Compare(ra, rb), a.Since.Compare(b.Since), strings.Compare(a.Name, b.Name), strings.Compare(a.Where, b.Where))
	})
	return out, nil
}

// where says what an alert is about, from the labels rules usually carry.
func where(l map[string]string) string {
	switch {
	case l["pod"] != "" && l["namespace"] != "":
		return l["namespace"] + "/" + l["pod"]
	case l["node"] != "":
		return l["node"]
	case l["namespace"] != "" && cmp.Or(l["deployment"], l["statefulset"], l["daemonset"], l["job_name"], l["persistentvolumeclaim"]) != "":
		return l["namespace"] + "/" + cmp.Or(l["deployment"], l["statefulset"], l["daemonset"], l["job_name"], l["persistentvolumeclaim"])
	case l["instance"] != "":
		return l["instance"]
	case l["namespace"] != "":
		return l["namespace"]
	default:
		return l["job"]
	}
}
