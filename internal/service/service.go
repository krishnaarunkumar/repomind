// Package service holds the application's operations. REST handlers use it now,
// and MCP tools will use the same functions, so both enforce the same rules.
package service

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"repomind/internal/analyzer"
	"repomind/internal/domain"
	"repomind/internal/graph"
	"repomind/internal/search"
	"repomind/internal/store/postgres"
)

type Kind int

const (
	KindInvalid Kind = iota
	KindNotFound
	KindConflict
)

// Error is a failure the caller can act on. Any other error is internal, and
// its text must not be shown to users.
type Error struct {
	Kind    Kind
	Code    string
	Message string
}

func (e *Error) Error() string { return e.Message }

func invalid(code, message string) error  { return &Error{KindInvalid, code, message} }
func missing(what string) error           { return &Error{KindNotFound, "not_found", what + " not found"} }
func conflict(code, message string) error { return &Error{KindConflict, code, message} }

type Service struct {
	store    *postgres.Store
	searcher *search.Searcher
	registry *analyzer.Registry
	// localRoots are the only directories local repositories may be in.
	localRoots []string
}

func New(store *postgres.Store, registry *analyzer.Registry, localRoots []string) *Service {
	return &Service{store: store, searcher: search.New(store), registry: registry, localRoots: localRoots}
}

func (s *Service) Ready(ctx context.Context) error { return s.store.Ready(ctx) }

func (s *Service) Languages() []analyzer.Descriptor { return s.registry.Descriptors() }

func (s *Service) Repositories(ctx context.Context, workspace int64) ([]domain.Repo, error) {
	return s.store.ListRepos(ctx, workspace)
}

func (s *Service) Repository(ctx context.Context, workspace, id int64) (domain.Repo, error) {
	repo, err := s.store.GetRepo(ctx, workspace, id)
	if errors.Is(err, domain.ErrNotFound) {
		return repo, missing("repository")
	}
	return repo, err
}

// AddLocalRepository registers a repository on the server's own disk.
func (s *Service) AddLocalRepository(ctx context.Context, workspace int64, path string) (domain.Repo, error) {
	if len(s.localRoots) == 0 {
		return domain.Repo{}, invalid("local_sources_disabled", "this server does not index local directories")
	}
	path = strings.TrimSpace(path)
	if path == "" {
		return domain.Repo{}, invalid("invalid_path", "path is required")
	}
	resolved, err := s.insideRoots(path)
	if err != nil {
		return domain.Repo{}, err
	}
	if _, err := os.Stat(filepath.Join(resolved, ".git")); err != nil {
		return domain.Repo{}, invalid("not_a_git_repo", "path must be the root of a Git repository")
	}
	repo, err := s.store.CreateRepo(ctx, workspace, domain.ProviderLocal, resolved, filepath.Base(resolved))
	if errors.Is(err, domain.ErrConflict) {
		return repo, conflict("repo_exists", "this repository is already registered")
	}
	return repo, err
}

// insideRoots resolves symlinks before checking, so a link cannot lead out. It
// answers the same for a missing path and a forbidden one.
func (s *Service) insideRoots(path string) (string, error) {
	denied := invalid("invalid_path", "path must be an existing directory inside a directory this server allows")
	if !filepath.IsAbs(path) {
		path = filepath.Join(s.localRoots[0], path)
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", denied
	}
	if info, err := os.Stat(resolved); err != nil || !info.IsDir() {
		return "", denied
	}
	for _, root := range s.localRoots {
		root, err := filepath.EvalSymlinks(root)
		if err != nil {
			continue
		}
		if rel, err := filepath.Rel(root, resolved); err == nil && filepath.IsLocal(rel) {
			return resolved, nil
		}
	}
	return "", denied
}

func (s *Service) DeleteRepository(ctx context.Context, workspace, id int64) error {
	switch err := s.store.DeleteRepo(ctx, workspace, id); {
	case errors.Is(err, domain.ErrNotFound):
		return missing("repository")
	case errors.Is(err, domain.ErrBusy):
		return conflict("repo_busy", "an index job is queued or running for this repository")
	default:
		return err
	}
}

func (s *Service) StartIndex(ctx context.Context, workspace, id int64, mode domain.IndexMode) (domain.IndexJob, error) {
	if mode == "" {
		mode = domain.IndexIncremental
	}
	if mode != domain.IndexIncremental && mode != domain.IndexFull {
		return domain.IndexJob{}, invalid("invalid_mode", "mode must be incremental or full")
	}
	repo, err := s.Repository(ctx, workspace, id)
	if err != nil {
		return domain.IndexJob{}, err
	}
	job, err := s.store.EnqueueJob(ctx, repo.ID, mode)
	if errors.Is(err, domain.ErrBusy) {
		return job, conflict("repo_busy", "an index job is already queued or running for this repository")
	}
	return job, err
}

func (s *Service) Job(ctx context.Context, workspace, id int64) (domain.IndexJob, error) {
	job, err := s.store.GetJob(ctx, workspace, id)
	if errors.Is(err, domain.ErrNotFound) {
		return job, missing("index job")
	}
	return job, err
}

