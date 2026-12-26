package service

import (
	"bytes"
	"context"
	"crypto/sha1" // The name that Git gives to a file, not a protection.
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"repomind/internal/domain"
	"repomind/internal/github"
	"repomind/internal/gitread"
)

const (
	maxChangedFiles   = 500 // In an answer. All of them count for the impact.
	maxChangedSymbols = 500
	maxSourceFile     = 8 << 20
)

// History describes the stored commits of a repository, or of one file.
func (s *Service) History(ctx context.Context, t Target, file string, limit int) (domain.History, error) {
	if err := between("limit", limit, 1, 200); err != nil {
		return domain.History{}, err
	}
	rev, err := s.revision(ctx, t)
	if err != nil {
		return domain.History{}, err
	}
	return s.store.History(ctx, rev.RepoID, rev.ID, file, limit)
}

type ChangeQuery struct {
	Base  string // A branch, tag or commit. Empty for the usual one.
	Depth int
}

// changedFile is a file with the places that changed.
type changedFile struct {
	domain.ChangedFile
	hunks []gitread.Hunk
	whole bool         // Every line is new.
	blank map[int]bool // New lines without text, which belong to nothing.
}

// comparison is what changed between a base and the indexed files.
type comparison struct {
	base, head domain.ChangePoint
	files      []changedFile
	notes      []string
	// before holds the SHA-256 of the changed files as they are in the base. An
	// index of a local repository can have edits that its commit lacks.
	before map[string]string
}

func (c *comparison) keep(name string, content []byte) {
	if c.before == nil {
		c.before = make(map[string]string)
	}
	sum := sha256.Sum256(content)
	c.before[name] = hex.EncodeToString(sum[:])
}

// Changes finds which symbols differ from the base, and what that can affect.
func (s *Service) Changes(ctx context.Context, t Target, q ChangeQuery) (domain.ChangeReport, error) {
	if err := between("depth", q.Depth, 1, 12); err != nil {
		return domain.ChangeReport{}, err
	}
	repo, err := s.Repository(ctx, t.Who, t.Repository)
	if err != nil {
		return domain.ChangeReport{}, err
	}
	rev, err := s.revision(ctx, t)
	if err != nil {
		return domain.ChangeReport{}, err
	}
	files, err := s.store.Files(ctx, rev.ID)
	if err != nil {
		return domain.ChangeReport{}, err
	}
	var c comparison
	if repo.Provider == domain.ProviderLocal {
		if repo.Revision == nil || rev.ID != repo.Revision.ID {
			return domain.ChangeReport{}, invalid("old_revision", "a local repository can only be compared at its newest index")
		}
		c, err = s.compareLocal(ctx, repo, files, q.Base)
	} else {
		c, err = s.compareGitHub(ctx, t.Who, repo, rev, files, q.Base)
	}
	if err != nil {
		return domain.ChangeReport{}, err
	}
	g, err := s.impactGraph(ctx, rev)
	if err != nil {
		return domain.ChangeReport{}, err
	}
	symbols, err := s.store.Symbols(ctx, rev.ID)
	if err != nil {
		return domain.ChangeReport{}, err
	}
	report := domain.ChangeReport{
		Base: c.base, Head: c.head, FilesTotal: len(c.files), Limitations: c.notes,
		Files: []domain.ChangedFile{}, Symbols: []domain.ChangedSymbol{}, Removed: []domain.ImpactPathNode{},
	}
	byFile := make(map[string][]domain.Symbol)
	for _, sym := range symbols {
		byFile[sym.File] = append(byFile[sym.File], sym)
	}
	var targets []int64
	outside, unmapped, removed := 0, 0, 0
	for i := range c.files {
		f := &c.files[i]
		f.Symbols = []string{}
		found, out := changedSymbols(byFile[f.Path], f)
		f.OutsideSymbols = out
		for _, ch := range found {
			targets = append(targets, ch.Symbol.ID)
			f.Symbols = append(f.Symbols, ch.Symbol.Key)
			if len(report.Symbols) < maxChangedSymbols {
				report.Symbols = append(report.Symbols, ch)
			}
		}
		if out {
			outside++
		}
		if f.Unmapped != "" {
			unmapped++
		}
		for _, h := range f.hunks {
			removed += max(0, h.OldCount-h.NewCount) // Lines that others did not replace.
		}
		if len(report.Files) < maxChangedFiles {
			report.Files = append(report.Files, f.ChangedFile)
		}
	}
	report.SymbolsTotal = len(targets)
	if report.Removed, report.RemovedKnown, err = s.removedSymbols(ctx, repo, rev, c, symbols); err != nil {
		return domain.ChangeReport{}, err
	}
	if report.Impact, err = g.ImpactOf(ctx, targets, "downstream", q.Depth, maxImpactNodes); err != nil {
		return domain.ChangeReport{}, err
	}
	note := func(n int, text string) {
		if n > 0 {
			report.Limitations = append(report.Limitations, fmt.Sprintf(text, n))
		}
	}
	note(outside, "%d file(s) also changed outside functions and types, for example imports or constants. What depends on those lines is not traced.")
	note(unmapped, "%d file(s) could not be linked to symbols. Their impact is unknown.")
	if !report.RemovedKnown {
		note(removed, "%d line(s) were removed. Functions that no longer exist are not listed, because the base has no index.")
	}
	note(max(0, len(c.files)-maxChangedFiles), "%d more changed file(s) are not listed, but they count for the impact.")
	note(max(0, len(targets)-maxChangedSymbols), "%d more changed symbol(s) are not listed, but they count for the impact.")
	if report.Limitations == nil {
		report.Limitations = []string{}
	}
	return report, nil
}

