package web

import (
	"bufio"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"

	"github.com/zachthieme/home-dashboard/internal/store"
)

// metrics serves what the dashboard measures in the Prometheus text format,
// for VictoriaMetrics to collect. It's where the charts' history comes from.
func (s *Server) metrics(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	gw, devices, devOK := s.gw, s.devices, s.devOK
	s.mu.Unlock()
	st, c := s.store.Status(), s.store.Counters()

	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	b := bufio.NewWriter(w)
	m := func(name, typ, help string) {
		_, _ = fmt.Fprintf(b, "# HELP %s %s\n# TYPE %s %s\n", name, help, name, typ)
	}
	v := func(name string, val float64, labels ...string) {
		_, _ = fmt.Fprintf(b, "%s%s %g\n", name, labelSet(labels), val)
	}

	m("home_probe_rounds_total", "counter", "Rounds of internet checks, by result: up, down (gateway reachable, internet not) or local (gateway not reachable either).")
	v("home_probe_rounds_total", float64(c.RoundsUp), "result", "up")
	v("home_probe_rounds_total", float64(c.RoundsDown), "result", "down")
	v("home_probe_rounds_total", float64(c.RoundsLocal), "result", "local")
	m("home_probe_checks_total", "counter", "Checks of public servers, in rounds that weren't local faults.")
	v("home_probe_checks_total", float64(c.Checks))
	m("home_probe_check_failures_total", "counter", "Checks that got no answer, in rounds that weren't local faults.")
	v("home_probe_check_failures_total", float64(c.Failures))
	m("home_probe_latency_seconds", "summary", "Round-trip time of the checks that were answered.")
	v("home_probe_latency_seconds_sum", c.LatencySum)
	v("home_probe_latency_seconds_count", float64(c.LatencyCount))
	if c.LastLatency != nil {
		m("home_probe_latency_last_seconds", "gauge", "Average answer time in the last round; absent when nothing answered.")
		v("home_probe_latency_last_seconds", *c.LastLatency)
		m("home_probe_latency_max_seconds", "gauge", "Slowest answer in the last round; absent when nothing answered.")
		v("home_probe_latency_max_seconds", *c.LastMax)
	}
	if c.LastLoss != nil {
		m("home_probe_loss_ratio", "gauge", "Share of checks that got no answer in the last round (0 to 1).")
		v("home_probe_loss_ratio", *c.LastLoss)
	}
	if st.State != store.Unknown {
		m("home_internet_up", "gauge", "1 when the internet is up, 0 during an outage; absent while it can't be told.")
		v("home_internet_up", boolf(st.State == store.Up))
	}

	if gw.Configured {
		m("unifi_up", "gauge", "1 when the last UniFi console reading worked.")
		v("unifi_up", boolf(gw.OK))
	}
	if gw.OK {
		m("unifi_wan_rx_bits_per_second", "gauge", "WAN download rate.")
		v("unifi_wan_rx_bits_per_second", gw.Rx)
		m("unifi_wan_tx_bits_per_second", "gauge", "WAN upload rate.")
		v("unifi_wan_tx_bits_per_second", gw.Tx)
		if gw.CPU != nil && gw.Mem != nil {
			m("unifi_gateway_cpu_percent", "gauge", "Gateway CPU use.")
			v("unifi_gateway_cpu_percent", *gw.CPU)
			m("unifi_gateway_memory_percent", "gauge", "Gateway memory use.")
			v("unifi_gateway_memory_percent", *gw.Mem)
		}
		m("unifi_clients", "gauge", "Clients on the LAN and Wi-Fi.")
		v("unifi_clients", float64(gw.Clients))
		if t := gw.SpeedTest; t != nil {
			m("unifi_speedtest_download_megabits", "gauge", "Last speed test's download.")
			v("unifi_speedtest_download_megabits", t.Down)
			m("unifi_speedtest_upload_megabits", "gauge", "Last speed test's upload.")
			v("unifi_speedtest_upload_megabits", t.Up)
			m("unifi_speedtest_timestamp_seconds", "gauge", "When the last speed test ran.")
			v("unifi_speedtest_timestamp_seconds", float64(t.At.Unix()))
		}
	}
	if devOK {
		m("unifi_device_connected", "gauge", "1 when a UniFi device is connected to the console.")
		for _, d := range devices {
			v("unifi_device_connected", boolf(d.Connected), "name", d.Name, "type", d.Type, "model", d.Model)
		}
		m("unifi_device_uptime_seconds", "gauge", "How long a connected UniFi device has been up.")
		for _, d := range devices {
			if d.Connected {
				v("unifi_device_uptime_seconds", d.Uptime.Seconds(), "name", d.Name)
			}
		}
		m("unifi_device_info", "gauge", "A UniFi device's firmware, always 1.")
		for _, d := range devices {
			v("unifi_device_info", 1, "name", d.Name, "type", d.Type, "model", d.Model, "version", d.Version, "mac", d.MAC)
		}
	}
	if err := b.Flush(); err != nil {
		slog.Debug("send metrics", "err", err)
	}
}

func boolf(b bool) float64 {
	if b {
		return 1
	}
	return 0
}

var escape = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`)

// labelSet formats name/value pairs as {a="1",b="2"}.
func labelSet(kv []string) string {
	if len(kv) == 0 {
		return ""
	}
	var sb strings.Builder
	sb.WriteByte('{')
	for i := 0; i+1 < len(kv); i += 2 {
		if i > 0 {
			sb.WriteByte(',')
		}
		_, _ = io.WriteString(&sb, kv[i]+`="`+escape.Replace(kv[i+1])+`"`)
	}
	sb.WriteByte('}')
	return sb.String()
}
