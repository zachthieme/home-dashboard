// Package ntfy follows an ntfy topic: the notifications that went to phones,
// from Alertmanager and from UniFi's Alarm Manager.
package ntfy

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Event is one notification.
type Event struct {
	ID       string    `json:"id"`
	Time     time.Time `json:"time"`
	Title    string    `json:"title,omitempty"`
	Message  string    `json:"message"`
	Priority int       `json:"priority,omitempty"` // 1 to 5; 0 means the default, 3
	Tags     []string  `json:"tags,omitempty"`
}

const (
	maxLine = 1 << 20
	// silent is how long a stream may say nothing before it's taken as dead:
	// ntfy sends a keepalive every 45 seconds.
	silent  = 2 * time.Minute
	backoff = 5 * time.Second
	maxWait = 2 * time.Minute
)

// Client follows one topic.
type Client struct {
	topic string // https://ntfy.sh/<topic>
	http  *http.Client
}

// New returns a client for a topic URL such as https://ntfy.sh/mytopic.
func New(topicURL string) *Client {
	return &Client{
		topic: strings.TrimRight(topicURL, "/"),
		http:  &http.Client{Transport: &http.Transport{ResponseHeaderTimeout: 15 * time.Second}},
	}
}

// Subscribe streams the topic's messages to fn, starting after since (a
// message ID, or a duration such as 12h), until the stream ends or ctx does.
// connected is called once the stream is open.
func (c *Client) Subscribe(ctx context.Context, since string, connected func(), fn func(Event)) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.topic+"/json?since="+url.QueryEscape(since), http.NoBody)
	if err != nil {
		return fmt.Errorf("build request: %w", err)
	}
	res, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("connect: %w", redact(err))
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("answered %s", res.Status)
	}
	connected()
	watchdog := time.AfterFunc(silent, cancel)
	defer watchdog.Stop()
	sc := bufio.NewScanner(res.Body)
	sc.Buffer(make([]byte, 64<<10), maxLine)
	for sc.Scan() {
		watchdog.Reset(silent)
		var m struct {
			ID       string   `json:"id"`
			Time     int64    `json:"time"`
			Event    string   `json:"event"`
			Title    string   `json:"title"`
			Message  string   `json:"message"`
			Priority int      `json:"priority"`
			Tags     []string `json:"tags"`
		}
		if err := json.Unmarshal(sc.Bytes(), &m); err != nil || m.Event != "message" {
			continue // open and keepalive events, or a line it can't read
		}
		fn(Event{ID: m.ID, Time: time.Unix(m.Time, 0).UTC(), Title: m.Title, Message: m.Message, Priority: m.Priority, Tags: m.Tags})
	}
	if ctx.Err() != nil && res.Request.Context().Err() != nil {
		return fmt.Errorf("stream went quiet or stopped: %w", ctx.Err())
	}
	if err := sc.Err(); err != nil {
		return fmt.Errorf("read stream: %w", redact(err))
	}
	return fmt.Errorf("stream ended")
}

// Run follows the topic until ctx ends, reconnecting after failures and
// picking up after the last message it saw. The first connection asks for
// the last 'back' of messages. state is told whether the stream is open.
func (c *Client) Run(ctx context.Context, back time.Duration, state func(ok bool), fn func(Event)) {
	since, wait := back.String(), backoff
	for {
		err := c.Subscribe(ctx, since, func() {
			state(true)
			wait = backoff
		}, func(e Event) {
			since = e.ID
			fn(e)
		})
		if ctx.Err() != nil {
			return
		}
		state(false)
		slog.Warn("ntfy stream dropped; reconnecting", "err", err, "in", wait)
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = min(wait*2, maxWait)
	}
}

// redact drops the URL from an error: the topic name in it is the secret.
func redact(err error) error {
	if u, ok := err.(*url.Error); ok {
		return u.Err
	}
	return err
}
