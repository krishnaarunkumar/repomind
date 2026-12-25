package indexer

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"repomind/internal/analyzer"
	"repomind/internal/domain"
	"repomind/internal/resolver"
	"repomind/internal/scanner"
	"repomind/internal/store/sqlite"
)

type Indexer interface {
	Index(ctx context.Context, repo domain.Repo, mode domain.IndexMode, progress func(phase string, done, total, changed int)) (domain.IndexSummary, error)
}

type Options struct {
	Store        *sqlite.Store
	Registry     *analyzer.Registry
	Scanner      scanner.Scanner
	Resolver     resolver.Resolver
	MaxFileBytes int64
	Workers      int
}

type Service struct {
	store        *sqlite.Store
	registry     *analyzer.Registry
	scanner      scanner.Scanner
	resolver     resolver.Resolver
	maxFileBytes int64
	workers      int
}

func New(opts Options) *Service {
	workers := opts.Workers
	if workers <= 0 {
		workers = 4
	}
	maxFileBytes := opts.MaxFileBytes
	if maxFileBytes <= 0 {
		maxFileBytes = 2 << 20
	}
	sc := opts.Scanner
	if sc == nil {
		sc = scanner.New()
	}
	res := opts.Resolver
	if res == nil {
		res = resolver.New()
	}
	return &Service{
		store: opts.Store, registry: opts.Registry, scanner: sc, resolver: res,
		maxFileBytes: maxFileBytes, workers: workers,
	}
}

type parseOutcome struct {
	index  int
	cand   scanner.Candidate
	result *domain.ParseResult
	err    error
}

func (s *Service) Index(ctx context.Context, repo domain.Repo, mode domain.IndexMode, progress func(phase string, done, total, changed int)) (domain.IndexSummary, error) {
	started := time.Now()
	if mode != domain.IndexFull && mode != domain.IndexIncremental {
		mode = domain.IndexIncremental
	}
	if progress == nil {
		progress = func(string, int, int, int) {}
	}
	summary := domain.IndexSummary{RepoID: repo.ID, Mode: mode}
	if err := s.store.SetRepoStatus(ctx, repo.ID, "indexing"); err != nil {
		return summary, err
	}
	fail := func(err error) (domain.IndexSummary, error) {
		_ = s.store.SetRepoIndexError(context.Background(), repo.ID, err.Error())
		return summary, err
	}

	modulePath, _ := readModulePath(repo.Path)
	progress("scanning", 0, 0, 0)
	candidates, err := s.scanner.Scan(ctx, repo.Path, scanner.Options{MaxFileBytes: s.maxFileBytes})
	if err != nil {
		return fail(fmt.Errorf("scan repository: %w", err))
	}
	existing, err := s.store.ListFiles(ctx, repo.ID)
	if err != nil {
		return fail(err)
	}
	existingByRel := make(map[string]domain.FileMeta, len(existing))
	for _, f := range existing {
		existingByRel[f.RelPath] = f
	}
	candidateByRel := make(map[string]scanner.Candidate, len(candidates))
	for _, c := range candidates {
		candidateByRel[c.RelPath] = c
	}

	var toParse []scanner.Candidate
	skipped := 0
	for _, c := range candidates {
		prev, exists := existingByRel[c.RelPath]
		if mode == domain.IndexIncremental && exists && prev.ContentHash == c.Hash {
			skipped++
			continue
		}
		toParse = append(toParse, c)
	}
	summary.FilesTotal = len(candidates)
	summary.FilesSkipped = skipped
	summary.FilesChanged = len(toParse)
	progress("parsing", 0, len(toParse), len(toParse))

	outcomes := make(chan parseOutcome, s.workers)
	jobs := make(chan struct {
		idx  int
		cand scanner.Candidate
	})
	workerCtx, cancelWorkers := context.WithCancel(ctx)
	defer cancelWorkers()
	for i := 0; i < s.workers; i++ {
		go func() {
			for job := range jobs {
				if workerCtx.Err() != nil {
					return
				}
				cand := job.cand
				result, parseErr := s.parseFile(workerCtx, repo.ID, modulePath, cand)
				select {
				case outcomes <- parseOutcome{index: job.idx, cand: cand, result: result, err: parseErr}:
				case <-workerCtx.Done():
					return
				}
			}
		}()
	}
	go func() {
		defer close(jobs)
		for i, c := range toParse {
			select {
			case jobs <- struct {
				idx  int
				cand scanner.Candidate
			}{idx: i, cand: c}:
			case <-workerCtx.Done():
				return
			}
		}
	}()

	pending := make(map[int]parseOutcome)
	done := 0
	flush := func(expected int) (int, error) {
		for {
			out, ok := pending[expected]
			if !ok {
				return expected, nil
			}
			delete(pending, expected)
			meta := domain.FileMeta{
				RelPath: out.cand.RelPath, Language: out.cand.Language, ContentHash: out.cand.Hash,
				SizeBytes: out.cand.SizeBytes, LineCount: out.cand.LineCount, ParseStatus: "parsed",
			}
			parseResult := out.result
			if out.err != nil {
				summary.FilesFailed++
				meta.ParseStatus = "error"
				parseResult = nil
			}
			if _, err := s.store.SaveFileAnalysis(ctx, repo.ID, meta, parseResult); err != nil {
				return expected, err
			}
			done++
			expected++
			progress("parsing", done, len(toParse), len(toParse))
		}
	}
	expected := 0
	for done < len(toParse) {
		select {
		case <-ctx.Done():
			cancelWorkers()
			return fail(ctx.Err())
		case out := <-outcomes:
			pending[out.index] = out
			var err error
			expected, err = flush(expected)
			if err != nil {
				cancelWorkers()
				return fail(err)
			}
		}
	}

	// Delete files that are no longer candidates (removed, excluded or too large).
	for _, f := range existing {
		if _, stillPresent := candidateByRel[f.RelPath]; stillPresent {
			continue
		}
		if err := s.store.DeleteFile(ctx, f.ID); err != nil {
			return fail(err)
		}
		summary.FilesRemoved++
	}

	if len(toParse) > 0 || summary.FilesRemoved > 0 {
		if err := s.store.LinkParents(ctx, repo.ID); err != nil {
			return fail(fmt.Errorf("link parent symbols: %w", err))
		}
		progress("resolving", done, len(toParse), len(toParse))
		resolution, err := s.resolveRepo(ctx, repo, modulePath)
		if err != nil {
			return fail(fmt.Errorf("resolve relationships: %w", err))
		}
		if err := s.store.SaveResolution(ctx, repo.ID, resolution); err != nil {
			return fail(err)
		}
		summary.Edges = len(resolution.Edges)
		summary.UnresolvedCalls = resolution.UnresolvedCalls
		summary.ExternalCalls = resolution.ExternalCalls
		for _, e := range resolution.Edges {
			if e.Confidence == domain.ConfidenceConfirmed {
				summary.ConfirmedEdges++
			} else {
				summary.UncertainEdges++
			}
		}
		symbols, err := s.store.SymbolsByRepo(ctx, repo.ID)
		if err != nil {
			return fail(err)
		}
		summary.Symbols = len(symbols)
	} else {
		symbols, err := s.store.SymbolsByRepo(ctx, repo.ID)
		if err != nil {
			return fail(err)
		}
		summary.Symbols = len(symbols)
		edges, err := s.store.EdgesByRepo(ctx, repo.ID)
		if err != nil {
			return fail(err)
		}
		summary.Edges = len(edges)
		for _, e := range edges {
			if e.Confidence == domain.ConfidenceConfirmed {
				summary.ConfirmedEdges++
			} else {
				summary.UncertainEdges++
			}
		}
		calls, err := s.store.CallSitesByRepo(ctx, repo.ID)
		if err != nil {
			return fail(err)
		}
		for _, c := range calls {
			switch c.Resolution {
			case domain.CallUnresolved:
				summary.UnresolvedCalls++
			case domain.CallExternal:
				summary.ExternalCalls++
			}
		}
	}

	commit := gitCommit(ctx, repo.Path)
	now := time.Now().UTC()
	if err := s.store.MarkRepoIndexed(ctx, repo.ID, commit, now); err != nil {
		return fail(err)
	}
	summary.Commit = commit
	summary.DurationMS = time.Since(started).Milliseconds()
	progress("done", done, len(toParse), len(toParse))
	return summary, nil
}

