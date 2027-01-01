// Package fleet puts together what the machines and apps of a cluster are
// doing, from Kubernetes and the metrics its monitoring collects.
package fleet

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"unicode"

	"github.com/zachthieme/home-dashboard/internal/history"
	"github.com/zachthieme/home-dashboard/internal/kube"
)

// App is something people use that runs in the cluster.
type App struct {
	Name, Note, Namespace, Prefix string
}

func (a App) has(namespace, pod string) bool {
	return namespace == a.Namespace && strings.HasPrefix(pod, a.Prefix)
}

// ParseApps reads one "Name=namespace/prefix | note" per line. The prefix
// limits it to pods whose names start with it; without one, the app is
// everything in the namespace. The note is optional.
func ParseApps(s string) ([]App, error) {
	var apps []App
	for line := range strings.Lines(s) {
		if line = strings.TrimSpace(line); line == "" {
			continue
		}
		def, note, _ := strings.Cut(line, " | ")
		name, where, _ := strings.Cut(def, "=")
		ns, prefix, _ := strings.Cut(strings.TrimSpace(where), "/")
		if name = strings.TrimSpace(name); name == "" || ns == "" {
			return nil, fmt.Errorf("app %q must look like Name=namespace or Name=namespace/pod-prefix", line)
		}
		apps = append(apps, App{name, strings.TrimSpace(note), ns, prefix})
	}
	return apps, nil
}

// Reading is what one machine's node-exporter reports. A field is nil, or the
// drive empty, when it doesn't.
type Reading struct {
	Temp  *float64 `json:"temp"` // °C
	Peak  *float64 `json:"peak"` // °C, the highest in the last day
	CPU   *float64 `json:"cpu"`  // %
	Mem   *float64 `json:"mem"`  // %
	Disk  *float64 `json:"disk"` // % of the drive that holds /var
	Drive string   `json:"drive,omitempty"`
	Boot  *float64 `json:"boot"` // Unix time

	memTotal, memUsed float64
}

// AppState is how an app is doing: "up", "partly" or "down".
type AppState struct {
	Name   string   `json:"name"`
	Note   string   `json:"note,omitempty"`
	Status string   `json:"status"`
	Mem    *float64 `json:"mem"` // bytes
}

// Share is one part of the memory in use.
type Share struct {
	Name  string  `json:"name"`
	Bytes float64 `json:"bytes"`
}

// Memory is the memory of the nodes that report it.
type Memory struct {
	Nodes  int     `json:"nodes"`
	Total  float64 `json:"total"`
	Used   float64 `json:"used"`
	Shares []Share `json:"shares"`
}

// Trouble is a workload that can't start or a job that failed.
type Trouble struct {
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
	Reason    string `json:"reason"`
}

// View is what the page shows about the cluster, besides kube.Health.
type View struct {
	Readings  map[string]Reading  `json:"readings"` // by machine, also ones outside the cluster
	Runs      map[string][]string `json:"runs"`     // by node: what would stop with it
	Apps      []AppState          `json:"apps"`
	Memory    *Memory             `json:"memory"`
	Trouble   []Trouble           `json:"trouble"`
	MetricsOK bool                `json:"metricsOk"`
}

// Metrics are the readings behind a View.
type Metrics struct {
	Machines map[string]Reading
	Pods     map[[2]string]float64 // bytes in use, by namespace and pod
	Failed   []Trouble             // jobs
}

// Querier runs a query on the metrics.
type Querier interface {
	Vector(ctx context.Context, query string) ([]history.Sample, error)
}

// named turns node-exporter's address into the machine's own name.
const named = ` * on(instance) group_left(nodename) max by(instance, nodename)(node_uname_info)`

const drives = `{mountpoint=~"/|/var", fstype!~"squashfs|overlay|tmpfs|ramfs"}`

