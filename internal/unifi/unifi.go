// Package unifi reads gateway statistics from a UniFi OS console's Network app.
//
// These are the endpoints the UniFi web app itself uses. Ubiquiti's documented
// integration API has no WAN latency, speed test or traffic history.
package unifi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/zachthieme/home-dashboard/internal/store"
)

const maxResponse = 16 << 20

// Client talks to one site on one console.
type Client struct {
	base string
	key  string
	http *http.Client
}

// New returns a client. Consoles use a self-signed certificate, so it is only
// checked when fingerprint (the certificate's SHA-256, in hex) is given.
func New(baseURL, site, key, fingerprint string) (*Client, error) {
	u, err := url.Parse(baseURL)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return nil, fmt.Errorf("UniFi URL %q must look like https://10.0.0.1", baseURL)
	}
	want := strings.ToLower(strings.ReplaceAll(fingerprint, ":", ""))
	if raw, err := hex.DecodeString(want); want != "" && (err != nil || len(raw) != sha256.Size) {
		return nil, errors.New("UniFi certificate fingerprint must be a SHA-256 in hex")
	}
	conf := &tls.Config{InsecureSkipVerify: true} //nolint:gosec // self-signed; pinned below when configured
	if want != "" {
		conf.VerifyConnection = func(cs tls.ConnectionState) error {
			return checkPin(cs.PeerCertificates, want)
		}
	}
	return &Client{
		base: strings.TrimRight(baseURL, "/") + "/proxy/network/api/s/" + url.PathEscape(site),
		key:  key,
		http: &http.Client{
			Timeout:   15 * time.Second,
			Transport: &http.Transport{TLSClientConfig: conf},
			// Go forwards custom headers on redirects, which could leak the key.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}, nil
}

func checkPin(certs []*x509.Certificate, want string) error {
	if len(certs) == 0 {
		return errors.New("no certificate presented")
	}
	sum := sha256.Sum256(certs[0].Raw)
	if got := hex.EncodeToString(sum[:]); got != want {
		return fmt.Errorf("certificate fingerprint is %s, not the configured one", got)
	}
	return nil
}

// number accepts JSON numbers and numeric strings: UniFi uses both.
type number float64

func (n *number) UnmarshalJSON(b []byte) error {
	s := strings.Trim(string(b), `"`)
	if s == "" || s == "null" {
		return nil
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return fmt.Errorf("parse number: %w", err)
	}
	*n = number(f)
	return nil
}

func (c *Client) call(ctx context.Context, method, path string, body, out any) error {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("encode %s request: %w", path, err)
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, rd)
	if err != nil {
		return fmt.Errorf("build %s request: %w", path, err)
	}
	req.Header.Set("X-API-KEY", c.key)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("call %s: %w", path, err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("call %s: %s", path, res.Status)
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, maxResponse)).Decode(out); err != nil {
		return fmt.Errorf("decode %s: %w", path, err)
	}
	return nil
}

// SpeedTest is the console's last speed test, in megabits per second.
type SpeedTest struct {
	At   time.Time `json:"at"`
	Down float64   `json:"down"`
	Up   float64   `json:"up"`
	Ping float64   `json:"ping"`
}

// Health is the current state of the gateway.
type Health struct {
	Load      store.Load
	SpeedTest *SpeedTest
	Clients   int
}

type subsystem struct {
	Name  string  `json:"subsystem"`
	Rx    *number `json:"rx_bytes-r"`
	Tx    *number `json:"tx_bytes-r"`
	Stats *struct {
		CPU *number `json:"cpu"`
		Mem *number `json:"mem"`
	} `json:"gw_system-stats"`
	Users   number `json:"num_user"`
	XDown   number `json:"xput_down"`
	XUp     number `json:"xput_up"`
	XPing   number `json:"speedtest_ping"`
	LastRun number `json:"speedtest_lastrun"`
}

// Health reads the current gateway load.
func (c *Client) Health(ctx context.Context) (Health, error) {
	var res struct {
		Data []subsystem `json:"data"`
	}
	if err := c.call(ctx, http.MethodGet, "/stat/health", nil, &res); err != nil {
		return Health{}, err
	}
	var h Health
	found := false
	for _, s := range res.Data {
		switch s.Name {
		case "wan":
			if s.Rx != nil && s.Tx != nil {
				h.Load.Rx, h.Load.Tx = float64(*s.Rx)*8, float64(*s.Tx)*8
				found = true
			}
			if s.Stats != nil && s.Stats.CPU != nil && s.Stats.Mem != nil {
				h.Load.CPU, h.Load.Mem = float64(*s.Stats.CPU), float64(*s.Stats.Mem)
				h.Load.HasStats = true
			}
		case "www":
			if s.LastRun > 0 {
				h.SpeedTest = &SpeedTest{
					At: time.Unix(int64(s.LastRun), 0), Down: float64(s.XDown),
					Up: float64(s.XUp), Ping: float64(s.XPing),
				}
			}
		case "wlan", "lan":
			h.Clients += int(s.Users)
		}
	}
	if !found {
		return Health{}, errors.New("health response has no WAN traffic rates")
	}
	return h, nil
}

// Device is one UniFi device: gateway, switch or access point.
type Device struct {
	Name      string
	MAC       string
	Type      string // ugw/udm (gateway), usw (switch), uap (access point)
	Model     string
	Version   string
	Connected bool
	Uptime    time.Duration
}

// Devices lists the site's adopted devices.
func (c *Client) Devices(ctx context.Context) ([]Device, error) {
	var res struct {
		Data []struct {
			Name    string `json:"name"`
			MAC     string `json:"mac"`
			Type    string `json:"type"`
			Model   string `json:"model"`
			Version string `json:"version"`
			State   number `json:"state"` // 1 is connected
			Uptime  number `json:"uptime"`
			Adopted bool   `json:"adopted"`
		} `json:"data"`
	}
	if err := c.call(ctx, http.MethodGet, "/stat/device", nil, &res); err != nil {
		return nil, err
	}
	out := []Device{}
	for _, d := range res.Data {
		if !d.Adopted {
			continue
		}
		name := d.Name
		if name == "" {
			name = d.MAC
		}
		out = append(out, Device{
			Name: name, MAC: d.MAC, Type: d.Type, Model: d.Model, Version: d.Version,
			Connected: d.State == 1, Uptime: time.Duration(d.Uptime) * time.Second,
		})
	}
	return out, nil
}
