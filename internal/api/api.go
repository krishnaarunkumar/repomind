// Package api exposes the service layer over REST. openapi.yaml is the contract.
package api

import (
	"errors"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"repomind/internal/contextpack"
	"repomind/internal/domain"
	"repomind/internal/service"
)

type Server struct {
	service *service.Service
	webDir  string
	version string
	log     *slog.Logger
	signIn  SignIn
}

func New(svc *service.Service, webDir, version string, log *slog.Logger, signIn SignIn) *Server {
	return &Server{service: svc, webDir: webDir, version: version, log: log, signIn: signIn}
}

const webhookPath = "/api/v1/github/webhook"

type errorEnvelope struct {
	Error apiError `json:"error"`
}

type apiError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func fail(c *gin.Context, status int, code, message string) {
	c.AbortWithStatusJSON(status, errorEnvelope{Error: apiError{Code: code, Message: message}})
}

// respond writes the result of a service call. Internal errors are logged, not
// returned, because their text can reveal how the server is set up.
func (s *Server) respond(c *gin.Context, status int, body any, err error) {
	var known *service.Error
	switch {
	case err == nil && body == nil:
		c.Status(status)
	case err == nil:
		c.JSON(status, body)
	case errors.As(err, &known):
		codes := map[service.Kind]int{
			service.KindInvalid: http.StatusBadRequest, service.KindNotFound: http.StatusNotFound, service.KindConflict: http.StatusConflict,
			service.KindUnauthorized: http.StatusUnauthorized, service.KindUnavailable: http.StatusBadGateway,
		}
		fail(c, codes[known.Kind], known.Code, known.Message)
	case c.Request.Context().Err() != nil:
		c.Abort() // The client has gone.
	default:
		s.log.Error("request failed", "method", c.Request.Method, "route", c.FullPath(), "error", err)
		fail(c, http.StatusInternalServerError, "internal_error", "the request could not be completed")
	}
}

func (s *Server) Router() *gin.Engine {
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	r.Use(gin.Recovery())
	sameSite := http.NewCrossOriginProtection()
	r.Use(func(c *gin.Context) {
		most := int64(1 << 20)
		if c.Request.URL.Path == webhookPath {
			most = 25 << 20 // GitHub's own limit.
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, most)
		h := c.Writer.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "same-origin")
		// The dashboard loads nothing from other hosts. Styles are set inline by
		// the graph and menu libraries.
		h.Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; font-src 'self' data:; frame-ancestors 'none'")
		// Another website must not be able to use a visitor's session.
		if err := sameSite.Check(c.Request); err != nil {
			fail(c, http.StatusForbidden, "cross_site_request", "this request came from another website")
			return
		}
		c.Next()
	})
	r.GET("/healthz", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"status": "ok", "version": s.version})
	})
	r.GET("/readyz", s.ready)

	v1 := r.Group("/api/v1", newLimiter(1200).handle)
	v1.GET("/languages", s.languages)
	v1.GET("/session", s.getSession)
	v1.POST("/github/webhook", s.receiveWebhook)
	signIn := v1.Group("/auth", newLimiter(30).handle)
	signIn.GET("/github/login", s.startSignIn)
	signIn.GET("/github/callback", s.finishSignIn)
	signIn.POST("/logout", s.signOut)

	v1 = v1.Group("", s.authenticate)
	v1.GET("/github/repositories", s.listGitHubRepositories)
	v1.GET("/github/branches", s.listGitHubBranches)
	v1.GET("/jobs/:id", s.getJob)
	v1.GET("/repositories", s.listRepositories)
	v1.POST("/repositories", s.createRepository)
	repo := v1.Group("/repositories/:id")
	repo.GET("", s.getRepository)
	repo.PATCH("", s.changeRepository)
	repo.DELETE("", s.deleteRepository)
	repo.POST("/index", s.startIndex)
	repo.GET("/index-status", s.indexStatus)
	repo.GET("/revisions", s.listRevisions)
	repo.GET("/diagnostics", s.listDiagnostics)
	repo.GET("/symbols", s.listSymbols)
	repo.GET("/symbols/:symbol", s.getSymbol)
	repo.GET("/graph", s.getGraph)
	repo.GET("/files", s.getFiles)
	repo.GET("/files/evidence", s.getFileEvidence)
	repo.GET("/files/symbols", s.getFileSymbols)
	repo.GET("/folders", s.getFolders)
	repo.GET("/folders/evidence", s.getFolderEvidence)
	repo.POST("/impact", s.analyseImpact)
	repo.POST("/changes", s.analyzeChanges)
	repo.GET("/history", s.getHistory)
	repo.POST("/context", s.buildContext)
	repo.GET("/search", s.search)
	r.NoRoute(s.serveStatic)
	return r
}

