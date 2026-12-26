// Package indexer turns a source directory into an index snapshot.
package indexer

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"repomind/internal/analyzer"
	"repomind/internal/domain"
	"repomind/internal/resolver"
	"repomind/internal/sandbox"
	"repomind/internal/scanner"
)

type Store interface {
	Files(ctx context.Context, revisionID int64) ([]domain.FileMeta, error)
	CachedAnalyses(ctx context.Context, repoID int64, keys []string) (map[string]*domain.ParseResult, error)
	CacheAnalysis(ctx context.Context, repoID int64, key string, result *domain.ParseResult) error
	SaveSnapshot(ctx context.Context, v domain.Revision, snap domain.Snapshot, keep int) (domain.Revision, error)
}

type Options struct {
	Store         Store
	Registry      *analyzer.Registry
	Sandbox       sandbox.Sandbox
	MaxFileBytes  int64
	Workers       int
	KeepRevisions int
}

type Service struct {
	opts     Options
	scanner  *scanner.Scanner
	resolver *resolver.StaticResolver
	versions map[string]string
}

func New(opts Options) *Service {
	if opts.Workers <= 0 {
		opts.Workers = 4
	}
	if opts.MaxFileBytes <= 0 {
		opts.MaxFileBytes = 2 << 20
	}
	if opts.KeepRevisions <= 0 {
		opts.KeepRevisions = 5
	}
	versions := make(map[string]string)
	for _, d := range opts.Registry.Descriptors() {
		versions[d.Language] = d.Version
	}
	return &Service{opts: opts, scanner: scanner.New(), resolver: resolver.New(), versions: versions}
}

// Progress receives the phase and the number of files done, in total, and
// changed. It may be called from several goroutines, but never concurrently.
type Progress func(phase string, done, total, changed int)

// Index builds and publishes a snapshot of repo. The previous snapshot stays
// current until the new one is complete.
func (s *Service) Index(ctx context.Context, repo domain.Repo, mode domain.IndexMode, progress Progress) (domain.IndexSummary, error) {
	started := time.Now()
	if progress == nil {
		progress = func(string, int, int, int) {}
	}
	summary := domain.IndexSummary{RepoID: repo.ID, Mode: mode}
	progress("scanning", 0, 0, 0)
	modulePath, _ := readModulePath(repo.Path) // Absent in most repositories.
	scan, err := s.scanner.Scan(ctx, repo.Path, scanner.Options{MaxFileBytes: s.opts.MaxFileBytes, Extensions: s.opts.Registry.Extensions()})
	if err != nil {
		return summary, fmt.Errorf("scan repository: %w", err)
	}
	summary.FilesTotal = len(scan.Files)
	summary.Commit = gitCommit(ctx, repo.Path)
	if summary.FilesRemoved, err = s.countRemoved(ctx, repo, scan.Files); err != nil {
		return summary, err
	}

	keys := make([]string, len(scan.Files))
	for i, c := range scan.Files {
		keys[i] = s.cacheKey(c, modulePath)
	}
	cached := map[string]*domain.ParseResult{}
	if mode != domain.IndexFull {
		if cached, err = s.opts.Store.CachedAnalyses(ctx, repo.ID, keys); err != nil {
			return summary, fmt.Errorf("load earlier analyses: %w", err)
		}
	}
	files := make([]analysedFile, len(scan.Files))
	var todo []int
	for i, c := range scan.Files {
		files[i] = analysedFile{
			meta: domain.FileMeta{
				RelPath: c.RelPath, Language: c.Language, ContentHash: c.Hash,
				SizeBytes: c.SizeBytes, LineCount: c.LineCount, ParseStatus: domain.ParseStatusParsed,
			},
			result: cached[keys[i]],
		}
		if files[i].result == nil {
			todo = append(todo, i)
		}
	}
	summary.FilesChanged = len(todo)
	summary.FilesSkipped = len(files) - len(todo)

	diagnostics := make([]domain.Diagnostic, 0, len(scan.Skipped))
	for _, skip := range scan.Skipped {
		diagnostics = append(diagnostics, domain.Diagnostic{File: skip.RelPath, Severity: "warning", Code: skip.Code, Message: skip.Message})
	}
	failures, err := s.analyse(ctx, repo.ID, modulePath, scan.Files, keys, todo, files, progress)
	if err != nil {
		return summary, err
	}
	summary.FilesFailed = len(failures)
	diagnostics = append(diagnostics, failures...)
	for i := range diagnostics {
		clean(&diagnostics[i].File, &diagnostics[i].Message)
	}

	progress("resolving", len(todo), len(todo), len(todo))
	snap := assemble(files)
	snap.Diagnostics = diagnostics
	counts, err := s.resolve(ctx, modulePath, &snap)
	if err != nil {
		return summary, fmt.Errorf("resolve relationships: %w", err)
	}

	progress("saving", len(todo), len(todo), len(todo))
	revision, err := s.opts.Store.SaveSnapshot(ctx, domain.Revision{
		RepoID: repo.ID, Commit: summary.Commit, TreeHash: treeHash(snap.Files), Counts: counts, Languages: languages(snap.Files),
	}, snap, s.opts.KeepRevisions)
	if err != nil {
		return summary, fmt.Errorf("save index: %w", err)
	}
	summary.RevisionID, summary.Counts = revision.ID, counts
	summary.DurationMS = time.Since(started).Milliseconds()
	progress("done", len(todo), len(todo), len(todo))
	return summary, nil
}

