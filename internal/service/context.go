package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"repomind/internal/contextpack"
	"repomind/internal/domain"
)

type ContextQuery struct {
	Task      string
	Budget    int
	Symbol    string // Optional places to start from.
	File      string
	Languages []string
}

const (
	maxTask         = 4000
	commitsPerFile  = 3
	maxFetchedFiles = 40 // From GitHub, for one pack.
)

var errChanged = errors.New("the file changed after it was indexed")

// Context chooses the code that matters for a task.
func (s *Service) Context(ctx context.Context, t Target, q ContextQuery) (domain.ContextPack, error) {
	started := time.Now()
	none := domain.ContextPack{}
	q.Task = strings.TrimSpace(q.Task)
	if q.Task == "" {
		return none, invalid("missing_task", "describe the task")
	}
	if utf8.RuneCountInString(q.Task) > maxTask {
		return none, invalid("invalid_task", "the task may have at most 4000 characters")
	}
	if err := between("token_budget", q.Budget, contextpack.MinBudget, contextpack.MaxBudget); err != nil {
		return none, err
	}
	known := s.registry.Extensions()
	for _, l := range q.Languages {
		found := false
		for _, k := range known {
			found = found || k == l
		}
		if !found {
			return none, invalid("invalid_language", "unknown language "+l)
		}
	}
	repo, err := s.Repository(ctx, t.Who, t.Repository)
	if err != nil {
		return none, err
	}
	rev, err := s.revision(ctx, t)
	if err != nil {
		return none, err
	}
	g, err := s.impactGraph(ctx, rev)
	if err != nil {
		return none, err
	}
	files, err := s.store.Files(ctx, rev.ID)
	if err != nil {
		return none, err
	}
	in := contextpack.Input{Task: contextpack.ParseTask(q.Task), Graph: g, Files: files, Languages: q.Languages, Focus: make(map[int64]bool)}
	if q.Symbol != "" {
		sym, err := s.symbol(ctx, rev, q.Symbol)
		if err != nil {
			return none, err
		}
		in.Focus[sym.ID] = true
	}
	if q.File != "" {
		if !slices.ContainsFunc(files, func(f domain.FileMeta) bool { return f.RelPath == q.File }) {
			return none, missing("file")
		}
		g.Symbols(func(sym domain.Symbol) {
			if sym.File == q.File && sym.ParentSymbolID == nil {
				in.Focus[sym.ID] = true
			}
		})
	}
	if in.InCode, in.InFile, err = s.store.WordsInCode(ctx, rev.ID, in.Task.Stems()); err != nil {
		return none, err
	}
	var failed error
	in.Together = func(file string) map[string]float64 {
		h, err := s.store.History(ctx, repo.ID, rev.ID, file, 1)
		if err != nil {
			failed = err
		}
		out := make(map[string]float64)
		for _, o := range h.ChangedTogether {
			out[o.Path] = float64(o.Together) / float64(max(h.Total, 4)) // One or two commits prove little.
		}
		return out
	}
	if err := s.addMeaning(ctx, repo, rev, q.Task, &in); err != nil {
		return none, err
	}
	source, done := s.source(ctx, t.Who, repo, rev, files)
	defer done()
	pack, err := contextpack.Build(ctx, in, contextpack.Request{
		Task: q.Task, Budget: q.Budget, Commit: rev.Commit, Name: repo.Name, Source: source,
		CommitsOf: func(file string) []domain.Commit {
			h, err := s.store.History(ctx, repo.ID, rev.ID, file, commitsPerFile)
			if err != nil {
				failed = err
			}
			return h.Commits
		},
	})
	if err = errors.Join(err, failed); err != nil {
		return none, err
	}
	pack.RepositoryID, pack.RevisionID, pack.DurationMS = repo.ID, rev.ID, time.Since(started).Milliseconds()
	return pack, s.store.RecordContextPack(ctx, repo.ID, pack)
}

// source reads files as they were indexed. RepoMind stores no source code, so
// it comes from the disk or from GitHub, and is compared with the hash.
func (s *Service) source(ctx context.Context, who Actor, repo domain.Repo, rev domain.Revision, files []domain.FileMeta) (contextpack.Source, func()) {
	hashes := make(map[string]string, len(files))
	for _, f := range files {
		hashes[f.RelPath] = f.ContentHash
	}
	type loaded struct {
		lines []string
		err   error
	}
	cache := make(map[string]loaded)
	read := func(string) ([]byte, error) { return nil, os.ErrNotExist }
	done := func() {}
	if repo.Provider == domain.ProviderLocal {
		if root, err := os.OpenRoot(repo.Path); err == nil {
			read = func(name string) ([]byte, error) { return readSource(root, name) }
			done = func() { _ = root.Close() }
		}
	} else {
		read = func(name string) ([]byte, error) {
			if len(cache) >= maxFetchedFiles {
				return nil, errors.New("too many files for one answer")
			}
			raw, err := s.hub.client.File(ctx, who.token, repo.Path, name, rev.Commit)
			return raw, s.refused(ctx, who, err)
		}
	}
	return func(_ context.Context, name string) ([]string, error) {
		if l, ok := cache[name]; ok {
			return l.lines, l.err
		}
		var l loaded
		raw, err := read(name)
		sum := sha256.Sum256(raw)
		switch {
		case err != nil:
			l.err = err
		case hex.EncodeToString(sum[:]) != hashes[name]:
			l.err = errChanged
		default:
			text := strings.ReplaceAll(strings.ToValidUTF8(string(raw), "\uFFFD"), "\r\n", "\n")
			l.lines = strings.Split(strings.TrimSuffix(text, "\n"), "\n")
		}
		cache[name] = l
		return l.lines, l.err
	}, done
}
