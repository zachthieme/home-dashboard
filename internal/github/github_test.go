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
	if err != nil || !reflect.DeepEqual(got, map[string]string{"a.md": "# A\n\nDo v1", "CHANGELOG.md": "# Changelog"}) {
		t.Fatalf("got %q, %v", got, err)
	}
	if _, err := c.Markdown(t.Context(), "me/lab", "runbooks", "CHANGELOG.md"); err != nil || reads["/repos/me/lab/contents/runbooks/a.md"] != 1 {
		t.Errorf("an unchanged file was downloaded again (%d reads), %v", reads["/repos/me/lab/contents/runbooks/a.md"], err)
	}
	sha = "v2"
	if got, err := c.Markdown(t.Context(), "me/lab", "runbooks"); err != nil || got["a.md"] != "# A\n\nDo v2" {
		t.Errorf("a changed file: %q, %v", got, err)
	}
	if _, err := New(srv.URL, "wrong").Markdown(t.Context(), "me/lab", "runbooks"); !errors.Is(err, ErrRefused) {
		t.Errorf("without access: %v, want ErrRefused", err)
	}
}