var queries = map[string]string{
	"temp":  `max by(instance)(node_thermal_zone_temp)` + named,
	"peak":  `max by(instance)(max_over_time(node_thermal_zone_temp[1d]))` + named,
	"cpu":   `(100 - 100 * avg by(instance)(rate(node_cpu_seconds_total{mode="idle"}[5m])))` + named,
	"total": `max by(instance)(node_memory_MemTotal_bytes)` + named,
	"used":  `max by(instance)(node_memory_MemTotal_bytes - node_memory_MemAvailable_bytes)` + named,
	"disk":  `max by(instance, device)(100 - 100 * node_filesystem_avail_bytes` + drives + ` / node_filesystem_size_bytes` + drives + `)` + named,
	"boot":  `max by(instance)(node_boot_time_seconds)` + named,
	"pods":  `sum by(namespace, pod)(container_memory_working_set_bytes{container!=""})`,
	// A failed run stays until it's cleaned up, so only recent ones count.
	"failed": `max by(namespace, job_name)(kube_job_failed{condition="true"} == 1) and on(namespace, job_name) (time() - kube_job_created < 86400)`,
}

// Read runs the queries. If any fails there are no metrics at all, so that a
// missing number can't look like a machine or app that isn't there.
func Read(ctx context.Context, q Querier) (*Metrics, error) {
	var (
		mu   sync.Mutex
		wg   sync.WaitGroup
		errs []error
		got  = map[string][]history.Sample{}
	)
	for name, query := range queries {
		wg.Go(func() {
			v, err := q.Vector(ctx, query)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", name, err))
			}
			got[name] = v
		})
	}
	wg.Wait()
	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	m := &Metrics{Machines: map[string]Reading{}, Pods: map[[2]string]float64{}}
	each := func(name string, set func(r *Reading, v float64, labels map[string]string)) {
		for _, s := range got[name] {
			machine := s.Labels["nodename"]
			r := m.Machines[machine]
			set(&r, s.Value, s.Labels)
			m.Machines[machine] = r
		}
	}
	each("temp", func(r *Reading, v float64, _ map[string]string) { r.Temp = &v })
	each("peak", func(r *Reading, v float64, _ map[string]string) { r.Peak = &v })
	each("cpu", func(r *Reading, v float64, _ map[string]string) { v = max(v, 0); r.CPU = &v })
	each("boot", func(r *Reading, v float64, _ map[string]string) { r.Boot = &v })
	each("total", func(r *Reading, v float64, _ map[string]string) { r.memTotal = v })
	each("used", func(r *Reading, v float64, _ map[string]string) {
		r.memUsed = v
		if r.memTotal > 0 {
			p := 100 * v / r.memTotal
			r.Mem = &p
		}
	})
	each("disk", func(r *Reading, v float64, l map[string]string) {
		if r.Disk == nil || v > *r.Disk { // the fullest, if there are several
			r.Disk, r.Drive = &v, drive(l["device"])
		}
	})
	for _, s := range got["pods"] {
		m.Pods[[2]string{s.Labels["namespace"], s.Labels["pod"]}] = s.Value
	}
	for _, s := range got["failed"] {
		m.Failed = append(m.Failed, Trouble{s.Labels["namespace"], s.Labels["job_name"], "failed"})
	}
	return m, nil
}

func drive(device string) string {
	switch device = strings.TrimPrefix(device, "/dev/"); {
	case strings.HasPrefix(device, "mmcblk"):
		return "SD card"
	case strings.HasPrefix(device, "nvme"):
		return "NVMe drive"
	case strings.HasPrefix(device, "sd"):
		return "USB drive"
	}
	return ""
}

// Build puts a View together. m is nil when the metrics can't be read.
func Build(h kube.Health, m *Metrics, apps []App) View {
	v := View{Readings: map[string]Reading{}, Runs: runs(h, apps), Apps: []AppState{}, Trouble: []Trouble{}, MetricsOK: m != nil}
	if m != nil {
		v.Readings = m.Machines
		v.Memory = memory(h, m, apps)
	}
	for _, a := range apps {
		v.Apps = append(v.Apps, state(a, h, m))
	}
	for _, p := range h.All {
		if t := (Trouble{p.Namespace, p.Workload, p.Stuck}); p.Stuck != "" && !p.Leaving && !slices.Contains(v.Trouble, t) {
			v.Trouble = append(v.Trouble, t)
		}
	}
	if m != nil {
		v.Trouble = append(v.Trouble, m.Failed...)
	}
	slices.SortFunc(v.Trouble, func(a, b Trouble) int {
		return cmp.Or(cmp.Compare(a.Namespace, b.Namespace), cmp.Compare(a.Name, b.Name))
	})
	return v
}

