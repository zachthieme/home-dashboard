package kube

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestConfigMap(t *testing.T) {
	stored := `{"metadata":{"name":"history"}}`
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/namespaces/home/configmaps/history" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.Method == http.MethodPatch && r.Header.Get("Content-Type") == "application/merge-patch+json" {
			b, _ := io.ReadAll(r.Body)
			stored = string(b)
		}
		_, _ = io.WriteString(w, stored)
	}))
	defer s.Close()
	c := New(s.URL)
	m, err := c.ConfigMap("home/history")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := m.Load(t.Context()); err != nil || got != nil {
		t.Errorf("empty: got %q, %v", got, err)
	}
	want := strings.Repeat("history ", 1000)
	if err := m.Save(t.Context(), []byte(want)); err != nil {
		t.Fatal(err)
	}
	if got, err := m.Load(t.Context()); err != nil || string(got) != want {
		t.Errorf("got %d bytes, %v", len(got), err)
	}
	if len(stored) > 500 {
		t.Errorf("stored %d bytes, so it isn't compressed", len(stored))
	}

	gone, _ := c.ConfigMap("home/gone")
	if _, err := gone.Load(t.Context()); err == nil {
		t.Error("a missing ConfigMap must be an error, not empty history")
	}
	stored = `{"binaryData":{"history.json.gz":"AAAA"}}`
	if _, err := m.Load(t.Context()); err == nil {
		t.Error("damaged history must be an error")
	}
	for _, name := range []string{"history", "/history", "home/", "a/b/c"} {
		if _, err := c.ConfigMap(name); err == nil {
			t.Errorf("accepted %q", name)
		}
	}
}
