// Package github reads open issues, and how much someone contributed each day.
package github

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
)

const (
	perPage     = 100 // the most GitHub sends at once
	maxResponse = 16 << 20
)

// ErrRefused means GitHub answered, but won't show the repository. For a
// private one that is usually a missing, expired or too narrow token.
var ErrRefused = errors.New("GitHub refused")

var repoName = regexp.MustCompile(`^[A-Za-z0-9-]+/[A-Za-z0-9._-]+$`)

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
	base, token string
	http        *http.Client
}

// New returns a client. Without a token it only sees public repositories.
func New(base, token string) *Client {
	return &Client{base: strings.TrimRight(base, "/"), token: token, http: &http.Client{Timeout: 15 * time.Second}}
}

// call decodes the answer to one request into out.
func (c *Client) call(ctx context.Context, method, path string, body []byte, out any) error {
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, bytes.NewReader(body))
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
		return fmt.Errorf("%w: %s", ErrRefused, res.Status)
	default:
		return fmt.Errorf("GitHub answered %s", res.Status)
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, maxResponse)).Decode(out); err != nil {
		return fmt.Errorf("decode answer: %w", err)
	}
	return nil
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
	if err := c.call(ctx, http.MethodGet, fmt.Sprintf("/repos/%s/issues?state=open&per_page=%d", repo, perPage), nil, &found); err != nil {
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

const contributionsQuery = `query($login: String!) { user(login: $login) { contributionsCollection { contributionCalendar {
	totalContributions weeks { contributionDays { date contributionCount contributionLevel } } } } } }`

var levels = map[string]int{"FIRST_QUARTILE": 1, "SECOND_QUARTILE": 2, "THIRD_QUARTILE": 3, "FOURTH_QUARTILE": 4}

// Contributions reads the graph on login's profile. It needs a token.
func (c *Client) Contributions(ctx context.Context, login string) (Contributions, error) {
	query, err := json.Marshal(map[string]any{"query": contributionsQuery, "variables": map[string]string{"login": login}})
	if err != nil {
		return Contributions{}, fmt.Errorf("build query: %w", err)
	}
	var found struct {
		Data struct {
			User *struct {
				Collection struct {
					Calendar struct {
						Total int `json:"totalContributions"`
						Weeks []struct {
							Days []struct {
								Date  string `json:"date"`
								Count int    `json:"contributionCount"`
								Level string `json:"contributionLevel"`
							} `json:"contributionDays"`
						} `json:"weeks"`
					} `json:"contributionCalendar"`
				} `json:"contributionsCollection"`
			} `json:"user"`
		} `json:"data"`
	}
	if err := c.call(ctx, http.MethodPost, "/graphql", query, &found); err != nil {
		return Contributions{}, fmt.Errorf("read contributions of %s: %w", login, err)
	}
	if found.Data.User == nil { // GraphQL reports errors with a 200
		return Contributions{}, fmt.Errorf("read contributions of %s: %w: no such user in the answer", login, ErrRefused)
	}
	cal := found.Data.User.Collection.Calendar
	out := Contributions{Total: cal.Total, Days: []Day{}}
	for _, w := range cal.Weeks {
		for _, d := range w.Days {
			out.Days = append(out.Days, Day{d.Date, d.Count, levels[d.Level]})
		}
	}
	return out, nil
}