// Settled reports whether every node and app is up. Right after a restart they
// aren't: this dashboard is an app too, and its pod isn't ready yet.
func (v View) Settled(h kube.Health) bool {
	return !slices.ContainsFunc(h.Nodes, func(n kube.Node) bool { return !n.Ready }) &&
		!slices.ContainsFunc(v.Apps, func(a AppState) bool { return a.Status != "up" })
}

// lasting reports whether a pod is meant to keep running wherever it can, unlike
// a job, a test pod started by hand, or one that belongs to its node.
func lasting(p kube.Pod) bool { return p.Kind == "ReplicaSet" || p.Kind == "StatefulSet" }

// state says how an app is doing. Pods that are leaving don't count: when a
// node dies, their replacements do.
func state(a App, h kube.Health, m *Metrics) AppState {
	s := AppState{Name: a.Name, Note: a.Note, Status: "down"}
	total, up, mem := 0, 0, 0.0
	for _, p := range h.All {
		if !a.has(p.Namespace, p.Name) || !lasting(p) || p.Leaving {
			continue
		}
		total++
		if p.Ready {
			up++
		}
		if m != nil {
			mem += m.Pods[[2]string{p.Namespace, p.Name}]
		}
	}
	switch {
	case up == 0:
	case up < total:
		s.Status = "partly"
	default:
		s.Status = "up"
	}
	if mem > 0 {
		s.Mem = &mem
	}
	return s
}

// runs lists what runs on each node: apps first, then other workloads. Ones
// that run on every node are left out.
func runs(h kube.Health, apps []App) map[string][]string {
	first, rest := map[string][]string{}, map[string][]string{}
	add := func(to map[string][]string, node, name string) {
		if !slices.Contains(to[node], name) {
			to[node] = append(to[node], name)
		}
	}
	for _, n := range h.Nodes {
		if n.ControlPlane {
			add(first, n.Name, "Kubernetes control plane")
		}
	}
	for _, p := range h.All {
		if p.Node == "" || !lasting(p) {
			continue
		}
		if i := slices.IndexFunc(apps, func(a App) bool { return a.has(p.Namespace, p.Name) }); i >= 0 {
			add(first, p.Node, apps[i].Name)
		} else {
			add(rest, p.Node, p.Workload)
		}
	}
	out := map[string][]string{}
	for _, n := range h.Nodes {
		slices.Sort(first[n.Name])
		slices.Sort(rest[n.Name])
		out[n.Name] = append(append([]string{}, first[n.Name]...), rest[n.Name]...)
	}
	return out
}

const biggest = 3 // namespaces with a share of their own

func memory(h kube.Health, m *Metrics, apps []App) *Memory {
	out := &Memory{Shares: []Share{}}
	for _, n := range h.Nodes {
		if r := m.Machines[n.Name]; r.memTotal > 0 {
			out.Nodes++
			out.Total += r.memTotal
			out.Used += r.memUsed
		}
	}
	if out.Nodes == 0 {
		return nil
	}
	by, pods := map[string]float64{}, 0.0
	for k, bytes := range m.Pods {
		by[k[0]] += bytes
		pods += bytes
	}
	names := slices.SortedFunc(maps.Keys(by), func(a, b string) int { return cmp.Or(cmp.Compare(by[b], by[a]), cmp.Compare(a, b)) })
	rest := 0.0
	for i, ns := range names {
		if i < biggest {
			out.Shares = append(out.Shares, Share{title(ns, apps), by[ns]})
		} else {
			rest += by[ns]
		}
	}
	// What no pod accounts for. The two are counted differently, so it's rough.
	out.Shares = append(out.Shares, Share{"Operating system", max(0, out.Used-pods)})
	slices.SortStableFunc(out.Shares, func(a, b Share) int { return cmp.Compare(b.Bytes, a.Bytes) })
	if rest > 0 {
		out.Shares = append(out.Shares, Share{"Everything else", rest})
	}
	return out
}

func title(namespace string, apps []App) string {
	for _, a := range apps {
		if a.Namespace == namespace && a.Prefix == "" {
			return a.Name
		}
	}
	if namespace == "kube-system" {
		return "Kubernetes and networking"
	}
	r := []rune(namespace)
	if len(r) > 0 {
		r[0] = unicode.ToUpper(r[0])
	}
	return string(r)
}
