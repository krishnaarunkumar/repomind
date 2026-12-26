package golang

import (
	"errors"
	"go/ast"
	"go/build/constraint"
	"go/parser"
	"go/token"
	"go/types"
	"maps"
	"path"
	"slices"
	"strings"

	"repomind/internal/domain"
)

// platform decides which files belong to a build. Files for other systems
// declare the same names again.
type platform struct{ os, arch string }

var (
	defaultPlatform = platform{"linux", "amd64"}
	knownOS         = words("aix android darwin dragonfly freebsd illumos ios js linux netbsd openbsd plan9 solaris wasip1 windows")
	knownArch       = words("386 amd64 arm arm64 loong64 mips mips64 mips64le mipsle ppc64 ppc64le riscv64 s390x wasm")
	unixOS          = words("aix android darwin dragonfly freebsd illumos ios linux netbsd openbsd solaris")
)

func words(s string) map[string]bool {
	out := make(map[string]bool)
	for _, w := range strings.Fields(s) {
		out[w] = true
	}
	return out
}

func (p platform) tag(tag string) bool {
	return tag == p.os || tag == p.arch || tag == "unix" && unixOS[p.os] || tag == "gc" || tag == "cgo" || strings.HasPrefix(tag, "go1.") ||
		p.os == "android" && tag == "linux" || p.os == "ios" && tag == "darwin"
}

// suffix reads the platform from a name such as file_linux_arm64.go.
func suffix(name string) (os, arch string) {
	parts := strings.Split(strings.TrimSuffix(strings.TrimSuffix(path.Base(name), ".go"), "_test"), "_")
	if n := len(parts); n > 1 && knownArch[parts[n-1]] {
		arch = parts[n-1]
		parts = parts[:n-1]
	}
	if n := len(parts); n > 1 && knownOS[parts[n-1]] {
		os = parts[n-1]
	}
	return os, arch
}

func buildLine(content string) constraint.Expr {
	for line := range strings.Lines(content) {
		line = strings.TrimSpace(line)
		if constraint.IsGoBuild(line) {
			if expr, err := constraint.Parse(line); err == nil {
				return expr
			}
		}
		if strings.HasPrefix(line, "package ") {
			break
		}
	}
	return nil
}

func (p platform) includes(name, content string) bool {
	os, arch := suffix(name)
	if os != "" && !p.tag(os) || arch != "" && arch != p.arch {
		return false
	}
	expr := buildLine(content)
	return expr == nil || expr.Eval(p.tag)
}

// platformOf finds a platform whose build has the file.
func platformOf(name, content string) platform {
	if defaultPlatform.includes(name, content) {
		return defaultPlatform
	}
	os, arch := suffix(name)
	if arch == "" {
		arch = defaultPlatform.arch
	}
	if os != "" {
		return platform{os, arch}
	}
	for _, os := range strings.Fields("windows darwin freebsd js plan9") {
		if p := (platform{os, arch}); p.includes(name, content) {
			return p
		}
	}
	return platform{defaultPlatform.os, arch} // Needs a tag of its own.
}

// workspace holds the packages around the files that are being analysed. All
// files of one package have the same surroundings, so one is kept.
type workspace struct {
	a        *Analyzer
	key      string
	module   string
	files    map[string]string
	fset     *token.FileSet
	packages map[string]*types.Package // Imported ones, by platform and path.
	loading  map[string]bool
	checked  map[string]*checkedPackage
}

type checkedPackage struct {
	files map[string]*ast.File
	pkg   *types.Package
	info  *types.Info
}

func newWorkspace(a *Analyzer, input domain.FileInput) *workspace {
	files := input.Headers
	if files[input.RelPath] != string(input.Content) {
		// Without surroundings, or with text that had to be repaired.
		files = map[string]string{input.RelPath: string(input.Content)}
		for name, content := range input.Headers {
			if name != input.RelPath {
				files[name] = content
			}
		}
	}
	return &workspace{
		a: a, key: input.HeadersKey, module: input.ModulePath, files: files, fset: token.NewFileSet(),
		packages: make(map[string]*types.Package), loading: make(map[string]bool), checked: make(map[string]*checkedPackage),
	}
}

