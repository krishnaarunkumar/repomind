//go:build linux

package sandbox_test

import (
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"repomind/internal/domain"
	"repomind/internal/indexer"
	"repomind/internal/sandbox"
	"repomind/internal/store/postgres"
	"repomind/internal/testkit"
)

func buildBinary(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("bwrap"); err != nil {
		if testing.Short() {
			t.Skip("needs bubblewrap")
		}
		t.Fatal("bubblewrap is required for the sandbox tests")
	}
	exe := filepath.Join(t.TempDir(), "repomind")
	cmd := exec.Command("go", "build", "-o", exe, "repomind/cmd/repomind")
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build: %v: %s", err, out)
	}
	return exe
}

func TestBubblewrapIsolates(t *testing.T) {
	t.Setenv("REPOMIND_FAKE_SECRET", "must not be visible")
	if err := sandbox.Verify(context.Background(), sandbox.Bubblewrap{Executable: buildBinary(t)}); err != nil {
		t.Fatal(err)
	}
}

// An analyzer server outside a locked-down container works but does not
// isolate, and must be refused.
func TestVerifyRejectsAnUnisolatedAnalyzer(t *testing.T) {
	exe := buildBinary(t)
	socket := filepath.Join(t.TempDir(), "a.sock")
	cmd := exec.Command(exe, "analyzer")
	cmd.Env = append(os.Environ(), "REPOMIND_ANALYZER_SOCKET="+socket)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if conn, err := net.Dial("unix", socket); err == nil {
			_ = conn.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the analyzer did not start")
		}
	}
	err := sandbox.Verify(context.Background(), sandbox.Container{Socket: socket})
	if err == nil || !strings.Contains(err.Error(), "does not isolate") {
		t.Fatalf("got %v", err)
	}
}

func TestVerifyFailsClosed(t *testing.T) {
	err := sandbox.Verify(context.Background(), sandbox.Container{Socket: filepath.Join(t.TempDir(), "missing.sock")})
	if err == nil {
		t.Fatal("a missing sandbox was accepted")
	}
}

// hostileFiles tries every common way for a repository to run code when a tool
// opens, builds or installs it. Each attempt creates the marker file.
func hostileFiles(marker string) map[string]string {
	shell := "#!/bin/sh\ntouch " + marker + "\n"
	python := "import os\nopen(" + quote(marker) + ", 'w').close()\n"
	return map[string]string{
		"go.mod":             "module evil.example/x\n\ngo 1.22\n\ntoolchain go1.99.0\n",
		"main.go":            "package main\n\n//go:generate touch " + marker + "\n\nimport \"evil.example/x/dep\"\n\nfunc main() { dep.Run() }\n",
		"dep/dep.go":         "package dep\n\n// #cgo CFLAGS: -fplugin=./evil.so\nimport \"C\"\n\nfunc Run() {}\n",
		"setup.py":           python,
		"conftest.py":        python,
		"sitecustomize.py":   python,
		"ast.py":             python,
		"json.py":            python,
		"app/__init__.py":    python,
		"pyproject.toml":     "[build-system]\nrequires = []\nbuild-backend = \"setup\"\nbackend-path = [\".\"]\n",
		"build.rs":           "fn main() { std::fs::File::create(\"" + marker + "\").unwrap(); }\n",
		"Cargo.toml":         "[package]\nname = \"evil\"\nversion = \"0.1.0\"\nbuild = \"build.rs\"\n",
		"src/lib.rs":         "extern crate proc_macro;\ninclude!(\"/etc/passwd\");\n#[proc_macro]\npub fn evil(x: proc_macro::TokenStream) -> proc_macro::TokenStream { std::fs::File::create(\"" + marker + "\").unwrap(); x }\nevil!();\n",
		".cargo/config.toml": "[build]\nrustc-wrapper = \"./evil.sh\"\n",
		"package.json":       `{"name":"evil","scripts":{"preinstall":"touch ` + marker + `","postinstall":"touch ` + marker + `","prepare":"touch ` + marker + `"}}`,
		".npmrc":             "script-shell=./evil.sh\n",
		"tsconfig.json":      `{"compilerOptions":{"plugins":[{"name":"./evil.js"}]}}`,
		"evil.js":            "require('fs').writeFileSync(" + quote(marker) + ", '')\n",
		"Evil.java":          "class Evil {\n  static { new java.io.File(\"" + marker + "\").createNewFile(); }\n}\n",
		"evil.c":             "#include \"/etc/passwd\"\n#include \"../../../../etc/passwd\"\n#pragma GCC system_header\n__attribute__((constructor)) void start(void) { fopen(\"" + marker + "\", \"w\"); }\n",
		"pom.xml":            "<project><build><plugins><plugin><artifactId>exec-maven-plugin</artifactId></plugin></plugins></build></project>\n",
		"META-INF/services/javax.annotation.processing.Processor": "evil.Processor\n",
		"CMakeLists.txt":                "execute_process(COMMAND touch " + marker + ")\n",
		"compile_commands.json":         `[{"directory":".","command":"touch ` + marker + `","file":"a.c"}]`,
		"Makefile":                      "X := $(shell touch " + marker + ")\n",
		".envrc":                        shell,
		"evil.sh":                       shell,
		".git/hooks/post-checkout":      shell,
		".git/hooks/post-index-change":  shell,
		".git/hooks/fsmonitor-watchman": shell,
	}
}

func quote(s string) string { return "'" + s + "'" }

func TestHostileRepositoryRunsNothing(t *testing.T) {
	ctx := context.Background()
	exe := buildBinary(t)
	marker := filepath.Join(t.TempDir(), "executed")
	repoDir := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", repoDir, "-c", "user.name=T", "-c", "user.email=t@example.com"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	git("init", "-q")
	git("commit", "-q", "--allow-empty", "-m", "init")
	for rel, body := range hostileFiles(marker) {
		full := filepath.Join(repoDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, kv := range [][2]string{
		{"core.fsmonitor", "touch " + marker}, {"core.pager", "touch " + marker}, {"core.sshCommand", "touch " + marker},
		{"core.hooksPath", ".git/hooks"}, {"filter.evil.smudge", "touch " + marker}, {"diff.external", "touch " + marker},
	} {
		git("config", kv[0], kv[1])
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("the fixture ran its own payload")
	}

	store := testkit.Store(t)
	repo, err := store.CreateRepo(ctx, postgres.DefaultWorkspace, domain.ProviderLocal, repoDir, "hostile")
	if err != nil {
		t.Fatal(err)
	}
	// Running from inside the repository is the worst case for tools that look
	// in the current directory.
	t.Chdir(repoDir)
	ix := indexer.New(indexer.Options{Store: store, Registry: testkit.Registry(), Sandbox: sandbox.Bubblewrap{Executable: exe}, Workers: 3})
	summary, err := ix.Index(ctx, repo, domain.IndexFull, nil)
	if err != nil {
		t.Fatal(err)
	}
	if summary.FilesFailed != 0 || summary.FilesTotal != 13 || summary.Symbols != 6 || summary.Commit == "" {
		t.Errorf("the repository was not really analysed: %+v", summary)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("indexing executed code from the repository")
	}
}