// changedSymbols finds the innermost symbol around each changed line, and
// whether lines outside any symbol changed.
func changedSymbols(symbols []domain.Symbol, f *changedFile) (out []domain.ChangedSymbol, outside bool) {
	if f.Unmapped != "" || f.Status == "deleted" {
		return nil, false
	}
	if f.whole {
		for _, sym := range symbols {
			out = append(out, domain.ChangedSymbol{Symbol: sym, Change: "added"})
		}
		return out, false
	}
	inner := func(first, last int) (domain.Symbol, bool) {
		best, ok := domain.Symbol{}, false
		for _, sym := range symbols {
			if sym.StartLine <= first && sym.EndLine >= last && (!ok || sym.EndLine-sym.StartLine < best.EndLine-best.StartLine) {
				best, ok = sym, true
			}
		}
		return best, ok
	}
	changes := make(map[int64]string)
	for _, h := range f.hunks {
		if h.NewCount == 0 {
			// Lines were removed between two that are still there.
			if sym, ok := inner(h.New, h.New+1); ok {
				changes[sym.ID] = "modified"
			} else {
				outside = true
			}
			continue
		}
		last := h.New + h.NewCount - 1
		for line := h.New; line <= last; line++ {
			sym, ok := inner(line, line)
			if !ok {
				outside = outside || !f.blank[line] || h.OldCount > 0
				continue
			}
			if h.OldCount == 0 && sym.StartLine >= h.New && sym.EndLine <= last {
				if changes[sym.ID] == "" {
					changes[sym.ID] = "added"
				}
			} else {
				changes[sym.ID] = "modified"
			}
		}
	}
	for _, sym := range symbols {
		if change := changes[sym.ID]; change != "" {
			out = append(out, domain.ChangedSymbol{Symbol: sym, Change: change})
		}
	}
	return out, outside
}

// removedSymbols compares with the index of the base, when there is one.
func (s *Service) removedSymbols(ctx context.Context, repo domain.Repo, rev domain.Revision, c comparison, now []domain.Symbol) ([]domain.ImpactPathNode, bool, error) {
	out := []domain.ImpactPathNode{}
	if c.base.Commit == "" {
		return out, true, nil // Nothing existed before.
	}
	revisions, err := s.store.ListRevisions(ctx, repo.ID)
	if err != nil {
		return out, false, err
	}
	at := slices.IndexFunc(revisions, func(v domain.Revision) bool { return v.Commit == c.base.Commit && v.ID != rev.ID })
	if at < 0 {
		return out, false, nil
	}
	if len(c.before) > 0 {
		files, err := s.store.Files(ctx, revisions[at].ID)
		if err != nil {
			return out, false, err
		}
		same := 0
		for _, f := range files {
			if c.before[f.RelPath] == f.ContentHash {
				same++
			}
		}
		if same != len(c.before) {
			return out, false, nil // That index was made with edits that are not in the commit.
		}
	}
	before, err := s.store.Symbols(ctx, revisions[at].ID)
	if err != nil {
		return out, false, err
	}
	changed := make(map[string]bool)
	for _, f := range c.files {
		changed[f.Path], changed[f.OldPath] = true, true
	}
	name := func(sym domain.Symbol) string {
		return sym.Language + "\x00" + string(sym.Kind) + "\x00" + sym.QualifiedName
	}
	left := make(map[string]bool)
	for _, sym := range now {
		left[name(sym)] = true
	}
	for _, sym := range before {
		if changed[sym.File] && !left[name(sym)] {
			out = append(out, domain.ImpactPathNode{SymbolID: sym.Key, QualifiedName: sym.QualifiedName, File: sym.File, Line: sym.StartLine})
		}
	}
	return out[:min(len(out), maxChangedSymbols)], true, nil
}

