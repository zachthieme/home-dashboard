package web

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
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
		Changes []RunbookChangelog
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
	if want := []RunbookChangelog{{Runbook{"CHANGELOG", "Changes to the lab", "A new Pi."}, "https://git.example/runbooks/"}, {Runbook{"dashboard-changes", "Changes to this dashboard", "A new page."}, ""}}; !slices.Equal(got.Changes, want) {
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
	s.SetRunbooks(github.MarkdownFiles{Files: map[string]string{"b.md": "# Beta\n\nStep.", "CHANGELOG.md": "# Changelog\n\nNew.", "x.txt": "no"}})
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

// labChangelog asks s for its runbooks and gives the lab's changelog, and the
// top-level source.
func labChangelog(t *testing.T, s *Server) (RunbookChangelog, string) {
	t.Helper()
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/runbooks", nil))
	var got struct {
		Source  string
		Changes []RunbookChangelog
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != http.StatusOK {
		t.Fatalf("%d %v: %s", w.Code, err, w.Body)
	}
	if len(got.Changes) != 2 || got.Changes[0].Name != "CHANGELOG" || got.Changes[1] != (RunbookChangelog{Runbook{"dashboard-changes", "Changes to this dashboard", "Ours."}, ""}) {
		t.Fatalf("changes = %+v, want the lab's, then the dashboard's without a source", got.Changes)
	}
	return got.Changes[0], got.Source
}

// A changelog among the files of RUNBOOKS_DIR is taken to be in the folder at
// RUNBOOKS_URL, before GitHub is read too.
func TestRunbooksChangelogInFolder(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "CHANGELOG.md"), []byte("# Changelog\n\nA new Pi.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ url, want string }{
		{"https://github.com/you/repo/blob/main/runbooks/", "https://github.com/you/repo/blob/main/runbooks/"},
		{"https://github.com/you/repo/blob/main/runbooks", "https://github.com/you/repo/blob/main/runbooks/"},
		{"", ""},
	} {
		s := New(store.New(), nil, nil, false, false, nil, "")
		s.EnableRunbooks(dir, c.url)
		s.SetChangelog("# Changelog\n\nOurs.\n")
		lab, source := labChangelog(t, s)
		if lab.Source != c.want || lab.Text != "A new Pi." {
			t.Errorf("RUNBOOKS_URL %q: the lab's changelog is %+v, want its source %q", c.url, lab, c.want)
		}
		if source != c.url {
			t.Errorf("RUNBOOKS_URL %q: the runbooks' source is %q, want it as given", c.url, source)
		}
	}

	// With RUNBOOKS_REPO too, the folder's is shown until GitHub is read, and
	// then the one read, with its own folder.
	top := true
	gh := fakeRunbooksRepo(t, "runbooks", &top)
	s := New(store.New(), nil, nil, false, false, nil, "")
	s.EnableRunbooks(dir, "https://github.com/you/repo/blob/main/runbooks/")
	s.SetChangelog("# Changelog\n\nOurs.\n")
	if lab, _ := labChangelog(t, s); lab.Text != "A new Pi." || lab.Source != "https://github.com/you/repo/blob/main/runbooks/" {
		t.Errorf("before GitHub is read: %+v, want RUNBOOKS_DIR's, in the folder", lab)
	}
	files, err := gh.Markdown(t.Context(), "me/lab", "runbooks", "CHANGELOG.md")
	if err != nil {
		t.Fatal(err)
	}
	s.SetRunbooks(files)
	if lab, _ := labChangelog(t, s); lab.Text != "At the top." || lab.Source != "https://github.com/you/repo/blob/main/" {
		t.Errorf("once GitHub is read: %+v, want the top-level one, at the top", lab)
	}
}

// fakeRunbooksRepo stands in for GitHub: a repo with a.md and a CHANGELOG.md in
// folder, and one at the top while *top is true.
func fakeRunbooksRepo(t *testing.T, folder string, top *bool) *github.Client {
	t.Helper()
	b64 := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	in := func(name string) string { return strings.TrimPrefix(folder+"/"+name, "/") }
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		file := func(path, text string) {
			_, _ = w.Write([]byte(`{"path":"` + path + `","type":"file","sha":"` + b64(text) + `","encoding":"base64","content":"` + b64(text) + `"}`))
		}
		p := strings.TrimPrefix(r.URL.Path, "/repos/me/lab/contents/")
		switch {
		case p == "CHANGELOG.md" && *top:
			file(p, "# Changelog\n\nAt the top.")
		case strings.Trim(p, "/") == folder:
			_, _ = w.Write([]byte(`[{"name":"a.md","path":"` + in("a.md") + `","type":"file","sha":"a"},
				{"name":"CHANGELOG.md","path":"` + in("CHANGELOG.md") + `","type":"file","sha":"c"}]`))
		case p == in("a.md"):
			file(p, "# A\n\nStep.")
		case p == in("CHANGELOG.md"):
			file(p, "# Changelog\n\nIn the folder.")
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return github.New(srv.URL, "")
}

// The lab's changelog's source is its folder: the top of the repo for one read
// from there, else RUNBOOKS_URL. It follows each read.
func TestRunbooksChangelogFromGitHubSource(t *testing.T) {
	const runbooks = "https://github.com/you/repo/blob/main/docs/runbooks/"
	for _, c := range []struct{ path, folder, url, top string }{
		{"runbooks", "runbooks", "https://github.com/you/repo/blob/main/runbooks/", "https://github.com/you/repo/blob/main/"},
		{"runbooks", "runbooks", "https://github.com/you/repo/blob/main/runbooks", "https://github.com/you/repo/blob/main/"},
		{"docs/runbooks", "docs/runbooks", runbooks, "https://github.com/you/repo/blob/main/"},
		{"/docs/runbooks/", "docs/runbooks", runbooks, "https://github.com/you/repo/blob/main/"},
		{"/docs/runbooks/", "docs/runbooks", strings.TrimSuffix(runbooks, "/"), "https://github.com/you/repo/blob/main/"},
		{"/", "", "https://github.com/you/repo/blob/main/", "https://github.com/you/repo/blob/main/"},
		{"docs/runbooks", "docs/runbooks", "", ""},
	} {
		inFolder := c.url
		if inFolder != "" {
			inFolder = strings.TrimSuffix(inFolder, "/") + "/"
		}
		top := false
		gh := fakeRunbooksRepo(t, c.folder, &top)
		s := New(store.New(), nil, nil, false, false, nil, "")
		s.EnableRunbooks("", c.url)
		s.SetChangelog("# Changelog\n\nOurs.\n")
		for _, step := range []struct {
			top        bool
			text, want string
		}{{false, "In the folder.", inFolder}, {true, "At the top.", c.top}, {false, "In the folder.", inFolder}} {
			top = step.top
			if c.folder == "" && !top {
				continue // the top is the folder
			}
			files, err := gh.Markdown(t.Context(), "me/lab", c.path, "CHANGELOG.md")
			if err != nil {
				t.Fatal(err)
			}
			s.SetRunbooks(files)
			lab, source := labChangelog(t, s)
			if lab.Text != step.text || lab.Source != step.want || source != c.url {
				t.Errorf("RUNBOOKS_PATH %q, RUNBOOKS_URL %q, top-level changelog %v: got %+v and the runbooks' source %q; want %q from %q",
					c.path, c.url, step.top, lab, source, step.text, step.want)
			}
		}
	}
}
