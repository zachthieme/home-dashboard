package kube

import (
	"math"
	"net/http"
	"net/http/httptest"
	"testing"
)

const nodes = `{"items":[
 {"metadata":{"name":"b"},"status":{"allocatable":{"cpu":"2","memory":"1000Ki"},"conditions":[{"type":"Ready","status":"Unknown","lastTransitionTime":"2026-12-31T10:00:00Z"}]}},
 {"metadata":{"name":"z","labels":{"node-role.kubernetes.io/control-plane":""}},"status":{"allocatable":{"cpu":"4000m","memory":"2Mi"},"conditions":[{"type":"DiskPressure","status":"False"},{"type":"Ready","status":"True"}]}}]}`

const pods = `{"items":[
 {"metadata":{"name":"web-5d9-x1","namespace":"app","deletionTimestamp":"2026-12-31T10:05:00Z","ownerReferences":[{"kind":"ReplicaSet","name":"my-web-5d9"}]},"spec":{"nodeName":"z"},"status":{"phase":"Running","conditions":[{"type":"Ready","status":"True"}]}},
 {"status":{"phase":"Running","conditions":[{"type":"Ready","status":"False"}]}},
 {"metadata":{"name":"db-0","ownerReferences":[{"kind":"StatefulSet","name":"my-db"}]},"status":{"phase":"Pending","initContainerStatuses":[{"state":{}}],"containerStatuses":[{"state":{"waiting":{"reason":"ImagePullBackOff"}}}]}},
 {"status":{"phase":"Succeeded","conditions":[{"type":"Ready","status":"False"}]}}]}`

const usage = `{"items":[{"metadata":{"name":"z"},"usage":{"cpu":"1000000000n","memory":"512Ki"}}]}`

func cluster(t *testing.T, answers map[string]string) *Client {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, ok := answers[r.URL.Path]
		if r.Method != http.MethodGet || !ok {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(s.Close)
	return New(s.URL + "/")
}

func TestHealth(t *testing.T) {
	c := cluster(t, map[string]string{"/api/v1/nodes": nodes, "/api/v1/pods": pods, "/apis/metrics.k8s.io/v1beta1/nodes": usage})
	h, err := c.Health(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if h.Pods != 3 || h.PodsReady != 1 {
		t.Errorf("got %d of %d pods ready, want 1 of 3", h.PodsReady, h.Pods)
	}
	if len(h.Nodes) != 2 || h.Nodes[0].Name != "z" || !h.Nodes[0].ControlPlane || !h.Nodes[0].Ready || h.Nodes[1].Ready {
		t.Fatalf("got nodes %+v", h.Nodes)
	}
	if n := h.Nodes[0]; n.CPU == nil || n.Mem == nil || math.Abs(*n.CPU-25) > 0.01 || math.Abs(*n.Mem-25) > 0.01 {
		t.Errorf("got usage %v, %v, want 25%% of each", n.CPU, n.Mem)
	}
	if h.Nodes[1].Since.Hour() != 10 {
		t.Errorf("got %v as when the node stopped answering", h.Nodes[1].Since)
	}
	if want := (Pod{Name: "web-5d9-x1", Namespace: "app", Node: "z", Kind: "ReplicaSet", Workload: "my-web", Ready: true, Leaving: true}); len(h.All) != 3 || h.All[0] != want {
		t.Errorf("got pods %+v, want the first to be %+v", h.All, want)
	}
	if p := h.All[2]; p.Workload != "my-db" || p.Stuck != "ImagePullBackOff" {
		t.Errorf("got %+v, want my-db stuck on its image", p)
	}
	if h.Nodes[1].CPU != nil {
		t.Error("a node without metrics must have no usage")
	}
}

func TestHealthWithoutMetrics(t *testing.T) {
	c := cluster(t, map[string]string{"/api/v1/nodes": nodes, "/api/v1/pods": pods})
	if h, err := c.Health(t.Context()); err != nil || len(h.Nodes) != 2 || h.Nodes[0].CPU != nil {
		t.Errorf("got %+v, %v", h, err)
	}
}

func TestHealthRefused(t *testing.T) {
	if _, err := cluster(t, map[string]string{"/api/v1/nodes": nodes}).Health(t.Context()); err == nil {
		t.Error("a refused pod list must be an error, not zero pods")
	}
}

func TestQuantity(t *testing.T) {
	for s, want := range map[string]float64{"3950m": 3.95, "4": 4, "989180Ki": 989180 * 1024, "1133572924n": 1.133572924, "2Gi": 2 << 30} {
		if got, err := quantity(s); err != nil || math.Abs(got-want) > 1e-6 {
			t.Errorf("%s: got %v, %v", s, got, err)
		}
	}
	if _, err := quantity(""); err == nil {
		t.Error("accepted an empty amount")
	}
}
