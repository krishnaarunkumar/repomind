package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"repomind/internal/api"
	"repomind/internal/domain"
	"repomind/internal/service"
	"repomind/internal/testkit"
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

func repoCommit(t *testing.T, dir string) string {
	t.Helper()
	out, err := exec.Command("git", "-C", dir, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}
	return string(bytes.TrimSpace(out))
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
	checkResponse(t, method, req.URL.Path, resp.StatusCode, raw)
	if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			t.Fatalf("decode %s %s (%d): %v: %s", method, url, resp.StatusCode, err, raw)
		}
	}
	return resp.StatusCode
}

func TestAPIRoutes(t *testing.T) {
	dir := makeRepo(t)
	store := testkit.Store(t)
	ctx, stop := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	go func() { _ = testkit.Worker(store).Run(ctx); close(stopped) }()
	defer func() { stop(); <-stopped }()
	outside := makeRepo(t)
	srv := api.New(service.New(store, testkit.Registry(), []string{dir}), "", "test", slog.New(slog.DiscardHandler), api.SignIn{})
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
	if code := doJSON(t, http.MethodPost, ts.URL+"/api/v1/repositories", map[string]string{"provider": "local", "path": "/no/such/repo"}, &errEnv); code != http.StatusBadRequest || errEnv.Error.Code != "invalid_path" {
		t.Fatalf("invalid repo: code=%d body=%+v", code, errEnv)
	}

	// A real repository outside the allowed roots looks the same as a missing one,
	// also when reached through a link.
	link := filepath.Join(dir, "escape")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{outside, link, filepath.Join(dir, "..", filepath.Base(outside))} {
		if code := doJSON(t, http.MethodPost, ts.URL+"/api/v1/repositories", map[string]string{"provider": "local", "path": path}, &errEnv); code != http.StatusBadRequest || errEnv.Error.Code != "invalid_path" {
			t.Fatalf("path outside the roots: code=%d body=%+v", code, errEnv)
		}
	}

	// A directory without .git is rejected.
	plain := filepath.Join(dir, "plain")
	if err := os.Mkdir(plain, 0o755); err != nil {
		t.Fatal(err)
	}
	if code := doJSON(t, http.MethodPost, ts.URL+"/api/v1/repositories", map[string]string{"provider": "local", "path": plain}, &errEnv); code != http.StatusBadRequest || errEnv.Error.Code != "not_a_git_repo" {
		t.Fatalf("non-git repo: code=%d body=%+v", code, errEnv)
	}

	var repo domain.Repo
	if code := doJSON(t, http.MethodPost, ts.URL+"/api/v1/repositories", map[string]string{"provider": "local", "path": dir}, &repo); code != http.StatusCreated || repo.ID == 0 {
		t.Fatalf("create repo: code=%d body=%+v", code, repo)
	}
	if code := doJSON(t, http.MethodPost, ts.URL+"/api/v1/repositories", map[string]string{"provider": "local", "path": dir}, &errEnv); code != http.StatusConflict || errEnv.Error.Code != "repo_exists" {
		t.Fatalf("duplicate repo: code=%d body=%+v", code, errEnv)
	}

	symbolsURL := fmt.Sprintf("%s/api/v1/repositories/%d/symbols", ts.URL, repo.ID)
	if code := doJSON(t, http.MethodGet, symbolsURL, nil, &errEnv); code != http.StatusConflict || errEnv.Error.Code != "not_indexed" {
		t.Fatalf("query before indexing: code=%d body=%+v", code, errEnv)
	}

	var accepted domain.IndexJob
	if code := doJSON(t, http.MethodPost, fmt.Sprintf("%s/api/v1/repositories/%d/index", ts.URL, repo.ID), map[string]string{"mode": "full"}, &accepted); code != http.StatusAccepted || accepted.ID == 0 {
		t.Fatalf("start index: code=%d body=%+v", code, accepted)
	}

	var job domain.IndexJob
	deadline := time.Now().Add(15 * time.Second)
	for {
		code := doJSON(t, http.MethodGet, fmt.Sprintf("%s/api/v1/jobs/%d", ts.URL, accepted.ID), nil, &job)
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

	var latest struct{ Job domain.IndexJob }
	if code := doJSON(t, http.MethodGet, fmt.Sprintf("%s/api/v1/repositories/%d/index-status", ts.URL, repo.ID), nil, &latest); code != http.StatusOK || latest.Job.ID != job.ID {
		t.Fatalf("latest job: code=%d body=%+v", code, latest)
	}

	var page domain.SymbolPage
	if code := doJSON(t, http.MethodGet, fmt.Sprintf("%s/api/v1/repositories/%d/symbols?q=helper&limit=10", ts.URL, repo.ID), nil, &page); code != http.StatusOK || len(page.Symbols) == 0 {
		t.Fatalf("list symbols: code=%d body=%+v", code, page)
	}
	var helperSym domain.Symbol
	for _, s := range page.Symbols {
		if s.Name == "helper" {
			helperSym = s
			break
		}
	}
	if helperSym.Key == "" {
		t.Fatalf("helper symbol not found: %+v", page.Symbols)
	}

	for _, path := range []string{"/revisions", "/diagnostics", ""} {
		if code := doJSON(t, http.MethodGet, fmt.Sprintf("%s/api/v1/repositories/%d%s", ts.URL, repo.ID, path), nil, nil); code != http.StatusOK {
			t.Fatalf("%s: code=%d", path, code)
		}
	}
	for _, path := range []string{"/readyz", "/api/v1/languages"} {
		if code := doJSON(t, http.MethodGet, ts.URL+path, nil, nil); code != http.StatusOK {
			t.Fatalf("%s: code=%d", path, code)
		}
	}
	if code := doJSON(t, http.MethodGet, symbolsURL+"?revision=0000000", nil, &errEnv); code != http.StatusNotFound {
		t.Fatalf("unknown revision: code=%d body=%+v", code, errEnv)
	}

	var searchResp struct {
		Count   int                   `json:"count"`
		Results []domain.SearchResult `json:"results"`
	}
	if code := doJSON(t, http.MethodGet, fmt.Sprintf("%s/api/v1/repositories/%d/search?q=helper", ts.URL, repo.ID), nil, &searchResp); code != http.StatusOK || searchResp.Count == 0 {
		t.Fatalf("search: code=%d body=%+v", code, searchResp)
	}
	if code := doJSON(t, http.MethodGet, fmt.Sprintf("%s/api/v1/repositories/%d/search", ts.URL, repo.ID), nil, &errEnv); code != http.StatusBadRequest || errEnv.Error.Code != "missing_query" {
		t.Fatalf("missing query: code=%d body=%+v", code, errEnv)
	}

	var detail domain.SymbolDetail
	if code := doJSON(t, http.MethodGet, symbolsURL+"/"+helperSym.Key, nil, &detail); code != http.StatusOK || len(detail.Callers) == 0 {
		t.Fatalf("symbol detail: code=%d body=%+v", code, detail)
	}

	var graphData domain.GraphData
	if code := doJSON(t, http.MethodGet, fmt.Sprintf("%s/api/v1/repositories/%d/graph?symbol=%s&depth=2&confidence=all", ts.URL, repo.ID, helperSym.Key), nil, &graphData); code != http.StatusOK || len(graphData.Nodes) < 2 || len(graphData.Edges) == 0 {
		t.Fatalf("graph: code=%d body=%+v", code, graphData)
	}

	filesURL := fmt.Sprintf("%s/api/v1/repositories/%d/files", ts.URL, repo.ID)
	var files domain.FileMap
	if code := doJSON(t, http.MethodGet, filesURL+"?folder=", nil, &files); code != http.StatusOK || len(files.Files) != 2 || files.Links == nil {
		t.Fatalf("files: code=%d body=%+v", code, files)
	}
	var inside domain.FileSymbols
	if code := doJSON(t, http.MethodGet, filesURL+"/symbols?path="+files.Files[0].Path, nil, &inside); code != http.StatusOK || len(inside.Symbols) == 0 {
		t.Fatalf("file symbols: code=%d body=%+v", code, inside)
	}
	if code := doJSON(t, http.MethodGet, filesURL+"/evidence?source=a&target=b", nil, nil); code != http.StatusOK {
		t.Fatalf("file evidence: code=%d", code)
	}
	for path, want := range map[string]string{"?folder=nope": "folder_not_found", "/symbols?path=nope": "file_not_found", "/evidence?source=a&target=a": "invalid_files"} {
		if code := doJSON(t, http.MethodGet, filesURL+path, nil, &errEnv); code < 400 || errEnv.Error.Code != want {
			t.Fatalf("%s: code=%d body=%+v", path, code, errEnv)
		}
	}
	foldersURL := fmt.Sprintf("%s/api/v1/repositories/%d/folders", ts.URL, repo.ID)
	var folders domain.FolderMap
	if code := doJSON(t, http.MethodGet, foldersURL, nil, &folders); code != http.StatusOK || len(folders.Folders) != 1 || folders.Folders[0].Files != 2 || folders.Links == nil {
		t.Fatalf("folders: code=%d body=%+v", code, folders)
	}
	if code := doJSON(t, http.MethodGet, foldersURL+"/evidence?source=&target=lib", nil, nil); code != http.StatusOK {
		t.Fatalf("folder evidence: code=%d", code)
	}
	if code := doJSON(t, http.MethodGet, foldersURL+"/evidence?source=a&target=a", nil, &errEnv); code != http.StatusBadRequest || errEnv.Error.Code != "invalid_folders" {
		t.Fatalf("folder evidence for one folder: code=%d body=%+v", code, errEnv)
	}

	var impact domain.ImpactReport
	if code := doJSON(t, http.MethodPost, fmt.Sprintf("%s/api/v1/repositories/%d/impact", ts.URL, repo.ID), map[string]string{"symbol": helperSym.Key, "revision": repoCommit(t, dir)[:7]}, &impact); code != http.StatusOK || len(impact.Direct) == 0 {
		t.Fatalf("impact: code=%d body=%+v", code, impact)
	}
	if impact.Outcome != domain.ImpactFound || len(impact.Limitations) == 0 || impact.UnresolvedCalls == nil || impact.FileScopeCallers == nil {
		t.Fatalf("impact response is missing its completeness fields: %+v", impact)
	}
	if code := doJSON(t, http.MethodPost, fmt.Sprintf("%s/api/v1/repositories/%d/impact", ts.URL, repo.ID), map[string]string{}, &errEnv); code != http.StatusBadRequest || errEnv.Error.Code != "missing_symbol" {
		t.Fatalf("impact missing symbol: code=%d body=%+v", code, errEnv)
	}

	var repos struct {
		Repos []domain.Repo `json:"repositories"`
	}
	if code := doJSON(t, http.MethodGet, ts.URL+"/api/v1/repositories", nil, &repos); code != http.StatusOK || len(repos.Repos) != 1 || repos.Repos[0].Revision == nil || repos.Repos[0].Revision.Counts.Files == 0 {
		t.Fatalf("list repos: code=%d body=%+v", code, repos)
	}

	if code := doJSON(t, http.MethodDelete, fmt.Sprintf("%s/api/v1/repositories/%d", ts.URL, repo.ID), nil, nil); code != http.StatusNoContent {
		t.Fatalf("delete repo: code=%d", code)
	}
	if code := doJSON(t, http.MethodGet, fmt.Sprintf("%s/api/v1/repositories/%d", ts.URL, repo.ID), nil, &errEnv); code != http.StatusNotFound || errEnv.Error.Code != "not_found" {
		t.Fatalf("get deleted repo: code=%d body=%+v", code, errEnv)
	}
	if code := doJSON(t, http.MethodGet, ts.URL+"/api/v1/nope", nil, &errEnv); code != http.StatusNotFound || errEnv.Error.Code != "route_not_found" {
		t.Fatalf("unknown api route: code=%d body=%+v", code, errEnv)
	}
}