// compareLocal compares the indexed files on disk with a commit. No Git runs.
func (s *Service) compareLocal(ctx context.Context, repo domain.Repo, files []domain.FileMeta, base string) (comparison, error) {
	c := comparison{head: domain.ChangePoint{Name: "files on disk"}}
	r, err := gitread.Open(repo.Path)
	if err != nil {
		return c, gitProblem(err)
	}
	defer r.Close()
	if base == "" {
		base = "HEAD"
	}
	id, err := r.Resolve(base)
	if err != nil {
		return c, gitProblem(err)
	}
	commit, err := r.Commit(id)
	if err != nil {
		return c, gitProblem(err)
	}
	c.base = domain.ChangePoint{Name: base, Commit: id, Subject: commit.Subject, Time: commit.Time}
	before, err := r.Files(ctx, id)
	if err != nil {
		return c, gitProblem(err)
	}
	root, err := os.OpenRoot(repo.Path)
	if err != nil {
		return c, conflict("not_readable", "the directory of this repository cannot be read")
	}
	defer root.Close()

	stale := false
	added := make(map[string]int) // New files by the ID of their content.
	indexed := make(map[string]bool, len(files))
	for _, meta := range files {
		if err := ctx.Err(); err != nil {
			return c, err
		}
		indexed[meta.RelPath] = true
		f := changedFile{ChangedFile: domain.ChangedFile{Path: meta.RelPath, Status: "modified", Language: meta.Language}}
		now, err := readSource(root, meta.RelPath)
		if err != nil {
			f.Unmapped, stale = "The file cannot be read any more. It was there when it was indexed.", true
			if errors.Is(err, os.ErrNotExist) {
				f.Status = "deleted"
			}
			c.files = append(c.files, f)
			continue
		}
		oldID := before[meta.RelPath]
		// Git on Windows can write other line ends than it stores.
		plain := bytes.ReplaceAll(now, []byte("\r\n"), []byte("\n"))
		if oldID != "" && (blobID(now) == oldID || blobID(plain) == oldID) {
			continue
		}
		var old []byte
		if oldID == "" {
			f.Status, f.whole = "added", true
			added[blobID(now)] = len(c.files)
		} else if old, err = r.Content(oldID); err != nil {
			return c, gitProblem(err)
		} else {
			c.keep(meta.RelPath, old)
		}
		f.hunks = gitread.Lines(old, now)
		if len(f.hunks) == 0 && oldID != "" {
			continue // Only line ends differ.
		}
		f.count()
		f.blank = gitread.Blank(now)
		sum := sha256.Sum256(now)
		switch {
		case hex.EncodeToString(sum[:]) != meta.ContentHash:
			f.Unmapped, stale = "The file changed after it was indexed.", true
		case meta.ParseStatus != domain.ParseStatusParsed:
			f.Unmapped = "The file could not be analysed."
		}
		c.files = append(c.files, f)
	}
	extensions := s.registry.Extensions()
	gone := make([]string, 0)
	for name := range before {
		// A file that is there but not indexed is one that RepoMind ignores.
		if _, err := root.Lstat(filepath.FromSlash(name)); extensions[strings.ToLower(path.Ext(name))] != "" && !indexed[name] && errors.Is(err, os.ErrNotExist) {
			gone = append(gone, name)
		}
	}
	sort.Strings(gone)
	for _, name := range gone {
		old, err := r.Content(before[name])
		if err != nil {
			return c, gitProblem(err)
		}
		c.keep(name, old)
		if at, moved := added[before[name]]; moved && c.files[at].OldPath == "" {
			f := &c.files[at]
			f.Status, f.OldPath, f.whole, f.hunks, f.AddedLines = "renamed", name, false, nil, 0
			continue
		}
		f := changedFile{ChangedFile: domain.ChangedFile{Path: name, Status: "deleted", Language: extensions[strings.ToLower(path.Ext(name))]}}
		f.hunks = gitread.Lines(old, nil)
		f.count()
		c.files = append(c.files, f)
	}
	sort.SliceStable(c.files, func(i, j int) bool { return c.files[i].Path < c.files[j].Path })
	if stale {
		c.notes = append(c.notes, "Files changed after the last index. Index the repository again for a complete answer.")
	}
	return c, nil
}

