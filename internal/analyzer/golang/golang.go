package golang

import (
	"bytes"
	"context"
	"fmt"
	"go/ast"
	"go/printer"
	"go/token"
	"go/types"
	"path"
	"strconv"
	"strings"
	"sync"

	"repomind/internal/analyzer"
	"repomind/internal/analyzer/golang/stdlib"
	"repomind/internal/domain"
)

const maxText = 500

type Analyzer struct {
	std  *stdlib.Importer
	mu   sync.Mutex
	last *workspace
}

func New() *Analyzer { return &Analyzer{std: stdlib.NewImporter()} }

func (a *Analyzer) Descriptor() analyzer.Descriptor {
	return analyzer.Descriptor{
		Language: "go", Extensions: []string{".go"}, Version: "3",
		Capabilities: analyzer.Capabilities{
			Symbols: analyzer.LevelSemantic, Imports: analyzer.LevelSemantic, Calls: analyzer.LevelSemantic,
			Inheritance: analyzer.LevelSemantic, References: analyzer.LevelNone, Tests: analyzer.LevelNone,
		},
		Limitations: []string{
			"Third-party packages are not read, so a receiver whose type comes from one is unknown.",
			"Files for several systems are checked for one of them each. Names that they declare twice stay unresolved.",
			"Generic types are not matched with interfaces.",
		},
	}
}

func (a *Analyzer) Parse(ctx context.Context, input domain.FileInput) (*domain.ParseResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	a.mu.Lock() // The packages around the last file are kept for the next one.
	defer a.mu.Unlock()
	if a.last == nil || input.HeadersKey == "" || a.last.key != input.HeadersKey || a.last.module != input.ModulePath {
		a.last = newWorkspace(a, input)
	}
	checked, err := a.last.check(input.RelPath)
	if err != nil {
		return nil, fmt.Errorf("parse Go file %s: %w", input.RelPath, err)
	}
	fset, file, info := a.last.fset, checked.files[input.RelPath], checked.info
	pkgPath := packagePath(input.ModulePath, input.RelPath, file.Name.Name)
	result := &domain.ParseResult{
		Symbols: make([]domain.Symbol, 0),
		Imports: make([]domain.ImportRecord, 0),
		Calls:   make([]domain.CallSite, 0),
	}

	for _, spec := range file.Imports {
		raw, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			continue
		}
		alias := ""
		if spec.Name != nil {
			alias = spec.Name.Name
		}
		result.Imports = append(result.Imports, domain.ImportRecord{
			RawPath: raw, Alias: alias, Line: fset.Position(spec.Pos()).Line,
		})
	}

	funcQNs := make(map[*ast.FuncDecl]string)
	var declared []*types.TypeName
	for _, decl := range file.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			recv := receiverTypeName(d.Recv)
			kind := domain.KindFunction
			qn := pkgPath + "." + d.Name.Name
			parent := ""
			sigName := d.Name.Name
			if recv != "" {
				kind = domain.KindMethod
				qn = pkgPath + "." + recv + "." + d.Name.Name
				parent = pkgPath + "." + recv
				sigName = "(" + recv + ") " + d.Name.Name
			}
			funcQNs[d] = qn
			result.Symbols = append(result.Symbols, domain.Symbol{
				Kind: kind, Name: d.Name.Name, QualifiedName: qn, ParentQualifiedName: parent,
				StartLine: fset.Position(d.Pos()).Line, EndLine: fset.Position(d.End()).Line,
				Signature: "func " + sigName + strings.TrimPrefix(nodeString(fset, d.Type), "func"),
				Doc:       clip(d.Doc.Text()),
			})
		case *ast.GenDecl:
			if d.Tok != token.TYPE {
				continue
			}
			for _, spec := range d.Specs {
				ts, ok := spec.(*ast.TypeSpec)
				if !ok {
					continue
				}
				qn := pkgPath + "." + ts.Name.Name
				doc := ""
				if ts.Doc != nil {
					doc = ts.Doc.Text()
				} else if d.Doc != nil {
					doc = d.Doc.Text()
				}
				result.Symbols = append(result.Symbols, domain.Symbol{
					Kind: typeKind(ts), Name: ts.Name.Name, QualifiedName: qn,
					StartLine: fset.Position(ts.Pos()).Line, EndLine: fset.Position(ts.End()).Line,
					Signature: clip("type " + ts.Name.Name + " " + nodeString(fset, ts.Type)), Doc: clip(doc),
					Bases: embedded(info, ts, checked.pkg, pkgPath),
				})
				if obj, ok := info.Defs[ts.Name].(*types.TypeName); ok {
					declared = append(declared, obj)
				}
				i, ok := ts.Type.(*ast.InterfaceType)
				if !ok {
					continue
				}
				for _, m := range i.Methods.List {
					f, ok := m.Type.(*ast.FuncType)
					if !ok || len(m.Names) != 1 {
						continue
					}
					result.Symbols = append(result.Symbols, domain.Symbol{
						Kind: domain.KindMethod, Name: m.Names[0].Name, QualifiedName: qn + "." + m.Names[0].Name, ParentQualifiedName: qn,
						StartLine: fset.Position(m.Pos()).Line, EndLine: fset.Position(m.End()).Line,
						Signature: clip("func (" + ts.Name.Name + ") " + m.Names[0].Name + strings.TrimPrefix(nodeString(fset, f), "func")),
						Doc:       clip(m.Doc.Text()), Abstract: true,
					})
				}
			}
		}
	}

	result.Values = checked.methodSets(pkgPath, declared)

	binder := newBinder(file, info, checked.pkg, pkgPath)
	record := func(root ast.Node, enclosing string, receiver *ast.Object) {
		ast.Inspect(root, func(n ast.Node) bool {
			if ctx.Err() != nil {
				return false
			}
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			callee, binding, hint := binder.classify(call.Fun, receiver)
			if callee == "" {
				return true
			}
			pos := fset.Position(call.Pos())
			result.Calls = append(result.Calls, domain.CallSite{
				EnclosingQN: enclosing, Callee: callee, Local: !strings.Contains(callee, "."),
				Line: pos.Line, Col: pos.Column, Hint: hint, Binding: binding,
			})
			return true
		})
	}
	for _, decl := range file.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			if d.Body != nil {
				record(d.Body, funcQNs[d], receiverObject(d.Recv))
			}
		case *ast.GenDecl:
			// Package-level initialisers run without an enclosing function.
			if d.Tok == token.VAR {
				record(d, "", nil)
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return result, nil
}

