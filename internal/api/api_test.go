package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"repomind/internal/analyzer"
	"repomind/internal/analyzer/golang"
	"repomind/internal/analyzer/python"
	"repomind/internal/api"
	"repomind/internal/domain"
	"repomind/internal/indexer"
	"repomind/internal/jobs"
	"repomind/internal/search"
	"repomind/internal/store/sqlite"
)

func makeRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{
		"go.mod": "module example.com/apitest\n\ngo 1.22\n",
		"lib.go": `package main

type Worker struct{}

func (w *Worker) Work() string { return helper() }

func helper() string { return "ok" }

func Entry() string {
	w := &Worker{}
	return w.Work()
}
`,
		"tool.py": `def helper_py(value):
    return value.strip()

def use_it(value):
    return helper_py(value)
`,
	}
	for rel, content := range files {
		if err := os.WriteFile(filepath.Join(dir, rel), []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", rel, err)
		}
	}
	if err := os.MkdirAll(filepath.Join(dir, ".git"), 0o755); err != nil {
		t.Fatalf("mkdir .git: %v", err)
	}
	for _, args := range [][]string{
		{"init", "-q"},
		{"add", "-A"},
		{"-c", "user.email=test@example.com", "-c", "user.name=Test", "commit", "-q", "-m", "init"},
	} {
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	return dir
}

func doJSON(t *testing.T, method, url string, body any, out any) int {
	t.Helper()
	var reader io.Reader
	if body != nil {
		buf, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal body: %v", err)
		}
		reader = bytes.NewReader(buf)
	}
	req, err := http.NewRequest(method, url, reader)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, url, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			t.Fatalf("decode %s %s (%d): %v: %s", method, url, resp.StatusCode, err, raw)
		}
	}
	return resp.StatusCode
}

