package indexer

import (
	"bufio"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var (
	objectID = regexp.MustCompile(`^(?:[0-9a-f]{40}|[0-9a-f]{64})$`)
	refName  = regexp.MustCompile(`^refs/[^\\:\x00-\x20]+$`)
)

// headCommit returns the checked-out commit, or nothing when it is unknown.
// It reads the files itself because repository configuration can make Git run
// other programs. Only a valid object ID is ever returned, so a crafted
// repository cannot use this to reveal the content of another file.
func headCommit(repo string) string {
	dir := filepath.Join(repo, ".git")
	if info, err := os.Stat(dir); err == nil && !info.IsDir() {
		// Worktrees and submodules keep a pointer to the real directory.
		target, ok := strings.CutPrefix(firstLine(dir), "gitdir: ")
		if !ok {
			return ""
		}
		if dir = target; !filepath.IsAbs(dir) {
			dir = filepath.Join(repo, dir)
		}
	}
	head := firstLine(filepath.Join(dir, "HEAD"))
	ref, symbolic := strings.CutPrefix(head, "ref: ")
	if !symbolic {
		return validID(head)
	}
	if !refName.MatchString(ref) || strings.Contains(ref, "..") {
		return ""
	}
	common := dir
	if shared := firstLine(filepath.Join(dir, "commondir")); shared != "" {
		if common = shared; !filepath.IsAbs(common) {
			common = filepath.Join(dir, common)
		}
	}
	if id := validID(firstLine(filepath.Join(common, filepath.FromSlash(ref)))); id != "" {
		return id
	}
	packed, err := os.Open(filepath.Join(common, "packed-refs"))
	if err != nil {
		return ""
	}
	defer packed.Close()
	lines := bufio.NewScanner(io.LimitReader(packed, 64<<20))
	for lines.Scan() {
		if id, name, ok := strings.Cut(lines.Text(), " "); ok && name == ref {
			return validID(id)
		}
	}
	return ""
}

func validID(id string) string {
	if objectID.MatchString(id) {
		return id
	}
	return ""
}

func firstLine(path string) string {
	// Opening a named pipe would wait for a writer.
	if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() {
		return ""
	}
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	data, _ := io.ReadAll(io.LimitReader(f, 4096))
	line, _, _ := strings.Cut(string(data), "\n")
	return strings.TrimSpace(line)
}
