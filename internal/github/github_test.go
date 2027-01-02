package github

import (
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func TestParseRepos(t *testing.T) {
	got, err := ParseRepos(" a/b\n c-d/e.f_g ")
	if err != nil || !reflect.DeepEqual(got, []string{"a/b", "c-d/e.f_g"}) {
		t.Fatalf("got %q, %v", got, err)
	}
	for _, bad := range []string{"a", "a/b/c", "a/b?x=1", "https://github.com/a/b"} {
		if _, err := ParseRepos(bad); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}

func TestIssues(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer secret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/repos/me/lab/issues":
			_, _ = w.Write([]byte(`[{"number":3,"title":"Fix <b>","labels":[{"name":"network"}],"milestone":{"due_on":"2027-01-01T08:00:00Z"},"html_url":"javascript:alert(1)"},
				{"number":2,"title":"A pull request","labels":[],"pull_request":{"url":"x"}}]`))
		case "/repos/me/empty/issues":
			_, _ = w.Write([]byte(`[]`))
		case "/repos/me/broken/issues":
			w.WriteHeader(http.StatusBadGateway)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	c := New(srv.URL, "secret")

	got, err := c.Issues(t.Context(), "me/lab")
	want := Issues{Open: []Issue{{3, "Fix <b>", "https://github.com/me/lab/issues/3", []string{"network"}, "2027-01-01"}}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, %v", got, err)
	}
	if got, err := c.Issues(t.Context(), "me/empty"); err != nil || got.Open == nil || len(got.Open) != 0 {
		t.Errorf("empty: got %+v, %v", got, err)
	}
	if _, err := c.Issues(t.Context(), "me/hidden"); !errors.Is(err, ErrRefused) {
		t.Errorf("hidden: got %v", err)
	}
	if _, err := c.Issues(t.Context(), "me/broken"); err == nil || errors.Is(err, ErrRefused) {
		t.Errorf("broken: got %v", err)
	}
	if _, err := New(srv.URL, "").Issues(t.Context(), "me/lab"); !errors.Is(err, ErrRefused) {
		t.Errorf("no token: got %v", err)
	}
}

func TestContributions(t *testing.T) {
	const page = `<td data-ix="0" data-date="2026-12-27" id="d-0-1" data-level="4" class="x"></td>
		<tool-tip id="t1" for="d-0-1" class="y">1,207 contributions on December 27th.</tool-tip>
		<td data-ix="0" data-date="2026-12-26" id="d-6-0" data-level="0" class="x"></td>
		<tool-tip id="t2" for="d-6-0" class="y">No contributions on December 26th.</tool-tip>`
	answer := page
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Error("the token was sent to the public page")
		}
		if r.URL.Path != "/users/me/contributions" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(answer))
	}))
	defer srv.Close()
	c := New(srv.URL, "secret")
	c.web = srv.URL
	want := Contributions{Total: 1207, Days: []Day{{"2026-12-26", 0, 0}, {"2026-12-27", 1207, 4}}}
	if got, err := c.Contributions(t.Context(), "me"); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, %v", got, err)
	}
	if _, err := c.Contributions(t.Context(), "nobody"); err == nil {
		t.Error("a missing profile was accepted")
	}
	for name, changed := range map[string]string{
		"empty":    "<html></html>",
		"no count": strings.ReplaceAll(page, "tool-tip", "span"),
		"no level": strings.ReplaceAll(page, "data-level", "data-shade"),
	} {
		answer = changed
		if got, err := c.Contributions(t.Context(), "me"); err == nil {
			t.Errorf("%s: a changed page gave %+v", name, got)
		}
	}
}

