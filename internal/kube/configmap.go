package kube

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

const historyKey = "history.json.gz"

// ConfigMap keeps a snapshot, compressed, in a ConfigMap that already exists.
// Kubernetes refuses more than 1 MiB; a full 7 days is about a third of that.
type ConfigMap struct {
	client *Client
	name   string
	path   string
}

// ConfigMap returns the ConfigMap called "namespace/name".
func (c *Client) ConfigMap(name string) (*ConfigMap, error) {
	ns, n, _ := strings.Cut(name, "/")
	if ns == "" || n == "" || strings.Contains(n, "/") {
		return nil, fmt.Errorf("ConfigMap %q must look like namespace/name", name)
	}
	return &ConfigMap{c, name, "/api/v1/namespaces/" + url.PathEscape(ns) + "/configmaps/" + url.PathEscape(n)}, nil
}

func (m *ConfigMap) String() string { return "ConfigMap " + m.name }

type contents struct {
	BinaryData map[string][]byte `json:"binaryData"`
}

// Load returns the snapshot, or nothing if none has been saved. A missing
// ConfigMap is an error, because then nothing could be saved either.
func (m *ConfigMap) Load(ctx context.Context) ([]byte, error) {
	var got contents
	if err := m.client.get(ctx, m.path, &got); err != nil {
		return nil, err
	}
	packed := got.BinaryData[historyKey]
	if len(packed) == 0 {
		return nil, nil
	}
	zr, err := gzip.NewReader(bytes.NewReader(packed))
	if err != nil {
		return nil, fmt.Errorf("unpack history: %w", err)
	}
	data, err := io.ReadAll(io.LimitReader(zr, maxResponse))
	if err != nil {
		return nil, fmt.Errorf("unpack history: %w", err)
	}
	return data, nil
}

// Save replaces the snapshot.
func (m *ConfigMap) Save(ctx context.Context, data []byte) error {
	var packed bytes.Buffer
	zw := gzip.NewWriter(&packed)
	if _, err := zw.Write(data); err != nil {
		return fmt.Errorf("pack history: %w", err)
	}
	if err := zw.Close(); err != nil {
		return fmt.Errorf("pack history: %w", err)
	}
	patch, err := json.Marshal(contents{map[string][]byte{historyKey: packed.Bytes()}})
	if err != nil {
		return fmt.Errorf("encode history: %w", err)
	}
	return m.client.call(ctx, http.MethodPatch, m.path, patch, nil)
}
