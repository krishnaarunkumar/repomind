package api_test

import (
	"encoding/json"
	"fmt"
	"hash/fnv"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"repomind/internal/api"
	"repomind/internal/domain"
	"repomind/internal/embed"
	"repomind/internal/service"
	"repomind/internal/testkit"
	"repomind/internal/words"
)

// pretendVoyage makes vectors in which "slow" and "throttle" are the same.
type pretendVoyage struct {
	mu    sync.Mutex
	texts []string
	fail  int
}

func (p *pretendVoyage) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.fail != 0 {
		w.WriteHeader(p.fail)
		return
	}
	var in struct{ Input []string }
	_ = json.NewDecoder(r.Body).Decode(&in)
	p.texts = append(p.texts, in.Input...)
	data, tokens := []any{}, 0
	for i, text := range in.Input {
		v := make([]float32, embed.Dimensions)
		for _, word := range words.Split(text) {
			if word == "slow" {
				word = "throttl"
			}
			h := fnv.New32()
			_, _ = h.Write([]byte(word))
			v[h.Sum32()%embed.Dimensions]++
			tokens++
		}
		data = append(data, map[string]any{"index": i, "embedding": v})
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"data": data, "usage": map[string]int{"total_tokens": tokens}})
}

// sent returns what was received since the last call.
func (p *pretendVoyage) sent() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := p.texts
	p.texts = nil
	return out
}

func TestSearchByMeaning(t *testing.T) {
	dir := makeRepo(t)
	code := "package main\n\nfunc Throttle() int {\n\treturn 1\n}\n\nfunc Paint() int {\n\treturn 2\n}\n"
	write := func(text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, "guard.go"), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(code)
	voyage := &pretendVoyage{}
	remote := httptest.NewServer(voyage)
	defer remote.Close()
	store := testkit.Store(t)
	meter := func(limit int) *embed.Meter {
		return embed.NewMeter(embed.NewVoyage("k", "voyage-code-4").At(remote.URL, time.Millisecond), store, limit)
	}
	worker := testkit.Worker(store)
	worker.UseEmbeddings(meter(1_000_000))
	svc := service.New(store, testkit.Registry(), []string{dir})
	ts := httptest.NewServer(api.New(svc, "", "test", slog.New(slog.DiscardHandler), api.SignIn{}).Router())
	defer ts.Close()
	var repo domain.Repo
	doJSON(t, "POST", ts.URL+"/api/v1/repositories", map[string]string{"provider": "local", "path": dir}, &repo)
	url := fmt.Sprintf("%s/api/v1/repositories/%d", ts.URL, repo.ID)
	index := func() {
		t.Helper()
		if _, err := worker.RunNow(t.Context(), repo.ID, domain.IndexIncremental); err != nil {
			t.Fatal(err)
		}
	}
	set := func(on bool, want int) {
		t.Helper()
		if code := doJSON(t, "PATCH", url, map[string]any{"meaning": on}, &repo); code != want {
			t.Fatalf("meaning %v: status %d", on, code)
		}
	}
	ask := func() (domain.ContextPack, bool) {
		t.Helper()
		var p domain.ContextPack
		if code := doJSON(t, "POST", url+"/context", map[string]any{"task": "Slow down greedy clients"}, &p); code != 200 {
			t.Fatalf("context: %d", code)
		}
		found := false
		for _, i := range p.Items {
			found = found || i.Section == "source" && i.Symbol != nil && i.Symbol.Name == "Throttle" && strings.Contains(strings.Join(i.Reasons, " "), "similar meaning")
		}
		return p, found
	}

	// Without a key it cannot be turned on.
	set(true, 409)
	svc.EnableEmbeddings(meter(1_000_000))
	// With a key, nothing is sent before the owner agrees.
	index()
	if _, found := ask(); found || len(voyage.sent()) != 0 {
		t.Fatal("something was sent without consent")
	}
	set(true, 200)
	if !repo.Meaning || !repo.MeaningAvailable || repo.MeaningNote == "" {
		t.Fatalf("after turning on: %+v", repo)
	}
	index()
	first := voyage.sent()
	if len(first) == 0 || !strings.Contains(strings.Join(first, "\n"), "func Throttle() int {\n\treturn 1") {
		t.Fatalf("sent: %q", first)
	}
	repo = domain.Repo{}
	if doJSON(t, "GET", url, nil, &repo) == 200 && repo.MeaningNote != "" {
		t.Fatalf("note: %s", repo.MeaningNote)
	}
	if _, found := ask(); !found {
		t.Fatal("the function with another word was not found")
	}
	if q := voyage.sent(); len(q) != 1 || q[0] != "Slow down greedy clients" {
		t.Fatalf("a question sends only the task: %q", q)
	}
	index()
	if again := voyage.sent(); len(again) != 0 {
		t.Fatalf("unchanged code was sent again: %q", again)
	}
	write(strings.Replace(code, "return 2", "return 3", 1))
	index()
	if again := voyage.sent(); len(again) != 1 || !strings.Contains(again[0], "Paint") {
		t.Fatalf("after one edit: %q", again)
	}

	// Problems are said, and do not stop anything else.
	voyage.fail = 401
	if p, found := ask(); found || !strings.Contains(strings.Join(p.Limitations, " "), "does not accept the key") {
		t.Fatalf("a refused key: %v", p.Limitations)
	}
	voyage.fail = 0
	svc.EnableEmbeddings(meter(1))
	if p, _ := ask(); !strings.Contains(strings.Join(p.Limitations, " "), "monthly limit") || len(voyage.sent()) != 0 {
		t.Fatalf("over the limit: %v", p.Limitations)
	}
	worker.UseEmbeddings(meter(1))
	write(strings.Replace(code, "return 2", "return 4", 1))
	index()
	repo = domain.Repo{}
	if doJSON(t, "GET", url, nil, &repo) == 200 && (!strings.Contains(repo.MeaningNote, "monthly limit") || repo.Status != domain.RepoReady) {
		t.Fatalf("over the limit: %+v", repo)
	}

	set(false, 200)
	if missing, err := store.MissingVectors(t.Context(), repo.ID, repo.Revision.ID, "voyage-code-4"); err != nil || len(missing) < 5 {
		t.Fatalf("the vectors are still there: %d missing, %v", len(missing), err)
	}
	svc.EnableEmbeddings(meter(1_000_000))
	index()
	if _, found := ask(); found || len(voyage.sent()) != 0 {
		t.Fatal("something was sent after it was turned off")
	}
}
