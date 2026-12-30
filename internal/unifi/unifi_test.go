package unifi

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func console(t *testing.T, health string) (*httptest.Server, string) {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /proxy/network/api/s/default/stat/health", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-API-KEY") != "secret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = fmt.Fprint(w, health)
	})
	mux.HandleFunc("GET /proxy/network/api/s/default/stat/device", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, `{"data":[
		 {"name":"AP-Kitchen","mac":"e0:63","type":"uap","model":"U7LR","version":"6.7.31","state":1,"uptime":"3600","adopted":true},
		 {"name":"","mac":"aa:bb","type":"usw","state":0,"adopted":true},
		 {"name":"Pending","mac":"cc:dd","type":"uap","state":1,"adopted":false}]}`)
	})
	s := httptest.NewTLSServer(mux)
	t.Cleanup(s.Close)
	sum := sha256.Sum256(s.Certificate().Raw)
	return s, hex.EncodeToString(sum[:])
}

const healthy = `{"data":[
 {"subsystem":"wan","rx_bytes-r":1000,"tx_bytes-r":"500","gw_system-stats":{"cpu":"12.5","mem":"60"}},
 {"subsystem":"www","xput_down":180.5,"xput_up":20,"speedtest_ping":31,"speedtest_lastrun":1700000000},
 {"subsystem":"wlan","num_user":40},{"subsystem":"lan","num_user":8}]}`

func TestHealth(t *testing.T) {
	s, pin := console(t, healthy)
	c, err := New(s.URL, "default", "secret", strings.ToUpper(pin))
	if err != nil {
		t.Fatal(err)
	}
	h, err := c.Health(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if h.Load.Rx != 8000 || h.Load.Tx != 4000 || h.Load.CPU != 12.5 || !h.Load.HasStats || h.Clients != 48 {
		t.Errorf("got %+v", h)
	}
	if h.SpeedTest == nil || h.SpeedTest.Down != 180.5 {
		t.Errorf("speed test: %+v", h.SpeedTest)
	}
}

func TestHealthErrors(t *testing.T) {
	s, pin := console(t, `{"data":[{"subsystem":"wan"}]}`)
	for _, tt := range []struct{ name, key, pin, want string }{
		{"wrong key", "nope", pin, "401"},
		{"wrong certificate", "secret", strings.Repeat("00", 32), "fingerprint"},
		{"no rates", "secret", pin, "no WAN traffic"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c, err := New(s.URL, "default", tt.key, tt.pin)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := c.Health(t.Context()); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("got %v, want %q", err, tt.want)
			}
		})
	}
}

func TestDevices(t *testing.T) {
	s, pin := console(t, healthy)
	c, err := New(s.URL, "default", "secret", pin)
	if err != nil {
		t.Fatal(err)
	}
	got, err := c.Devices(t.Context())
	if err != nil || len(got) != 2 {
		t.Fatalf("got %+v, %v", got, err)
	}
	if d := got[0]; d.Name != "AP-Kitchen" || !d.Connected || d.Uptime != time.Hour || d.Version != "6.7.31" {
		t.Errorf("got %+v", d)
	}
	if d := got[1]; d.Name != "aa:bb" || d.Connected {
		t.Errorf("unnamed, disconnected device: %+v", d)
	}
}

func TestNewRejects(t *testing.T) {
	for _, tt := range []struct{ url, pin string }{{"http://10.0.0.1", ""}, {"10.0.0.1", ""}, {"https://10.0.0.1", "abc"}} {
		if _, err := New(tt.url, "default", "k", tt.pin); err == nil {
			t.Errorf("accepted %+v", tt)
		}
	}
}
