package fleet

import (
	"context"
	"errors"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/zachthieme/home-dashboard/internal/history"
	"github.com/zachthieme/home-dashboard/internal/kube"
)

const setting = "NetBox=netbox\n\n Grafana = monitoring/vm-grafana | graphs \nHubble=kube-system/hubble-\n"

func testApps(t *testing.T) []App {
	t.Helper()
	apps, err := ParseApps(setting)
	if err != nil {
		t.Fatal(err)
	}
	return apps
}

func TestParseApps(t *testing.T) {
	want := []App{{Name: "NetBox", Namespace: "netbox"}, {"Grafana", "graphs", "monitoring", "vm-grafana"}, {Name: "Hubble", Namespace: "kube-system", Prefix: "hubble-"}}
	if got := testApps(t); !slices.Equal(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
	for _, bad := range []string{"NetBox", "=netbox", "NetBox=", "NetBox=/x"} {
		if _, err := ParseApps(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

// answers replies to each query with the samples under its name.
type answers map[string][]history.Sample

func (a answers) Vector(_ context.Context, query string) ([]history.Sample, error) {
	for name, q := range queries {
		if q == query {
			if a[name] == nil {
				return nil, errors.New("gone")
			}
			return a[name], nil
		}
	}
	return nil, errors.New("unknown query")
}

func on(node string, v float64, more ...string) history.Sample {
	l := map[string]string{"nodename": node}
	for i := 0; i < len(more); i += 2 {
		l[more[i]] = more[i+1]
	}
	return history.Sample{Labels: l, Value: v}
}

func pod(ns, name string, v float64) history.Sample {
	return history.Sample{Labels: map[string]string{"namespace": ns, "pod": name}, Value: v}
}

func full() answers {
	return answers{
		"temp": {on("a", 71), on("omni", 51)}, "peak": {on("a", 82)}, "cpu": {on("a", 12)}, "boot": {on("a", 1000)},
		"total": {on("a", 1000), on("omni", 9000)}, "used": {on("a", 700), on("omni", 900)},
		"disk":   {on("a", 5, "device", "/dev/sda6"), on("a", 40, "device", "/dev/mmcblk0p1"), on("omni", 9, "device", "/dev/nvme0n1p2")},
		"pods":   {pod("netbox", "netbox-1", 100), pod("netbox", "pg-0", 50), pod("kube-system", "hubble-ui-1", 200), pod("monitoring", "vm-grafana-1", 30), pod("demo", "x", 2), pod("other", "y", 1)},
		"failed": {{Labels: map[string]string{"namespace": "netbox", "job_name": "backup-1"}, Value: 1}},
	}
}

func TestRead(t *testing.T) {
	m, err := Read(t.Context(), full())
	if err != nil {
		t.Fatal(err)
	}
	a, o := m.Machines["a"], m.Machines["omni"]
	if *a.Temp != 71 || *a.Peak != 82 || *a.Mem != 70 || *a.Disk != 40 || a.Drive != "SD card" || *a.Boot != 1000 {
		t.Errorf("got %+v", a)
	}
	if o.CPU != nil || *o.Mem != 10 || o.Drive != "NVMe drive" {
		t.Errorf("got %+v for a machine outside the cluster", o)
	}
	broken := full()
	delete(broken, "temp")
	if m, err := Read(t.Context(), broken); err == nil || m != nil {
		t.Errorf("got %v, %v, want no metrics when a query fails", m, err)
	}
}

func health() kube.Health {
	return kube.Health{
		Nodes: []kube.Node{{Name: "cp", ControlPlane: true, Ready: true}, {Name: "a", Ready: true}, {Name: "b"}},
		All: []kube.Pod{
			{Name: "netbox-1", Namespace: "netbox", Node: "a", Kind: "ReplicaSet", Workload: "netbox", Ready: true},
			{Name: "pg-0", Namespace: "netbox", Node: "b", Kind: "StatefulSet", Workload: "pg"},
			{Name: "backup-1-x", Namespace: "netbox", Node: "a", Kind: "Job", Workload: "backup-1"},
			{Name: "vm-grafana-0", Namespace: "monitoring", Node: "b", Kind: "ReplicaSet", Workload: "vm-grafana", Leaving: true, Stuck: "CrashLoopBackOff"},
			{Name: "vm-grafana-1", Namespace: "monitoring", Node: "a", Kind: "ReplicaSet", Workload: "vm-grafana", Ready: true},
			{Name: "vmagent-1", Namespace: "monitoring", Node: "a", Kind: "ReplicaSet", Workload: "vmagent", Stuck: "CrashLoopBackOff"},
			{Name: "cilium-1", Namespace: "kube-system", Node: "a", Kind: "DaemonSet", Workload: "cilium", Ready: true},
			{Name: "hubble-ui-1", Namespace: "kube-system", Kind: "ReplicaSet", Workload: "hubble-ui"},
		},
	}
}

func TestBuild(t *testing.T) {
	m, err := Read(t.Context(), full())
	if err != nil {
		t.Fatal(err)
	}
	v := Build(health(), m, testApps(t))
	status := []string{}
	for _, a := range v.Apps {
		status = append(status, a.Name+" "+a.Status)
	}
	if want := []string{"NetBox partly", "Grafana up", "Hubble down"}; !slices.Equal(status, want) {
		t.Errorf("got %v, want %v", status, want)
	}
	if v.Apps[0].Mem == nil || *v.Apps[0].Mem != 150 {
		t.Errorf("got %v bytes for NetBox, want 150", v.Apps[0].Mem)
	}
	if want := map[string][]string{"cp": {"Kubernetes control plane"}, "a": {"Grafana", "NetBox", "vmagent"}, "b": {"Grafana", "NetBox"}}; !maps.EqualFunc(v.Runs, want, slices.Equal) {
		t.Errorf("got %v, want %v", v.Runs, want)
	}
	// Omni isn't a node, so its memory isn't the cluster's.
	want := &Memory{Nodes: 1, Total: 1000, Used: 700, Shares: []Share{{"Operating system", 317}, {"Kubernetes and networking", 200}, {"NetBox", 150}, {"Monitoring", 30}, {"Everything else", 3}}}
	if !reflect.DeepEqual(v.Memory, want) {
		t.Errorf("got %+v, want %+v", v.Memory, want)
	}
	if want := []Trouble{{"monitoring", "vmagent", "CrashLoopBackOff"}, {"netbox", "backup-1", "failed"}}; !slices.Equal(v.Trouble, want) {
		t.Errorf("got %v, want %v", v.Trouble, want)
	}
}

func TestBuildWithoutMetrics(t *testing.T) {
	v := Build(health(), nil, testApps(t))
	if v.MetricsOK || v.Memory != nil || v.Readings == nil || v.Apps[1].Status != "up" || v.Apps[1].Mem != nil {
		t.Errorf("got %+v", v)
	}
}

func TestSettled(t *testing.T) {
	up, down := []kube.Node{{Ready: true}}, []kube.Node{{Ready: true}, {}}
	good, bad := View{Apps: []AppState{{Status: "up"}}}, View{Apps: []AppState{{Status: "up"}, {Status: "partly"}}}
	if !good.Settled(kube.Health{Nodes: up}) || good.Settled(kube.Health{Nodes: down}) || bad.Settled(kube.Health{Nodes: up}) {
		t.Error("only a cluster with every node and app up is settled")
	}
}

func TestQueriesNameMachines(t *testing.T) {
	for name, q := range queries {
		if name != "pods" && name != "failed" && !strings.Contains(q, "nodename") {
			t.Errorf("%s doesn't give the machine's name", name)
		}
	}
}
