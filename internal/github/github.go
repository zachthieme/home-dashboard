// Package github reads open issues, how much someone contributed each day,
// Markdown files and the latest release from a repository.
package github

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	perPage     = 100 // the most GitHub sends at once
	maxResponse = 16 << 20
)

// ErrRefused means GitHub answered, but won't show the repository. For a
// private one that is usually a missing, expired or too narrow token.
var ErrRefused = errors.New("GitHub refused")

// refusal is ErrRefused with the status GitHub gave, so that a 404 can be told
// apart from the others.
type refusal struct {
	code   int
	status string
}

func (r refusal) Error() string { return fmt.Sprintf("%v: %s", ErrRefused, r.status) }
func (r refusal) Unwrap() error { return ErrRefused }

// isMissing says whether err is GitHub answering 404.
func isMissing(err error) bool {
	var r refusal
	return errors.As(err, &r) && r.code == http.StatusNotFound
}

var repoName = regexp.MustCompile(`^[A-Za-z0-9-]+/[A-Za-z0-9._-]+$`)

// IsRepo says whether s looks like "owner/name".
func IsRepo(s string) bool { return repoName.MatchString(s) }

// ParseRepos reads "owner/name" entries separated by spaces.
func ParseRepos(s string) ([]string, error) {
	repos := strings.Fields(s)
	for _, r := range repos {
		if !repoName.MatchString(r) {
			return nil, fmt.Errorf("repository %q must look like owner/name", r)
		}
	}
	return repos, nil
}

// Issue is one open issue.
type Issue struct {
	Number int      `json:"number"`
	Title  string   `json:"title"`
	URL    string   `json:"url"`
	Labels []string `json:"labels"`
	Due    string   `json:"due,omitempty"` // its milestone's date, YYYY-MM-DD
}

// Issues is what a repository has open, newest first. More says that GitHub
// has further ones that aren't listed.
type Issues struct {
	Open []Issue `json:"open"`
	More bool    `json:"more"`
}

// Client reads from GitHub's API.
type Client struct {
	api, web, token string
	http            *http.Client

	mu    sync.Mutex
	files map[string]cached // by path, for Markdown
}

// New returns a client. Without a token it only sees public repositories.
func New(api, token string) *Client {
	return &Client{api: strings.TrimRight(api, "/"), web: "https://github.com", token: token, http: &http.Client{Timeout: 15 * time.Second}}
}

// call decodes what the API has at path into out.
func (c *Client) call(ctx context.Context, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.api+path, http.NoBody)
	if err != nil {
		return fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "home-dashboard")
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	res, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("call GitHub: %w", err)
	}
	defer func() { _ = res.Body.Close() }()
	switch res.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound:
		return refusal{res.StatusCode, res.Status}
	default:
		return fmt.Errorf("GitHub answered %s", res.Status)
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, maxResponse)).Decode(out); err != nil {
		return fmt.Errorf("decode answer: %w", err)
	}
	return nil
}

// LatestRelease is the tag of repo's latest release, as GitHub has it, which
// leaves out pre-releases and drafts.
func (c *Client) LatestRelease(ctx context.Context, repo string) (string, error) {
	var found struct {
		Tag string `json:"tag_name"`
	}
	if err := c.call(ctx, "/repos/"+repo+"/releases/latest", &found); err != nil {
		return "", fmt.Errorf("read the latest release of %s: %w", repo, err)
	}
	return found.Tag, nil
}

