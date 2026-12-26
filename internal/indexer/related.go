package indexer

import (
	"crypto/sha256"
	"encoding/hex"
	"io"

	"repomind/internal/scanner"
)

// relatedFiles knows the other files of the repository that an analyzer needs
// to understand a file: headers for C and C++, packages for Go.
type relatedFiles struct {
	headers  *headerIndex
	packages *goPackages
}

// readRelated may correct the language of a header.
func readRelated(files []scanner.Candidate, modulePath string) *relatedFiles {
	return &relatedFiles{headers: readHeaders(files), packages: readGoPackages(files, modulePath)}
}

// key changes when any file that c needs changes. It is empty without any.
func (r *relatedFiles) key(c scanner.Candidate) string {
	if c.Language == "go" {
		return r.packages.key(c.RelPath)
	}
	return r.headers.key(c.RelPath)
}

func (r *relatedFiles) collect(c scanner.Candidate) (files map[string]string, dirs []string) {
	if c.Language == "go" {
		return r.packages.collect(c.RelPath), nil
	}
	return r.headers.collect(c.RelPath)
}

type hashedFile struct{ name, hash string }

func hashFiles(files []hashedFile) string {
	h := sha256.New()
	for _, f := range files {
		_, _ = io.WriteString(h, f.name+"\x00"+f.hash+"\x00")
	}
	return hex.EncodeToString(h.Sum(nil))
}