func (s *Service) countRemoved(ctx context.Context, repo domain.Repo, current []scanner.Candidate) (int, error) {
	if repo.Revision == nil {
		return 0, nil
	}
	previous, err := s.opts.Store.Files(ctx, repo.Revision.ID)
	if err != nil {
		return 0, fmt.Errorf("load previous files: %w", err)
	}
	present := make(map[string]bool, len(current))
	for _, c := range current {
		present[c.RelPath] = true
	}
	removed := 0
	for _, f := range previous {
		if !present[f.RelPath] {
			removed++
		}
	}
	return removed, nil
}

// cacheKey covers everything a parse result depends on.
func (s *Service) cacheKey(c scanner.Candidate, modulePath string) string {
	sum := sha256.Sum256([]byte(strings.Join([]string{c.Language, s.versions[c.Language], modulePath, c.RelPath, c.Hash}, "\x00")))
	return hex.EncodeToString(sum[:])
}

// analyse fills in files[i].result for every i in todo. A file that cannot be
// analysed becomes a diagnostic; only infrastructure failures end the run.
func (s *Service) analyse(ctx context.Context, repoID int64, modulePath string, candidates []scanner.Candidate, keys []string,
	todo []int, files []analysedFile, progress Progress) ([]domain.Diagnostic, error) {
	progress("parsing", 0, len(todo), len(todo))
	if len(todo) == 0 {
		return nil, nil
	}
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	queue := make(chan int)
	go func() {
		defer close(queue)
		for _, i := range todo {
			select {
			case queue <- i:
			case <-ctx.Done():
				return
			}
		}
	}()
	var (
		wg       sync.WaitGroup
		mu       sync.Mutex
		done     int
		failures = make(map[int]domain.Diagnostic)
	)
	for range min(s.opts.Workers, len(todo)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var session sandbox.Session
			defer func() {
				if session != nil {
					_ = session.Close()
				}
			}()
			for i := range queue {
				if session == nil {
					var err error
					if session, err = s.opts.Sandbox.Open(ctx); err != nil {
						cancel(fmt.Errorf("start analyzer sandbox: %w", err))
						return
					}
				}
				result, err := s.parseFile(ctx, session, modulePath, candidates[i])
				if ctx.Err() != nil {
					return
				}
				if errors.Is(err, sandbox.ErrSession) {
					// The file broke its process. Carry on with a new one.
					_ = session.Close()
					session = nil
				}
				if err == nil {
					cleanResult(result)
					if err := s.opts.Store.CacheAnalysis(ctx, repoID, keys[i], result); err != nil {
						cancel(fmt.Errorf("store analysis: %w", err))
						return
					}
				}
				mu.Lock()
				if err != nil {
					files[i].meta.ParseStatus = domain.ParseStatusError
					failures[i] = domain.Diagnostic{File: candidates[i].RelPath, Severity: "error", Code: "parse_failed", Message: err.Error()}
				} else {
					files[i].result = result
				}
				done++
				progress("parsing", done, len(todo), len(todo))
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if ctx.Err() != nil {
		return nil, context.Cause(ctx)
	}
	out := make([]domain.Diagnostic, 0, len(failures))
	for _, i := range todo {
		if d, ok := failures[i]; ok {
			out = append(out, d)
		}
	}
	return out, nil
}

func (s *Service) parseFile(ctx context.Context, session sandbox.Session, modulePath string, c scanner.Candidate) (*domain.ParseResult, error) {
	f, err := os.Open(c.AbsPath)
	if err != nil {
		return nil, errors.New("the file could not be opened")
	}
	defer f.Close()
	content, err := io.ReadAll(io.LimitReader(f, s.opts.MaxFileBytes+1))
	if err != nil {
		return nil, errors.New("the file could not be read")
	}
	sum := sha256.Sum256(content)
	if hex.EncodeToString(sum[:]) != c.Hash {
		return nil, errors.New("the file changed while it was being indexed")
	}
	return session.Analyze(ctx, domain.FileInput{RelPath: c.RelPath, Language: c.Language, Content: content, ModulePath: modulePath})
}

// resolve adds edges and call outcomes to snap.
func (s *Service) resolve(ctx context.Context, modulePath string, snap *domain.Snapshot) (domain.Counts, error) {
	res, err := s.resolver.Resolve(ctx, resolver.Input{
		ModulePath: modulePath, Files: snap.Files, Symbols: snap.Symbols, Imports: snap.Imports, Calls: snap.Calls,
	})
	if err != nil {
		return domain.Counts{}, err
	}
	counts := domain.Counts{
		Files: len(snap.Files), Symbols: len(snap.Symbols), Edges: len(res.Edges), Diagnostics: len(snap.Diagnostics),
		UnresolvedCalls: res.UnresolvedCalls, ExternalCalls: res.ExternalCalls,
	}
	for i := range res.Edges {
		e := &res.Edges[i]
		e.ID = int64(i + 1)
		if e.DstExternal != nil {
			clean(e.DstExternal)
		}
		if e.Confidence == domain.ConfidenceConfirmed {
			counts.ConfirmedEdges++
		} else {
			counts.ProbableEdges++
		}
	}
	snap.Edges = res.Edges
	for i := range snap.Imports {
		if id, ok := res.ImportFiles[snap.Imports[i].ID]; ok {
			snap.Imports[i].ResolvedFileID = &id
		}
	}
	for i := range snap.Calls {
		outcome, ok := res.Calls[snap.Calls[i].ID]
		if !ok {
			return counts, fmt.Errorf("call at %s:%d has no outcome", snap.Calls[i].File, snap.Calls[i].Line)
		}
		snap.Calls[i].Resolution, snap.Calls[i].ResolutionReason = outcome.Resolution, outcome.Reason
	}
	return counts, nil
}

func treeHash(files []domain.FileMeta) string {
	h := sha256.New()
	for _, f := range files {
		fmt.Fprintf(h, "%s\x00%s\x00", f.RelPath, f.ContentHash)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func languages(files []domain.FileMeta) []string {
	seen := make(map[string]bool)
	out := []string{}
	for _, f := range files {
		if !seen[f.Language] {
			seen[f.Language] = true
			out = append(out, f.Language)
		}
	}
	sort.Strings(out)
	return out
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

// gitCommit returns the checked-out commit, or nothing outside a repository.
func gitCommit(ctx context.Context, repoPath string) string {
	cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	// Repository configuration can name programs for Git to run, so those
	// settings are overridden. Mounted repositories may have another owner.
	cmd := exec.CommandContext(cctx, "git", "-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false",
		"-c", "safe.directory=*", "-C", repoPath, "rev-parse", "--verify", "HEAD")
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_CONFIG_NOSYSTEM=1", "GIT_OPTIONAL_LOCKS=0")
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}
