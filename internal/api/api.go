package api

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"repomind/internal/domain"
	"repomind/internal/graph"
	"repomind/internal/jobs"
	"repomind/internal/search"
	"repomind/internal/store/sqlite"
)

type Server struct {
	store    *sqlite.Store
	jobs     *jobs.Runner
	searcher search.Searcher
	webDir   string
	version  string
}

func New(store *sqlite.Store, runner *jobs.Runner, searcher search.Searcher, webDir, version string) *Server {
	return &Server{store: store, jobs: runner, searcher: searcher, webDir: webDir, version: version}
}

type errorEnvelope struct {
	Error apiError `json:"error"`
}

type apiError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Details any    `json:"details,omitempty"`
}

func fail(c *gin.Context, status int, code, message string, details any) {
	c.AbortWithStatusJSON(status, errorEnvelope{Error: apiError{Code: code, Message: message, Details: details}})
}

func (s *Server) Router() *gin.Engine {
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	r.Use(gin.Recovery())
	r.Use(func(c *gin.Context) {
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1<<20)
		c.Next()
	})
	r.GET("/healthz", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"status": "ok", "version": s.version})
	})
	v1 := r.Group("/api/v1")
	{
		v1.POST("/repos", s.createRepo)
		v1.GET("/repos", s.listRepos)
		v1.GET("/repos/:id", s.getRepo)
		v1.DELETE("/repos/:id", s.deleteRepo)
		v1.POST("/repos/:id/index", s.startIndex)
		v1.GET("/jobs/:id", s.getJob)
		v1.GET("/repos/:id/jobs/latest", s.getLatestJob)
		v1.GET("/repos/:id/symbols", s.listSymbols)
		v1.GET("/symbols/:id", s.getSymbol)
		v1.GET("/repos/:id/graph", s.getGraph)
		v1.GET("/repos/:id/impact", s.getImpact)
		v1.GET("/repos/:id/search", s.search)
	}
	r.NoRoute(s.serveStatic)
	return r
}

func parseID(c *gin.Context, name string) (int64, bool) {
	id, err := strconv.ParseInt(c.Param(name), 10, 64)
	if err != nil || id <= 0 {
		fail(c, http.StatusBadRequest, "invalid_id", name+" must be a positive integer", nil)
		return 0, false
	}
	return id, true
}

