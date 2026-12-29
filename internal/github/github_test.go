package github

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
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
	answer := `{"data":{"user":{"contributionsCollection":{"contributionCalendar":{"totalContributions":7,"weeks":[
		{"contributionDays":[{"date":"2026-12-26","contributionCount":0,"contributionLevel":"NONE"}]},
		{"contributionDays":[{"date":"2026-12-27","contributionCount":7,"contributionLevel":"FOURTH_QUARTILE"}]}]}}}}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/graphql" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(answer))
	}))
	defer srv.Close()
	c := New(srv.URL, "secret")
	want := Contributions{Total: 7, Days: []Day{{"2026-12-26", 0, 0}, {"2026-12-27", 7, 4}}}
	if got, err := c.Contributions(t.Context(), "me"); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, %v", got, err)
	}
	answer = `{"data":{"user":null},"errors":[{"message":"no"}]}`
	if _, err := c.Contributions(t.Context(), "me"); !errors.Is(err, ErrRefused) {
		t.Errorf("an error in a 200 answer: got %v", err)
	}
}