// Issues lists the open issues of repo ("owner/name"), without pull requests.
func (c *Client) Issues(ctx context.Context, repo string) (Issues, error) {
	var found []struct {
		Number      int       `json:"number"`
		Title       string    `json:"title"`
		PullRequest *struct{} `json:"pull_request"` // GitHub lists these as issues too
		Labels      []struct {
			Name string `json:"name"`
		} `json:"labels"`
		Milestone *struct {
			DueOn string `json:"due_on"`
		} `json:"milestone"`
	}
	if err := c.call(ctx, fmt.Sprintf("/repos/%s/issues?state=open&per_page=%d", repo, perPage), &found); err != nil {
		return Issues{}, fmt.Errorf("list issues of %s: %w", repo, err)
	}
	out := Issues{Open: []Issue{}, More: len(found) == perPage}
	for _, f := range found {
		if f.PullRequest != nil {
			continue
		}
		issue := Issue{Number: f.Number, Title: f.Title, Labels: []string{}, URL: fmt.Sprintf("https://github.com/%s/issues/%d", repo, f.Number)}
		for _, l := range f.Labels {
			issue.Labels = append(issue.Labels, l.Name)
		}
		if f.Milestone != nil {
			issue.Due, _, _ = strings.Cut(f.Milestone.DueOn, "T")
		}
		out.Open = append(out.Open, issue)
	}
	return out, nil
}

// Day is one square of the contribution graph. Level is GitHub's shade, 0 to 4.
type Day struct {
	Date  string `json:"date"`
	Count int    `json:"count"`
	Level int    `json:"level"`
}

// Contributions is the last year of someone's contribution graph, oldest first.
type Contributions struct {
	Total int   `json:"total"`
	Days  []Day `json:"days"`
}

var (
	dayCell = regexp.MustCompile(`<td[^>]*\bdata-date="[^>]*>`)
	dayTip  = regexp.MustCompile(`<tool-tip[^>]*\bfor="([^"]+)"[^>]*>\s*(No|[\d,]+) contribution`)
	attr    = regexp.MustCompile(`([\w-]+)="([^"]*)"`)
)

// Contributions reads the graph from login's public profile. The API would be
// tidier, but it leaves out private work in every repository the token can't
// see, and so gives a total that is too low without saying so.
func (c *Client) Contributions(ctx context.Context, login string) (Contributions, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.web+"/users/"+url.PathEscape(login)+"/contributions", http.NoBody)
	if err != nil {
		return Contributions{}, fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("User-Agent", "home-dashboard") // and no token: the page is public
	res, err := c.http.Do(req)
	if err != nil {
		return Contributions{}, fmt.Errorf("read contributions of %s: %w", login, err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return Contributions{}, fmt.Errorf("read contributions of %s: %s", login, res.Status)
	}
	page, err := io.ReadAll(io.LimitReader(res.Body, maxResponse))
	if err != nil {
		return Contributions{}, fmt.Errorf("read contributions of %s: %w", login, err)
	}
	return parseContributions(string(page))
}

// parseContributions fails on anything it doesn't expect, because a page that
// GitHub has changed must not turn into wrong numbers.
func parseContributions(page string) (Contributions, error) {
	counts := map[string]int{}
	for _, m := range dayTip.FindAllStringSubmatch(page, -1) {
		n := 0
		if m[2] != "No" {
			var err error
			if n, err = strconv.Atoi(strings.ReplaceAll(m[2], ",", "")); err != nil {
				return Contributions{}, fmt.Errorf("contribution count %q: %w", m[2], err)
			}
		}
		counts[m[1]] = n
	}
	out := Contributions{Days: []Day{}}
	for _, cell := range dayCell.FindAllString(page, -1) {
		at := map[string]string{}
		for _, m := range attr.FindAllStringSubmatch(cell, -1) {
			at[m[1]] = m[2]
		}
		count, found := counts[at["id"]]
		level, err := strconv.Atoi(at["data-level"])
		if _, badDate := time.Parse(time.DateOnly, at["data-date"]); !found || err != nil || badDate != nil || level < 0 || level > 4 {
			return Contributions{}, fmt.Errorf("GitHub's contribution page has changed: can't read %s", cell)
		}
		out.Days = append(out.Days, Day{at["data-date"], count, level})
		out.Total += count
	}
	if len(out.Days) == 0 {
		return Contributions{}, errors.New("GitHub's contribution page has changed: no days in it")
	}
	slices.SortFunc(out.Days, func(a, b Day) int { return strings.Compare(a.Date, b.Date) }) // the page goes by weekday
	return out, nil
}

// file is a file as GitHub's contents API describes it.
type file struct {
	Name     string `json:"name"`
	Path     string `json:"path"`
	Type     string `json:"type"`
	SHA      string `json:"sha"`
	Content  string `json:"content"`
	Encoding string `json:"encoding"`
}

// cached is a file's text, with the version it was read at.
type cached struct{ sha, text string }

func contentsPath(repo, path string) string {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	for i, p := range parts {
		parts[i] = url.PathEscape(p)
	}
	return fmt.Sprintf("/repos/%s/contents/%s", repo, strings.Join(parts, "/"))
}

// read returns the text of the file at path in repo.
func (c *Client) read(ctx context.Context, repo, path string) (cached, error) {
	var f file
	if err := c.call(ctx, contentsPath(repo, path), &f); err != nil {
		return cached{}, fmt.Errorf("read %s: %w", path, err)
	}
	if f.Type != "file" || f.Encoding != "base64" {
		return cached{}, fmt.Errorf("read %s: not a file GitHub sent whole", path)
	}
	b, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(f.Content, "\n", ""))
	if err != nil {
		return cached{}, fmt.Errorf("read %s: %w", path, err)
	}
	return cached{f.SHA, string(b)}, nil
}