func (s *Service) parseFile(ctx context.Context, repoID int64, modulePath string, cand scanner.Candidate) (*domain.ParseResult, error) {
	a, ok := s.registry.AnalyzerFor(cand.Language)
	if !ok {
		return nil, fmt.Errorf("no analyzer for language %q", cand.Language)
	}
	f, err := os.Open(cand.AbsPath)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	content, err := io.ReadAll(io.LimitReader(f, s.maxFileBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(content)) > s.maxFileBytes {
		return nil, fmt.Errorf("file exceeds max size of %d bytes", s.maxFileBytes)
	}
	return a.Parse(ctx, domain.FileInput{
		RepoID: repoID, RelPath: cand.RelPath, Language: cand.Language, Content: content, ModulePath: modulePath,
	})
}

func (s *Service) resolveRepo(ctx context.Context, repo domain.Repo, modulePath string) (domain.Resolution, error) {
	files, err := s.store.ListFiles(ctx, repo.ID)
	if err != nil {
		return domain.Resolution{}, err
	}
	symbols, err := s.store.SymbolsByRepo(ctx, repo.ID)
	if err != nil {
		return domain.Resolution{}, err
	}
	imports, err := s.store.ImportsByRepo(ctx, repo.ID)
	if err != nil {
		return domain.Resolution{}, err
	}
	calls, err := s.store.CallSitesByRepo(ctx, repo.ID)
	if err != nil {
		return domain.Resolution{}, err
	}
	return s.resolver.Resolve(ctx, resolver.Input{
		RepoID: repo.ID, RepoPath: repo.Path, ModulePath: modulePath,
		Files: files, Symbols: symbols, Imports: imports, Calls: calls,
	})
}

func readModulePath(root string) (string, error) {
	f, err := os.Open(filepath.Join(root, "go.mod"))
	if err != nil {
		return "", err
	}
	defer f.Close()
	sc := bufio.NewScanner(io.LimitReader(f, 256*1024))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if strings.HasPrefix(line, "module ") {
			mod := strings.TrimSpace(strings.TrimPrefix(line, "module "))
			mod = strings.Trim(mod, `"'`)
			if i := strings.Index(mod, "//"); i >= 0 {
				mod = strings.TrimSpace(mod[:i])
			}
			return mod, nil
		}
	}
	if err := sc.Err(); err != nil {
		return "", err
	}
	return "", errors.New("module directive not found")
}

func gitCommit(ctx context.Context, repoPath string) string {
	cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, "git", "-C", repoPath, "rev-parse", "HEAD")
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}
