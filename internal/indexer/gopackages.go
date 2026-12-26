package indexer

import (
	"io"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"sync"

	"repomind/internal/scanner"
)

const maxPackageBytes = 12 << 20 // For one Go package with everything it imports.

var (
	goImports = regexp.MustCompile(`(?m)^import[ \t]*(\([^)]*\)|[^\n(]*"[^"\n]+")`)
	goQuoted  = regexp.MustCompile("[\"`]([^\"`\n]+)[\"`]")
)

// goPackages knows which directories each Go package of a repository imports.
// It only looks for import lines; the analyzer does the real parsing.
type goPackages struct {
	module  string
	files   map[string][]scanner.Candidate // By directory.
	imports map[string][]string            // Directories, by directory.

	mu       sync.Mutex
	closures map[string]*goClosure
	loaded   map[string]string // Content of the files of one directory's closure.
	current  string
}

type goClosure struct {
	files []scanner.Candidate
	key   string
}

func readGoPackages(files []scanner.Candidate, module string) *goPackages {
	p := &goPackages{module: module, files: make(map[string][]scanner.Candidate), imports: make(map[string][]string), closures: make(map[string]*goClosure)}
	for _, c := range files {
		if c.Language == "go" {
			dir := goDir(c.RelPath)
			p.files[dir] = append(p.files[dir], c)
		}
	}
	for dir, list := range p.files {
		for _, c := range list {
			for _, block := range goImports.FindAllString(readText(c), -1) {
				for _, m := range goQuoted.FindAllStringSubmatch(block, -1) {
					to, ok := p.dirOf(m[1])
					if ok && to != dir && len(p.files[to]) > 0 && !slices.Contains(p.imports[dir], to) {
						p.imports[dir] = append(p.imports[dir], to)
					}
				}
			}
		}
		slices.Sort(p.imports[dir])
	}
	return p
}

func goDir(file string) string {
	if dir := path.Dir(file); dir != "." {
		return dir
	}
	return ""
}

func (p *goPackages) dirOf(importPath string) (string, bool) {
	if p.module == "" {
		return importPath, true
	}
	if importPath == p.module {
		return "", true
	}
	return strings.CutPrefix(importPath, p.module+"/")
}

// closure lists the files of a package and of all local packages it imports,
// the nearest first. A package that does not fit any more is left out, which
// makes its types unknown.
func (p *goPackages) closure(dir string) *goClosure {
	p.mu.Lock()
	defer p.mu.Unlock()
	if c := p.closures[dir]; c != nil {
		return c
	}
	out := &goClosure{}
	seen := map[string]bool{dir: true}
	size := int64(0)
	var hashed []hashedFile
	for queue := []string{dir}; len(queue) > 0; queue = queue[1:] {
		at := queue[0]
		var add []scanner.Candidate
		bytes := int64(0)
		for _, c := range p.files[at] {
			// Tests of an imported package cannot be used from outside.
			if at == dir || !strings.HasSuffix(c.RelPath, "_test.go") {
				add = append(add, c)
				bytes += c.SizeBytes
			}
		}
		if size+bytes > maxPackageBytes {
			continue
		}
		size += bytes
		for _, c := range add {
			out.files = append(out.files, c)
			hashed = append(hashed, hashedFile{c.RelPath, c.Hash})
		}
		for _, to := range p.imports[at] {
			if !seen[to] {
				seen[to] = true
				queue = append(queue, to)
			}
		}
	}
	out.key = hashFiles(hashed)
	p.closures[dir] = out
	return out
}

func (p *goPackages) key(file string) string { return p.closure(goDir(file)).key }

func (p *goPackages) collect(file string) map[string]string {
	dir := goDir(file)
	closure := p.closure(dir)
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.loaded == nil || p.current != dir {
		p.current, p.loaded = dir, make(map[string]string, len(closure.files))
		for _, c := range closure.files {
			p.loaded[c.RelPath] = readText(c)
		}
	}
	return p.loaded // Never changed after this.
}

// readText returns nothing for a file that cannot be read. Reading it again
// for the analysis reports the reason.
func readText(c scanner.Candidate) string {
	f, err := os.Open(c.AbsPath)
	if err != nil {
		return ""
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, c.SizeBytes+1))
	if err != nil {
		return ""
	}
	return strings.ToValidUTF8(string(raw), "?")
}
