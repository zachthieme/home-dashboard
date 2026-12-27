package probe

import (
	"net"
	"testing"
	"time"
)

func TestCheck(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	open := l.Addr().String()
	c, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closed := c.Addr().String()
	_ = c.Close()

	tests := []struct {
		name    string
		targets []string
		gateway string
		answers int
		gwOK    bool
	}{
		{"some answer", []string{open, closed}, closed, 1, false},
		{"internet down, gateway up", []string{closed}, open, 0, true},
		{"both down", []string{closed}, closed, 0, false},
		{"no gateway configured", []string{closed}, "", 0, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := Prober{Targets: tt.targets, Gateway: tt.gateway, Timeout: time.Second}
			r := p.Check(t.Context())
			if len(r.Latencies) != tt.answers || r.GatewayOK != tt.gwOK || r.Tries != len(tt.targets) {
				t.Errorf("got %+v", r)
			}
		})
	}
}