func (f *changedFile) count() {
	for _, h := range f.hunks {
		f.AddedLines += h.NewCount
		f.RemovedLines += h.OldCount
	}
}

func readSource(root *os.Root, name string) ([]byte, error) {
	local := filepath.FromSlash(name)
	info, err := root.Lstat(local)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxSourceFile {
		return nil, errors.New("not a source file")
	}
	f, err := root.Open(local)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, maxSourceFile))
}

func blobID(content []byte) string {
	h := sha1.New()
	fmt.Fprintf(h, "blob %d\x00", len(content))
	_, _ = h.Write(content)
	return hex.EncodeToString(h.Sum(nil))
}

func gitProblem(err error) error {
	switch {
	case errors.Is(err, gitread.ErrNotFound):
		return missing("this branch, tag or commit")
	case errors.Is(err, gitread.ErrUnsupported), errors.Is(err, gitread.ErrDamaged):
		return conflict("git_not_readable", err.Error())
	}
	return err
}

// compareGitHub asks GitHub what changed between a base and the indexed commit.
func (s *Service) compareGitHub(ctx context.Context, who Actor, repo domain.Repo, rev domain.Revision, files []domain.FileMeta, base string) (comparison, error) {
	c := comparison{head: domain.ChangePoint{Name: repo.Ref, Commit: rev.Commit}}
	if err := s.requireGitHub(who); err != nil {
		return c, err
	}
	if base == "" {
		parent, err := s.hub.client.Parent(ctx, who.token, repo.Path, rev.Commit)
		if err != nil {
			return c, s.refused(ctx, who, err)
		}
		if parent == "" {
			return c, conflict("no_earlier_commit", "the indexed commit is the first one, so there is nothing to compare it with")
		}
		base = parent
	}
	if err := checkRef(base); err != nil {
		return c, err
	}
	from, list, more, err := s.hub.client.Compare(ctx, who.token, repo.Path, base, rev.Commit)
	if errors.Is(err, github.ErrNotFound) {
		return c, missing("this branch, tag or commit")
	}
	if err != nil {
		return c, s.refused(ctx, who, err)
	}
	c.base = domain.ChangePoint{Name: base, Commit: from.Hash, Subject: from.Subject, Time: from.Time}
	if more {
		c.notes = append(c.notes, "GitHub lists at most 300 changed files. More changed, and their impact is missing.")
	}
	indexed := make(map[string]domain.FileMeta, len(files))
	for _, f := range files {
		indexed[f.RelPath] = f
	}
	extensions := s.registry.Extensions()
	for _, ch := range list {
		meta, known := indexed[ch.Path]
		language := extensions[strings.ToLower(path.Ext(ch.Path))]
		if !known && (ch.Status != "deleted" || language == "") {
			continue // Not a source file that RepoMind reads.
		}
		if known {
			language = meta.Language
		}
		f := changedFile{ChangedFile: domain.ChangedFile{Path: ch.Path, OldPath: ch.OldPath, Status: ch.Status, Language: language}, hunks: ch.Hunks, blank: ch.Blank, whole: ch.Status == "added"}
		f.count()
		switch {
		case ch.Status == "deleted" || f.whole:
		case ch.Hunks == nil:
			f.Unmapped = "GitHub does not show which lines changed in this file."
		case meta.ParseStatus != domain.ParseStatusParsed:
			f.Unmapped = "The file could not be analysed."
		}
		c.files = append(c.files, f)
	}
	return c, nil
}
