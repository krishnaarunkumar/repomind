package golang

import (
	"go/ast"
	"go/types"
	"path"
	"strconv"
	"strings"

	"repomind/internal/domain"
)

// binder determines what a called expression refers to. It combines the
// parser's file-local scopes, which are complete even when type checking is
// not, with whatever go/types could establish.
type binder struct {
	info    *types.Info
	pkg     *ast.Scope
	imports map[string]string
	own     *types.Package
	ownPath string
}

func newBinder(file *ast.File, info *types.Info, own *types.Package, ownPath string) *binder {
	b := &binder{info: info, own: own, ownPath: ownPath, pkg: file.Scope, imports: make(map[string]string)}
	for _, spec := range file.Imports {
		raw, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			continue
		}
		name := path.Base(raw)
		if spec.Name != nil {
			name = spec.Name.Name
		}
		b.imports[name] = raw
	}
	return b
}

func receiverObject(recv *ast.FieldList) *ast.Object {
	if recv == nil || len(recv.List) == 0 || len(recv.List[0].Names) == 0 {
		return nil
	}
	return recv.List[0].Names[0].Obj
}

// classify returns the callee text, its binding, and a qualified-name hint. An
// empty callee means the expression is not a function call, such as a
// conversion to an unnamed type.
func (b *binder) classify(expr ast.Expr, receiver *ast.Object) (string, domain.CallBinding, string) {
	switch f := unwrapExpr(expr).(type) {
	case *ast.Ident:
		return f.Name, b.identBinding(f), ""
	case *ast.SelectorExpr:
		return b.classifySelector(f, receiver)
	case *ast.CallExpr, *ast.FuncLit, *ast.TypeAssertExpr:
		return "<expr>", domain.BindingFunctionValue, ""
	}
	return "", domain.BindingUnknown, ""
}

func (b *binder) identBinding(id *ast.Ident) domain.CallBinding {
	if id.Obj != nil {
		declared := b.pkg.Lookup(id.Name) == id.Obj
		if declared && (id.Obj.Kind == ast.Fun || id.Obj.Kind == ast.Typ) {
			return domain.BindingDirect
		}
		return domain.BindingFunctionValue
	}
	// Not declared in this file: another file of the package, a dot import, or
	// a predeclared identifier. The resolver knows the rest of the package.
	if types.Universe.Lookup(id.Name) != nil {
		return domain.BindingBuiltin
	}
	return domain.BindingDirect
}

func (b *binder) classifySelector(sel *ast.SelectorExpr, receiver *ast.Object) (string, domain.CallBinding, string) {
	callee, named := dottedName(sel)
	if !named {
		callee = "<expr>." + sel.Sel.Name
	}
	if selection, ok := b.info.Selections[sel]; ok {
		fn, isFunc := selection.Obj().(*types.Func)
		if !isFunc {
			return callee, domain.BindingFunctionValue, ""
		}
		// An unknown embedded type could have a method that comes first.
		if len(selection.Index()) > 1 && embedsUnknown(selection.Recv(), len(selection.Index())) {
			return callee, domain.BindingValue, ""
		}
		qn := typeQN(fn.Signature().Recv().Type(), b.own, b.ownPath)
		if qn != "" {
			qn += "." + fn.Name()
		}
		if types.IsInterface(fn.Signature().Recv().Type()) {
			return callee, domain.BindingInterface, qn
		}
		if qn != "" {
			return callee, domain.BindingTyped, qn
		}
	}
	if !named {
		return callee, domain.BindingValue, ""
	}
	parts := strings.Split(callee, ".")
	root := rootIdent(sel)
	if root.Obj == nil {
		if name, ok := b.info.Uses[root].(*types.PkgName); ok {
			return callee, domain.BindingPackage, name.Imported().Path() + "." + strings.Join(parts[1:], ".")
		}
		if raw, ok := b.imports[root.Name]; ok {
			return callee, domain.BindingPackage, raw + "." + strings.Join(parts[1:], ".")
		}
		return callee, domain.BindingValue, ""
	}
	if receiver != nil && root.Obj == receiver && len(parts) == 2 {
		return callee, domain.BindingSelf, ""
	}
	return callee, domain.BindingValue, ""
}

func rootIdent(expr ast.Expr) *ast.Ident {
	for {
		switch e := unwrapExpr(expr).(type) {
		case *ast.SelectorExpr:
			expr = e.X
		case *ast.Ident:
			return e
		default:
			return &ast.Ident{}
		}
	}
}
