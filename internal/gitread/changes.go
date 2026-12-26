package gitread

import (
	"bytes"
	"context"
	"encoding/hex"
	"sort"
	"strings"
)

type Status string

const (
	Added    Status = "added"
	Modified Status = "modified"
	Deleted  Status = "deleted"
	Renamed  Status = "renamed" // Moved without a change of the content.
)

type Change struct {
	Path    string
	OldPath string // Only when renamed.
	Status  Status
	old     string
	new     string
}

const (
	maxTreeDepth = 64
	maxFiles     = 1_000_000
)

type entry struct {
	id  string
	dir bool
}

func (r *Repo) tree(id string) (map[string]entry, error) {
	out := make(map[string]entry)
	if id == "" {
		return out, nil
	}
	o, err := r.object(id)
	if err != nil {
		return nil, err
	}
	if o.kind != "tree" {
		return nil, ErrDamaged
	}
	for data := o.data; len(data) > 0; {
		head, rest, ok := bytes.Cut(data, []byte{0})
		mode, name, named := strings.Cut(string(head), " ")
		if !ok || !named || len(rest) < 20 || name == "" || name == ".." || name == "." || strings.Contains(name, "/") {
			return nil, ErrDamaged
		}
		data = rest[20:]
		switch mode {
		case "40000", "040000":
			out[name] = entry{hex.EncodeToString(rest[:20]), true}
		case "100644", "100755", "100664":
			out[name] = entry{hex.EncodeToString(rest[:20]), false}
		} // Links and submodules are no source files.
	}
	return out, nil
}

// Files lists the files of a commit with the IDs of their contents.
func (r *Repo) Files(ctx context.Context, commit string) (map[string]string, error) {
	c, err := r.Commit(commit)
	if err != nil {
		return nil, err
	}
	out := make(map[string]string)
	changes, err := r.compare(ctx, "", c.Tree)
	for _, ch := range changes {
		out[ch.Path] = ch.new
	}
	return out, err
}

// Changes compares two commits. An empty from stands for an empty repository.
func (r *Repo) Changes(ctx context.Context, from, to string) ([]Change, error) {
	trees := [2]string{}
	for i, id := range []string{from, to} {
		if id == "" {
			continue
		}
		c, err := r.Commit(id)
		if err != nil {
			return nil, err
		}
		trees[i] = c.Tree
	}
	changes, err := r.compare(ctx, trees[0], trees[1])
	return Renames(changes), err
}

// compare walks two directories and skips what has the same ID.
func (r *Repo) compare(ctx context.Context, from, to string) ([]Change, error) {
	var out []Change
	var walk func(prefix, a, b string, depth int) error
	walk = func(prefix, a, b string, depth int) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if a == b {
			return nil
		}
		if depth > maxTreeDepth || len(out) > maxFiles {
			return ErrDamaged
		}
		old, err := r.tree(a)
		if err != nil {
			return err
		}
		now, err := r.tree(b)
		if err != nil {
			return err
		}
		names := make([]string, 0, len(old)+len(now))
		for n := range old {
			names = append(names, n)
		}
		for n := range now {
			if _, both := old[n]; !both {
				names = append(names, n)
			}
		}
		sort.Strings(names)
		for _, n := range names {
			o, n2 := old[n], now[n]
			if o == n2 {
				continue
			}
			full := prefix + n
			sub := func(e entry) string {
				if e.dir {
					return e.id
				}
				return ""
			}
			file := func(e entry) string {
				if e.dir {
					return ""
				}
				return e.id
			}
			if oldFile, newFile := file(o), file(n2); oldFile != newFile {
				status := Modified
				if oldFile == "" {
					status = Added
				} else if newFile == "" {
					status = Deleted
				}
				out = append(out, Change{Path: full, Status: status, old: oldFile, new: newFile})
			}
			if o.dir || n2.dir {
				if err := walk(full+"/", sub(o), sub(n2), depth+1); err != nil {
					return err
				}
			}
		}
		return nil
	}
	return out, walk("", from, to, 0)
}

// Renames joins a deleted and an added file with the same content.
func Renames(changes []Change) []Change {
	gone := make(map[string][]int)
	for i, c := range changes {
		if c.Status == Deleted {
			gone[c.old] = append(gone[c.old], i)
		}
	}
	drop := make(map[int]bool)
	for i, c := range changes {
		if list := gone[c.new]; c.Status == Added && len(list) > 0 {
			changes[i].Status, changes[i].OldPath, changes[i].old = Renamed, changes[list[0]].Path, c.new
			drop[list[0]] = true
			gone[c.new] = list[1:]
		}
	}
	out := changes[:0]
	for i, c := range changes {
		if !drop[i] {
			out = append(out, c)
		}
	}
	return out
}

// Content returns a file by the ID that Files gave.
func (r *Repo) Content(id string) ([]byte, error) {
	o, err := r.object(id)
	if err != nil {
		return nil, err
	}
	if o.kind != "blob" {
		return nil, ErrNotFound
	}
	return o.data, nil
}

// Logged is a commit with the files it changed.
type Logged struct {
	Commit
	Files []Change
}

// Log returns the newest commits that lead to id, at most limit. Merges are
// left out, because their changes are in the commits they join. The second
// result is false when there are older commits.
func (r *Repo) Log(ctx context.Context, id string, limit int) ([]Logged, bool, error) {
	first, err := r.Commit(id)
	if err != nil {
		return nil, false, err
	}
	seen := map[string]bool{id: true}
	queue := []Commit{first} // Newest first.
	var out []Logged
	complete := true
	for steps := 0; len(queue) > 0; steps++ {
		if len(out) >= limit || steps > limit*10 {
			return out, false, nil
		}
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
		c := queue[0]
		queue = queue[1:]
		missing := false
		for _, p := range c.Parents {
			if seen[p] {
				continue
			}
			seen[p] = true
			parent, err := r.Commit(p)
			if err == ErrNotFound {
				missing, complete = true, false // A shallow clone ends here.
				continue
			}
			if err != nil {
				return nil, false, err
			}
			at := sort.Search(len(queue), func(i int) bool { return queue[i].Time.Before(parent.Time) })
			queue = append(queue, Commit{})
			copy(queue[at+1:], queue[at:])
			queue[at] = parent
		}
		if len(c.Parents) > 1 || missing {
			continue // Without its parent, every file would count as changed.
		}
		parent := ""
		if len(c.Parents) == 1 {
			parent = c.Parents[0]
		}
		files, err := r.Changes(ctx, parent, c.ID)
		if err != nil {
			return nil, false, err
		}
		out = append(out, Logged{c, files})
	}
	return out, complete, nil
}
