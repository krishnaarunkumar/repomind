package indexer

import (
	"maps"
	"slices"
	"strings"

	"repomind/internal/domain"
	"repomind/internal/scanner"
	"repomind/internal/words"
)

const maxWords = 400 // For one symbol, or for the rest of a file.

// addWords records which words the code of each symbol contains. A line counts
// for the innermost symbol around it, or for the file when there is none.
func addWords(files []scanner.Candidate, snap *domain.Snapshot) {
	byFile := make(map[int64][]int)
	for i, s := range snap.Symbols {
		byFile[s.FileID] = append(byFile[s.FileID], i)
	}
	for i := range snap.Files {
		f := &snap.Files[i]
		symbols := byFile[f.ID]
		sets := make(map[int]map[string]bool) // -1 is the file itself.
		n := 0
		for line := range strings.Lines(readText(files[i])) {
			n++
			owner, size := -1, 0
			for _, at := range symbols {
				s := &snap.Symbols[at]
				if s.StartLine <= n && n <= s.EndLine && (owner < 0 || s.EndLine-s.StartLine < size) {
					owner, size = at, s.EndLine-s.StartLine
				}
			}
			if len(line) > 2000 {
				continue // Generated or packed code.
			}
			set := sets[owner]
			if set == nil {
				set = make(map[string]bool)
				sets[owner] = set
			}
			for _, w := range words.Split(line) {
				if len(set) < maxWords {
					set[w] = true
				}
			}
		}
		for owner, set := range sets {
			list := slices.Sorted(maps.Keys(set))
			if owner < 0 {
				f.Words = list
			} else {
				snap.Symbols[owner].Words = list
			}
		}
	}
}
