package resolver

import (
	"path"
	"strings"

	"repomind/internal/domain"
)

type goResolver struct {
	implementers map[string][]goImplementer // By interface.
	related      []relation
	modulePath   string
	idx          symbolIndex
	packages     map[string]int64
	dotImports   map[int64][]string
}

func newGoResolver(input Input, idx symbolIndex, files map[int64]domain.FileMeta) *goResolver {
	r := &goResolver{
		modulePath: input.ModulePath, idx: idx,
		packages: make(map[string]int64), dotImports: make(map[int64][]string),
	}
	for _, f := range input.Files {
		if f.Language != "go" {
			continue
		}
		pkg := goPackagePath(input.ModulePath, f.RelPath)
		if _, exists := r.packages[pkg]; !exists {
			r.packages[pkg] = f.ID
		}
	}
	for _, imp := range input.Imports {
		if imp.Alias == "." && files[imp.FileID].Language == "go" {
			r.dotImports[imp.FileID] = append(r.dotImports[imp.FileID], imp.RawPath)
		}
	}
	r.matchInterfaces(input)
	return r
}

func (r *goResolver) importTarget(_ domain.FileMeta, imp domain.ImportRecord) (string, int64) {
	return imp.RawPath, r.packages[imp.RawPath]
}

func (r *goResolver) call(file domain.FileMeta, enclosing domain.Symbol, call domain.CallSite) verdict {
	name := lastSegment(call.Callee)
	switch call.Binding {
	case domain.BindingDirect, domain.BindingBuiltin:
		return r.unqualified(file, call.Callee, call.Binding)
	case domain.BindingSelf:
		if enclosing.ParentQualifiedName != "" {
			if sym, ok := r.idx.one("go", enclosing.ParentQualifiedName+"."+name, domain.KindMethod); ok {
				return confirmed(sym, "same_type_call")
			}
		}
		// Promoted from an embedded type, or a function-valued field.
		return r.idx.guess("go", name, "not_declared_on_receiver")
	case domain.BindingPackage:
		if !r.isLocal(call.Hint) {
			return external()
		}
		return r.declared(call.Hint, "imported_call")
	case domain.BindingTyped:
		if !r.isLocal(call.Hint) {
			return external()
		}
		return r.declared(call.Hint, "type_checked_call")
	case domain.BindingInterface:
		return r.interfaceCall(call.Hint, name)
	case domain.BindingValue:
		return r.idx.guess("go", name, "unknown_receiver_type")
	case domain.BindingFunctionValue:
		return unresolved("function_value")
	}
	return unresolved("unknown_binding")
}

func (r *goResolver) unqualified(file domain.FileMeta, name string, binding domain.CallBinding) verdict {
	pkg := goPackagePath(r.modulePath, file.RelPath)
	if len(r.idx.byQN[qnKey("go", pkg+"."+name)]) > 0 {
		return r.declared(pkg+"."+name, "same_package_call")
	}
	for _, dot := range r.dotImports[file.ID] {
		if sym, ok := r.idx.one("go", dot+"."+name); ok {
			return r.function(sym, "dot_import_call")
		}
	}
	if binding == domain.BindingBuiltin {
		return builtin("predeclared")
	}
	return unresolved("target_not_found")
}

// declared links to a declaration by its qualified name. Files for different
// builds can declare a name again; then each of them is only probable.
func (r *goResolver) declared(qn, reason string) verdict {
	list := r.idx.byQN[qnKey("go", qn)]
	if len(list) == 1 {
		return r.function(list[0], reason)
	}
	v := unresolved("target_not_found")
	if len(list) > maxDeclarations {
		return unresolved("multiple_declarations")
	}
	for _, sym := range list {
		if !sym.Kind.IsType() {
			v.targets = append(v.targets, target{sym, domain.ConfidenceProbable, "declared_for_several_builds"})
		}
	}
	if len(list) > 0 && len(v.targets) == 0 {
		return builtin("type_conversion")
	}
	return v
}

// maxDeclarations is more than the systems that one function is written for.
const maxDeclarations = 12

// function confirms a callable symbol. A type in call position is a
// conversion, which is not a call.
func (r *goResolver) function(sym domain.Symbol, reason string) verdict {
	if sym.Kind.IsType() {
		return builtin("type_conversion")
	}
	return confirmed(sym, reason)
}

// isLocal reports whether a qualified name belongs to an indexed package.
func (r *goResolver) isLocal(qn string) bool {
	for i := strings.LastIndex(qn, "/") + 1; i < len(qn); i++ {
		if qn[i] == '.' {
			if _, ok := r.packages[qn[:i]]; ok {
				return true
			}
		}
	}
	return false
}

func goPackagePath(modulePath, relPath string) string {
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
	return strings.TrimSuffix(path.Base(relPath), ".go")
}