// IndexStatus returns the latest job, or nil when the repository has none.
func (s *Service) IndexStatus(ctx context.Context, workspace, id int64) (*domain.IndexJob, error) {
	repo, err := s.Repository(ctx, workspace, id)
	if err != nil {
		return nil, err
	}
	job, err := s.store.LatestJob(ctx, repo.ID)
	if errors.Is(err, domain.ErrNotFound) {
		return nil, nil
	}
	return &job, err
}

func (s *Service) Revisions(ctx context.Context, workspace, id int64) ([]domain.Revision, error) {
	repo, err := s.Repository(ctx, workspace, id)
	if err != nil {
		return nil, err
	}
	return s.store.ListRevisions(ctx, repo.ID)
}

// Target selects what a query reads. An empty revision means the current one;
// otherwise it is a revision ID or at least seven characters of a commit.
type Target struct {
	Workspace  int64
	Repository int64
	Revision   string
}

func (s *Service) revision(ctx context.Context, t Target) (domain.Revision, error) {
	repo, err := s.Repository(ctx, t.Workspace, t.Repository)
	if err != nil {
		return domain.Revision{}, err
	}
	if t.Revision == "" {
		if repo.Revision == nil {
			return domain.Revision{}, conflict("not_indexed", "this repository has not been indexed yet")
		}
		return *repo.Revision, nil
	}
	revisions, err := s.store.ListRevisions(ctx, repo.ID)
	if err != nil {
		return domain.Revision{}, err
	}
	var matches []domain.Revision
	for _, v := range revisions {
		if strconv.FormatInt(v.ID, 10) == t.Revision {
			return v, nil
		}
		if len(t.Revision) >= 7 && strings.HasPrefix(v.Commit, strings.ToLower(t.Revision)) {
			matches = append(matches, v)
		}
	}
	switch len(matches) {
	case 0:
		return domain.Revision{}, missing("indexed revision")
	case 1:
		return matches[0], nil
	}
	return domain.Revision{}, invalid("ambiguous_revision", "more than one indexed commit starts with that text")
}

func (s *Service) Diagnostics(ctx context.Context, t Target) ([]domain.Diagnostic, error) {
	rev, err := s.revision(ctx, t)
	if err != nil {
		return nil, err
	}
	return s.store.Diagnostics(ctx, rev.ID)
}

type SymbolQuery struct {
	Kind   domain.SymbolKind
	Text   string
	Limit  int
	Cursor string
}

func (s *Service) Symbols(ctx context.Context, t Target, q SymbolQuery) (domain.SymbolPage, error) {
	page := domain.SymbolPage{}
	if q.Kind != "" && !q.Kind.Valid() {
		return page, invalid("invalid_kind", "kind is not a known symbol kind")
	}
	if err := between("limit", q.Limit, 1, 200); err != nil {
		return page, err
	}
	rev, err := s.revision(ctx, t)
	if err != nil {
		return page, err
	}
	after, err := decodeCursor(q.Cursor, rev.ID)
	if err != nil {
		return page, err
	}
	symbols, total, err := s.store.SymbolPage(ctx, rev.ID, q.Kind, strings.TrimSpace(q.Text), q.Limit+1, after)
	if err != nil {
		return page, err
	}
	page.Total = total
	if len(symbols) > q.Limit {
		symbols = symbols[:q.Limit]
		page.NextCursor = encodeCursor(rev.ID, symbols[q.Limit-1].ID)
	}
	page.Symbols = symbols
	return page, nil
}

// Cursors name their revision, because positions differ between revisions.
func encodeCursor(rev, after int64) string {
	return base64.RawURLEncoding.EncodeToString(fmt.Appendf(nil, "%d:%d", rev, after))
}

func decodeCursor(cursor string, rev int64) (int64, error) {
	if cursor == "" {
		return 0, nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return 0, invalid("invalid_cursor", "cursor is not valid")
	}
	left, right, _ := strings.Cut(string(raw), ":")
	from, err1 := strconv.ParseInt(left, 10, 64)
	after, err2 := strconv.ParseInt(right, 10, 32)
	if err1 != nil || err2 != nil {
		return 0, invalid("invalid_cursor", "cursor is not valid")
	}
	if from != rev {
		return 0, invalid("stale_cursor", "the repository was indexed again; start from the first page")
	}
	return after, nil
}

func (s *Service) symbol(ctx context.Context, rev domain.Revision, key string) (domain.Symbol, error) {
	if key == "" {
		return domain.Symbol{}, invalid("missing_symbol", "symbol is required")
	}
	sym, err := s.store.Symbol(ctx, rev.ID, key)
	if errors.Is(err, domain.ErrNotFound) {
		return sym, missing("symbol")
	}
	return sym, err
}