func (s *Server) ready(c *gin.Context) {
	if err := s.service.Ready(c.Request.Context()); err != nil {
		s.log.Warn("not ready", "error", err)
		fail(c, http.StatusServiceUnavailable, "not_ready", "the database is unavailable or not migrated")
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "ready", "version": s.version})
}

func pathID(c *gin.Context) (int64, bool) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		fail(c, http.StatusBadRequest, "invalid_id", "id must be a positive integer")
		return 0, false
	}
	return id, true
}

func target(c *gin.Context) (service.Target, bool) {
	id, ok := pathID(c)
	return service.Target{Who: actor(c), Repository: id, Revision: c.Query("revision")}, ok
}

func queryInt(c *gin.Context, name string, fallback int) (int, bool) {
	raw := c.Query(name)
	if raw == "" {
		return fallback, true
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		fail(c, http.StatusBadRequest, "invalid_"+name, name+" must be a whole number")
		return 0, false
	}
	return n, true
}

func bindBody(c *gin.Context, body any) bool {
	if err := c.ShouldBindJSON(body); err != nil {
		fail(c, http.StatusBadRequest, "invalid_json", "the request body is not valid JSON for this operation")
		return false
	}
	return true
}

func (s *Server) languages(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"languages": s.service.Languages()})
}

func (s *Server) listRepositories(c *gin.Context) {
	repos, err := s.service.Repositories(c.Request.Context(), actor(c))
	s.respond(c, http.StatusOK, gin.H{"repositories": repos}, err)
}

func (s *Server) createRepository(c *gin.Context) {
	var body struct {
		Provider   domain.Provider `json:"provider"`
		Path       string          `json:"path"`
		Repository string          `json:"repository"`
		Ref        string          `json:"ref"`
	}
	if !bindBody(c, &body) {
		return
	}
	var repo domain.Repo
	var err error
	switch body.Provider {
	case domain.ProviderLocal:
		repo, err = s.service.AddLocalRepository(c.Request.Context(), actor(c), body.Path)
	case domain.ProviderGitHub:
		repo, err = s.service.AddGitHubRepository(c.Request.Context(), actor(c), body.Repository, body.Ref)
	default:
		fail(c, http.StatusBadRequest, "invalid_provider", "provider must be local or github")
		return
	}
	s.respond(c, http.StatusCreated, repo, err)
}

func (s *Server) getRepository(c *gin.Context) {
	if id, ok := pathID(c); ok {
		repo, err := s.service.Repository(c.Request.Context(), actor(c), id)
		s.respond(c, http.StatusOK, repo, err)
	}
}

func (s *Server) changeRepository(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	var body struct {
		Meaning *bool `json:"meaning"`
	}
	if !bindBody(c, &body) {
		return
	}
	if body.Meaning == nil {
		fail(c, http.StatusBadRequest, "nothing_to_change", "meaning is required")
		return
	}
	repo, err := s.service.SetMeaning(c.Request.Context(), actor(c), id, *body.Meaning)
	s.respond(c, http.StatusOK, repo, err)
}

func (s *Server) deleteRepository(c *gin.Context) {
	if id, ok := pathID(c); ok {
		s.respond(c, http.StatusNoContent, nil, s.service.DeleteRepository(c.Request.Context(), actor(c), id))
	}
}

func (s *Server) startIndex(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	var body struct {
		Mode domain.IndexMode `json:"mode"`
		Ref  string           `json:"ref"`
	}
	if c.Request.ContentLength != 0 && !bindBody(c, &body) {
		return
	}
	job, err := s.service.StartIndex(c.Request.Context(), actor(c), id, body.Mode, body.Ref)
	s.respond(c, http.StatusAccepted, job, err)
}

