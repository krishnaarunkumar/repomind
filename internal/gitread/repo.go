// Package gitread reads commits, directories and files from a Git repository
// without starting Git, because the configuration of a repository can make Git
// run other programs. It only reads, and treats every byte as untrusted.
package gitread

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

var (
	ErrNotFound    = errors.New("the commit or file is not in this repository")
	ErrUnsupported = errors.New("this kind of Git repository cannot be read")
	ErrDamaged     = errors.New("the Git data is damaged or too large")

	objectID = regexp.MustCompile(`^[0-9a-f]{40}$`)
	shortID  = regexp.MustCompile(`^[0-9a-f]{7,40}$`)
	refName  = regexp.MustCompile(`^[^\\:\x00-\x20~^?*\[]+$`)
)

const maxObject = 64 << 20

// Repo is an open repository. It is not safe for concurrent use.
type Repo struct {
	dir    *os.Root // The files of this checkout, such as HEAD.
	common *os.Root // Objects and branches, shared by all checkouts.
	packs  []*pack
	cache  map[string]object // Bases of deltas.
	cached int
}

type object struct {
	kind string
	data []byte
}

// Open opens the repository whose files are in dir.
func Open(dir string) (*Repo, error) {
	place := filepath.Join(dir, ".git")
	info, err := os.Lstat(place)
	if err != nil {
		return nil, ErrNotFound
	}
	if !info.IsDir() {
		if place, err = linked(dir, info); err != nil {
			return nil, err
		}
	}
	r := &Repo{cache: make(map[string]object)}
	if r.dir, err = os.OpenRoot(place); err != nil {
		return nil, ErrNotFound
	}
	shared := place
	if raw, err := r.read(r.dir, "commondir", 4096); err == nil {
		if shared = firstLine(raw); !filepath.IsAbs(shared) {
			shared = filepath.Join(place, shared)
		}
	}
	if r.common, err = os.OpenRoot(shared); err != nil {
		_ = r.dir.Close()
		return nil, ErrNotFound
	}
	// Objects somewhere else, or in another format, would look like missing ones.
	_, err = r.common.Stat("objects/info/alternates")
	config, _ := r.read(r.common, "config", 1<<20)
	if lower := strings.ToLower(string(config)); err == nil || strings.Contains(lower, "objectformat") || strings.Contains(lower, "refstorage") {
		r.Close()
		return nil, ErrUnsupported
	}
	if err := r.openPacks(); err != nil {
		r.Close()
		return nil, err
	}
	return r, nil
}

func (r *Repo) Close() {
	for _, p := range r.packs {
		_ = p.data.Close()
	}
	_ = r.dir.Close()
	_ = r.common.Close()
}

// linked follows the pointer of a worktree or submodule to the real directory.
// Only a directory that names this one in return is accepted, so a crafted
// repository cannot open another one on this computer.
func linked(dir string, info os.FileInfo) (string, error) {
	if !info.Mode().IsRegular() || info.Size() > 4096 {
		return "", ErrUnsupported
	}
	raw, err := os.ReadFile(filepath.Join(dir, ".git"))
	place, ok := strings.CutPrefix(firstLine(raw), "gitdir: ")
	if err != nil || !ok {
		return "", ErrUnsupported
	}
	if !filepath.IsAbs(place) {
		place = filepath.Join(dir, place)
	}
	same := func(name string) bool {
		if name != "" && !filepath.IsAbs(name) {
			name = filepath.Join(place, name)
		}
		a, errA := os.Stat(name)
		b, errB := os.Stat(dir)
		return errA == nil && errB == nil && os.SameFile(a, b)
	}
	small := func(name string) []byte {
		if info, err := os.Lstat(filepath.Join(place, name)); err != nil || !info.Mode().IsRegular() || info.Size() > 1<<20 {
			return nil
		}
		raw, _ := os.ReadFile(filepath.Join(place, name))
		return raw
	}
	if back := firstLine(small("gitdir")); back != "" && same(filepath.Dir(back)) {
		return place, nil
	}
	for line := range strings.Lines(string(small("config"))) {
		if key, value, ok := strings.Cut(line, "="); ok && strings.TrimSpace(key) == "worktree" && same(strings.TrimSpace(value)) {
			return place, nil
		}
	}
	return "", ErrUnsupported
}

// read returns a regular file of at most limit bytes. A named pipe would block.
func (r *Repo) read(root *os.Root, name string, limit int64) ([]byte, error) {
	info, err := root.Stat(name)
	if err != nil {
		return nil, ErrNotFound
	}
	if !info.Mode().IsRegular() || info.Size() > limit {
		return nil, ErrDamaged
	}
	f, err := root.Open(name)
	if err != nil {
		return nil, ErrNotFound
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, limit))
}

func firstLine(raw []byte) string {
	line, _, _ := strings.Cut(string(raw), "\n")
	return strings.TrimSpace(line)
}

// Resolve turns HEAD, a branch, a tag or the start of a commit ID into a
// commit ID. "~n" at the end goes back n commits.
func (r *Repo) Resolve(name string) (string, error) {
	name, back, _ := strings.Cut(name, "~")
	steps := 0
	if back != "" {
		var err error
		if steps, err = strconv.Atoi(back); err != nil || steps < 0 || steps > 10_000 {
			return "", ErrNotFound
		}
	}
	id, err := r.resolve(name)
	for ; err == nil && steps > 0; steps-- {
		var c Commit
		if c, err = r.Commit(id); err == nil {
			if len(c.Parents) == 0 {
				return "", ErrNotFound
			}
			id = c.Parents[0]
		}
	}
	return id, err
}