func TestAPIRoutes(t *testing.T) {
	ctx := context.Background()
	store, err := sqlite.Open(ctx, ":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer store.Close()

	reg := analyzer.NewRegistry(golang.New(), python.New())
	ix := indexer.New(indexer.Options{Store: store, Registry: reg, Workers: 2})
	runner := jobs.New(store, ix)
	defer runner.Close()
	srv := api.New(store, runner, search.New(store), "", "test")
	ts := httptest.NewServer(srv.Router())
	defer ts.Close()

	var health map[string]any
	if code := doJSON(t, http.MethodGet, ts.URL+"/healthz", nil, &health); code != http.StatusOK || health["status"] != "ok" {
		t.Fatalf("healthz: code=%d body=%+v", code, health)
	}

	// Error envelope on an invalid path.
	var errEnv struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if code := doJSON(t, http.MethodPost, ts.URL+"/api/v1/repos", map[string]string{"path": "/no/such/repo"}, &errEnv); code != http.StatusBadRequest || errEnv.Error.Code != "invalid_path" {
		t.Fatalf("invalid repo: code=%d body=%+v", code, errEnv)
	}

	// A directory without .git is rejected.
	plain := t.TempDir()
	if code := doJSON(t, http.MethodPost, ts.URL+"/api/v1/repos", map[string]string{"path": plain}, &errEnv); code != http.StatusBadRequest || errEnv.Error.Code != "not_a_git_repo" {
		t.Fatalf("non-git repo: code=%d body=%+v", code, errEnv)
	}

	dir := makeRepo(t)
	var repo domain.Repo
	if code := doJSON(t, http.MethodPost, ts.URL+"/api/v1/repos", map[string]string{"path": dir}, &repo); code != http.StatusCreated || repo.ID == 0 {
		t.Fatalf("create repo: code=%d body=%+v", code, repo)
	}
	if code := doJSON(t, http.MethodPost, ts.URL+"/api/v1/repos", map[string]string{"path": dir}, &errEnv); code != http.StatusConflict || errEnv.Error.Code != "repo_exists" {
		t.Fatalf("duplicate repo: code=%d body=%+v", code, errEnv)
	}

	var accepted domain.JobAccepted
	if code := doJSON(t, http.MethodPost, fmt.Sprintf("%s/api/v1/repos/%d/index", ts.URL, repo.ID), map[string]string{"mode": "full"}, &accepted); code != http.StatusAccepted || accepted.JobID == 0 {
		t.Fatalf("start index: code=%d body=%+v", code, accepted)
	}

	var job domain.IndexJob
	deadline := time.Now().Add(15 * time.Second)
	for {
		code := doJSON(t, http.MethodGet, fmt.Sprintf("%s/api/v1/jobs/%d", ts.URL, accepted.JobID), nil, &job)
		if code != http.StatusOK {
			t.Fatalf("get job: code=%d", code)
		}
		if job.Status == "succeeded" || job.Status == "failed" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("job did not finish: %+v", job)
		}
		time.Sleep(25 * time.Millisecond)
	}
	if job.Status != "succeeded" {
		t.Fatalf("job failed: %+v", job)
	}

	var latest domain.IndexJob
	if code := doJSON(t, http.MethodGet, fmt.Sprintf("%s/api/v1/repos/%d/jobs/latest", ts.URL, repo.ID), nil, &latest); code != http.StatusOK || latest.ID != job.ID {
		t.Fatalf("latest job: code=%d body=%+v", code, latest)
	}

	var page domain.SymbolPage
	if code := doJSON(t, http.MethodGet, fmt.Sprintf("%s/api/v1/repos/%d/symbols?q=helper&limit=10", ts.URL, repo.ID), nil, &page); code != http.StatusOK || len(page.Symbols) == 0 {
		t.Fatalf("list symbols: code=%d body=%+v", code, page)
	}
	var helperSym domain.Symbol
	for _, s := range page.Symbols {
		if s.Name == "helper" {
			helperSym = s
			break
		}
	}
	if helperSym.ID == 0 {
		t.Fatalf("helper symbol not found: %+v", page.Symbols)
	}

	var searchResp struct {
		Count   int                   `json:"count"`
		Results []domain.SearchResult `json:"results"`
	}
	if code := doJSON(t, http.MethodGet, fmt.Sprintf("%s/api/v1/repos/%d/search?q=helper", ts.URL, repo.ID), nil, &searchResp); code != http.StatusOK || searchResp.Count == 0 {
		t.Fatalf("search: code=%d body=%+v", code, searchResp)
	}
	if code := doJSON(t, http.MethodGet, fmt.Sprintf("%s/api/v1/repos/%d/search", ts.URL, repo.ID), nil, &errEnv); code != http.StatusBadRequest || errEnv.Error.Code != "missing_query" {
		t.Fatalf("missing query: code=%d body=%+v", code, errEnv)
	}

	var detail domain.SymbolDetail
	if code := doJSON(t, http.MethodGet, fmt.Sprintf("%s/api/v1/symbols/%d", ts.URL, helperSym.ID), nil, &detail); code != http.StatusOK || len(detail.Callers) == 0 {
		t.Fatalf("symbol detail: code=%d body=%+v", code, detail)
	}

	var graphData domain.GraphData
	if code := doJSON(t, http.MethodGet, fmt.Sprintf("%s/api/v1/repos/%d/graph?symbol_id=%d&depth=2&confidence=all", ts.URL, repo.ID, helperSym.ID), nil, &graphData); code != http.StatusOK || len(graphData.Nodes) < 2 || len(graphData.Edges) == 0 {
		t.Fatalf("graph: code=%d body=%+v", code, graphData)
	}

	var impact domain.ImpactReport
	if code := doJSON(t, http.MethodGet, fmt.Sprintf("%s/api/v1/repos/%d/impact?symbol_id=%d&direction=downstream", ts.URL, repo.ID, helperSym.ID), nil, &impact); code != http.StatusOK || len(impact.Direct) == 0 {
		t.Fatalf("impact: code=%d body=%+v", code, impact)
	}
	if impact.Outcome != domain.ImpactFound || len(impact.Limitations) == 0 || impact.UnresolvedCalls == nil || impact.FileScopeCallers == nil {
		t.Fatalf("impact response is missing its completeness fields: %+v", impact)
	}
	if code := doJSON(t, http.MethodGet, fmt.Sprintf("%s/api/v1/repos/%d/impact", ts.URL, repo.ID), nil, &errEnv); code != http.StatusBadRequest || errEnv.Error.Code != "missing_symbol_id" {
		t.Fatalf("impact missing symbol: code=%d body=%+v", code, errEnv)
	}

	var repos struct {
		Repos []domain.Repo `json:"repos"`
	}
	if code := doJSON(t, http.MethodGet, ts.URL+"/api/v1/repos", nil, &repos); code != http.StatusOK || len(repos.Repos) != 1 || repos.Repos[0].Files == 0 {
		t.Fatalf("list repos: code=%d body=%+v", code, repos)
	}

	if code := doJSON(t, http.MethodDelete, fmt.Sprintf("%s/api/v1/repos/%d", ts.URL, repo.ID), nil, nil); code != http.StatusNoContent {
		t.Fatalf("delete repo: code=%d", code)
	}
	if code := doJSON(t, http.MethodGet, fmt.Sprintf("%s/api/v1/repos/%d", ts.URL, repo.ID), nil, &errEnv); code != http.StatusNotFound || errEnv.Error.Code != "not_found" {
		t.Fatalf("get deleted repo: code=%d body=%+v", code, errEnv)
	}
	if code := doJSON(t, http.MethodGet, ts.URL+"/api/v1/nope", nil, &errEnv); code != http.StatusNotFound || errEnv.Error.Code != "route_not_found" {
		t.Fatalf("unknown api route: code=%d body=%+v", code, errEnv)
	}
}
