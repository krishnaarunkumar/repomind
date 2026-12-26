package github

import (
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"repomind/internal/gitread"
)

// The hunks of a patch must rebuild the new text, for patches made by Git.
func TestHunksOfPatches(t *testing.T) {
	dir := t.TempDir()
	r := rand.New(rand.NewPCG(5, 6))
	for range 150 {
		var a, b []string
		for i := range r.IntN(40) {
			a = append(a, strings.Repeat("-+@"[i%3:i%3+1], r.IntN(3))+string(rune('a'+r.IntN(6))))
		}
		for _, s := range a {
			switch r.IntN(9) {
			case 0:
			case 1:
				b = append(b, "new", s)
			default:
				b = append(b, s)
			}
		}
		for name, l := range map[string][]string{"a": a, "b": b} {
			text := strings.Join(l, "\n")
			if len(l) > 0 && r.IntN(2) == 0 {
				text += "\n"
			}
			if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		cmd := exec.Command("git", "diff", "--no-index", "--no-color", "a", "b")
		cmd.Dir = dir
		out, _ := cmd.Output() // The status is 1 when the files differ.
		_, patch, found := strings.Cut(string(out), "\n@@ ")
		if !found {
			continue
		}
		list, _ := hunks(strings.TrimSuffix("@@ "+patch, "\n"))
		var got []string
		at := 0
		for _, h := range list {
			from := h.Old - 1
			if h.OldCount == 0 {
				from = h.Old
			}
			got = append(got, a[at:from]...)
			if h.NewCount > 0 {
				got = append(got, b[h.New-1:h.New-1+h.NewCount]...)
			}
			at = from + h.OldCount
		}
		if got = append(got, a[at:]...); strings.Join(got, "\n") != strings.Join(b, "\n") {
			t.Fatalf("%q to %q: %+v\n%s", a, b, list, patch)
		}
	}
	if got, _ := hunks("@@ -1,2 +0,0 @@\n-x\n-y"); len(got) != 1 || got[0] != (gitread.Hunk{Old: 1, OldCount: 2, New: 0, NewCount: 0}) {
		t.Fatalf("an emptied file: %+v", got)
	}
}