// check type-checks the package of a file, with the files that are built
// together with it. Errors are expected and leave types unknown.
func (w *workspace) check(name string) (*checkedPackage, error) {
	content := w.files[name]
	parsed, err := parser.ParseFile(w.fset, name, content, parser.ParseComments)
	if err != nil {
		return nil, err
	}
	p := platformOf(name, content)
	test := strings.HasSuffix(name, "_test.go")
	variant := strings.Join([]string{path.Dir(name), parsed.Name.Name, p.os, p.arch}, "|")
	if test {
		variant += "|test"
	}
	if c := w.checked[variant]; c != nil && c.files[name] != nil {
		return c, nil
	}
	c := &checkedPackage{files: map[string]*ast.File{name: parsed}, info: &types.Info{
		Uses: make(map[*ast.Ident]types.Object), Defs: make(map[*ast.Ident]types.Object), Selections: make(map[*ast.SelectorExpr]*types.Selection),
	}}
	list := []*ast.File{parsed} // First, so that its own declarations win over repeated ones.
	for _, other := range slices.Sorted(maps.Keys(w.files)) {
		text := w.files[other]
		if other == name || path.Dir(other) != path.Dir(name) || !test && strings.HasSuffix(other, "_test.go") || !p.includes(other, text) {
			continue
		}
		f, err := parser.ParseFile(w.fset, other, text, parser.ParseComments)
		if err != nil || f.Name.Name != parsed.Name.Name {
			continue
		}
		c.files[other] = f
		list = append(list, f)
	}
	conf := types.Config{Importer: w.importer(p, path.Dir(name)), Error: func(error) {}, DisableUnusedImportCheck: true, FakeImportC: true}
	c.pkg, _ = conf.Check(packagePath(w.module, name, parsed.Name.Name), w.fset, list, c.info)
	w.checked[variant] = c
	return c, nil
}

type importFunc func(string) (*types.Package, error)

func (f importFunc) Import(name string) (*types.Package, error) { return f(name) }

var errMissing = errors.New("the package is not in the repository")

// importer finds packages of the repository, then of the standard library.
// from is the directory of the package under analysis: an external test sees
// the test files of the package it tests.
func (w *workspace) importer(p platform, from string) types.Importer {
	var load importFunc
	load = func(name string) (*types.Package, error) {
		dir, local := name, true
		if w.module != "" {
			if dir, local = strings.CutPrefix(name, w.module+"/"); name == w.module {
				dir, local = ".", true
			}
		}
		var list []*ast.File
		key := p.os + "|" + p.arch + "|" + name
		if pkg := w.packages[key]; pkg != nil {
			return pkg, nil
		}
		if w.loading[key] {
			return nil, errMissing // A circle, which Go does not allow.
		}
		if local {
			names := make(map[string][]*ast.File)
			for _, file := range slices.Sorted(maps.Keys(w.files)) {
				text := w.files[file]
				test := strings.HasSuffix(file, "_test.go")
				if path.Dir(file) != dir || test && dir != from || !p.includes(file, text) {
					continue
				}
				if f, err := parser.ParseFile(w.fset, file, text, parser.SkipObjectResolution); err == nil && !strings.HasSuffix(f.Name.Name, "_test") {
					names[f.Name.Name] = append(names[f.Name.Name], f)
				}
			}
			for _, name := range slices.Sorted(maps.Keys(names)) {
				if len(names[name]) > len(list) {
					list = names[name]
				}
			}
		}
		if len(list) == 0 {
			return w.a.std.Import(name)
		}
		w.loading[key] = true
		defer delete(w.loading, key)
		conf := types.Config{Importer: load, IgnoreFuncBodies: true, Error: func(error) {}, DisableUnusedImportCheck: true, FakeImportC: true}
		pkg, _ := conf.Check(name, w.fset, list, nil)
		pkg.MarkComplete()
		w.packages[key] = pkg
		return pkg, nil
	}
	return load
}