func (r *Repo) resolve(name string) (string, error) {
	if !refName.MatchString(name) || strings.Contains(name, "..") || strings.HasPrefix(name, "/") || strings.HasPrefix(name, "-") {
		return "", ErrNotFound
	}
	if objectID.MatchString(name) {
		return r.peel(name)
	}
	if name == "HEAD" {
		raw, err := r.read(r.dir, "HEAD", 4096)
		if err != nil {
			return "", err
		}
		ref, symbolic := strings.CutPrefix(firstLine(raw), "ref: ")
		if !symbolic {
			if !objectID.MatchString(ref) {
				return "", ErrNotFound
			}
			return ref, nil
		}
		if !strings.HasPrefix(ref, "refs/") || !refName.MatchString(ref) || strings.Contains(ref, "..") {
			return "", ErrNotFound
		}
		id := r.ref(ref)
		if id == "" {
			return "", ErrNotFound
		}
		return id, nil
	}
	for _, prefix := range []string{"refs/heads/", "refs/tags/", "refs/remotes/", ""} {
		if prefix == "" && !strings.HasPrefix(name, "refs/") {
			continue
		}
		if id := r.ref(prefix + name); id != "" {
			return r.peel(id)
		}
	}
	if shortID.MatchString(name) {
		id, err := r.expand(name)
		if err != nil {
			return "", err
		}
		return r.peel(id)
	}
	return "", ErrNotFound
}

// ref reads a branch or tag. A reference to another reference, as in
// refs/remotes/origin/HEAD, is followed once.
func (r *Repo) ref(name string) string {
	for range 2 {
		value := ""
		if raw, err := r.read(r.common, filepath.FromSlash(name), 4096); err == nil {
			value = firstLine(raw)
		} else {
			value = r.packedRefs(func(ref string) bool { return ref == name })[name]
		}
		next, symbolic := strings.CutPrefix(value, "ref: ")
		if !symbolic {
			if objectID.MatchString(value) {
				return value
			}
			return ""
		}
		if name = next; !strings.HasPrefix(name, "refs/") || strings.Contains(name, "..") || !refName.MatchString(name) {
			return ""
		}
	}
	return ""
}

func (r *Repo) packedRefs(want func(string) bool) map[string]string {
	out := make(map[string]string)
	raw, err := r.read(r.common, "packed-refs", 64<<20)
	if err != nil {
		return out
	}
	lines := bufio.NewScanner(bytes.NewReader(raw))
	for lines.Scan() {
		if id, name, ok := strings.Cut(lines.Text(), " "); ok && objectID.MatchString(id) && want(name) {
			out[name] = id
		}
	}
	return out
}

// peel follows an annotated tag to its commit.
func (r *Repo) peel(id string) (string, error) {
	for range 5 {
		o, err := r.object(id)
		if err != nil {
			return "", err
		}
		if o.kind == "commit" {
			return id, nil
		}
		target, ok := strings.CutPrefix(firstLine(o.data), "object ")
		if o.kind != "tag" || !ok || !objectID.MatchString(target) {
			return "", ErrNotFound
		}
		id = target
	}
	return "", ErrNotFound
}

// Commit is what a commit says about itself. The address of the author is
// left out on purpose.
type Commit struct {
	ID      string
	Tree    string
	Parents []string
	Author  string
	Time    time.Time
	Subject string
}

func (r *Repo) Commit(id string) (Commit, error) {
	o, err := r.object(id)
	if err != nil {
		return Commit{}, err
	}
	if o.kind != "commit" {
		return Commit{}, ErrNotFound
	}
	c := Commit{ID: id}
	head, message, _ := strings.Cut(string(o.data), "\n\n")
	for _, line := range strings.Split(head, "\n") {
		key, value, _ := strings.Cut(line, " ")
		switch key {
		case "tree":
			c.Tree = value
		case "parent":
			if objectID.MatchString(value) {
				c.Parents = append(c.Parents, value)
			}
		case "author":
			name, rest, _ := strings.Cut(value, " <")
			c.Author = text(name, 200)
			if _, when, ok := strings.Cut(rest, "> "); ok {
				seconds, _, _ := strings.Cut(when, " ")
				if n, err := strconv.ParseInt(seconds, 10, 64); err == nil && n >= 0 && n < 1<<35 {
					c.Time = time.Unix(n, 0).UTC()
				}
			}
		}
	}
	if !objectID.MatchString(c.Tree) {
		return Commit{}, ErrDamaged
	}
	subject, _, _ := strings.Cut(strings.TrimLeft(message, "\n"), "\n")
	c.Subject = text(subject, 300)
	return c, nil
}

func text(s string, limit int) string {
	s = strings.TrimSpace(strings.ReplaceAll(strings.ToValidUTF8(s, "\uFFFD"), "\x00", "\uFFFD"))
	for len(s) > limit {
		_, size := utf8.DecodeLastRuneInString(s[:limit])
		s = s[:limit-size]
	}
	return s
}

// Text makes a path or message storable.
func Text(s string) string { return text(s, 4096) }
