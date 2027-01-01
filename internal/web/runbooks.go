package web

import (
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// EnableRunbooks turns on the Runbooks page. dir holds Markdown files, and is
// used until SetRunbooks is called (it may be empty); source is the web address
// of their folder, for the links in them that leave it.
func (s *Server) EnableRunbooks(dir, source string) {
	s.runbooksOn, s.runbooks, s.runbookSource = true, dir, source
}

// SetRunbooks gives the runbooks as read from elsewhere, such as GitHub: file
// name to Markdown. From then on the folder isn't read.
func (s *Server) SetRunbooks(files map[string]string) {
	s.mu.Lock()
	s.fetched = files
	s.mu.Unlock()
}

// SetChangelog gives the dashboard's own changelog, as Markdown.
func (s *Server) SetChangelog(text string) {
	_, s.changelog, _ = strings.Cut(strings.TrimSpace(text), "\n") // without the title
	s.changelog = strings.TrimSpace(s.changelog)
}

// Runbook is one file.
type Runbook struct {
	Name  string `json:"name"` // without .md
	Title string `json:"title"`
	Text  string `json:"text"` // Markdown, without the title
}

// readRunbooks reads the folder each time, so an update to a mounted ConfigMap
// shows without a restart.
func readRunbooks(dir string) ([]Runbook, error) {
	files, err := filepath.Glob(filepath.Join(dir, "*.md"))
	if err != nil {
		return nil, err
	}
	texts := map[string]string{}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			return nil, err
		}
		texts[filepath.Base(f)] = string(b)
	}
	return parseRunbooks(texts), nil
}

// parseRunbooks turns Markdown files, by file name, into runbooks sorted by title.
func parseRunbooks(texts map[string]string) []Runbook {
	books := []Runbook{}
	for file, text := range texts {
		if !strings.HasSuffix(file, ".md") {
			continue
		}
		name := strings.TrimSuffix(file, ".md")
		text = strings.TrimSpace(text)
		title := name
		if t, ok := strings.CutPrefix(text, "# "); ok {
			title, text, _ = strings.Cut(t, "\n")
		}
		books = append(books, Runbook{name, strings.TrimSpace(title), strings.TrimSpace(text)})
	}
	slices.SortFunc(books, func(a, b Runbook) int { return strings.Compare(strings.ToLower(a.Title), strings.ToLower(b.Title)) })
	return books
}

// Two files in the folder aren't runbooks: the one shown before a runbook is
// picked (Git hosts show it on the folder, too), and the lab's changelog.
const (
	introName   = "README"
	changesName = "CHANGELOG"
)

// take removes the named file from books and returns it, or nil.
func take(books []Runbook, name string) (*Runbook, []Runbook) {
	i := slices.IndexFunc(books, func(b Runbook) bool { return b.Name == name })
	if i < 0 {
		return nil, books
	}
	b := books[i]
	return &b, slices.Delete(books, i, i+1)
}

func (s *Server) runbookList(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	fetched := s.fetched
	s.mu.Unlock()
	var books []Runbook
	switch {
	case fetched != nil:
		books = parseRunbooks(fetched)
	case s.runbooks != "":
		var err error
		if books, err = readRunbooks(s.runbooks); err != nil {
			slog.Warn("read runbooks", "err", err)
			problem(w, http.StatusInternalServerError, "The runbooks can't be read.")
			return
		}
	default:
		problem(w, http.StatusServiceUnavailable, "The runbooks haven't been read from GitHub yet.")
		return
	}
	intro, books := take(books, introName)
	lab, books := take(books, changesName)
	changes := []Runbook{}
	if lab != nil {
		lab.Title = "Changes to the lab"
		changes = append(changes, *lab)
	}
	if s.changelog != "" {
		changes = append(changes, Runbook{"dashboard-changes", "Changes to this dashboard", s.changelog})
	}
	s.mu.Lock()
	repos := slices.Clone(s.repos)
	s.mu.Unlock()
	reply(w, http.StatusOK, struct {
		Source  string    `json:"source"`
		Intro   *Runbook  `json:"intro"` // null without a README
		Books   []Runbook `json:"books"`
		Changes []Runbook `json:"changes"`
		Repos   []Repo    `json:"repos"` // their open issues
	}{s.runbookSource, intro, books, changes, repos})
}
