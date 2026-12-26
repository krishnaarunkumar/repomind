package github

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"repomind/internal/domain"
	"repomind/internal/gitread"
)

// FileChange is a file in a comparison. Hunks is nil when GitHub does not show
// the lines, as for large files.
type FileChange struct {
	domain.CommitFile
	Hunks []gitread.Hunk
	Blank map[int]bool // Added lines without text.
}

type apiFile struct {
	Name     string  `json:"filename"`
	Previous string  `json:"previous_filename"`
	Status   string  `json:"status"`
	Patch    *string `json:"patch"`
}

type apiCommit struct {
	SHA     string `json:"sha"`
	Parents []struct {
		SHA string `json:"sha"`
	} `json:"parents"`
	Commit struct {
		Message string `json:"message"`
		Author  struct {
			Name string    `json:"name"`
			Date time.Time `json:"date"`
		} `json:"author"`
	} `json:"commit"`
	Files []apiFile `json:"files"`
}

func (f apiFile) change() domain.CommitFile {
	c := domain.CommitFile{Path: clean(f.Name, 4096), Status: "modified"}
	switch f.Status {
	case "added", "copied":
		c.Status = "added"
	case "removed":
		c.Status = "deleted"
	case "renamed":
		c.Status, c.OldPath = "renamed", clean(f.Previous, 4096)
	}
	return c
}

func (a apiCommit) commit() domain.Commit {
	subject, _, _ := strings.Cut(a.Commit.Message, "\n")
	c := domain.Commit{Hash: a.SHA, Author: clean(a.Commit.Author.Name, 200), Time: a.Commit.Author.Date, Subject: clean(subject, 300), Files: []domain.CommitFile{}}
	seen := make(map[string]bool)
	for _, f := range a.Files {
		if ch := f.change(); ch.Path != "" && !seen[ch.Path] {
			seen[ch.Path] = true
			c.Files = append(c.Files, ch)
		}
	}
	c.FilesAll = len(c.Files)
	return c
}

func clean(s string, limit int) string {
	s = strings.ReplaceAll(strings.ToValidUTF8(s, "\uFFFD"), "\x00", "\uFFFD")
	for len(s) > limit {
		_, size := utf8.DecodeLastRuneInString(s[:limit])
		s = s[:limit-size]
	}
	return s
}

const maxCompared = 300 // GitHub lists no more files.

// Compare lists what changed from the commit where two versions parted. more
// is true when GitHub left files out.
func (c *Client) Compare(ctx context.Context, token, fullName, base, head string) (from domain.Commit, files []FileChange, more bool, err error) {
	var out struct {
		MergeBase apiCommit `json:"merge_base_commit"`
		Files     []apiFile `json:"files"`
	}
	path := "/repos/" + escape(fullName) + "/compare/" + url.PathEscape(base) + "..." + url.PathEscape(head) + "?per_page=1"
	if err := c.get(ctx, path, token, &out); err != nil {
		return from, nil, false, err
	}
	for _, f := range out.Files {
		change := FileChange{CommitFile: f.change()}
		if f.Patch != nil {
			change.Hunks, change.Blank = hunks(*f.Patch)
		} else if change.Status == "renamed" {
			change.Hunks = []gitread.Hunk{}
		}
		files = append(files, change)
	}
	return out.MergeBase.commit(), files, len(out.Files) >= maxCompared, nil
}

// Parent returns the first parent of a commit, or nothing for the first one.
func (c *Client) Parent(ctx context.Context, token, fullName, commit string) (string, error) {
	var out apiCommit
	if err := c.get(ctx, "/repos/"+escape(fullName)+"/commits/"+url.PathEscape(commit)+"?per_page=1", token, &out); err != nil {
		return "", err
	}
	if len(out.Parents) == 0 || !validSHA(out.Parents[0].SHA) {
		return "", nil
	}
	return out.Parents[0].SHA, nil
}

