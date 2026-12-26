package api_test

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"repomind/internal/api"
	"repomind/internal/domain"
	"repomind/internal/github"
	"repomind/internal/service"
	"repomind/internal/store/postgres"
	"repomind/internal/testkit"
)

const webhookSecret = "hook"

var (
	first  = strings.Repeat("a", 40)
	second = strings.Repeat("b", 40)
	third  = strings.Repeat("c", 40)
)

type world struct {
	t         *testing.T
	hub       *testkit.Hub
	url       string
	store     *postgres.Store
	downloads string
	localRepo string
}

func newWorld(t *testing.T) *world {
	hub := testkit.NewHub(t)
	hub.Users = map[string]int64{"ann": 11, "bob": 12}
	code := func(name string) map[string]string {
		return map[string]string{"go.mod": "module m\n", "a.go": "package m\n\nfunc " + name + "() {}\n", "README.md": "hello"}
	}
	hub.Repos["ann/secret"] = &testkit.HubRepo{
		ID: 21, Private: true, Installed: true, Readers: []string{"ann"},
		Branches: map[string]string{"main": first, "feature/x": second},
		Files:    map[string]map[string]string{first: code("One"), second: code("Two"), third: code("Three")},
		Parents:  map[string]string{second: first, third: second},
	}
	hub.Repos["org/open"] = &testkit.HubRepo{ID: 22, Branches: map[string]string{"main": first}, Files: map[string]map[string]string{first: code("Open")}}
	hub.Extra = []tar.Header{
		{Typeflag: tar.TypeSymlink, Name: "top-1234567/etc", Linkname: "/etc"},
		{Typeflag: tar.TypeReg, Name: "top-1234567/../../escape.go"},
	}

	w := &world{t: t, hub: hub, store: testkit.Store(t), downloads: t.TempDir(), localRepo: makeRepo(t)}
	worker := testkit.Worker(w.store)
	worker.UseGitHub(hub.Client(), github.DefaultLimits(1<<20), w.downloads)
	ctx, stop := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	go func() { _ = worker.Run(ctx); close(stopped) }()
	t.Cleanup(func() { stop(); <-stopped })

	svc := service.New(w.store, testkit.Registry(), []string{w.localRepo})
	if err := svc.EnableGitHub(hub.Client(), hub.Key); err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewUnstartedServer(nil)
	w.url = "http://" + ts.Listener.Addr().String()
	ts.Config.Handler = api.New(svc, "", "test", slog.New(slog.DiscardHandler), api.SignIn{PublicURL: w.url, WebhookSecret: webhookSecret}).Router()
	ts.Start()
	t.Cleanup(ts.Close)
	return w
}

// person is a browser: it keeps cookies and does not follow redirects.
type person struct {
	w    *world
	http *http.Client
}