func TestMarkdown(t *testing.T) {
	b64 := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	reads := map[string]int{}
	sha := "v1"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer secret" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		reads[r.URL.Path]++
		switch r.URL.Path {
		case "/repos/me/lab/contents/runbooks":
			_, _ = w.Write([]byte(`[{"name":"a.md","path":"runbooks/a.md","type":"file","sha":"` + sha + `"},
				{"name":"notes.txt","path":"runbooks/notes.txt","type":"file","sha":"x"},
				{"name":"old","path":"runbooks/old","type":"dir","sha":"y"}]`))
		case "/repos/me/lab/contents/runbooks/a.md":
			_, _ = w.Write([]byte(`{"name":"a.md","path":"runbooks/a.md","type":"file","sha":"` + sha + `","encoding":"base64","content":"` + b64("# A\n\nDo "+sha) + `"}`))
		case "/repos/me/lab/contents/CHANGELOG.md":
			_, _ = w.Write([]byte(`{"name":"CHANGELOG.md","path":"CHANGELOG.md","type":"file","sha":"c","encoding":"base64","content":"` + b64("# Changelog") + `"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	c := New(srv.URL, "secret")
	got, err := c.Markdown(t.Context(), "me/lab", "runbooks", "CHANGELOG.md")
	if err != nil || !reflect.DeepEqual(got.Files, map[string]string{"a.md": "# A\n\nDo v1", "CHANGELOG.md": "# Changelog"}) {
		t.Fatalf("got %q, %v", got.Files, err)
	}
	if _, err := c.Markdown(t.Context(), "me/lab", "runbooks", "CHANGELOG.md"); err != nil || reads["/repos/me/lab/contents/runbooks/a.md"] != 1 {
		t.Errorf("an unchanged file was downloaded again (%d reads), %v", reads["/repos/me/lab/contents/runbooks/a.md"], err)
	}
	sha = "v2"
	if got, err := c.Markdown(t.Context(), "me/lab", "runbooks"); err != nil || got.Files["a.md"] != "# A\n\nDo v2" {
		t.Errorf("a changed file: %q, %v", got.Files, err)
	}
	if _, err := New(srv.URL, "wrong").Markdown(t.Context(), "me/lab", "runbooks"); !errors.Is(err, ErrRefused) {
		t.Errorf("without access: %v, want ErrRefused", err)
	}
}

// changelogRepo stands in for GitHub: a runbooks folder with the given files,
// and a top-level CHANGELOG.md that answers topStatus (with the file on 200).
func changelogRepo(t *testing.T, folder map[string]string, topStatus *int) *Client {
	t.Helper()
	b64 := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	fileJSON := func(path, text string) string {
		name := path[strings.LastIndex(path, "/")+1:]
		return `{"name":"` + name + `","path":"` + path + `","type":"file","sha":"` + b64(text) + `","encoding":"base64","content":"` + b64(text) + `"}`
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		const dir = "/repos/me/lab/contents/runbooks"
		switch {
		case r.URL.Path == dir:
			var list []string
			for name, text := range folder {
				list = append(list, `{"name":"`+name+`","path":"runbooks/`+name+`","type":"file","sha":"`+b64(text)+`"}`)
			}
			_, _ = w.Write([]byte("[" + strings.Join(list, ",") + "]"))
		case strings.HasPrefix(r.URL.Path, dir+"/"):
			name := strings.TrimPrefix(r.URL.Path, dir+"/")
			text, ok := folder[name]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_, _ = w.Write([]byte(fileJSON("runbooks/"+name, text)))
		case r.URL.Path == "/repos/me/lab/contents/CHANGELOG.md" && *topStatus == http.StatusOK:
			_, _ = w.Write([]byte(fileJSON("CHANGELOG.md", "# Top changelog")))
		case r.URL.Path == "/repos/me/lab/contents/CHANGELOG.md":
			w.WriteHeader(*topStatus)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return New(srv.URL, "")
}

func TestMarkdownWithoutTopChangelog(t *testing.T) {
	missing := http.StatusNotFound
	c := changelogRepo(t, map[string]string{"a.md": "# A"}, &missing)
	got, err := c.Markdown(t.Context(), "me/lab", "runbooks", "CHANGELOG.md")
	if err != nil || !reflect.DeepEqual(got.Files, map[string]string{"a.md": "# A"}) {
		t.Errorf("got %q, %v; want the folder's files and no error", got.Files, err)
	}
}

func TestMarkdownFolderChangelog(t *testing.T) {
	top := http.StatusNotFound
	c := changelogRepo(t, map[string]string{"a.md": "# A", "CHANGELOG.md": "# Folder changelog"}, &top)
	want := map[string]string{"a.md": "# A", "CHANGELOG.md": "# Folder changelog"}
	if got, err := c.Markdown(t.Context(), "me/lab", "runbooks", "CHANGELOG.md"); err != nil || !reflect.DeepEqual(got.Files, want) {
		t.Errorf("without a top-level one: got %q, %v; want the folder's", got.Files, err)
	}

	top = http.StatusOK
	if got, err := c.Markdown(t.Context(), "me/lab", "runbooks", "CHANGELOG.md"); err != nil || got.Files["CHANGELOG.md"] != "# Top changelog" {
		t.Errorf("with both: got %q, %v; want the top-level one", got.Files, err)
	}

	top = http.StatusNotFound
	if got, err := c.Markdown(t.Context(), "me/lab", "runbooks", "CHANGELOG.md"); err != nil || !reflect.DeepEqual(got.Files, want) {
		t.Errorf("once the top-level one is removed: got %q, %v; want the folder's", got.Files, err)
	}
}

func TestMarkdownTopChangelogRemoved(t *testing.T) {
	top := http.StatusOK
	c := changelogRepo(t, map[string]string{"a.md": "# A"}, &top)
	if got, err := c.Markdown(t.Context(), "me/lab", "runbooks", "CHANGELOG.md"); err != nil || got.Files["CHANGELOG.md"] != "# Top changelog" {
		t.Fatalf("got %q, %v", got.Files, err)
	}
	top = http.StatusNotFound
	if got, err := c.Markdown(t.Context(), "me/lab", "runbooks", "CHANGELOG.md"); err != nil || !reflect.DeepEqual(got.Files, map[string]string{"a.md": "# A"}) {
		t.Errorf("once it's removed: got %q, %v; want it gone", got.Files, err)
	}
}

func TestMarkdownTopChangelogFailing(t *testing.T) {
	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusInternalServerError} {
		top := status
		c := changelogRepo(t, map[string]string{"a.md": "# A"}, &top)
		if got, err := c.Markdown(t.Context(), "me/lab", "runbooks", "CHANGELOG.md"); err == nil {
			t.Errorf("with %d for CHANGELOG.md: got %q and no error", status, got)
		}
	}
}

func TestMarkdownMissingRunbooks(t *testing.T) {
	top := http.StatusOK
	c := changelogRepo(t, map[string]string{"a.md": "# A"}, &top)
	_, err := c.Markdown(t.Context(), "me/lab", "elsewhere", "CHANGELOG.md")
	if !errors.Is(err, ErrRefused) || err.Error() != "list elsewhere of me/lab: GitHub refused: 404 Not Found" {
		t.Errorf("a missing folder: %v, want ErrRefused", err)
	}

	// The folder lists a file that GitHub then can't find.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/me/lab/contents/runbooks":
			_, _ = w.Write([]byte(`[{"name":"gone.md","path":"runbooks/gone.md","type":"file","sha":"g"}]`))
		case "/repos/me/lab/contents/CHANGELOG.md":
			_, _ = w.Write([]byte(`{"name":"CHANGELOG.md","path":"CHANGELOG.md","type":"file","sha":"c","encoding":"base64","content":""}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	_, err = New(srv.URL, "").Markdown(t.Context(), "me/lab", "runbooks", "CHANGELOG.md")
	if !errors.Is(err, ErrRefused) || err.Error() != "read runbooks/gone.md: GitHub refused: 404 Not Found" {
		t.Errorf("a missing runbook: %v, want ErrRefused", err)
	}
}

// Markdown says where each file it read is, relative to the folder, so that a
// changelog at the top of the repo can be told from one among the runbooks.
func TestMarkdownSaysWhereFilesAre(t *testing.T) {
	b64 := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	for _, c := range []struct{ dir, folder, top string }{
		{"runbooks", "runbooks", "../CHANGELOG.md"},
		{"docs/runbooks", "docs/runbooks", "../../CHANGELOG.md"},
		{"/docs/runbooks/", "docs/runbooks", "../../CHANGELOG.md"},
		{"/", "", "CHANGELOG.md"},
	} {
		inFolder := func(name string) string {
			if c.folder == "" {
				return name
			}
			return c.folder + "/" + name
		}
		top := true
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			file := func(path, text string) {
				_, _ = w.Write([]byte(`{"name":"x","path":"` + path + `","type":"file","sha":"s","encoding":"base64","content":"` + b64(text) + `"}`))
			}
			switch r.URL.Path {
			case strings.TrimSuffix("/repos/me/lab/contents/"+c.folder, "/"), "/repos/me/lab/contents/":
				_, _ = w.Write([]byte(`[{"name":"a.md","path":"` + inFolder("a.md") + `","type":"file","sha":"a"},
					{"name":"CHANGELOG.md","path":"` + inFolder("CHANGELOG.md") + `","type":"file","sha":"c"}]`))
			case "/repos/me/lab/contents/" + inFolder("a.md"):
				file(inFolder("a.md"), "# A")
			case "/repos/me/lab/contents/CHANGELOG.md":
				if !top {
					w.WriteHeader(http.StatusNotFound)
					return
				}
				file("CHANGELOG.md", "# Top changelog")
			case "/repos/me/lab/contents/" + inFolder("CHANGELOG.md"):
				file(inFolder("CHANGELOG.md"), "# Folder changelog")
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		cl := New(srv.URL, "")
		got, err := cl.Markdown(t.Context(), "me/lab", c.dir, "CHANGELOG.md")
		if want := map[string]string{"a.md": "a.md", "CHANGELOG.md": c.top}; err != nil || !reflect.DeepEqual(got.At, want) || got.Files["CHANGELOG.md"] != "# Top changelog" {
			t.Errorf("%q with a top-level changelog: got %+v, %v; want At %q", c.dir, got, err, want)
		}
		top = false
		if c.folder == "" {
			srv.Close()
			continue // the top is the folder
		}
		got, err = cl.Markdown(t.Context(), "me/lab", c.dir, "CHANGELOG.md")
		if want := map[string]string{"a.md": "a.md", "CHANGELOG.md": "CHANGELOG.md"}; err != nil || !reflect.DeepEqual(got.At, want) || got.Files["CHANGELOG.md"] != "# Folder changelog" {
			t.Errorf("%q once the top-level one is gone: got %+v, %v; want At %q", c.dir, got, err, want)
		}
		srv.Close()
	}
}

func TestLatestRelease(t *testing.T) {
	var auth []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = append(auth, r.Header.Get("Authorization"))
		switch r.URL.Path {
		case "/repos/siderolabs/talos/releases/latest":
			_, _ = w.Write([]byte(`{"tag_name":"v1.11.5","name":"Talos 1.11.5","prerelease":false}`))
		case "/repos/me/broken/releases/latest":
			w.WriteHeader(http.StatusBadGateway)
		default:
			w.WriteHeader(http.StatusNotFound) // also a repo without releases
		}
	}))
	defer srv.Close()

	if got, err := New(srv.URL, "").LatestRelease(t.Context(), "siderolabs/talos"); err != nil || got != "v1.11.5" {
		t.Errorf("got %q, %v, want the tag", got, err)
	}
	if got, err := New(srv.URL, "secret").LatestRelease(t.Context(), "siderolabs/talos"); err != nil || got != "v1.11.5" {
		t.Errorf("with a token: got %q, %v", got, err)
	}
	if !reflect.DeepEqual(auth, []string{"", "Bearer secret"}) {
		t.Errorf("sent the tokens %q, want none, then the one set", auth)
	}
	if _, err := New(srv.URL, "").LatestRelease(t.Context(), "me/none"); !errors.Is(err, ErrRefused) {
		t.Errorf("no releases: got %v", err)
	}
	if _, err := New(srv.URL, "").LatestRelease(t.Context(), "me/broken"); err == nil || !strings.Contains(err.Error(), "me/broken") {
		t.Errorf("broken: got %v, want an error that names the repo", err)
	}
}