// hunks reads the changed lines of a patch, without the lines around them.
func hunks(patch string) ([]gitread.Hunk, map[int]bool) {
	blank := make(map[int]bool)
	out := []gitread.Hunk{}
	old, now := 0, 0
	var at *gitread.Hunk
	flush := func() {
		if at != nil {
			if at.OldCount == 0 {
				at.Old--
			}
			if at.NewCount == 0 {
				at.New--
			}
			out = append(out, *at)
			at = nil
		}
	}
	for _, line := range strings.Split(patch, "\n") {
		if strings.HasPrefix(line, "@@ ") {
			flush()
			fields := strings.Fields(line)
			if len(fields) < 3 {
				return nil, nil
			}
			start := func(s string) int {
				n, _, _ := strings.Cut(s[1:], ",")
				v, _ := strconv.Atoi(n)
				return max(v, 0)
			}
			old, now = start(fields[1]), start(fields[2])
			continue
		}
		if at == nil && (strings.HasPrefix(line, "-") || strings.HasPrefix(line, "+")) {
			at = &gitread.Hunk{Old: max(old, 1), New: max(now, 1)}
		}
		switch {
		case strings.HasPrefix(line, "-"):
			at.OldCount++
			old++
		case strings.HasPrefix(line, "+"):
			at.NewCount++
			blank[now] = strings.TrimSpace(line[1:]) == ""
			now++
		case strings.HasPrefix(line, "\\"): // No newline at the end of the file.
		default:
			flush()
			old++
			now++
		}
	}
	flush()
	return out, blank
}

const (
	historyCommits = 100
	// Without the app, GitHub allows 60 requests in an hour for one address.
	historyWithoutToken = 15
)

// History returns the newest commits that lead to head. known holds commits
// whose files need not be asked for again. The note says what is missing.
func (c *Client) History(ctx context.Context, fullName string, id int64, head string, known map[string]domain.Commit) ([]domain.Commit, string, error) {
	token, err := c.repositoryToken(ctx, fullName, id)
	if err != nil {
		return nil, "", err
	}
	var list []apiCommit
	if err := c.get(ctx, fmt.Sprintf("/repos/%s/commits?sha=%s&per_page=%d", escape(fullName), url.QueryEscape(head), historyCommits), token, &list); err != nil {
		return nil, "", err
	}
	note := ""
	if len(list) == historyCommits {
		note = fmt.Sprintf("Only the newest %d commits were read.", historyCommits)
	}
	limit := historyCommits
	if token == "" {
		limit = historyWithoutToken
	}
	var picked []apiCommit
	missing := 0
	for _, a := range list {
		if len(a.Parents) > 1 || !validSHA(a.SHA) {
			continue // The changes of a merge are in the commits it joins.
		}
		if _, ok := known[a.SHA]; !ok {
			if missing++; missing > limit {
				note = fmt.Sprintf("Only the newest %d commits were read, because the RepoMind app is not installed for this repository.", len(picked))
				break
			}
		}
		picked = append(picked, a)
	}
	out := make([]domain.Commit, len(picked))
	failed := make([]error, len(picked))
	var wait sync.WaitGroup
	slots := make(chan struct{}, 6)
	for i, a := range picked {
		if k, ok := known[a.SHA]; ok {
			out[i] = k
			continue
		}
		wait.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			var full apiCommit
			failed[i] = c.get(ctx, "/repos/"+escape(fullName)+"/commits/"+a.SHA, token, &full)
			out[i] = full.commit()
		})
	}
	wait.Wait()
	for i, err := range failed {
		switch {
		case err == nil:
		case errors.Is(err, ErrRateLimited) || errors.Is(err, ErrUnavailable):
			// A gap would make files look less changed than they are.
			return out[:i], fmt.Sprintf("Only the newest %d commits were read, because GitHub did not answer all requests.", i), nil
		default:
			return nil, "", err
		}
	}
	return out, note, nil
}
