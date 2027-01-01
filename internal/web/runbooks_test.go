package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/zachthieme/home-dashboard/internal/github"
	"github.com/zachthieme/home-dashboard/internal/store"
)

func TestRunbooks(t *testing.T) {
	dir := t.TempDir()
	for name, text := range map[string]string{
		"b.md": "# Alpha\n\nDo this.\n", "a.md": "No title here.\n", "c.md": "# upgrade\n", "README.md": "# Our lab\n\nHello.\n", "CHANGELOG.md": "# Changelog\n\nA new Pi.\n", "notes.txt": "not a runbook",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s := New(store.New(), nil, nil, false, false, []string{"me/lab"}, "")
	s.SetChangelog("# Changelog\n\nA new page.\n")
	s.SetIssues(time.Now(), "me/lab", github.Issues{Open: []github.Issue{{Number: 7}}}, nil)
	get := func() *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/runbooks", nil))
		return w
	}
	if w := get(); w.Code != http.StatusNotFound {
		t.Errorf("without a folder: %d, want 404", w.Code)
	}
	s.EnableRunbooks(dir, "https://git.example/runbooks/")
	var got struct {
		Source  string
		Intro   *Runbook
		Books   []Runbook
		Changes []Runbook
		Repos   []Repo
	}
	if err := json.Unmarshal(get().Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	want := []Runbook{{"a", "a", "No title here."}, {"b", "Alpha", "Do this."}, {"c", "upgrade", ""}}
	if got.Source != "https://git.example/runbooks/" || len(got.Books) != len(want) {
		t.Fatalf("got %+v", got)
	}
	if got.Intro == nil || *got.Intro != (Runbook{"README", "Our lab", "Hello."}) {
		t.Errorf("the README is the introduction, not a runbook: %+v", got.Intro)
	}
	if want := []Runbook{{"CHANGELOG", "Changes to the lab", "A new Pi."}, {"dashboard-changes", "Changes to this dashboard", "A new page."}}; !slices.Equal(got.Changes, want) {
		t.Errorf("changes = %+v, want %+v", got.Changes, want)
	}
	if len(got.Repos) != 1 || len(got.Repos[0].Open) != 1 || got.Repos[0].Open[0].Number != 7 {
		t.Errorf("open issues: %+v", got.Repos)
	}
	for i := range want {
		if got.Books[i] != want[i] {
			t.Errorf("book %d = %+v, want %+v", i, got.Books[i], want[i])
		}
	}
}

func TestRunbooksFromGitHub(t *testing.T) {
	s := New(store.New(), nil, nil, false, false, nil, "")
	s.EnableRunbooks("", "https://git.example/runbooks/")
	get := func() *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/runbooks", nil))
		return w
	}
	if w := get(); w.Code != http.StatusServiceUnavailable {
		t.Errorf("before GitHub is read: %d, want 503", w.Code)
	}
	s.SetRunbooks(map[string]string{"b.md": "# Beta\n\nStep.", "CHANGELOG.md": "# Changelog\n\nNew.", "x.txt": "no"})
	var got struct {
		Books   []Runbook
		Changes []Runbook
	}
	w := get()
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != http.StatusOK {
		t.Fatalf("%d %v", w.Code, err)
	}
	if !slices.Equal(got.Books, []Runbook{{"b", "Beta", "Step."}}) || len(got.Changes) != 1 || got.Changes[0].Text != "New." {
		t.Errorf("got %+v", got)
	}
}
