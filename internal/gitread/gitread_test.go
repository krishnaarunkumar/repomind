package gitread

import (
	"bytes"
	"context"
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// git runs the real Git on a repository that the test made, to compare with.
func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=Ann Example", "-c", "user.email=ann@example.com", "-c", "commit.gpgsign=false"}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("git %v: %v", args, err)
	}
	return strings.TrimSpace(string(out))
}

func write(t *testing.T, dir, name, body string) {
	t.Helper()
	full := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// sample makes 60 commits that edit a large file, add, move and delete others.
func sample(t *testing.T) string {
	dir := t.TempDir()
	git(t, dir, "init", "-q", "-b", "main")
	lines := make([]string, 400)
	for i := range lines {
		lines[i] = fmt.Sprintf("line %d of a file that is long enough to be stored as a difference", i)
	}
	r := rand.New(rand.NewPCG(1, 2))
	for n := range 60 {
		lines[r.IntN(len(lines))] = fmt.Sprintf("edit %d", n)
		write(t, dir, "src/big.go", strings.Join(lines, "\n")+"\n")
		write(t, dir, fmt.Sprintf("docs/%d/note.md", n%7), fmt.Sprintf("note %d\n", n))
		if n == 30 {
			git(t, dir, "mv", "docs/1/note.md", "moved.md")
			write(t, dir, "docs/1/other.md", "x")
		}
		if n == 40 {
			git(t, dir, "rm", "-q", "docs/2/note.md")
		}
		git(t, dir, "add", "-A")
		git(t, dir, "commit", "-q", "-m", fmt.Sprintf("Change %d\n\nbody", n))
	}
	git(t, dir, "tag", "-a", "v1", "-m", "first", "HEAD~20")
	git(t, dir, "branch", "topic/x", "HEAD~5")
	git(t, dir, "checkout", "-q", "topic/x")
	write(t, dir, "topic.txt", "t")
	git(t, dir, "add", "-A")
	git(t, dir, "commit", "-q", "-m", "On the topic")
	git(t, dir, "checkout", "-q", "main")
	git(t, dir, "merge", "-q", "--no-ff", "-m", "Merge", "topic/x")
	return dir
}

func TestSameAsGit(t *testing.T) {
	dir := sample(t)
	for _, packed := range []bool{false, true} {
		t.Run(fmt.Sprintf("packed=%v", packed), func(t *testing.T) {
			if packed {
				git(t, dir, "gc", "-q", "--aggressive", "--prune=now")
				if loose := git(t, dir, "count-objects"); !strings.HasPrefix(loose, "0 ") {
					t.Fatalf("not everything is packed: %s", loose)
				}
			}
			r, err := Open(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			short := git(t, dir, "rev-parse", "--short=9", "HEAD~7")
			for _, name := range []string{"HEAD", "main", "topic/x", "v1", "HEAD~3", "main~10", "refs/heads/main", short} {
				want := git(t, dir, "rev-parse", name+"^{commit}")
				if got, err := r.Resolve(name); err != nil || got != want {
					t.Errorf("%s: got %s, %v, want %s", name, got, err, want)
				}
			}
			for _, name := range []string{"nothing", "../../etc/passwd", "HEAD~999", "-x", "", "refs/../../x", "abcdef1", "a b"} {
				if got, err := r.Resolve(name); err == nil {
					t.Errorf("%q gave %s", name, got)
				}
			}
			head, _ := r.Resolve("HEAD")
			log, complete, err := r.Log(context.Background(), head, 1000)
			if err != nil || !complete || len(log) != 61 {
				t.Fatalf("log: %d commits, complete=%v, %v", len(log), complete, err)
			}
			for _, c := range log {
				var got []string
				for _, f := range c.Files {
					got = append(got, strings.ToUpper(string(f.Status[:1]))+" "+strings.TrimSpace(f.OldPath+" "+f.Path))
				}
				want := git(t, dir, "show", "--no-renames", "--format=%an|%at|%s", "--name-status", c.ID)
				if c.Subject != "Change 30" { // The one with a move, checked below.
					lines := strings.Split(strings.ReplaceAll(want, "\t", " "), "\n")
					if head := fmt.Sprintf("%s|%d|%s", c.Author, c.Time.Unix(), c.Subject); head != lines[0] || strings.Join(got, "\n") != strings.Join(lines[2:], "\n") {
						t.Fatalf("got  %s\n%s\nwant %s", head, strings.Join(got, "\n"), want)
					}
				} else if !strings.Contains(strings.Join(got, "\n"), "R docs/1/note.md moved.md") {
					t.Fatalf("the move is missing: %v", got)
				}
			}
			files, err := r.Files(context.Background(), head)
			if err != nil {
				t.Fatal(err)
			}
			for name, id := range files {
				body, err := r.Content(id)
				if want, _ := os.ReadFile(filepath.Join(dir, name)); err != nil || !bytes.Equal(body, want) {
					t.Fatalf("%s differs: %v", name, err)
				}
			}
			if want := git(t, dir, "ls-files"); len(files) != len(strings.Split(want, "\n")) {
				t.Fatalf("%d files, Git has\n%s", len(files), want)
			}
		})
	}
	t.Run("worktree", func(t *testing.T) {
		other := filepath.Join(t.TempDir(), "tree")
		git(t, dir, "worktree", "add", "-q", other, "topic/x")
		r, err := Open(other)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Close()
		if got, _ := r.Resolve("HEAD"); got != git(t, other, "rev-parse", "HEAD") {
			t.Fatalf("HEAD of a worktree: %s", got)
		}
	})
	t.Run("pointer to a repository of somebody else", func(t *testing.T) {
		other := t.TempDir()
		write(t, other, ".git", "gitdir: "+filepath.Join(dir, ".git")+"\n")
		if _, err := Open(other); err != ErrUnsupported {
			t.Fatalf("opened: %v", err)
		}
		if err := os.Remove(filepath.Join(other, ".git")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(dir, ".git"), filepath.Join(other, ".git")); err != nil {
			t.Skip("no symbolic links here")
		}
		if _, err := Open(other); err != ErrUnsupported {
			t.Fatalf("opened through a link: %v", err)
		}
	})
	t.Run("submodule", func(t *testing.T) {
		other := t.TempDir()
		git(t, other, "init", "-q")
		git(t, other, "-c", "protocol.file.allow=always", "submodule", "--quiet", "add", dir, "sub")
		r, err := Open(filepath.Join(other, "sub"))
		if err != nil {
			t.Fatal(err)
		}
		defer r.Close()
		if got, _ := r.Resolve("HEAD"); got != git(t, dir, "rev-parse", "HEAD") {
			t.Fatalf("HEAD of a submodule: %s", got)
		}
	})
	t.Run("shallow clone", func(t *testing.T) {
		other := filepath.Join(t.TempDir(), "clone")
		git(t, dir, "clone", "-q", "--depth", "3", "--single-branch", "-b", "topic/x", "file://"+dir, other)
		r, err := Open(other)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Close()
		head, _ := r.Resolve("HEAD")
		if log, complete, err := r.Log(context.Background(), head, 100); err != nil || complete || len(log) != 2 {
			t.Fatalf("%d commits, complete=%v, %v", len(log), complete, err)
		}
	})
	t.Run("unsupported", func(t *testing.T) {
		other := t.TempDir()
		git(t, other, "init", "-q", "--object-format=sha256")
		if _, err := Open(other); err != ErrUnsupported {
			t.Fatalf("sha256: %v", err)
		}
	})
}

// apply rebuilds the new text from the old one and the hunks.
func TestLines(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	for range 3000 {
		var a, b []string
		for range r.IntN(12) {
			a = append(a, []string{"a", "b", "c", ""}[r.IntN(4)])
		}
		for _, s := range a {
			switch r.IntN(5) {
			case 0:
			case 1:
				b = append(b, "x", s)
			default:
				b = append(b, s)
			}
		}
		join := func(l []string) []byte {
			if len(l) == 0 {
				return nil
			}
			return []byte(strings.Join(l, "\n") + "\n")
		}
		var got []string
		at := 0
		changed := 0
		for _, h := range Lines(join(a), join(b)) {
			from := h.Old - 1
			if h.OldCount == 0 {
				from = h.Old
			}
			got = append(got, a[at:from]...)
			if h.NewCount > 0 {
				got = append(got, b[h.New-1:h.New-1+h.NewCount]...)
			}
			at = from + h.OldCount
			changed += h.OldCount + h.NewCount
		}
		if got = append(got, a[at:]...); strings.Join(got, "") != strings.Join(b, "") {
			t.Fatalf("%v to %v gave %v by %v", a, b, got, Lines(join(a), join(b)))
		}
		if changed > len(a)+len(b) {
			t.Fatalf("%d changed lines", changed)
		}
	}
	a := "f {\n x\n}\n\ng {\n x\n}\n"
	if h := Lines([]byte(a), []byte("f {\n x\n}\n\nnew {\n x\n}\n\ng {\n x\n}\n")); len(h) != 1 || h[0].NewCount != 4 || h[0].New != 4 && h[0].New != 5 {
		t.Fatalf("a new function: %v", h)
	}
	// Both functions begin with the same line.
	if h := Lines([]byte(a), []byte("f {\n x\n}\n\ng {\n y\n}\n\ng {\n x\n}\n")); len(h) != 1 || h[0].NewCount != 4 || h[0].New != 5 {
		t.Fatalf("a new function that begins like the next one: %v", h)
	}
	if h := Lines([]byte(a), []byte("f {\n x\n}\n")); len(h) != 1 || h[0].Old != 4 || h[0].OldCount != 4 {
		t.Fatalf("a removed function: %v", h)
	}
	if h := Lines([]byte("a\r\nb\r\n"), []byte("a\nb\n")); len(h) != 0 {
		t.Fatalf("Windows line ends count as a change: %v", h)
	}
	if h := Lines([]byte("1\n2\n3\n4\n"), []byte("1\n4\n")); len(h) != 1 || h[0] != (Hunk{2, 2, 1, 0}) {
		t.Fatalf("removal: %v", h)
	}
}

// Damaged data must give an error, never a crash or endless work.
func FuzzPack(f *testing.F) {
	f.Add([]byte("PACK"), uint16(3))
	f.Fuzz(func(t *testing.T, noise []byte, at uint16) {
		base := bytes.Repeat([]byte("base"), 20)
		_, _ = patch(base, noise)
		dir := t.TempDir()
		data, err := os.Create(filepath.Join(dir, "p"))
		if err != nil {
			t.Fatal(err)
		}
		defer data.Close()
		_, _ = data.Write(noise)
		r := &Repo{cache: map[string]object{}}
		p := &pack{data: data, size: int64(len(noise)), index: make([]byte, 2000), count: 1}
		_, _ = r.packed(p, int64(at))
	})
}
