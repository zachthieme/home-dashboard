package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zachthieme/home-dashboard/internal/fleet"
	"github.com/zachthieme/home-dashboard/internal/kube"
	"github.com/zachthieme/home-dashboard/internal/netbox"
	"github.com/zachthieme/home-dashboard/internal/store"
)

type fakeBoards struct{}

func (fakeBoards) Boards(context.Context) ([]netbox.Board, error) {
	return []netbox.Board{{Name: "pi5", MAC: "aa:aa:aa:aa:aa:05"}, {Name: "node", MAC: "aa:aa:aa:aa:aa:01"}}, nil
}

func TestSetup(t *testing.T) {
	var asked []string
	back := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if r.Method == http.MethodPost {
			asked = append(asked, r.URL.Path+" "+string(b))
		}
		if strings.Contains(string(b), "wrong") {
			w.WriteHeader(http.StatusForbidden)
		}
		_, _ = w.Write([]byte(`{"job":null}`))
	}))
	defer back.Close()
	s := New(store.New(), nil, []LinkGroup{{Links: []Link{{Name: "NetBox", URL: "https://nb.example"}}}}, false, true, nil, "")
	s.EnableSetup(back.URL, back.URL, fakeBoards{})
	h := s.Handler()
	post := func(path, body, origin string) int {
		r := httptest.NewRequest(http.MethodPost, "http://db.example/api/setup/"+path, strings.NewReader(body))
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	const pi5 = `{"name":"pi5","mode":"check","image":"i","password":"p"}`
	if code := post("start", pi5, ""); code != http.StatusConflict {
		t.Errorf("start with the cluster unknown = %d", code)
	}
	s.SetCluster(time.Now(), kube.Health{Nodes: []kube.Node{{Name: "node", Ready: true}}}, fleet.View{}, nil)
	for _, c := range []struct {
		name, path, body, origin string
		want                     int
	}{
		{"a node", "start", strings.Replace(pi5, "pi5", "node", 1), "", http.StatusConflict},
		{"an unknown Pi", "start", strings.Replace(pi5, "pi5", "x", 1), "", http.StatusNotFound},
		{"another site", "start", pi5, "https://evil.example", http.StatusForbidden},
		{"another site's scan", "scan", `{}`, "https://evil.example", http.StatusForbidden},
		{"nonsense", "start", `<`, "", http.StatusBadRequest},
	} {
		if code := post(c.path, c.body, c.origin); code != c.want {
			t.Errorf("%s = %d, want %d", c.name, code, c.want)
		}
	}
	if len(asked) != 0 {
		t.Fatalf("a refused request was passed on: %q", asked)
	}
	if code := post("start", pi5, "http://db.example"); code != http.StatusOK || len(asked) != 1 || !strings.Contains(asked[0], `"mac":"aa:aa:aa:aa:aa:05"`) || !strings.Contains(asked[0], `"disk":"auto"`) {
		t.Errorf("start = %d, passed on %q", code, asked)
	}
	if code := post("start", strings.Replace(pi5, `"p"`, `"wrong"`, 1), ""); code != http.StatusForbidden {
		t.Errorf("wrong password = %d", code)
	}
	if code := post("scan", `{}`, ""); code != http.StatusOK || asked[len(asked)-1] != "/scan null" {
		t.Errorf("scan = %d, passed on %q", code, asked)
	}

	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/setup", nil))
	var d struct {
		Installer, Scanner struct{ OK bool }
		ClusterOK          bool
		NetBox             string
		Boards             []struct {
			Name      string
			InCluster bool
		}
	}
	if err := json.Unmarshal(w.Body.Bytes(), &d); err != nil || !d.Installer.OK || !d.Scanner.OK || !d.ClusterOK || d.NetBox != "https://nb.example" || len(d.Boards) != 2 || d.Boards[0].InCluster || !d.Boards[1].InCluster {
		t.Errorf("status %+v, %v", d, err)
	}
}

func TestSetupOff(t *testing.T) {
	w := httptest.NewRecorder()
	New(store.New(), nil, nil, false, false, nil, "").Handler().ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/setup/scan", nil))
	if w.Code == http.StatusOK {
		t.Error("the Setup requests must not exist unless enabled")
	}
	s := New(store.New(), nil, nil, false, false, nil, "")
	s.EnableSetup("http://127.0.0.1:1", "", failing{})
	w = httptest.NewRecorder()
	s.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/setup", nil))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"boardsOk":false`) {
		t.Errorf("with everything down: %d %s", w.Code, w.Body)
	}
}

// slowBoards takes its time, and counts how often it's asked.
type slowBoards struct {
	wait  chan struct{}
	asked atomic.Int32
}

func (b *slowBoards) Boards(context.Context) ([]netbox.Board, error) {
	n := b.asked.Add(1)
	if n > 1 {
		<-b.wait
	}
	return []netbox.Board{{Name: fmt.Sprint("pi", n)}}, nil
}

func TestSetupDoesNotWaitForNetBox(t *testing.T) {
	b := &slowBoards{wait: make(chan struct{})}
	u := &setup{boards: b}
	if got, err := u.known(t.Context()); err != nil || got[0].Name != "pi1" {
		t.Fatalf("first read = %v, %v", got, err)
	}
	u.listAt = time.Now().Add(-2 * boardsFor)
	for range 3 { // NetBox is stuck: the old list comes at once, and it's asked only once more
		if got, _ := u.known(t.Context()); got[0].Name != "pi1" {
			t.Fatalf("while waiting = %v", got)
		}
	}
	close(b.wait)
	for range 200 {
		if got, _ := u.known(t.Context()); got[0].Name == "pi2" {
			if n := b.asked.Load(); n != 2 {
				t.Errorf("asked %d times, want 2", n)
			}
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Error("the new list never arrived")
}

type failing struct{}

func (failing) Boards(context.Context) ([]netbox.Board, error) { return nil, errors.New("down") }

// runbooksAnswer asks one of the pages' requests whether there's a Runbooks page.
func runbooksAnswer(t *testing.T, h http.Handler, path string) bool {
	t.Helper()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
	var d struct{ Runbooks *bool }
	if err := json.Unmarshal(w.Body.Bytes(), &d); err != nil || d.Runbooks == nil {
		t.Fatalf("%s: %d %s, %v", path, w.Code, w.Body, err)
	}
	return *d.Runbooks
}

// The Setup tab links to the runbooks whenever the Runbooks page is on, as the
// top bar does, whether it reads them from a folder or from GitHub.
func TestSetupAgreesWithHeaderOnRunbooks(t *testing.T) {
	for _, c := range []struct {
		name string
		on   func(*Server)
		want bool
	}{
		{"off", func(*Server) {}, false},
		{"from GitHub, without a folder", func(s *Server) { s.EnableRunbooks("", "https://github.com/me/runbooks") }, true},
		{"from a folder", func(s *Server) { s.EnableRunbooks(t.TempDir(), "") }, true},
	} {
		s := New(store.New(), nil, nil, false, false, nil, "")
		s.EnableSetup("", "", nil)
		c.on(s)
		h := s.Handler()
		if got := runbooksAnswer(t, h, "/api/header"); got != c.want {
			t.Errorf("%s: /api/header runbooks = %v, want %v", c.name, got, c.want)
		}
		if got := runbooksAnswer(t, h, "/api/setup"); got != c.want {
			t.Errorf("%s: /api/setup runbooks = %v, want %v", c.name, got, c.want)
		}
	}
}
