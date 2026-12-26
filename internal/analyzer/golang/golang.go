package golang

import (
	"bytes"
	"context"
	"fmt"
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"go/types"
	"path"
	"strconv"
	"strings"

	"repomind/internal/analyzer"
	"repomind/internal/analyzer/golang/stdlib"
	"repomind/internal/domain"
)

const maxText = 500

type Analyzer struct{ std *stdlib.Importer }

func New() *Analyzer { return &Analyzer{std: stdlib.NewImporter()} }

func (a *Analyzer) Descriptor() analyzer.Descriptor {
	return analyzer.Descriptor{
		Language: "go", Extensions: []string{".go"}, Version: "2",
		Capabilities: analyzer.Capabilities{
			Symbols: analyzer.LevelSemantic, Imports: analyzer.LevelSemantic, Calls: analyzer.LevelPartial,
			Inheritance: analyzer.LevelNone, References: analyzer.LevelNone, Tests: analyzer.LevelNone,
		},
		Limitations: []string{
			"Files are type-checked one at a time, so receivers whose type comes from another file or a third-party package are often unknown.",
			"Interface calls are not linked to implementations.",
		},
	}
}

func (a *Analyzer) Parse(ctx context.Context, input domain.FileInput) (*domain.ParseResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, input.RelPath, input.Content, parser.ParseComments)
	if err != nil {
		return nil, fmt.Errorf("parse Go file %s: %w", input.RelPath, err)
	}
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
				})
			}
		}
	}

	// Best-effort type checking enriches call resolution for resolved objects.
	// Import failures are expected on partial repositories and never fatal.
	info := &types.Info{
		Uses:       make(map[*ast.Ident]types.Object),
		Selections: make(map[*ast.SelectorExpr]*types.Selection),
	}
	typeConf := types.Config{
		Importer:                 a.std,
		Error:                    func(error) {},
		DisableUnusedImportCheck: true,
	}
	_, _ = typeConf.Check(pkgPath, fset, []*ast.File{file}, info)

	binder := newBinder(file, info)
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

func objectQN(fn *types.Func) string {
	if fn == nil || fn.Pkg() == nil {
		return ""
	}
	pkg := fn.Pkg().Path()
	if sig, ok := fn.Type().(*types.Signature); ok && sig.Recv() != nil {
		recv := sig.Recv().Type()
		if ptr, ok := recv.(*types.Pointer); ok {
			recv = ptr.Elem()
		}
		if named, ok := recv.(*types.Named); ok {
			return pkg + "." + named.Obj().Name() + "." + fn.Name()
		}
	}
	return pkg + "." + fn.Name()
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
