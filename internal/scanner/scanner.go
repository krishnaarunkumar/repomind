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
)

type IgnoreFunc func(relPath string, isDir bool) bool

type Options struct {
	MaxFileBytes int64
	Ignore       IgnoreFunc
	Extensions   map[string]string
}

type Candidate struct {
	RelPath   string
	AbsPath   string
	Language  string
	SizeBytes int64
	Hash      string
	LineCount int
}

type Scanner interface {
	Scan(ctx context.Context, root string, opts Options) ([]Candidate, error)
}

type WalkScanner struct{}

func New() *WalkScanner { return &WalkScanner{} }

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

func DefaultExtensions() map[string]string {
	return map[string]string{".go": "go", ".py": "python"}
}

// Scan walks a repository without loading file contents into memory. Each
// candidate is hashed in a streaming pass with a fixed-size buffer.
func (s *WalkScanner) Scan(ctx context.Context, root string, opts Options) ([]Candidate, error) {
	info, err := os.Stat(root)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, errors.New("repository path is not a directory")
	}
	if opts.MaxFileBytes <= 0 {
		opts.MaxFileBytes = 2 << 20
	}
	if opts.Ignore == nil {
		opts.Ignore = DefaultIgnore
	}
	if opts.Extensions == nil {
		opts.Extensions = DefaultExtensions()
	}

	var out []Candidate
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			if errors.Is(walkErr, fs.ErrPermission) {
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
			return nil
		}
		fileInfo, err := d.Info()
		if err != nil {
			return nil
		}
		if fileInfo.Size() == 0 || fileInfo.Size() > opts.MaxFileBytes {
			return nil
		}
		hash, lines, err := hashFile(path)
		if err != nil {
			return fmt.Errorf("hash %s: %w", rel, err)
		}
		out = append(out, Candidate{
			RelPath: rel, AbsPath: path, Language: lang, SizeBytes: fileInfo.Size(), Hash: hash, LineCount: lines,
		})
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool { return out[i].RelPath < out[j].RelPath })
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