// MarkdownFiles is what Markdown read from a folder of a repository.
type MarkdownFiles struct {
	Files map[string]string // text, by file name
	// At is where each of Files is, as a path relative to the folder: its name
	// for one in the folder, or such as "../CHANGELOG.md" for an extra file at
	// the top of the repo.
	At map[string]string
}

// relativeTo gives path (from the top of the repo) as a path relative to dir,
// for a path that is in dir or in a folder above it. Slashes at either end of
// either don't count.
func relativeTo(dir, path string) string {
	dir, path = strings.Trim(dir, "/"), strings.Trim(path, "/")
	if dir == "" {
		return path
	}
	if rest, ok := strings.CutPrefix(path, dir+"/"); ok {
		return rest
	}
	return strings.Repeat("../", strings.Count(dir, "/")+1) + path
}

// Markdown reads the Markdown files in dir of repo, and the extra files (such as
// "CHANGELOG.md" at the top), keyed by file name. An extra file replaces a file
// of the same name in dir. An extra file the repo doesn't have (GitHub answers
// 404) is left out of the result; any other failure to read one fails the whole
// call. A file in dir that hasn't changed since the last call isn't downloaded
// again.
func (c *Client) Markdown(ctx context.Context, repo, dir string, extra ...string) (MarkdownFiles, error) {
	var list []file
	if err := c.call(ctx, contentsPath(repo, dir), &list); err != nil {
		return MarkdownFiles{}, fmt.Errorf("list %s of %s: %w", dir, repo, err)
	}
	c.mu.Lock()
	known := c.files
	c.mu.Unlock()
	fresh := map[string]cached{}
	out := MarkdownFiles{Files: map[string]string{}, At: map[string]string{}}
	for _, f := range list {
		if f.Type != "file" || !strings.HasSuffix(f.Name, ".md") {
			continue
		}
		got, ok := known[f.Path]
		if !ok || got.sha != f.SHA {
			var err error
			if got, err = c.read(ctx, repo, f.Path); err != nil {
				return MarkdownFiles{}, err
			}
		}
		fresh[f.Path], out.Files[f.Name], out.At[f.Name] = got, got.text, f.Name
	}
	for _, p := range extra {
		got, err := c.read(ctx, repo, p)
		if isMissing(err) {
			continue
		}
		if err != nil {
			return MarkdownFiles{}, err
		}
		_, name, _ := strings.Cut("/"+p, "/")
		if i := strings.LastIndex(name, "/"); i >= 0 {
			name = name[i+1:]
		}
		out.Files[name], out.At[name] = got.text, relativeTo(dir, p)
	}
	c.mu.Lock()
	c.files = fresh
	c.mu.Unlock()
	return out, nil
}