func (s *Service) Symbol(ctx context.Context, t Target, key string) (domain.SymbolDetail, error) {
	rev, err := s.revision(ctx, t)
	if err != nil {
		return domain.SymbolDetail{}, err
	}
	sym, err := s.symbol(ctx, rev, key)
	if err != nil {
		return domain.SymbolDetail{}, err
	}
	detail := domain.SymbolDetail{Symbol: sym}
	if detail.Callers, err = s.store.Callers(ctx, rev.ID, sym.ID); err != nil {
		return detail, err
	}
	if detail.Callees, err = s.store.Callees(ctx, rev.ID, sym.ID); err != nil {
		return detail, err
	}
	detail.Imports, err = s.store.FileImports(ctx, rev.ID, sym.FileID)
	return detail, err
}

func (s *Service) loadGraph(ctx context.Context, rev domain.Revision) (*graph.Graph, error) {
	symbols, err := s.store.Symbols(ctx, rev.ID)
	if err != nil {
		return nil, err
	}
	edges, err := s.store.Edges(ctx, rev.ID)
	if err != nil {
		return nil, err
	}
	return graph.Build(symbols, edges), nil
}

type GraphQuery struct {
	Symbol     string
	Depth      int
	Limit      int
	Confidence string
}

func (s *Service) Graph(ctx context.Context, t Target, q GraphQuery) (domain.GraphData, error) {
	if err := between("depth", q.Depth, 1, 6); err != nil {
		return domain.GraphData{}, err
	}
	if err := between("limit", q.Limit, 1, 400); err != nil {
		return domain.GraphData{}, err
	}
	switch q.Confidence {
	case "all", string(domain.ConfidenceConfirmed), string(domain.ConfidenceProbable):
	default:
		return domain.GraphData{}, invalid("invalid_confidence", "confidence must be all, confirmed or probable")
	}
	rev, err := s.revision(ctx, t)
	if err != nil {
		return domain.GraphData{}, err
	}
	var root int64
	if q.Symbol != "" {
		sym, err := s.symbol(ctx, rev, q.Symbol)
		if err != nil {
			return domain.GraphData{}, err
		}
		root = sym.ID
	}
	g, err := s.loadGraph(ctx, rev)
	if err != nil {
		return domain.GraphData{}, err
	}
	return g.Subgraph(ctx, root, q.Depth, q.Confidence, q.Limit)
}

// Folders summarises the repository by folder and the links between them.
func (s *Service) Folders(ctx context.Context, t Target) (domain.FolderMap, error) {
	rev, err := s.revision(ctx, t)
	if err != nil {
		return domain.FolderMap{}, err
	}
	return s.store.FolderMap(ctx, rev.ID)
}

const maxFolderUses = 200

// FolderEvidence lists the imports and calls that make source use target.
func (s *Service) FolderEvidence(ctx context.Context, t Target, source, target string) (domain.FolderEvidence, error) {
	if source == target {
		return domain.FolderEvidence{}, invalid("invalid_folders", "source and target must be two different folders")
	}
	rev, err := s.revision(ctx, t)
	if err != nil {
		return domain.FolderEvidence{}, err
	}
	return s.store.FolderEvidence(ctx, rev.ID, source, target, maxFolderUses)
}

type ImpactQuery struct {
	Symbol    string
	Direction string
	Depth     int
}

const maxImpactNodes = 1000

func (s *Service) Impact(ctx context.Context, t Target, q ImpactQuery) (domain.ImpactReport, error) {
	if q.Direction != "downstream" && q.Direction != "upstream" {
		return domain.ImpactReport{}, invalid("invalid_direction", "direction must be downstream or upstream")
	}
	if err := between("depth", q.Depth, 1, 12); err != nil {
		return domain.ImpactReport{}, err
	}
	rev, err := s.revision(ctx, t)
	if err != nil {
		return domain.ImpactReport{}, err
	}
	sym, err := s.symbol(ctx, rev, q.Symbol)
	if err != nil {
		return domain.ImpactReport{}, err
	}
	g, err := s.loadGraph(ctx, rev)
	if err != nil {
		return domain.ImpactReport{}, err
	}
	calls, err := s.store.UnresolvedCalls(ctx, rev.ID)
	if err != nil {
		return domain.ImpactReport{}, err
	}
	diagnostics, err := s.store.Diagnostics(ctx, rev.ID)
	if err != nil {
		return domain.ImpactReport{}, err
	}
	return g.WithCallSites(calls, len(diagnostics)).Impact(ctx, sym.ID, q.Direction, q.Depth, maxImpactNodes)
}

func (s *Service) Search(ctx context.Context, t Target, query string, limit int) ([]domain.SearchResult, error) {
	if strings.TrimSpace(query) == "" {
		return nil, invalid("missing_query", "q is required")
	}
	if err := between("limit", limit, 1, 100); err != nil {
		return nil, err
	}
	rev, err := s.revision(ctx, t)
	if err != nil {
		return nil, err
	}
	return s.searcher.Search(ctx, rev.ID, query, limit)
}

func between(name string, value, low, high int) error {
	if value < low || value > high {
		return invalid("invalid_"+name, fmt.Sprintf("%s must be between %d and %d", name, low, high))
	}
	return nil
}