func (w *world) visitor() *person {
	jar, _ := cookiejar.New(nil)
	return &person{w, &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

func (w *world) signIn(login string) *person {
	w.t.Helper()
	p := w.visitor()
	_, to := p.open("/api/v1/auth/github/login")
	if to.Query().Get("code_challenge") == "" || to.Query().Get("redirect_uri") != w.url+"/api/v1/auth/github/callback" {
		w.t.Fatalf("sign-in address: %s", to)
	}
	if status, back := p.open("/api/v1/auth/github/callback?code=" + login + "&state=" + to.Query().Get("state")); status != 302 || back.String() != "/" {
		w.t.Fatalf("sign-in of %s: %d %s", login, status, back)
	}
	return p
}

func (p *person) open(path string) (int, *url.URL) {
	p.w.t.Helper()
	res, err := p.http.Get(p.w.url + path)
	if err != nil {
		p.w.t.Fatal(err)
	}
	res.Body.Close()
	to, _ := url.Parse(res.Header.Get("Location"))
	return res.StatusCode, to
}

func (p *person) do(method, path string, body, out any, headers ...string) (int, string) {
	p.w.t.Helper()
	var payload []byte
	if raw, ok := body.([]byte); ok {
		payload = raw
	} else if body != nil {
		payload, _ = json.Marshal(body)
	}
	req, err := http.NewRequest(method, p.w.url+path, bytes.NewReader(payload))
	if err != nil {
		p.w.t.Fatal(err)
	}
	for i := 0; i < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	res, err := p.http.Do(req)
	if err != nil {
		p.w.t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	checkResponse(p.w.t, method, req.URL.Path, res.StatusCode, raw)
	var problem struct {
		Error struct{ Code string }
	}
	_ = json.Unmarshal(raw, &problem)
	if out != nil {
		_ = json.Unmarshal(raw, out)
	}
	return res.StatusCode, problem.Error.Code
}

func (p *person) want(status int, code, method, path string, body, out any, headers ...string) {
	p.w.t.Helper()
	if s, c := p.do(method, path, body, out, headers...); s != status || c != code {
		p.w.t.Fatalf("%s %s: got %d %q, want %d %q", method, path, s, c, status, code)
	}
}

type m = map[string]string

func (p *person) index(id int64, body any, commit string) {
	p.w.t.Helper()
	p.want(202, "", "POST", fmt.Sprintf("/api/v1/repositories/%d/index", id), body, nil)
	p.waitFor(id, commit)
}

func (p *person) waitFor(id int64, commit string) {
	p.w.t.Helper()
	for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		var status struct{ Job *domain.IndexJob }
		var repo domain.Repo
		p.do("GET", fmt.Sprintf("/api/v1/repositories/%d/index-status", id), nil, &status)
		p.do("GET", fmt.Sprintf("/api/v1/repositories/%d", id), nil, &repo)
		if status.Job != nil && status.Job.Status == domain.JobFailed {
			p.w.t.Fatalf("job failed: %s", status.Job.Error)
		}
		if repo.Revision != nil && repo.Revision.Commit == commit && status.Job.Status == domain.JobSucceeded {
			return
		}
		if time.Now().After(deadline) {
			p.w.t.Fatalf("commit %s was not indexed: %+v %+v", commit, repo, status.Job)
		}
	}
}

func TestEveryPrivateRouteNeedsASession(t *testing.T) {
	w := newWorld(t)
	svc := service.New(nil, testkit.Registry(), nil)
	public := []string{"/healthz", "/readyz", "/api/v1/session", "/api/v1/languages", "/api/v1/github/webhook",
		"/api/v1/auth/github/login", "/api/v1/auth/github/callback", "/api/v1/auth/logout"}
	checked := 0
	for _, r := range api.New(svc, "", "", slog.New(slog.DiscardHandler), api.SignIn{}).Router().Routes() {
		if slices.Contains(public, r.Path) {
			continue
		}
		path := strings.NewReplacer(":id", "1", ":symbol", "x").Replace(r.Path)
		w.visitor().want(401, "sign_in_required", r.Method, path, nil, nil)
		w.visitor().want(401, "sign_in_required", r.Method, path, nil, nil, "Cookie", "repomind_session=guess")
		checked++
	}
	if checked < 15 {
		t.Fatalf("only %d routes were checked", checked)
	}
}

func TestSignIn(t *testing.T) {
	w := newWorld(t)
	p := w.visitor()
	var session struct {
		SignInRequired bool `json:"sign_in_required"`
		LocalSources   bool `json:"local_sources"`
		User           *domain.User
	}
	p.want(200, "", "GET", "/api/v1/session", nil, &session)
	if !session.SignInRequired || session.User != nil || session.LocalSources {
		t.Fatalf("before sign-in: %+v", session)
	}
	// A link made by someone else carries a state this browser never got.
	for _, path := range []string{"?code=ann&state=x", "?code=ann&state=", "?code=ann"} {
		if _, to := p.open("/api/v1/auth/github/callback" + path); to.String() != "/?sign_in=expired" {
			t.Errorf("%s led to %s", path, to)
		}
	}
	_, to := p.open("/api/v1/auth/github/login")
	if _, back := p.open("/api/v1/auth/github/callback?code=stranger&state=" + to.Query().Get("state")); back.String() != "/?sign_in=failed" {
		t.Errorf("a refused code led to %s", back)
	}

	ann := w.signIn("ann")
	ann.want(200, "", "GET", "/api/v1/session", nil, &session)
	if session.User == nil || session.User.Login != "ann" || session.User.Name != "ann" || !session.LocalSources {
		t.Fatalf("after sign-in: %+v", session)
	}
	ann.want(403, "cross_site_request", "POST", "/api/v1/auth/logout", nil, nil, "Sec-Fetch-Site", "cross-site")
	ann.want(200, "", "GET", "/api/v1/repositories", nil, nil)

	site, _ := url.Parse(w.url)
	cookie := ann.http.Jar.Cookies(site)[0]
	ann.want(204, "", "POST", "/api/v1/auth/logout", nil, nil)
	// The old cookie is worthless, not only removed from the browser.
	w.visitor().want(401, "sign_in_required", "GET", "/api/v1/repositories", nil, nil, "Cookie", cookie.String())
}

func TestWorkspacesAreSeparate(t *testing.T) {
	w := newWorld(t)
	ann, bob := w.signIn("ann"), w.signIn("bob")
	var local, private domain.Repo
	ann.want(201, "", "POST", "/api/v1/repositories", m{"provider": "local", "path": w.localRepo}, &local)
	ann.want(201, "", "POST", "/api/v1/repositories", m{"provider": "github", "repository": "ann/secret"}, &private)
	ann.index(private.ID, nil, first)

	bob.want(400, "local_sources_disabled", "POST", "/api/v1/repositories", m{"provider": "local", "path": w.localRepo}, nil)
	bob.want(404, "not_on_github", "POST", "/api/v1/repositories", m{"provider": "github", "repository": "ann/secret"}, nil)
	bob.want(404, "not_on_github", "GET", "/api/v1/github/branches?repository=ann/secret", nil, nil)
	var list struct{ Repositories []domain.Repo }
	bob.want(200, "", "GET", "/api/v1/repositories", nil, &list)
	if len(list.Repositories) != 0 {
		t.Fatalf("bob sees %+v", list.Repositories)
	}
	for _, id := range []int64{local.ID, private.ID} {
		for _, rest := range []string{"", "/symbols", "/graph", "/folders", "/revisions", "/diagnostics", "/index-status", "/search?q=One"} {
			bob.want(404, "not_found", "GET", fmt.Sprintf("/api/v1/repositories/%d%s", id, rest), nil, nil)
		}
		bob.want(404, "not_found", "POST", fmt.Sprintf("/api/v1/repositories/%d/index", id), nil, nil)
		bob.want(404, "not_found", "DELETE", fmt.Sprintf("/api/v1/repositories/%d", id), nil, nil)
	}
	bob.want(404, "not_found", "GET", "/api/v1/jobs/1", nil, nil)
}

func TestGitHubRepository(t *testing.T) {
	w := newWorld(t)
	ann := w.signIn("ann")
	var offered service.GitHubRepositories
	ann.want(200, "", "GET", "/api/v1/github/repositories", nil, &offered)
	if len(offered.Repositories) != 1 || offered.Repositories[0].FullName != "ann/secret" || !strings.HasSuffix(offered.InstallURL, "/apps/repomind-test/installations/new") {
		t.Fatalf("offered: %+v", offered)
	}
	var branches service.Branches
	ann.want(200, "", "GET", "/api/v1/github/branches?repository=ann/secret", nil, &branches)
	if len(branches.Branches) != 2 || branches.DefaultBranch != "main" {
		t.Fatalf("branches: %+v", branches)
	}
	for text, code := range map[string]string{
		"https://evil.example/a/b": "invalid_repository", "a": "invalid_repository", "a/..": "invalid_repository",
		"http://127.0.0.1/a/b": "invalid_repository", "https://github.com@evil.example/a/b": "invalid_repository", "a/b/c": "invalid_repository",
	} {
		ann.want(400, code, "POST", "/api/v1/repositories", m{"provider": "github", "repository": text}, nil)
	}
	for ref, code := range map[string]string{"nope": "unknown_ref", "../../user": "invalid_ref", "-x": "invalid_ref", "a b": "invalid_ref"} {
		ann.want(400, code, "POST", "/api/v1/repositories", m{"provider": "github", "repository": "ann/secret", "ref": ref}, nil)
	}

	var repo, open domain.Repo
	ann.want(201, "", "POST", "/api/v1/repositories", m{"provider": "github", "repository": "https://github.com/ann/secret.git"}, &repo)
	if repo.Ref != "main" || !repo.Private || repo.Path != "ann/secret" || repo.Name != "secret" {
		t.Fatalf("added: %+v", repo)
	}
	ann.want(409, "repo_exists", "POST", "/api/v1/repositories", m{"provider": "github", "repository": "ann/secret"}, nil)
	ann.index(repo.ID, nil, first)
	ann.index(repo.ID, m{"ref": "feature/x"}, second)
	ann.index(repo.ID, m{"ref": third}, third)
	ann.want(400, "unknown_ref", "POST", fmt.Sprintf("/api/v1/repositories/%d/index", repo.ID), m{"ref": "gone"}, nil)
	var page domain.SymbolPage
	ann.want(200, "", "GET", fmt.Sprintf("/api/v1/repositories/%d/symbols", repo.ID), nil, &page)
	if len(page.Symbols) != 1 || page.Symbols[0].Name != "Three" {
		t.Fatalf("symbols: %+v", page.Symbols)
	}

	changes := fmt.Sprintf("/api/v1/repositories/%d/changes", repo.ID)
	var report domain.ChangeReport
	ann.want(200, "", "POST", changes, nil, &report) // The commit before.
	if report.Base.Commit != second || report.Head.Commit != third || len(report.Files) != 1 || report.Files[0].Path != "a.go" || report.Files[0].AddedLines != 3 ||
		len(report.Symbols) != 1 || report.Symbols[0].Symbol.Name != "Three" || !report.RemovedKnown || len(report.Removed) != 1 || report.Removed[0].QualifiedName != "m.Two" {
		t.Fatalf("changes: %+v", report)
	}
	ann.want(200, "", "POST", changes, m{"base": "main"}, &report)
	if report.Base.Commit != first || report.Removed[0].QualifiedName != "m.One" {
		t.Fatalf("changes since main: %+v", report)
	}
	ann.want(404, "not_found", "POST", changes, m{"base": "gone"}, nil)
	ann.want(400, "invalid_ref", "POST", changes, m{"base": "../../user"}, nil)
	w.signIn("bob").want(404, "not_found", "POST", changes, nil, nil)
	var pack domain.ContextPack
	ann.want(200, "", "POST", fmt.Sprintf("/api/v1/repositories/%d/context", repo.ID), m{"task": "Change three"}, &pack)
	if !strings.Contains(pack.Text, "func Three() {}") || pack.Commit != third {
		t.Fatalf("context: %s", pack.Text)
	}
	w.signIn("bob").want(404, "not_found", "POST", fmt.Sprintf("/api/v1/repositories/%d/context", repo.ID), m{"task": "Change three"}, nil)
	var history domain.History
	ann.want(200, "", "GET", fmt.Sprintf("/api/v1/repositories/%d/history", repo.ID), nil, &history)
	if history.Total != 3 || history.Commits[0].Hash != third || history.Commits[0].Subject != "Change c" || len(history.MostChanged) != 1 || history.MostChanged[0] != (domain.FileCount{Path: "a.go", Changes: 3}) {
		t.Fatalf("history: %+v", history)
	}
	w.signIn("bob").want(404, "not_found", "GET", fmt.Sprintf("/api/v1/repositories/%d/history", repo.ID), nil, nil)

	// Public code needs no installation.
	ann.want(201, "", "POST", "/api/v1/repositories", m{"provider": "github", "repository": "org/open"}, &open)
	ann.index(open.ID, nil, first)

	if left, _ := os.ReadDir(w.downloads); len(left) != 0 {
		t.Fatalf("source code was left behind: %v", left)
	}
}

func TestLosingAccess(t *testing.T) {
	w := newWorld(t)
	ann := w.signIn("ann")
	var repo domain.Repo
	ann.want(201, "", "POST", "/api/v1/repositories", m{"provider": "github", "repository": "ann/secret"}, &repo)
	ann.index(repo.ID, nil, first)
	path := fmt.Sprintf("/api/v1/repositories/%d", repo.ID)
	state := func(p *person) domain.Repo {
		var list struct{ Repositories []domain.Repo }
		p.want(200, "", "GET", "/api/v1/repositories", nil, &list)
		return list.Repositories[0]
	}

	// Another server process has no earlier answer to rely on.
	again := func() *person {
		svc := service.New(w.store, testkit.Registry(), nil)
		if err := svc.EnableGitHub(w.hub.Client(), w.hub.Key); err != nil {
			t.Fatal(err)
		}
		ts := httptest.NewServer(api.New(svc, "", "test", slog.New(slog.DiscardHandler), api.SignIn{}).Router())
		t.Cleanup(ts.Close)
		other := *w
		other.url = ts.URL
		return &person{&other, ann.http}
	}
	w.hub.Change(func() { w.hub.Down = true })
	p := again()
	p.want(502, "github_unavailable", "GET", path+"/symbols", nil, nil)
	if got := state(p); got.Access != domain.AccessUnknown || got.Revision != nil {
		t.Fatalf("GitHub is down: %+v", got)
	}
	w.hub.Change(func() { w.hub.Down = false; w.hub.Repos["ann/secret"].Readers = nil })
	p = again()
	p.want(404, "no_access", "GET", path+"/symbols", nil, nil)
	p.want(404, "no_access", "POST", path+"/index", nil, nil)
	if got := state(p); got.Access != domain.AccessDenied || got.Revision != nil {
		t.Fatalf("access was removed: %+v", got)
	}
	// Another repository that takes the name is not the one that was added.
	w.hub.Change(func() { w.hub.Repos["ann/secret"].Readers = []string{"ann"}; w.hub.Repos["ann/secret"].ID = 99 })
	p = again()
	p.want(404, "no_access", "GET", path+"/symbols", nil, nil)
	p.want(204, "", "DELETE", path, nil, nil)
}

func TestRevokedTokenEndsTheSession(t *testing.T) {
	w := newWorld(t)
	ann := w.signIn("ann")
	w.hub.Change(func() { w.hub.Revoked = true })
	ann.want(401, "sign_in_required", "GET", "/api/v1/github/repositories", nil, nil)
	var session struct{ User *domain.User }
	ann.want(200, "", "GET", "/api/v1/session", nil, &session)
	if session.User != nil {
		t.Fatal("the session is still there, so the dashboard would not offer to sign in")
	}
}

func TestWebhook(t *testing.T) {
	w := newWorld(t)
	ann := w.signIn("ann")
	var repo domain.Repo
	ann.want(201, "", "POST", "/api/v1/repositories", m{"provider": "github", "repository": "ann/secret"}, &repo)
	ann.index(repo.ID, nil, first)

	send := func(status int, code, secret, ref string) {
		t.Helper()
		body := fmt.Appendf(nil, `{"ref":%q,"repository":{"id":21,"full_name":"ann/secret"}}`, ref)
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write(body)
		w.visitor().want(status, code, "POST", "/api/v1/github/webhook", body, nil,
			"X-GitHub-Event", "push", "X-Hub-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	}
	w.hub.Change(func() { w.hub.Repos["ann/secret"].Branches["main"] = third })
	send(401, "invalid_signature", "wrong", "refs/heads/main")
	send(204, "", webhookSecret, "refs/heads/feature/x")
	send(204, "", webhookSecret, "refs/tags/main")
	time.Sleep(1200 * time.Millisecond) // Two polls of the worker.
	var revisions struct{ Revisions []domain.Revision }
	ann.want(200, "", "GET", fmt.Sprintf("/api/v1/repositories/%d/revisions", repo.ID), nil, &revisions)
	if len(revisions.Revisions) != 1 {
		t.Fatalf("something else started an index run: %+v", revisions)
	}
	send(204, "", webhookSecret, "refs/heads/main")
	ann.waitFor(repo.ID, third)
}