func (s *Server) getJob(c *gin.Context) {
	if id, ok := pathID(c); ok {
		job, err := s.service.Job(c.Request.Context(), actor(c), id)
		s.respond(c, http.StatusOK, job, err)
	}
}

func (s *Server) indexStatus(c *gin.Context) {
	if id, ok := pathID(c); ok {
		job, err := s.service.IndexStatus(c.Request.Context(), actor(c), id)
		s.respond(c, http.StatusOK, gin.H{"job": job}, err)
	}
}

func (s *Server) listRevisions(c *gin.Context) {
	if id, ok := pathID(c); ok {
		revisions, err := s.service.Revisions(c.Request.Context(), actor(c), id)
		s.respond(c, http.StatusOK, gin.H{"revisions": revisions}, err)
	}
}

func (s *Server) listDiagnostics(c *gin.Context) {
	if t, ok := target(c); ok {
		diagnostics, err := s.service.Diagnostics(c.Request.Context(), t)
		s.respond(c, http.StatusOK, gin.H{"diagnostics": diagnostics}, err)
	}
}

func (s *Server) listSymbols(c *gin.Context) {
	t, ok := target(c)
	if !ok {
		return
	}
	limit, ok := queryInt(c, "limit", 50)
	if !ok {
		return
	}
	page, err := s.service.Symbols(c.Request.Context(), t, service.SymbolQuery{
		Kind: domain.SymbolKind(c.Query("kind")), Text: c.Query("q"), Limit: limit, Cursor: c.Query("cursor"),
	})
	s.respond(c, http.StatusOK, page, err)
}

func (s *Server) getSymbol(c *gin.Context) {
	if t, ok := target(c); ok {
		detail, err := s.service.Symbol(c.Request.Context(), t, c.Param("symbol"))
		s.respond(c, http.StatusOK, detail, err)
	}
}

func (s *Server) getGraph(c *gin.Context) {
	t, ok := target(c)
	if !ok {
		return
	}
	depth, ok := queryInt(c, "depth", 1)
	if !ok {
		return
	}
	limit, ok := queryInt(c, "limit", 160)
	if !ok {
		return
	}
	data, err := s.service.Graph(c.Request.Context(), t, service.GraphQuery{
		Symbol: c.Query("symbol"), Depth: depth, Limit: limit, Confidence: c.DefaultQuery("confidence", "all"),
	})
	s.respond(c, http.StatusOK, data, err)
}

func (s *Server) getFolders(c *gin.Context) {
	if t, ok := target(c); ok {
		folders, err := s.service.Folders(c.Request.Context(), t)
		s.respond(c, http.StatusOK, folders, err)
	}
}

func (s *Server) getFiles(c *gin.Context) {
	if t, ok := target(c); ok {
		files, err := s.service.Files(c.Request.Context(), t, c.Query("folder"))
		s.respond(c, http.StatusOK, files, err)
	}
}

func (s *Server) getFileEvidence(c *gin.Context) {
	if t, ok := target(c); ok {
		evidence, err := s.service.FileEvidence(c.Request.Context(), t, c.Query("source"), c.Query("target"))
		s.respond(c, http.StatusOK, evidence, err)
	}
}

func (s *Server) getFileSymbols(c *gin.Context) {
	if t, ok := target(c); ok {
		symbols, err := s.service.FileSymbols(c.Request.Context(), t, c.Query("path"))
		s.respond(c, http.StatusOK, symbols, err)
	}
}

func (s *Server) getFolderEvidence(c *gin.Context) {
	if t, ok := target(c); ok {
		evidence, err := s.service.FolderEvidence(c.Request.Context(), t, c.Query("source"), c.Query("target"))
		s.respond(c, http.StatusOK, evidence, err)
	}
}

