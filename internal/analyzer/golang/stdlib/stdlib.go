// Package stdlib type-checks the Go standard library from embedded
// declarations. The standard importers run the Go command or read a local
// toolchain; this one needs neither, so it works inside the analysis sandbox.
package stdlib

//go:generate go run gen.go

import (
	"archive/zip"
	"bytes"
	_ "embed"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"path"
	"sync"
)

//go:embed std.zip
var archive []byte

// Importer resolves standard-library packages and reports every other import
// as missing. It is safe for concurrent use.
type Importer struct {
	mu       sync.Mutex
	files    map[string][]*zip.File
	packages map[string]*types.Package
}

func NewImporter() *Importer {
	zr, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		panic(fmt.Sprintf("embedded standard library is damaged: %v", err)) // A build defect.
	}
	i := &Importer{files: make(map[string][]*zip.File), packages: map[string]*types.Package{"unsafe": types.Unsafe}}
	for _, f := range zr.File {
		dir := path.Dir(f.Name)
		i.files[dir] = append(i.files[dir], f)
	}
	return i
}

func (i *Importer) Import(pkg string) (*types.Package, error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.load(pkg)
}

type importFunc func(string) (*types.Package, error)

func (f importFunc) Import(pkg string) (*types.Package, error) { return f(pkg) }

func (i *Importer) load(pkg string) (*types.Package, error) {
	if p, ok := i.packages[pkg]; ok {
		return p, nil
	}
	sources, ok := i.files[pkg]
	if !ok {
		return nil, fmt.Errorf("package %q is not in the standard library", pkg)
	}
	fset := token.NewFileSet()
	files := make([]*ast.File, 0, len(sources))
	for _, src := range sources {
		r, err := src.Open()
		if err != nil {
			return nil, err
		}
		body, err := io.ReadAll(r)
		if err != nil {
			return nil, err
		}
		f, err := parser.ParseFile(fset, src.Name, body, parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		files = append(files, f)
	}
	conf := types.Config{
		Importer: importFunc(i.load), IgnoreFuncBodies: true, DisableUnusedImportCheck: true,
		// Vendored dependencies are not embedded; a partly typed package still
		// identifies its own functions and methods.
		Error: func(error) {},
	}
	p, _ := conf.Check(pkg, fset, files, nil)
	p.MarkComplete()
	i.packages[pkg] = p
	return p, nil
}
