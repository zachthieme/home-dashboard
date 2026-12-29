// Package kube reads node and pod health from the Kubernetes API, and keeps the
// dashboard's history in one ConfigMap. It needs to list nodes, pods and node
// metrics, and to get and patch that ConfigMap.
package kube

import (
	"bytes"
	"cmp"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	maxResponse = 32 << 20
	accountDir  = "/var/run/secrets/kubernetes.io/serviceaccount/"
)

// Client talks to one cluster.
type Client struct {
	base      string
	tokenFile string // read on every call, because Kubernetes rotates the token
	http      *http.Client
}

// New returns a client for an API address that needs no login, such as the one
// "kubectl proxy" serves.
func New(base string) *Client {
	return &Client{base: strings.TrimRight(base, "/"), http: &http.Client{Timeout: 15 * time.Second}}
}

// InCluster returns a client that uses the pod's service account, or nil when
// the pod has none.
func InCluster() (*Client, error) {
	host, port := os.Getenv("KUBERNETES_SERVICE_HOST"), os.Getenv("KUBERNETES_SERVICE_PORT")
	if _, err := os.Stat(accountDir + "token"); host == "" || err != nil {
		return nil, nil //nolint:nilnil // no cluster is a normal way to run
	}
	ca, err := os.ReadFile(accountDir + "ca.crt")
	if err != nil {
		return nil, fmt.Errorf("read cluster certificate: %w", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(ca) {
		return nil, errors.New("cluster certificate is not valid PEM")
	}
	c := New("https://" + net.JoinHostPort(host, port))
	c.tokenFile = accountDir + "token"
	c.http.Transport = &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}}
	return c, nil
}

// Node is one machine. CPU and Mem are percentages, nil without metrics-server.
type Node struct {
	Name         string   `json:"name"`
	ControlPlane bool     `json:"controlPlane"`
	Ready        bool     `json:"ready"`
	CPU          *float64 `json:"cpu"`
	Mem          *float64 `json:"mem"`
}

// Health is the state of the cluster. Finished pods aren't counted.
type Health struct {
	Nodes     []Node `json:"nodes"`
	Pods      int    `json:"pods"`
	PodsReady int    `json:"podsReady"`
}

type condition struct {
	Type   string `json:"type"`
	Status string `json:"status"`
}

func ready(cs []condition) bool {
	return slices.Contains(cs, condition{"Ready", "True"})
}

type amounts struct {
	CPU    string `json:"cpu"`
	Memory string `json:"memory"`
}

func (c *Client) get(ctx context.Context, path string, out any) error {
	return c.call(ctx, http.MethodGet, path, nil, out)
}

// call sends patch, if there is one, and decodes the answer into out unless
// that is nil.
func (c *Client) call(ctx context.Context, method, path string, patch []byte, out any) error {
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, bytes.NewReader(patch))
	if err != nil {
		return fmt.Errorf("build %s request: %w", path, err)
	}
	req.Header.Set("Accept", "application/json")
	if patch != nil {
		req.Header.Set("Content-Type", "application/merge-patch+json")
	}
	if c.tokenFile != "" {
		token, err := os.ReadFile(c.tokenFile)
		if err != nil {
			return fmt.Errorf("read service account token: %w", err)
		}
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(token)))
	}
	res, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("call %s: %w", path, err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("call %s: %s", path, res.Status)
	}
	if out == nil {
		return nil
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, maxResponse)).Decode(out); err != nil {
		return fmt.Errorf("decode %s: %w", path, err)
	}
	return nil
}

// Health reads nodes, pods and usage. Missing usage is not an error.
func (c *Client) Health(ctx context.Context) (Health, error) {
	var nodes struct {
		Items []struct {
			Metadata struct {
				Name   string            `json:"name"`
				Labels map[string]string `json:"labels"`
			} `json:"metadata"`
			Status struct {
				Allocatable amounts     `json:"allocatable"`
				Conditions  []condition `json:"conditions"`
			} `json:"status"`
		} `json:"items"`
	}
	if err := c.get(ctx, "/api/v1/nodes", &nodes); err != nil {
		return Health{}, err
	}
	var pods struct {
		Items []struct {
			Status struct {
				Phase      string      `json:"phase"`
				Conditions []condition `json:"conditions"`
			} `json:"status"`
		} `json:"items"`
	}
	if err := c.get(ctx, "/api/v1/pods", &pods); err != nil {
		return Health{}, err
	}
	var usage struct {
		Items []struct {
			Metadata struct {
				Name string `json:"name"`
			} `json:"metadata"`
			Usage amounts `json:"usage"`
		} `json:"items"`
	}
	used := map[string]amounts{}
	if err := c.get(ctx, "/apis/metrics.k8s.io/v1beta1/nodes", &usage); err == nil {
		for _, u := range usage.Items {
			used[u.Metadata.Name] = u.Usage
		}
	}

	h := Health{Nodes: []Node{}}
	for _, n := range nodes.Items {
		_, cp := n.Metadata.Labels["node-role.kubernetes.io/control-plane"]
		u := used[n.Metadata.Name]
		h.Nodes = append(h.Nodes, Node{
			Name: n.Metadata.Name, ControlPlane: cp, Ready: ready(n.Status.Conditions),
			CPU: percent(u.CPU, n.Status.Allocatable.CPU), Mem: percent(u.Memory, n.Status.Allocatable.Memory),
		})
	}
	slices.SortFunc(h.Nodes, func(a, b Node) int {
		if a.ControlPlane != b.ControlPlane {
			if a.ControlPlane {
				return -1
			}
			return 1
		}
		return cmp.Compare(a.Name, b.Name)
	})
	for _, p := range pods.Items {
		if p.Status.Phase == "Succeeded" {
			continue
		}
		h.Pods++
		if ready(p.Status.Conditions) {
			h.PodsReady++
		}
	}
	return h, nil
}

func percent(used, total string) *float64 {
	u, err1 := quantity(used)
	t, err2 := quantity(total)
	if err1 != nil || err2 != nil || t <= 0 {
		return nil
	}
	v := 100 * u / t
	return &v
}

var units = []struct {
	suffix string
	factor float64
}{
	{"Ki", 1 << 10}, {"Mi", 1 << 20}, {"Gi", 1 << 30}, {"Ti", 1 << 40},
	{"n", 1e-9}, {"u", 1e-6}, {"m", 1e-3}, {"k", 1e3}, {"M", 1e6}, {"G", 1e9}, {"T", 1e12},
}

// quantity parses a Kubernetes amount such as 3950m or 989180Ki.
func quantity(s string) (float64, error) {
	factor := 1.0
	for _, u := range units {
		if n, ok := strings.CutSuffix(s, u.suffix); ok {
			s, factor = n, u.factor
			break
		}
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0, fmt.Errorf("parse quantity: %w", err)
	}
	return v * factor, nil
}
