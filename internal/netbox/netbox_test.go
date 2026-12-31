package netbox

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

func serve(t *testing.T, code int, body, wantAuth string) string {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/dcim/device-bays/" || r.URL.Query().Get("device") != "Pi tray" {
			t.Errorf("asked for %s", r.URL)
		}
		if r.Host != "nb.example" {
			t.Errorf("asked for host %q", r.Host)
		}
		if got := r.Header.Get("Authorization"); got != wantAuth {
			t.Errorf("got authorization %q, want %q", got, wantAuth)
		}
		w.WriteHeader(code)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(s.Close)
	return s.URL + "/"
}

func TestSlots(t *testing.T) {
	const body = `{"results":[{"name":"Slot 10","installed_device":{"name":"omni"}},{"name":"Slot 1","installed_device":{"name":"a"}},{"name":"Slot 2","installed_device":null}]}`
	got, err := New(serve(t, 200, body, "Bearer nbt_k.t"), "nb.example", "nbt_k.t").Slots(t.Context(), "Pi tray")
	if want := []Slot{{1, "a"}, {2, ""}, {10, "omni"}}; err != nil || !slices.Equal(got, want) {
		t.Errorf("got %v, %v, want %v", got, err, want)
	}
}

func TestSlotsFail(t *testing.T) {
	if _, err := New(serve(t, 403, `{}`, ""), "nb.example", "").Slots(t.Context(), "Pi tray"); !errors.Is(err, ErrRefused) {
		t.Errorf("got %v, want refused", err)
	}
	for _, body := range []string{`{"results":[]}`, `{"results":[{"name":"Left"}]}`, `<html>`} {
		if got, err := New(serve(t, 200, body, "Token old"), "nb.example", "old").Slots(t.Context(), "Pi tray"); err == nil {
			t.Errorf("%s: got %v, want an error", body, got)
		}
	}
}