func (s *Server) analyzeChanges(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	body := struct {
		Base     string `json:"base"`
		Depth    int    `json:"depth"`
		Revision string `json:"revision"`
	}{Depth: 5}
	if c.Request.ContentLength != 0 && !bindBody(c, &body) {
		return
	}
	report, err := s.service.Changes(c.Request.Context(), service.Target{Who: actor(c), Repository: id, Revision: body.Revision},
		service.ChangeQuery{Base: strings.TrimSpace(body.Base), Depth: body.Depth})
	s.respond(c, http.StatusOK, report, err)
}

func (s *Server) buildContext(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	body := struct {
		Task      string   `json:"task"`
		Budget    int      `json:"token_budget"`
		Symbol    string   `json:"symbol"`
		File      string   `json:"file"`
		Languages []string `json:"languages"`
		Revision  string   `json:"revision"`
	}{Budget: contextpack.DefaultBudget}
	if !bindBody(c, &body) {
		return
	}
	pack, err := s.service.Context(c.Request.Context(), service.Target{Who: actor(c), Repository: id, Revision: body.Revision},
		service.ContextQuery{Task: body.Task, Budget: body.Budget, Symbol: body.Symbol, File: body.File, Languages: body.Languages})
	s.respond(c, http.StatusOK, pack, err)
}

func (s *Server) getHistory(c *gin.Context) {
	t, ok := target(c)
	if !ok {
		return
	}
	limit, ok := queryInt(c, "limit", 50)
	if !ok {
		return
	}
	history, err := s.service.History(c.Request.Context(), t, c.Query("path"), limit)
	s.respond(c, http.StatusOK, history, err)
}

func (s *Server) analyseImpact(c *gin.Context) {
	t, ok := target(c)
	if !ok {
		return
	}
	body := struct {
		Symbol    string `json:"symbol"`
		Direction string `json:"direction"`
		Depth     int    `json:"depth"`
		Revision  string `json:"revision"`
	}{Direction: "downstream", Depth: 5}
	if !bindBody(c, &body) {
		return
	}
	t.Revision = body.Revision
	report, err := s.service.Impact(c.Request.Context(), t, service.ImpactQuery{Symbol: body.Symbol, Direction: body.Direction, Depth: body.Depth})
	s.respond(c, http.StatusOK, report, err)
}

func (s *Server) search(c *gin.Context) {
	t, ok := target(c)
	if !ok {
		return
	}
	limit, ok := queryInt(c, "limit", 20)
	if !ok {
		return
	}
	query := strings.TrimSpace(c.Query("q"))
	results, err := s.service.Search(c.Request.Context(), t, query, limit)
	s.respond(c, http.StatusOK, gin.H{"query": query, "count": len(results), "results": results}, err)
}

func (s *Server) serveStatic(c *gin.Context) {
	path := c.Request.URL.Path
	if strings.HasPrefix(path, "/api/") {
		fail(c, http.StatusNotFound, "route_not_found", "API route not found")
		return
	}
	if c.Request.Method != http.MethodGet && c.Request.Method != http.MethodHead {
		fail(c, http.StatusNotFound, "not_found", "resource not found")
		return
	}
	indexPath := filepath.Join(s.webDir, "index.html")
	if s.webDir == "" {
		c.String(http.StatusOK, "RepoMind API is running. Build the dashboard with `npm --prefix web run build`.\n")
		return
	}
	if _, err := os.Stat(indexPath); err != nil {
		c.String(http.StatusOK, "RepoMind API is running. Build the dashboard with `npm --prefix web run build`.\n")
		return
	}
	clean := strings.TrimPrefix(filepath.Clean("/"+path), "/")
	full := filepath.Join(s.webDir, filepath.FromSlash(clean))
	rel, err := filepath.Rel(s.webDir, full)
	if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && clean != "" {
		if info, statErr := os.Stat(full); statErr == nil && !info.IsDir() {
			// The build puts a hash in the name of each asset, so its content never changes.
			if strings.HasPrefix(clean, "assets/") {
				c.Header("Cache-Control", "public, max-age=31536000, immutable")
			} else {
				c.Header("Cache-Control", "no-cache")
			}
			c.File(full)
			return
		}
	}
	// The page names the current assets. A browser must ask whether it changed, or it
	// keeps showing the old dashboard after an update.
	c.Header("Cache-Control", "no-cache")
	c.File(indexPath)
}
