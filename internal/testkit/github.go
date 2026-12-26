package testkit

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"

	"repomind/internal/github"
)

// HubRepo is a repository on the pretended GitHub.
type HubRepo struct {
	ID      int64
	Private bool
	// Branches maps a branch to its commit, and Files a commit to its content.
	Branches map[string]string
	Files    map[string]map[string]string
	// Parents maps a commit to the one before it.
	Parents map[string]string
	// Readers are the logins that may see a private repository.
	Readers   []string
	Installed bool
}

// Hub pretends to be GitHub. A sign-in code is simply the login of the user.
type Hub struct {
	*httptest.Server
	Key *rsa.PrivateKey

	mu    sync.Mutex
	Users map[string]int64
	Repos map[string]*HubRepo
	// Extra entries are added to every archive.
	Extra []tar.Header
	Down  bool
	// Revoked refuses the tokens of all users.
	Revoked bool
}

func NewHub(t testing.TB) *Hub {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	h := &Hub{Key: key, Users: map[string]int64{}, Repos: map[string]*HubRepo{}}
	h.Server = httptest.NewServer(http.HandlerFunc(h.serve))
	t.Cleanup(h.Close)
	return h
}

func (h *Hub) Client() *github.Client {
	return github.New(github.Config{AppID: "1", ClientID: "id", ClientSecret: "secret", Key: h.Key, APIURL: h.URL, WebURL: h.URL})
}

// Change edits the state while requests may be running.
func (h *Hub) Change(edit func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	edit()
}

