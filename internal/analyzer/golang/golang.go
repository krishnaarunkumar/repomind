package golang

import (
	"bytes"
	"context"
	"fmt"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/printer"
	"go/token"
	"go/types"
	"path"
	"strconv"
	"strings"

	"repomind/internal/domain"
)

const maxText = 500

type Analyzer struct{}

func New() *Analyzer { return &Analyzer{} }

func (a *Analyzer) Languages() []string { return []string{"go"} }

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
					Kind: domain.KindType, Name: ts.Name.Name, QualifiedName: qn,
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
		Importer:                 importer.Default(),
		Error:                    func(error) {},
		DisableUnusedImportCheck: true,
	}
	_, _ = typeConf.Check(pkgPath, fset, []*ast.File{file}, info)

	for _, decl := range file.Decls {
		fd, ok := decl.(*ast.FuncDecl)
		if !ok || fd.Body == nil {
			continue
		}
		enclosing := funcQNs[fd]
		ast.Inspect(fd.Body, func(n ast.Node) bool {
			if err := ctx.Err(); err != nil {
				return false
			}
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			callee, local := calleeName(call.Fun)
			if callee == "" {
				return true
			}
			pos := fset.Position(call.Pos())
			result.Calls = append(result.Calls, domain.CallSite{
				EnclosingQN: enclosing, Callee: callee, Local: local,
				Line: pos.Line, Col: pos.Column, Hint: typeHint(info, call.Fun),
			})
			return true
		})
	}
	return result, nil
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

func calleeName(expr ast.Expr) (string, bool) {
	expr = unwrapExpr(expr)
	switch f := expr.(type) {
	case *ast.Ident:
		return f.Name, true
	case *ast.SelectorExpr:
		if base, ok := dottedName(f); ok {
			return base, false
		}
	}
	return "", false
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

func typeHint(info *types.Info, expr ast.Expr) string {
	expr = unwrapExpr(expr)
	switch f := expr.(type) {
	case *ast.Ident:
		if fn, ok := info.Uses[f].(*types.Func); ok {
			return objectQN(fn)
		}
	case *ast.SelectorExpr:
		if sel, ok := info.Selections[f]; ok {
			if fn, ok := sel.Obj().(*types.Func); ok {
				recv := sel.Recv()
				if ptr, ok := recv.(*types.Pointer); ok {
					recv = ptr.Elem()
				}
				if named, ok := recv.(*types.Named); ok && named.Obj().Pkg() != nil {
					return named.Obj().Pkg().Path() + "." + named.Obj().Name() + "." + fn.Name()
				}
				return objectQN(fn)
			}
		}
		if fn, ok := info.Uses[f.Sel].(*types.Func); ok {
			return objectQN(fn)
		}
	}
	return ""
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
