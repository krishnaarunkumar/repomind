package scanner

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"
)

type IgnoreFunc func(relPath string, isDir bool) bool

type Options struct {
	MaxFileBytes int64
	Ignore       IgnoreFunc
	Extensions   map[string]string
	// Config picks files that are listed in Result.Configs and not indexed.
	Config func(relPath string) bool
}

type Candidate struct {
	RelPath   string
	AbsPath   string
	Language  string
	SizeBytes int64
	Hash      string
	LineCount int
}

// Skip is a source file that was found but will not be indexed.
type Skip struct {
	RelPath string
	Code    string
	Message string
}

type Result struct {
	Files   []Candidate
	Skipped []Skip
	Configs []string
}

type Scanner struct{}

func New() *Scanner { return &Scanner{} }

var defaultIgnoredDirs = map[string]bool{
	".git": true, ".hg": true, ".svn": true, "vendor": true, "node_modules": true,
	"dist": true, "build": true, "coverage": true, "__pycache__": true, ".venv": true,
	"venv": true, ".next": true, ".idea": true, ".vscode": true, "migrations": false,
}

func DefaultIgnore(relPath string, isDir bool) bool {
	base := filepath.Base(relPath)
	if isDir {
		if defaultIgnoredDirs[base] {
			return true
		}
		if strings.HasPrefix(base, ".") && relPath != "." {
			return true
		}
		return false
	}
	if strings.HasPrefix(base, ".") && base != ".go" {
		return true
	}
	lower := strings.ToLower(base)
	if strings.HasSuffix(lower, ".min.js") || strings.HasSuffix(lower, ".generated.go") {
		return true
	}
	return false
}

// Scan walks a repository without loading file contents into memory. Each
// candidate is hashed in a streaming pass with a fixed-size buffer.
func (s *Scanner) Scan(ctx context.Context, root string, opts Options) (Result, error) {
	info, err := os.Stat(root)
	if err != nil {
		return Result{}, err
	}
	if !info.IsDir() {
		return Result{}, errors.New("repository path is not a directory")
	}
	if opts.MaxFileBytes <= 0 {
		opts.MaxFileBytes = 2 << 20
	}
	if opts.Ignore == nil {
		opts.Ignore = DefaultIgnore
	}

	var out Result
	skip := func(rel, code, message string) {
		out.Skipped = append(out.Skipped, Skip{RelPath: rel, Code: code, Message: message})
	}
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			if errors.Is(walkErr, fs.ErrPermission) && path != root {
				rel, _ := filepath.Rel(root, path)
				skip(filepath.ToSlash(rel), "unreadable", "permission denied")
				return nil
			}
			return walkErr
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		if path == root {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if d.Type()&os.ModeSymlink != 0 {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			if opts.Ignore(rel, true) {
				return filepath.SkipDir
			}
			return nil
		}
		if opts.Ignore(rel, false) {
			return nil
		}
		lang, ok := opts.Extensions[strings.ToLower(filepath.Ext(d.Name()))]
		if !ok {
			if opts.Config != nil && d.Type().IsRegular() && opts.Config(rel) {
				out.Configs = append(out.Configs, rel)
			}
			return nil
		}
		if !utf8.ValidString(rel) {
			skip(rel, "invalid_path", "the path is not valid UTF-8")
			return nil
		}
		fileInfo, err := d.Info()
		if err != nil {
			skip(rel, "unreadable", "the file could not be read")
			return nil
		}
		if !fileInfo.Mode().IsRegular() || fileInfo.Size() == 0 {
			return nil
		}
		if fileInfo.Size() > opts.MaxFileBytes {
			skip(rel, "file_too_large", fmt.Sprintf("%d bytes is over the limit of %d", fileInfo.Size(), opts.MaxFileBytes))
			return nil
		}
		hash, lines, err := hashFile(path)
		if err != nil {
			skip(rel, "unreadable", "the file could not be read")
			return nil
		}
		out.Files = append(out.Files, Candidate{
			RelPath: rel, AbsPath: path, Language: lang, SizeBytes: fileInfo.Size(), Hash: hash, LineCount: lines,
		})
		return nil
	})
	if err != nil {
		return Result{}, err
	}
	sort.Slice(out.Files, func(i, j int) bool { return out.Files[i].RelPath < out.Files[j].RelPath })
	return out, nil
}

func hashFile(path string) (string, int, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	r := bufio.NewReaderSize(f, 32*1024)
	buf := make([]byte, 32*1024)
	lines := 0
	lastByte := byte(0)
	for {
		n, readErr := r.Read(buf)
		if n > 0 {
			_, _ = h.Write(buf[:n])
			for _, b := range buf[:n] {
				if b == '\n' {
					lines++
				}
			}
			lastByte = buf[n-1]
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return "", 0, readErr
		}
	}
	if lastByte != '\n' && lastByte != 0 {
		lines++
	}
	return hex.EncodeToString(h.Sum(nil)), lines, nil
}
