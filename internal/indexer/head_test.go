package indexer

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestHeadCommitMatchesGit(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	base := t.TempDir()
	repo, tree := filepath.Join(base, "repo"), filepath.Join(base, "tree")
	git := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	check := func(name, dir string) {
		t.Helper()
		if got, want := headCommit(dir), git(dir, "rev-parse", "HEAD"); got != want {
			t.Errorf("%s: got %q, want %q", name, got, want)
		}
	}
	git(base, "init", "-q", "--ref-format=files", repo)
	if got := headCommit(repo); got != "" {
		t.Errorf("no commits yet: got %q", got)
	}
	git(repo, "commit", "-q", "--allow-empty", "-m", "one")
	check("branch", repo)
	git(repo, "worktree", "add", "-q", "-b", "feature/x", tree)
	git(tree, "commit", "-q", "--allow-empty", "-m", "two")
	check("worktree", tree)
	git(repo, "pack-refs", "--all")
	check("packed", repo)
	check("packed worktree", tree)
	git(repo, "checkout", "-q", "--detach")
	check("detached", repo)
}

func TestHeadCommitRejectsOtherContent(t *testing.T) {
	repo := t.TempDir()
	secret := filepath.Join(repo, "secret")
	write := func(path, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(secret, "password\n")
	for _, head := range []string{"ref: ../secret", "ref: refs/../../secret", "ref: refs/heads/leak", "password"} {
		write(filepath.Join(repo, ".git", "HEAD"), head)
		write(filepath.Join(repo, ".git", "refs", "heads", "leak"), "password")
		if got := headCommit(repo); got != "" {
			t.Errorf("%q returned %q", head, got)
		}
	}
}