func typeKind(ts *ast.TypeSpec) domain.SymbolKind {
	switch ts.Type.(type) {
	case *ast.StructType:
		return domain.KindStruct
	case *ast.InterfaceType:
		return domain.KindInterface
	}
	return domain.KindType
}

func packagePath(modulePath, relPath, pkgName string) string {
	dir := path.Dir(relPath)
	if dir == "." {
		dir = ""
	}
	if modulePath != "" {
		if dir == "" {
			return modulePath
		}
		return modulePath + "/" + dir
	}
	if dir != "" {
		return dir
	}
	return pkgName
}

func receiverTypeName(recv *ast.FieldList) string {
	if recv == nil || len(recv.List) == 0 {
		return ""
	}
	return unwrapTypeName(recv.List[0].Type)
}

func unwrapTypeName(expr ast.Expr) string {
	switch t := expr.(type) {
	case *ast.StarExpr:
		return unwrapTypeName(t.X)
	case *ast.Ident:
		return t.Name
	case *ast.IndexExpr:
		return unwrapTypeName(t.X)
	case *ast.IndexListExpr:
		return unwrapTypeName(t.X)
	case *ast.SelectorExpr:
		return t.Sel.Name
	case *ast.ParenExpr:
		return unwrapTypeName(t.X)
	}
	return ""
}

func unwrapExpr(expr ast.Expr) ast.Expr {
	for {
		switch e := expr.(type) {
		case *ast.ParenExpr:
			expr = e.X
		case *ast.IndexExpr:
			expr = e.X
		case *ast.IndexListExpr:
			expr = e.X
		default:
			return expr
		}
	}
}

func dottedName(expr ast.Expr) (string, bool) {
	expr = unwrapExpr(expr)
	switch e := expr.(type) {
	case *ast.Ident:
		return e.Name, true
	case *ast.SelectorExpr:
		base, ok := dottedName(e.X)
		if !ok {
			return "", false
		}
		return base + "." + e.Sel.Name, true
	}
	return "", false
}

// typeQN names a type of the repository or a library, or nothing when it has
// no name. own is the package under analysis, whose symbols are named after the
// directory also in tests that have a package of their own.
func typeQN(t types.Type, own *types.Package, ownPath string) string {
	t = types.Unalias(t)
	if ptr, ok := t.(*types.Pointer); ok {
		t = types.Unalias(ptr.Elem())
	}
	named, ok := t.(*types.Named)
	if !ok || named.Obj().Pkg() == nil {
		return ""
	}
	if named.Obj().Pkg() == own {
		return ownPath + "." + named.Obj().Name()
	}
	return named.Obj().Pkg().Path() + "." + named.Obj().Name()
}

// embedded lists the types that a struct or interface takes methods from.
func embedded(info *types.Info, ts *ast.TypeSpec, own *types.Package, ownPath string) []string {
	obj, ok := info.Defs[ts.Name].(*types.TypeName)
	if !ok || obj.IsAlias() {
		return nil
	}
	var out []string
	add := func(t types.Type) {
		if name := typeQN(t, own, ownPath); name != "" {
			out = append(out, name)
		}
	}
	switch t := obj.Type().Underlying().(type) {
	case *types.Struct:
		if _, direct := ts.Type.(*ast.StructType); !direct {
			return nil
		}
		for f := range t.Fields() {
			if f.Embedded() {
				add(f.Type())
			}
		}
	case *types.Interface:
		if _, direct := ts.Type.(*ast.InterfaceType); !direct {
			return nil
		}
		for e := range t.EmbeddedTypes() {
			add(e)
		}
	}
	return out
}

func nodeString(fset *token.FileSet, node any) string {
	var buf bytes.Buffer
	if err := printer.Fprint(&buf, fset, node); err != nil {
		return ""
	}
	return clip(buf.String())
}

func clip(s string) string {
	s = strings.Join(strings.Fields(strings.TrimSpace(s)), " ")
	if len(s) > maxText {
		return s[:maxText]
	}
	return s
}