func (s *Server) createRepo(c *gin.Context) {
	var body struct {
		Path string `json:"path"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		fail(c, http.StatusBadRequest, "invalid_json", "request body must be valid JSON with a path", nil)
		return
	}
	rawPath := strings.TrimSpace(body.Path)
	if rawPath == "" {
		fail(c, http.StatusBadRequest, "invalid_path", "path is required", nil)
		return
	}
	abs, err := filepath.Abs(rawPath)
	if err != nil {
		fail(c, http.StatusBadRequest, "invalid_path", "path cannot be resolved", nil)
		return
	}
	info, err := os.Stat(abs)
	if err != nil || !info.IsDir() {
		fail(c, http.StatusBadRequest, "invalid_path", "path must be an existing directory", nil)
		return
	}
	gitInfo, err := os.Stat(filepath.Join(abs, ".git"))
	if err != nil || (!gitInfo.IsDir() && gitInfo.Mode().IsRegular()) {
		fail(c, http.StatusBadRequest, "not_a_git_repo", "path must be the root of a local Git repository", nil)
		return
	}
	repo, err := s.store.CreateRepo(c.Request.Context(), abs, filepath.Base(abs))
	if errors.Is(err, sqlite.ErrConflict) {
		fail(c, http.StatusConflict, "repo_exists", "this repository is already registered", nil)
		return
	}
	if err != nil {
		fail(c, http.StatusInternalServerError, "internal_error", "could not register repository", nil)
		return
	}
	c.JSON(http.StatusCreated, repo)
}

func (s *Server) listRepos(c *gin.Context) {
	repos, err := s.store.ListRepos(c.Request.Context())
	if err != nil {
		fail(c, http.StatusInternalServerError, "internal_error", "could not list repositories", nil)
		return
	}
	c.JSON(http.StatusOK, gin.H{"repos": repos})
}

func (s *Server) getRepo(c *gin.Context) {
	id, ok := parseID(c, "id")
	if !ok {
		return
	}
	repo, err := s.store.GetRepo(c.Request.Context(), id)
	if errors.Is(err, sqlite.ErrNotFound) {
		fail(c, http.StatusNotFound, "not_found", "repository not found", nil)
		return
	}
	if err != nil {
		fail(c, http.StatusInternalServerError, "internal_error", "could not load repository", nil)
		return
	}
	c.JSON(http.StatusOK, repo)
}

func (s *Server) deleteRepo(c *gin.Context) {
	id, ok := parseID(c, "id")
	if !ok {
		return
	}
	if s.jobs != nil && s.jobs.IsActive(id) {
		fail(c, http.StatusConflict, "repo_busy", "an indexing job is running for this repository", nil)
		return
	}
	err := s.store.DeleteRepo(c.Request.Context(), id)
	if errors.Is(err, sqlite.ErrNotFound) {
		fail(c, http.StatusNotFound, "not_found", "repository not found", nil)
		return
	}
	if err != nil {
		fail(c, http.StatusInternalServerError, "internal_error", "could not remove repository index", nil)
		return
	}
	c.Status(http.StatusNoContent)
}

func (s *Server) startIndex(c *gin.Context) {
	id, ok := parseID(c, "id")
	if !ok {
		return
	}
	repo, err := s.store.GetRepo(c.Request.Context(), id)
	if errors.Is(err, sqlite.ErrNotFound) {
		fail(c, http.StatusNotFound, "not_found", "repository not found", nil)
		return
	}
	if err != nil {
		fail(c, http.StatusInternalServerError, "internal_error", "could not load repository", nil)
		return
	}
	var body struct {
		Mode string `json:"mode"`
	}
	if c.Request.ContentLength > 0 {
		if err := c.ShouldBindJSON(&body); err != nil {
			fail(c, http.StatusBadRequest, "invalid_json", "request body must be valid JSON with an optional mode", nil)
			return
		}
	}
	mode := domain.IndexMode(body.Mode)
	if mode == "" {
		mode = domain.IndexIncremental
	}
	if mode != domain.IndexIncremental && mode != domain.IndexFull {
		fail(c, http.StatusBadRequest, "invalid_mode", "mode must be incremental or full", nil)
		return
	}
	if _, err := os.Stat(repo.Path); err != nil {
		fail(c, http.StatusBadRequest, "repo_unavailable", "the registered repository path is no longer accessible", nil)
		return
	}
	job, err := s.jobs.Start(id, mode)
	if errors.Is(err, jobs.ErrRepoBusy) {
		fail(c, http.StatusConflict, "repo_busy", "an indexing job is already running for this repository", nil)
		return
	}
	if err != nil {
		fail(c, http.StatusInternalServerError, "internal_error", "could not start indexing job", nil)
		return
	}
	c.JSON(http.StatusAccepted, domain.JobAccepted{JobID: job.ID})
}

func (s *Server) getJob(c *gin.Context) {
	id, ok := parseID(c, "id")
	if !ok {
		return
	}
	job, err := s.store.GetJob(c.Request.Context(), id)
	if errors.Is(err, sqlite.ErrNotFound) {
		fail(c, http.StatusNotFound, "not_found", "indexing job not found", nil)
		return
	}
	if err != nil {
		fail(c, http.StatusInternalServerError, "internal_error", "could not load indexing job", nil)
		return
	}
	c.JSON(http.StatusOK, job)
}

func (s *Server) getLatestJob(c *gin.Context) {
	repoID, ok := parseID(c, "id")
	if !ok {
		return
	}
	job, err := s.store.LatestJob(c.Request.Context(), repoID)
	if errors.Is(err, sqlite.ErrNotFound) {
		fail(c, http.StatusNotFound, "not_found", "no indexing job found for this repository", nil)
		return
	}
	if err != nil {
		fail(c, http.StatusInternalServerError, "internal_error", "could not load latest indexing job", nil)
		return
	}
	c.JSON(http.StatusOK, job)
}

func (s *Server) listSymbols(c *gin.Context) {
	repoID, ok := parseID(c, "id")
	if !ok {
		return
	}
	if _, err := s.store.GetRepo(c.Request.Context(), repoID); errors.Is(err, sqlite.ErrNotFound) {
		fail(c, http.StatusNotFound, "not_found", "repository not found", nil)
		return
	} else if err != nil {
		fail(c, http.StatusInternalServerError, "internal_error", "could not load repository", nil)
		return
	}
	kind := c.Query("kind")
	if kind != "" && !domain.SymbolKind(kind).Valid() {
		fail(c, http.StatusBadRequest, "invalid_kind", "kind must be function, method, class or type", nil)
		return
	}
	limit := 50
	if raw := c.Query("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n <= 0 || n > 200 {
			fail(c, http.StatusBadRequest, "invalid_limit", "limit must be between 1 and 200", nil)
			return
		}
		limit = n
	}
	cursor, err := sqlite.DecodeCursor(c.Query("cursor"))
	if err != nil {
		fail(c, http.StatusBadRequest, "invalid_cursor", "cursor is not valid", nil)
		return
	}
	symbols, next, total, err := s.store.SymbolPage(c.Request.Context(), repoID, kind, strings.TrimSpace(c.Query("q")), limit, cursor)
	if err != nil {
		fail(c, http.StatusInternalServerError, "internal_error", "could not list symbols", nil)
		return
	}
	c.JSON(http.StatusOK, domain.SymbolPage{Symbols: symbols, NextCursor: next, Total: total})
}

func (s *Server) getSymbol(c *gin.Context) {
	id, ok := parseID(c, "id")
	if !ok {
		return
	}
	ctx := c.Request.Context()
	sym, err := s.store.GetSymbol(ctx, id)
	if errors.Is(err, sqlite.ErrNotFound) {
		fail(c, http.StatusNotFound, "not_found", "symbol not found", nil)
		return
	}
	if err != nil {
		fail(c, http.StatusInternalServerError, "internal_error", "could not load symbol", nil)
		return
	}
	callers, err := s.store.Callers(ctx, id)
	if err != nil {
		fail(c, http.StatusInternalServerError, "internal_error", "could not load callers", nil)
		return
	}
	callees, err := s.store.Callees(ctx, id)
	if err != nil {
		fail(c, http.StatusInternalServerError, "internal_error", "could not load callees", nil)
		return
	}
	imports, err := s.store.ImportsForFile(ctx, sym.FileID)
	if err != nil {
		fail(c, http.StatusInternalServerError, "internal_error", "could not load imports", nil)
		return
	}
	c.JSON(http.StatusOK, domain.SymbolDetail{Symbol: sym, Callers: callers, Callees: callees, Imports: imports})
}

func (s *Server) loadGraph(c *gin.Context, repoID int64) (*graph.Graph, bool) {
	symbols, err := s.store.SymbolsByRepo(c.Request.Context(), repoID)
	if err != nil {
		fail(c, http.StatusInternalServerError, "internal_error", "could not load symbols", nil)
		return nil, false
	}
	edges, err := s.store.EdgesByRepo(c.Request.Context(), repoID)
	if err != nil {
		fail(c, http.StatusInternalServerError, "internal_error", "could not load relationships", nil)
		return nil, false
	}
	return graph.Build(symbols, edges), true
}

func (s *Server) getGraph(c *gin.Context) {
	repoID, ok := parseID(c, "id")
	if !ok {
		return
	}
	if _, err := s.store.GetRepo(c.Request.Context(), repoID); errors.Is(err, sqlite.ErrNotFound) {
		fail(c, http.StatusNotFound, "not_found", "repository not found", nil)
		return
	} else if err != nil {
		fail(c, http.StatusInternalServerError, "internal_error", "could not load repository", nil)
		return
	}
	g, ok := s.loadGraph(c, repoID)
	if !ok {
		return
	}
	var symbolID int64
	if raw := c.Query("symbol_id"); raw != "" {
		id, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || id <= 0 {
			fail(c, http.StatusBadRequest, "invalid_symbol_id", "symbol_id must be a positive integer", nil)
			return
		}
		symbolID = id
	}
	depth := 1
	if raw := c.Query("depth"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n <= 0 || n > 6 {
			fail(c, http.StatusBadRequest, "invalid_depth", "depth must be between 1 and 6", nil)
			return
		}
		depth = n
	}
	limit := 160
	if raw := c.Query("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n <= 0 || n > 400 {
			fail(c, http.StatusBadRequest, "invalid_limit", "limit must be between 1 and 400", nil)
			return
		}
		limit = n
	}
	confidence := c.DefaultQuery("confidence", "all")
	data, err := g.Subgraph(c.Request.Context(), symbolID, depth, confidence, limit)
	if errors.Is(err, graph.ErrSymbolNotFound) {
		fail(c, http.StatusNotFound, "not_found", "symbol not found in this repository", nil)
		return
	}
	if err != nil {
		fail(c, http.StatusBadRequest, "invalid_graph_query", err.Error(), nil)
		return
	}
	c.JSON(http.StatusOK, data)
}

func (s *Server) getImpact(c *gin.Context) {
	repoID, ok := parseID(c, "id")
	if !ok {
		return
	}
	if _, err := s.store.GetRepo(c.Request.Context(), repoID); errors.Is(err, sqlite.ErrNotFound) {
		fail(c, http.StatusNotFound, "not_found", "repository not found", nil)
		return
	} else if err != nil {
		fail(c, http.StatusInternalServerError, "internal_error", "could not load repository", nil)
		return
	}
	rawSymbol := c.Query("symbol_id")
	if rawSymbol == "" {
		fail(c, http.StatusBadRequest, "missing_symbol_id", "symbol_id is required", nil)
		return
	}
	symbolID, err := strconv.ParseInt(rawSymbol, 10, 64)
	if err != nil || symbolID <= 0 {
		fail(c, http.StatusBadRequest, "invalid_symbol_id", "symbol_id must be a positive integer", nil)
		return
	}
	depth := 5
	if raw := c.Query("depth"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n <= 0 || n > 12 {
			fail(c, http.StatusBadRequest, "invalid_depth", "depth must be between 1 and 12", nil)
			return
		}
		depth = n
	}
	direction := c.DefaultQuery("direction", "downstream")
	if direction != "downstream" && direction != "upstream" {
		fail(c, http.StatusBadRequest, "invalid_direction", "direction must be downstream or upstream", nil)
		return
	}
	g, ok := s.loadGraph(c, repoID)
	if !ok {
		return
	}
	calls, err := s.store.CallSitesByRepo(c.Request.Context(), repoID)
	if err != nil {
		fail(c, http.StatusInternalServerError, "internal_error", "could not load call sites", nil)
		return
	}
	files, err := s.store.ListFiles(c.Request.Context(), repoID)
	if err != nil {
		fail(c, http.StatusInternalServerError, "internal_error", "could not load files", nil)
		return
	}
	unparsed := 0
	for _, f := range files {
		if f.ParseStatus == "error" {
			unparsed++
		}
	}
	report, err := g.WithCallSites(calls, unparsed).Impact(c.Request.Context(), symbolID, direction, depth, 1000)
	if errors.Is(err, graph.ErrSymbolNotFound) {
		fail(c, http.StatusNotFound, "not_found", "symbol not found in this repository", nil)
		return
	}
	if err != nil {
		fail(c, http.StatusBadRequest, "invalid_impact_query", err.Error(), nil)
		return
	}
	c.JSON(http.StatusOK, report)
}

func (s *Server) search(c *gin.Context) {
	repoID, ok := parseID(c, "id")
	if !ok {
		return
	}
	if _, err := s.store.GetRepo(c.Request.Context(), repoID); errors.Is(err, sqlite.ErrNotFound) {
		fail(c, http.StatusNotFound, "not_found", "repository not found", nil)
		return
	} else if err != nil {
		fail(c, http.StatusInternalServerError, "internal_error", "could not load repository", nil)
		return
	}
	query := strings.TrimSpace(c.Query("q"))
	if query == "" {
		fail(c, http.StatusBadRequest, "missing_query", "q is required", nil)
		return
	}
	limit := 20
	if raw := c.Query("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n <= 0 || n > 100 {
			fail(c, http.StatusBadRequest, "invalid_limit", "limit must be between 1 and 100", nil)
			return
		}
		limit = n
	}
	results, err := s.searcher.Search(c.Request.Context(), repoID, query, limit)
	if err != nil {
		fail(c, http.StatusInternalServerError, "internal_error", "search failed", nil)
		return
	}
	c.JSON(http.StatusOK, gin.H{"query": query, "count": len(results), "results": results})
}

func (s *Server) serveStatic(c *gin.Context) {
	path := c.Request.URL.Path
	if strings.HasPrefix(path, "/api/") {
		fail(c, http.StatusNotFound, "route_not_found", "API route not found", nil)
		return
	}
	if c.Request.Method != http.MethodGet && c.Request.Method != http.MethodHead {
		fail(c, http.StatusNotFound, "not_found", "resource not found", nil)
		return
	}
	indexPath := filepath.Join(s.webDir, "index.html")
	if s.webDir == "" {
		c.String(http.StatusOK, "RepoMind API is running. Build the dashboard with `make web`.\n")
		return
	}
	if _, err := os.Stat(indexPath); err != nil {
		c.String(http.StatusOK, "RepoMind API is running. Build the dashboard with `make web`.\n")
		return
	}
	clean := strings.TrimPrefix(filepath.Clean("/"+path), "/")
	full := filepath.Join(s.webDir, filepath.FromSlash(clean))
	rel, err := filepath.Rel(s.webDir, full)
	if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && clean != "" {
		if info, statErr := os.Stat(full); statErr == nil && !info.IsDir() {
			c.File(full)
			return
		}
	}
	c.File(indexPath)
}
