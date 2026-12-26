package indexer

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"

	"repomind/internal/domain"
	"repomind/internal/scanner"
)

const maxTextRunes = 6000 // Of one symbol, for an embedding.

// MeaningText is the text that stands for a symbol when code is searched by
// meaning: where it is, what is said about it, and its beginning.
func MeaningText(s domain.Symbol, lines []string) string {
	from, to := min(s.StartLine-1, len(lines)), min(s.EndLine, len(lines))
	if s.Kind.IsType() {
		to = min(to, from+40) // Its methods have texts of their own.
	}
	text := s.File + "\n" + s.QualifiedName + "\n" + s.Doc + "\n" + strings.Join(lines[from:to], "\n")
	if runes := []rune(text); len(runes) > maxTextRunes {
		text = string(runes[:maxTextRunes])
	}
	return text
}

// MeaningHash names a text.
func MeaningHash(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

func addTextHashes(files []scanner.Candidate, snap *domain.Snapshot) {
	lines, at := []string(nil), int64(0)
	for i := range snap.Symbols {
		s := &snap.Symbols[i]
		if s.FileID != at { // Symbols are ordered by file.
			lines, at = strings.Split(readText(files[s.FileID-1]), "\n"), s.FileID
		}
		s.TextHash = MeaningHash(MeaningText(*s, lines))
	}
}