func (h *Hub) serve(w http.ResponseWriter, r *http.Request) {
	h.mu.Lock()
	defer h.mu.Unlock()
	reply := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	type m = map[string]any
	if h.Down {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	login, isUser := strings.CutPrefix(token, "user-")
	if isUser && h.Revoked {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	installed, isInstallation := strings.CutPrefix(token, "installation-")
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	describe := func(name string, repo *HubRepo) m {
		return m{"id": repo.ID, "full_name": name, "private": repo.Private, "default_branch": "main"}
	}
	switch {
	case r.URL.Path == "/login/oauth/access_token":
		if r.FormValue("client_secret") != "secret" || r.FormValue("code_verifier") == "" || h.Users[r.FormValue("code")] == 0 {
			reply(m{"error": "bad_verification_code"})
			return
		}
		reply(m{"access_token": "user-" + r.FormValue("code"), "expires_in": 28800})
	case r.URL.Path == "/login/oauth/authorize":
		// Everybody approves at once, as the first user in alphabetical order.
		q := r.URL.Query()
		back := url.Values{"code": {slices.Min(slices.Collect(maps.Keys(h.Users)))}, "state": {q.Get("state")}}
		http.Redirect(w, r, q.Get("redirect_uri")+"?"+back.Encode(), http.StatusFound)
	case r.URL.Path == "/app":
		reply(m{"slug": "repomind-test"})
	case r.URL.Path == "/user":
		reply(m{"id": h.Users[login], "login": login, "name": ""})
	case r.URL.Path == "/user/installations":
		reply(m{"installations": []m{{"id": 5}}})
	case strings.HasPrefix(r.URL.Path, "/user/installations/"):
		list := []m{}
		for name, repo := range h.Repos {
			if repo.Installed && h.reads(repo, login) {
				list = append(list, describe(name, repo))
			}
		}
		reply(m{"repositories": list})
	case strings.HasPrefix(r.URL.Path, "/app/installations/"):
		var body struct {
			IDs []int64 `json:"repository_ids"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		reply(m{"token": fmt.Sprint("installation-", body.IDs[0])})
	case parts[0] == "repos" && len(parts) >= 3:
		name := parts[1] + "/" + parts[2]
		repo := h.Repos[name]
		last := parts[len(parts)-1]
		if repo != nil && last == "installation" && repo.Installed {
			reply(m{"id": 5})
			return
		}
		allowed := repo != nil && (!repo.Private || isUser && h.reads(repo, login) || isInstallation && installed == fmt.Sprint(repo.ID))
		if !allowed || last == "installation" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		switch {
		case len(parts) == 3:
			reply(describe(name, repo))
		case parts[3] == "branches":
			list := []m{}
			for b := range repo.Branches {
				list = append(list, m{"name": b})
			}
			reply(list)
		case parts[3] == "compare":
			base, head, _ := strings.Cut(last, "...")
			if commit, ok := repo.Branches[base]; ok {
				base = commit
			}
			if repo.Files[base] == nil || repo.Files[head] == nil {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			reply(m{"merge_base_commit": m{"sha": base, "commit": m{"message": "Base\n\nbody"}}, "files": repo.diff(base, head)})
		case parts[3] == "commits" && len(parts) == 4:
			list := []m{}
			for at := r.URL.Query().Get("sha"); at != ""; at = repo.Parents[at] {
				list = append(list, repo.commit(at))
			}
			reply(list)
		case parts[3] == "commits":
			ref := strings.Join(parts[4:], "/")
			if commit, ok := repo.Branches[ref]; ok {
				ref = commit
			}
			if repo.Files[ref] == nil {
				w.WriteHeader(http.StatusUnprocessableEntity)
				return
			}
			commit := repo.commit(ref)
			commit["files"] = repo.diff(repo.Parents[ref], ref)
			reply(commit)
		case parts[3] == "contents":
			body, ok := repo.Files[r.URL.Query().Get("ref")][strings.Join(parts[4:], "/")]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			reply(m{"encoding": "base64", "content": base64.StdEncoding.EncodeToString([]byte(body)) + "\n"})
		case parts[3] == "tarball":
			_, _ = w.Write(Archive(repo.Files[last], h.Extra))
		}
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func (repo *HubRepo) commit(id string) map[string]any {
	type m = map[string]any
	parents := []m{}
	if p := repo.Parents[id]; p != "" {
		parents = append(parents, m{"sha": p})
	}
	return m{"sha": id, "parents": parents, "commit": m{"message": "Change " + id[:1] + "\n\nMore text", "author": m{"name": "Ann", "date": "2026-12-01T10:00:00Z"}}}
}

// diff replaces whole files, as a patch of GitHub would when every line differs.
func (repo *HubRepo) diff(from, to string) []map[string]any {
	out := []map[string]any{}
	lines := func(sign, text string) (string, int) {
		list := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
		return sign + strings.Join(list, "\n"+sign), len(list)
	}
	for _, name := range slices.Sorted(maps.Keys(repo.Files[to])) {
		now := repo.Files[to][name]
		old, both := repo.Files[from][name]
		if both && old == now {
			continue
		}
		added, n := lines("+", now)
		file := map[string]any{"filename": name, "status": "added", "patch": fmt.Sprintf("@@ -0,0 +1,%d @@\n%s", n, added)}
		if both {
			removed, o := lines("-", old)
			file["status"], file["patch"] = "modified", fmt.Sprintf("@@ -1,%d +1,%d @@\n%s\n%s", o, n, removed, added)
		}
		out = append(out, file)
	}
	for _, name := range slices.Sorted(maps.Keys(repo.Files[from])) {
		if _, left := repo.Files[to][name]; !left {
			out = append(out, map[string]any{"filename": name, "status": "removed"})
		}
	}
	return out
}

func (h *Hub) reads(repo *HubRepo, login string) bool {
	return !repo.Private || slices.Contains(repo.Readers, login)
}

// Archive packs files the way GitHub does, inside one top directory.
func Archive(files map[string]string, extra []tar.Header) []byte {
	var out bytes.Buffer
	zip := gzip.NewWriter(&out)
	t := tar.NewWriter(zip)
	write := func(h tar.Header, body string) {
		h.Size = int64(len(body))
		if h.Mode == 0 {
			h.Mode = 0o644
		}
		_ = t.WriteHeader(&h)
		_, _ = t.Write([]byte(body))
	}
	for name, body := range files {
		write(tar.Header{Typeflag: tar.TypeReg, Name: "top-1234567/" + name}, body)
	}
	for _, h := range extra {
		body := ""
		if h.Typeflag == tar.TypeReg {
			body = "package evil\n"
		}
		write(h, body)
	}
	_ = t.Close()
	_ = zip.Close()
	return out.Bytes()
}
