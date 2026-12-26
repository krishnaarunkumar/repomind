package api_test

import (
	"fmt"
	"log/slog"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"repomind/internal/api"
	"repomind/internal/domain"
	"repomind/internal/service"
	"repomind/internal/testkit"
)

func describe(r domain.ChangeReport) string {
	var out []string
	for _, f := range r.Files {
		line := fmt.Sprintf("%s %s +%d -%d", f.Status, strings.TrimSpace(f.OldPath+" "+f.Path), f.AddedLines, f.RemovedLines)
		if f.OutsideSymbols {
			line += " outside"
		}
		if f.Unmapped != "" {
			line += " unmapped"
		}
		out = append(out, line)
	}
	for _, s := range r.Symbols {
		out = append(out, s.Change+" "+s.Symbol.Name)
	}
	return strings.Join(out, "\n")
}

func TestLocalChangesAndHistory(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) {
		t.Helper()
		full := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=Ann", "-c", "user.email=ann@example.com", "-c", "core.autocrlf=false", "-c", "commit.gpgsign=false"}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	write("app.py", "import os\n\ndef total(items):\n    result = 0\n    return result\n\ndef old():\n    return 1\n\ndef main():\n    return total([])\n\nclass Cart:\n    size = 1\n\n    def add(self):\n        return total([])\n")
	write("tests/test_app.py", "from app import main\n\ndef test_main():\n    main()\n")
	write("same.py", "def same():\n    pass\n")
	write("moved.py", "def moved():\n    pass\n")
	write("gone.py", "def gone():\n    pass\n")
	write("vendor/lib.py", "def lib(): pass\n")
	write("notes.txt", "one\n")
	git("init", "-q", "-b", "main")
	git("add", "-A")
	git("commit", "-q", "-m", "First")

	store := testkit.Store(t)
	worker := testkit.Worker(store)
	ts := httptest.NewServer(api.New(service.New(store, testkit.Registry(), []string{dir}), "", "test", slog.New(slog.DiscardHandler), api.SignIn{}).Router())
	defer ts.Close()
	var repo domain.Repo
	if code := doJSON(t, "POST", ts.URL+"/api/v1/repositories", map[string]string{"provider": "local", "path": dir}, &repo); code != 201 {
		t.Fatalf("add: %d", code)
	}
	index := func() {
		t.Helper()
		if _, err := worker.RunNow(t.Context(), repo.ID, domain.IndexIncremental); err != nil {
			t.Fatal(err)
		}
	}
	changes := func(base string, want int) domain.ChangeReport {
		t.Helper()
		var r domain.ChangeReport
		if code := doJSON(t, "POST", fmt.Sprintf("%s/api/v1/repositories/%d/changes", ts.URL, repo.ID), map[string]any{"base": base}, &r); code != want {
			t.Fatalf("changes since %q: status %d", base, code)
		}
		return r
	}
	expect := func(r domain.ChangeReport, want string) {
		t.Helper()
		if got := describe(r); got != want {
			t.Fatalf("got\n%s\n\nwant\n%s", got, want)
		}
	}
	index()
	if r := changes("", 200); r.FilesTotal != 0 || r.Impact.Outcome != domain.ImpactNoneFound || r.Base.Subject != "First" || r.Head.Commit != "" {
		t.Fatalf("nothing changed: %+v", r)
	}

	write("app.py", "import os\n\ndef total(items):\n    result = 0\n    return result\n\ndef old():\n    return 1\n\ndef main():\n    return total([])\n\nclass Cart:\n    size = 1\n\n    def add(self):\n        return total([])\n\n\ndef extra(): pass\n")
	index()
	expect(changes("", 200), "modified app.py +3 -0\nadded extra") // Blank lines belong to nothing.

	// A context pack reads the same files, and does not show other content than was indexed.
	ask := func(body map[string]any, want int) domain.ContextPack {
		t.Helper()
		var p domain.ContextPack
		if code := doJSON(t, "POST", fmt.Sprintf("%s/api/v1/repositories/%d/context", ts.URL, repo.ID), body, &p); code != want {
			t.Fatalf("context %v: status %d", body, code)
		}
		return p
	}
	pack := ask(map[string]any{"task": "Round the total of a cart", "token_budget": 2000}, 200)
	if !strings.Contains(pack.Text, "def total(items):") || !strings.Contains(pack.Text, "test_main") || !strings.Contains(pack.Text, "First") || pack.Tokens > 2000 || pack.TokensExact {
		t.Fatalf("context: %s", pack.Text)
	}
	if pack := ask(map[string]any{"task": "Make it better", "file": "same.py"}, 200); !strings.Contains(pack.Text, "def same()") {
		t.Fatalf("starting from a file: %s", pack.Text)
	}
	ask(map[string]any{"task": "  "}, 400)
	ask(map[string]any{"task": "x", "token_budget": 10}, 400)
	ask(map[string]any{"task": "x", "languages": []string{"cobol"}}, 400)
	ask(map[string]any{"task": "x", "file": "../../etc/passwd"}, 404)
	ask(map[string]any{"task": "x", "symbol": "sym_none"}, 404)
	write("app.py", "def total(items): return 'secret'\n")
	if pack := ask(map[string]any{"task": "Round the total of a cart"}, 200); strings.Contains(pack.Text, "secret") || !strings.Contains(strings.Join(pack.Limitations, " "), "could not be read as it was indexed") {
		t.Fatalf("a changed file: %s", pack.Text)
	}

	// Edit without a commit.
	write("app.py", "import sys\n\ndef total(items):\n    result = 1\n    return result\n\ndef main():\n    return total([])\n\nclass Cart:\n    size = 2\n\n    def add(self):\n        return total([])\n\ndef fresh():\n    pass\n")
	write("same.py", "def same():\r\n    pass\r\n") // Another line end is no change.
	git("mv", "moved.py", "pkg_moved.py")
	git("rm", "-q", "gone.py")
	write("new.py", "from app import total\ndef brand_new():\n    total([])\n")
	if r := changes("", 200); !strings.Contains(strings.Join(r.Limitations, " "), "Index the repository again") || !strings.Contains(describe(r), "modified app.py +6 -6 unmapped\ndeleted gone.py +0 -0 unmapped") {
		t.Fatalf("files that changed after the index: %s\n%v", describe(r), r.Limitations)
	}
	index()
	r := changes("", 200)
	expect(r, "modified app.py +6 -6 outside\ndeleted gone.py +0 -2\nadded new.py +3 -0\nrenamed moved.py pkg_moved.py +0 -0\n"+
		"modified total\nmodified Cart\nadded fresh\nadded brand_new")
	var affected []string
	for _, i := range append(r.Impact.Direct, r.Impact.Transitive...) {
		affected = append(affected, i.Symbol.Name)
	}
	if strings.Join(affected, " ") != "main add test_main" || r.Impact.Target != nil || r.Impact.RelatedTestsTotal != 1 || r.Impact.RelatedTests[0].Symbol.Name != "test_main" {
		t.Fatalf("affected: %v, tests %+v", affected, r.Impact.RelatedTests)
	}
	if text := strings.Join(r.Limitations, " "); r.RemovedKnown || !strings.Contains(text, "no longer exist") || !strings.Contains(text, "outside functions") {
		t.Fatalf("limitations: %v", r.Limitations)
	}

	git("add", "-A")
	git("commit", "-q", "-m", "Second")
	index()
	if r := changes("", 200); r.FilesTotal != 0 {
		t.Fatalf("all is committed: %s", describe(r))
	}
	// The index of the first commit had edits, so it must not count as its content.
	if r = changes("HEAD~1", 200); r.RemovedKnown || len(r.Removed) != 0 || r.Base.Commit != git("rev-parse", "HEAD~1") {
		t.Fatalf("removed: %+v %+v", r.Removed, r.Base)
	}
	write("new.py", "from app import total\n")
	git("rm", "-q", "same.py")
	git("commit", "-q", "-am", "Third")
	index()
	r = changes("HEAD~1", 200)
	var removed []string
	for _, s := range r.Removed {
		removed = append(removed, s.QualifiedName)
	}
	if !r.RemovedKnown || strings.Join(removed, " ") != "new.brand_new same.same" {
		t.Fatalf("removed: %v %v", removed, describe(r))
	}
	changes("no-such-branch", 404)
	changes("../../etc/passwd", 404)

	var h domain.History
	url := fmt.Sprintf("%s/api/v1/repositories/%d/history", ts.URL, repo.ID)
	if code := doJSON(t, "GET", url, nil, &h); code != 200 || h.Total != 3 || h.Note != "" || h.Commits[0].Subject != "Third" || h.Commits[0].Author != "Ann" ||
		h.MostChanged[0] != (domain.FileCount{Path: "app.py", Changes: 2}) {
		t.Fatalf("history: %d %+v", code, h)
	}
	for _, body := range []string{"a", "b"} {
		write("app.py", "def total(items):\n    return '"+body+"'\n")
		write("tests/test_app.py", "x = '"+body+"'\n")
		git("commit", "-q", "-am", "Edit "+body)
	}
	index()
	if doJSON(t, "GET", url+"?path=app.py&limit=1", nil, &h); h.Total != 4 || len(h.Commits) != 1 || len(h.ChangedTogether) != 1 ||
		h.ChangedTogether[0] != (domain.FileCount{Path: "tests/test_app.py", Changes: 3, Together: 3}) {
		t.Fatalf("changed together: %+v", h)
	}
}
