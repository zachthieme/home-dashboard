// Package netbox reads from NetBox which device sits in which bay of a tray, and
// the Raspberry Pis with their network addresses.
package netbox

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

const maxResponse = 4 << 20

// ErrRefused means NetBox answered, but wants a (different) token.
var ErrRefused = errors.New("NetBox refused")

// Slot is one bay of the tray. Device is empty when nothing is in it.
type Slot struct {
	Number int    `json:"number"`
	Device string `json:"device"`
}

// Client reads from one NetBox.
type Client struct {
	base, host, token string
	http              *http.Client
}

// New returns a client for an address such as https://netbox.example. host, if
// set, is the name to ask for: NetBox rejects ones it doesn't know, such as its
// address inside a cluster.
func New(base, host, token string) *Client {
	return &Client{base: strings.TrimRight(base, "/"), host: host, token: token, http: &http.Client{Timeout: 15 * time.Second}}
}

// get decodes the answer to one request.
func (c *Client) get(ctx context.Context, path string, q url.Values, into any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+path+"?"+q.Encode(), http.NoBody)
	if err != nil {
		return fmt.Errorf("build request: %w", err)
	}
	req.Host = c.host // empty: the address's own
	req.Header.Set("Accept", "application/json")
	if c.token != "" {
		scheme := "Token " // NetBox's older kind of token
		if strings.HasPrefix(c.token, "nbt_") {
			scheme = "Bearer "
		}
		req.Header.Set("Authorization", scheme+c.token)
	}
	res, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("call NetBox: %w", err)
	}
	defer func() { _ = res.Body.Close() }()
	switch res.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized, http.StatusForbidden:
		return fmt.Errorf("%w: %s", ErrRefused, res.Status)
	default:
		return fmt.Errorf("NetBox answered %s", res.Status)
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, maxResponse)).Decode(into); err != nil {
		return fmt.Errorf("decode NetBox's answer: %w", err)
	}
	return nil
}

// Board is a Raspberry Pi and the address of its network port.
type Board struct {
	Name  string `json:"name"`
	Model string `json:"model"`
	MAC   string `json:"mac"`
}

// Boards lists every Raspberry Pi whose eth0 has a MAC address, by name.
func (c *Client) Boards(ctx context.Context) ([]Board, error) {
	var devices struct {
		Results []struct {
			ID   int    `json:"id"`
			Name string `json:"name"`
			Type struct {
				Model string `json:"model"`
			} `json:"device_type"`
		} `json:"results"`
	}
	if err := c.get(ctx, "/api/dcim/devices/", url.Values{"limit": {"1000"}}, &devices); err != nil {
		return nil, err
	}
	var ports struct {
		Results []struct {
			Device struct {
				ID int `json:"id"`
			} `json:"device"`
			MAC *struct {
				Address string `json:"mac_address"`
			} `json:"primary_mac_address"`
		} `json:"results"`
	}
	if err := c.get(ctx, "/api/dcim/interfaces/", url.Values{"name": {"eth0"}, "limit": {"1000"}}, &ports); err != nil {
		return nil, err
	}
	mac := map[int]string{}
	for _, p := range ports.Results {
		if p.MAC != nil {
			mac[p.Device.ID] = strings.ToLower(p.MAC.Address)
		}
	}
	boards := []Board{}
	for _, d := range devices.Results {
		if strings.HasPrefix(d.Type.Model, "Raspberry Pi") && d.Name != "" && mac[d.ID] != "" {
			boards = append(boards, Board{Name: d.Name, Model: d.Type.Model, MAC: mac[d.ID]})
		}
	}
	slices.SortFunc(boards, func(a, b Board) int { return cmp.Compare(a.Name, b.Name) })
	return boards, nil
}

// Slots lists a device's bays in order. A bay's number is the one its name
// ends with, as in "Slot 7".
func (c *Client) Slots(ctx context.Context, tray string) ([]Slot, error) {
	var found struct {
		Results []struct {
			Name      string `json:"name"`
			Installed *struct {
				Name string `json:"name"`
			} `json:"installed_device"`
		} `json:"results"`
	}
	if err := c.get(ctx, "/api/dcim/device-bays/", url.Values{"device": {tray}, "limit": {"200"}}, &found); err != nil {
		return nil, err
	}
	slots := []Slot{}
	for _, b := range found.Results {
		n, err := strconv.Atoi(b.Name[strings.LastIndex(b.Name, " ")+1:])
		if err != nil {
			return nil, fmt.Errorf("bay %q of %q doesn't end with a number", b.Name, tray)
		}
		s := Slot{Number: n}
		if b.Installed != nil {
			s.Device = b.Installed.Name
		}
		slots = append(slots, s)
	}
	if len(slots) == 0 { // a wrong name, or a token that can't see bays
		return nil, fmt.Errorf("NetBox shows no bays for %q", tray)
	}
	slices.SortFunc(slots, func(a, b Slot) int { return cmp.Compare(a.Number, b.Number) })
	return slots, nil
}
