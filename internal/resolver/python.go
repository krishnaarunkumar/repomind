package resolver

import (
	"path"
	"strings"

	"repomind/internal/domain"
)

// maxClassDepth bounds inheritance walks, including malformed cycles.
const maxClassDepth = 32

type pyResolver struct {
	idx         symbolIndex
	modules     map[string]int64
	starImports map[int64][]domain.ImportRecord
	bases       map[string][]classRef
	classes     []domain.Symbol
	descendants map[string][]string
}

// classRef is a resolved base class. An empty name means it is not in the
// repository or could not be identified.
func (r *pyResolver) relations() []relation {
	return declaredBases(r.classes, func(s domain.Symbol) (out []typeRef) {
		for _, b := range r.bases[s.QualifiedName] {
			// A module that is defined twice gives no certain target.
			if list := r.idx.byQN[qnKey("python", b.qn)]; b.qn != "" && len(list) > 0 {
				out = append(out, typeRef{list[0].ID, b.certain && len(list) == 1 && len(r.idx.byQN[qnKey("python", s.QualifiedName)]) == 1})
			}
		}
		return out
	})
}

type classRef struct {
	qn      string
	certain bool
}

func newPythonResolver(input Input, idx symbolIndex, files map[int64]domain.FileMeta) *pyResolver {
	r := &pyResolver{
		idx: idx, modules: make(map[string]int64), starImports: make(map[int64][]domain.ImportRecord),
		bases: make(map[string][]classRef), descendants: make(map[string][]string),
	}
	for _, f := range input.Files {
		if f.Language == "python" {
			if mod := pyModuleName(f.RelPath); r.modules[mod] == 0 {
				r.modules[mod] = f.ID
			}
		}
	}
	for _, imp := range input.Imports {
		if imp.ImportedName == "*" && files[imp.FileID].Language == "python" {
			r.starImports[imp.FileID] = append(r.starImports[imp.FileID], imp)
		}
	}
	children := make(map[string][]string)
	for _, sym := range input.Symbols {
		if sym.Language != "python" || sym.Kind != domain.KindClass {
			continue
		}
		r.classes = append(r.classes, sym)
		for _, ref := range sym.Bases {
			base := classRef{}
			if t, ok := r.follow(files[sym.FileID], ref); ok && t.symbol.Kind == domain.KindClass {
				base = classRef{qn: t.symbol.QualifiedName, certain: t.certain}
				children[base.qn] = append(children[base.qn], sym.QualifiedName)
			}
			r.bases[sym.QualifiedName] = append(r.bases[sym.QualifiedName], base)
		}
	}
	for qn := range children {
		r.descendants[qn] = collectDescendants(children, qn)
	}
	return r
}

func collectDescendants(children map[string][]string, root string) []string {
	var out []string
	seen := map[string]bool{root: true}
	queue := []string{root}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, child := range children[cur] {
			if !seen[child] {
				seen[child] = true
				out = append(out, child)
				queue = append(queue, child)
			}
		}
	}
	return out
}

func (r *pyResolver) importTarget(file domain.FileMeta, imp domain.ImportRecord) (string, int64) {
	name := normalizePyImport(imp.RawPath, file.RelPath)
	if name == "" {
		name = imp.RawPath
	}
	imported := imp.ImportedName
	if imported == "*" {
		imported = ""
	}
	// Whether a name is in the standard library is only known per call, so an
	// absolute import is matched here by position in the tree alone.
	loc, ok := r.locate(file, "import", imp.RawPath, splitPath(imported))
	if !ok || !loc.certain {
		return name, 0
	}
	return loc.module, r.modules[loc.module]
}

func (r *pyResolver) call(file domain.FileMeta, _ domain.Symbol, call domain.CallSite) verdict {
	name := lastSegment(call.Callee)
	switch call.Binding {
	case domain.BindingDirect:
		return r.direct(file, call.Hint)
	case domain.BindingSelf:
		return r.selfCall(call.Hint, name)
	case domain.BindingSuper:
		return r.superCall(call.Hint, name)
	case domain.BindingInstance:
		return r.instanceCall(file, call.Hint, name)
	case domain.BindingAmbiguous:
		if name == call.Callee {
			if sym, ok := r.idx.uniqueByName("python", name, domain.KindFunction, domain.KindClass); ok {
				return probable(sym, "multiple_bindings")
			}
			return unresolved("multiple_bindings")
		}
		return r.idx.guess("python", name, "multiple_bindings")
	case domain.BindingValue:
		return r.idx.guess("python", name, "unknown_receiver_type")
	case domain.BindingFunctionValue:
		return unresolved("function_value")
	case domain.BindingUnbound:
		return r.unbound(file, call.Callee)
	}
	return unresolved("unknown_binding")
}

func (r *pyResolver) direct(file domain.FileMeta, ref string) verdict {
	if kind, raw, name, rest, ok := splitImportRef(ref); ok {
		if _, local := r.locate(file, kind, raw, append(splitPath(name), splitPath(rest)...)); !local {
			return external()
		}
	}
	t, ok := r.follow(file, ref)
	if !ok {
		return unresolved("target_not_found")
	}
	reason := "same_module_call"
	if !strings.HasPrefix(ref, "local|") {
		reason = "imported_call"
	}
	v := r.verdictFor(t, reason)
	if t.symbol.Kind == domain.KindClass {
		if init, ok := r.method(t.symbol.QualifiedName, "__init__", 0); ok {
			init.certain = init.certain && t.certain
			v.targets = append(v.targets, r.verdictFor(init, "constructor_call").targets...)
		}
	}
	return v
}

func (r *pyResolver) verdictFor(t located, reason string) verdict {
	if t.certain {
		return confirmed(t.symbol, reason)
	}
	return probable(t.symbol, reason)
}

// selfCall resolves a method on the enclosing class. The runtime class may be
// any subclass, so the edge is confirmed only when none of them changes the
// answer.
func (r *pyResolver) selfCall(class, name string) verdict {
	found, ok := r.method(class, name, 0)
	if !ok {
		if sym, unique := r.idx.uniqueByName("python", name, domain.KindMethod); unique {
			for _, d := range r.descendants[class] {
				if sym.ParentQualifiedName == d {
					return probable(sym, "defined_in_subclass")
				}
			}
		}
		return unresolved("not_found_in_class_hierarchy")
	}
	overrides := []target{}
	seen := map[int64]bool{found.symbol.ID: true}
	replaced := r.assigns(class, name, 0)
	for _, d := range r.descendants[class] {
		replaced = replaced || r.assigns(d, name, 0)
		if other, ok := r.method(d, name, 0); ok && !seen[other.symbol.ID] {
			seen[other.symbol.ID] = true
			overrides = append(overrides, target{other.symbol, domain.ConfidenceProbable, "overriding_method"})
		}
	}
	switch {
	case len(overrides) > 0:
		return verdict{targets: append([]target{{found.symbol, domain.ConfidenceProbable, "overridden_method"}}, overrides...)}
	case replaced:
		return probable(found.symbol, "attribute_may_replace_method")
	}
	reason := "same_class_call"
	if found.symbol.ParentQualifiedName != class {
		reason = "inherited_method_call"
	}
	return r.verdictFor(found, reason)
}

// superCall resolves super().name(). A subclass with several bases can place
// another class between this one and its base, so that case stays probable.
func (r *pyResolver) superCall(class, name string) verdict {
	found, ok := r.inherited(class, name, 0)
	if !ok {
		return unresolved("not_found_in_class_hierarchy")
	}
	for _, d := range r.descendants[class] {
		if len(r.bases[d]) > 1 {
			found.certain = false
		}
	}
	return r.verdictFor(found, "super_call")
}

func (r *pyResolver) instanceCall(file domain.FileMeta, ref, name string) verdict {
	class, ok := r.follow(file, ref)
	if !ok || class.symbol.Kind != domain.KindClass {
		return r.idx.guess("python", name, "unknown_receiver_type")
	}
	qn := class.symbol.QualifiedName
	found, ok := r.method(qn, name, 0)
	if !ok {
		return unresolved("not_found_in_class_hierarchy")
	}
	_, customNew := r.method(qn, "__new__", 0)
	found.certain = found.certain && class.certain && !customNew && !r.assigns(qn, name, 0)
	return r.verdictFor(found, "constructed_instance_call")
}

func (r *pyResolver) unbound(file domain.FileMeta, callee string) verdict {
	root := strings.SplitN(callee, ".", 2)[0]
	if stars := r.starImports[file.ID]; len(stars) > 0 && root == callee {
		for _, imp := range stars {
			if t, ok := r.follow(file, "import|"+imp.RawPath+"|"+callee+"|"); ok {
				t.certain = t.certain && len(stars) == 1
				return r.verdictFor(t, "star_import_call")
			}
		}
	}
	if isPythonBuiltin(root) {
		return builtin("builtin")
	}
	return unresolved("name_not_bound")
}

// located is a symbol together with whether its identity is certain.
type located struct {
	symbol  domain.Symbol
	certain bool
}

// known wraps a declaration. If its name is also bound to something else, the
// declaration may not be what callers or subclasses see at runtime.
func known(sym domain.Symbol) located { return located{sym, !sym.Rebound} }

// follow resolves an analyzer reference, either "local|qualified name|rest" or
// "import|module|name|rest", where rest is a dotted attribute path.
func (r *pyResolver) follow(file domain.FileMeta, ref string) (located, bool) {
	if kind, raw, name, rest, ok := splitImportRef(ref); ok {
		loc, ok := r.locate(file, kind, raw, append(splitPath(name), splitPath(rest)...))
		if !ok || len(loc.rest) == 0 {
			return located{}, false
		}
		t, ok := r.member(loc.module, loc.rest)
		t.certain = t.certain && loc.certain
		return t, ok
	}
	parts := strings.Split(ref, "|")
	if len(parts) != 3 || parts[0] != "local" {
		return located{}, false
	}
	return r.member(parts[1], splitPath(parts[2]))
}

func (r *pyResolver) member(prefix string, rest []string) (located, bool) {
	full := strings.Join(append([]string{prefix}, rest...), ".")
	if sym, ok := r.idx.one("python", full); ok {
		return known(sym), true
	}
	if len(rest) == 0 {
		return located{}, false
	}
	owner := strings.Join(append([]string{prefix}, rest[:len(rest)-1]...), ".")
	if class, ok := r.idx.one("python", owner, domain.KindClass); ok {
		t, ok := r.method(class.QualifiedName, rest[len(rest)-1], 0)
		t.certain = t.certain && !class.Rebound
		return t, ok
	}
	return located{}, false
}

// method finds name on a class or its bases.
func (r *pyResolver) method(class, name string, depth int) (located, bool) {
	if len(r.idx.byQN[qnKey("python", class)]) != 1 {
		return located{}, false
	}
	qn := class + "." + name
	if sym, ok := r.idx.one("python", qn, domain.KindMethod); ok {
		return known(sym), true
	}
	if len(r.idx.byQN[qnKey("python", qn)]) > 0 {
		return located{}, false // Declared more than once, or not a method.
	}
	return r.inherited(class, name, depth)
}

func (r *pyResolver) inherited(class, name string, depth int) (located, bool) {
	if depth > maxClassDepth {
		return located{}, false
	}
	var first located
	found, certain := false, true
	for _, base := range r.bases[class] {
		if base.qn == "" {
			certain = false // An unseen base may define the method.
			continue
		}
		t, ok := r.method(base.qn, name, depth+1)
		if !ok {
			continue
		}
		if found && t.symbol.ID != first.symbol.ID {
			certain = false
			continue
		}
		if !found {
			first, found = t, true
			certain = certain && t.certain && base.certain
		}
	}
	first.certain = certain
	return first, found
}

// assigns reports whether a class or its bases replace an attribute at runtime.
func (r *pyResolver) assigns(class, name string, depth int) bool {
	if depth > maxClassDepth {
		return true
	}
	if sym, ok := r.idx.one("python", class, domain.KindClass); ok {
		for _, attr := range sym.AssignedAttributes {
			if attr == name {
				return true
			}
		}
	}
	for _, base := range r.bases[class] {
		if base.qn != "" && r.assigns(base.qn, name, depth+1) {
			return true
		}
	}
	return false
}

type moduleLocation struct {
	module  string
	rest    []string
	certain bool
}

// locate finds the repository module an import refers to. An absolute import
// depends on sys.path, which static analysis cannot see, so only conventional
// roots are certain: the repository, a src directory, and the directory of a
// script that is not inside a package.
func (r *pyResolver) locate(file domain.FileMeta, kind, raw string, names []string) (moduleLocation, bool) {
	relative := strings.HasPrefix(raw, ".")
	base := normalizePyImport(raw, file.RelPath)
	if relative && base == "" && strings.Trim(raw, ".") != "" {
		return moduleLocation{}, false
	}
	segs := append(splitPath(base), names...)
	least := max(1, len(splitPath(base)))
	stdlib := kind == "stdlib"
	for k := len(segs); k >= least; k-- {
		if mod := strings.Join(segs[:k], "."); r.modules[mod] != 0 {
			return moduleLocation{mod, segs[k:], relative || !stdlib}, true
		}
	}
	if relative || stdlib {
		return moduleLocation{}, false
	}
	for k := len(segs); k >= least; k-- {
		suffix := "." + strings.Join(segs[:k], ".")
		match, count := "", 0
		for mod := range r.modules {
			if strings.HasSuffix(mod, suffix) {
				match = mod
				count++
			}
		}
		if count > 1 {
			return moduleLocation{}, false
		}
		if count == 1 {
			root := strings.TrimSuffix(match, suffix)
			return moduleLocation{match, segs[k:], r.isImportRoot(file, root)}, true
		}
	}
	return moduleLocation{}, false
}

func (r *pyResolver) isImportRoot(file domain.FileMeta, root string) bool {
	if r.modules[root] != 0 {
		return false // Inside a package, so not on sys.path by convention.
	}
	dir := strings.ReplaceAll(path.Dir(file.RelPath), "/", ".")
	return root == "src" || root == dir
}

func splitImportRef(ref string) (kind, raw, name, rest string, ok bool) {
	parts := strings.Split(ref, "|")
	if len(parts) != 4 {
		return "", "", "", "", false
	}
	return parts[0], parts[1], parts[2], parts[3], true
}

func splitPath(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(s, ".")
}

func pyModuleName(relPath string) string {
	p := strings.TrimSuffix(strings.ReplaceAll(relPath, "\\", "/"), ".py")
	parts := strings.Split(p, "/")
	if len(parts) > 0 && parts[len(parts)-1] == "__init__" {
		parts = parts[:len(parts)-1]
	}
	clean := parts[:0]
	for _, part := range parts {
		if part != "" {
			clean = append(clean, part)
		}
	}
	if len(clean) == 0 {
		return "__init__"
	}
	return strings.Join(clean, ".")
}

func normalizePyImport(raw, importerRel string) string {
	if !strings.HasPrefix(raw, ".") {
		return raw
	}
	level := 0
	for level < len(raw) && raw[level] == '.' {
		level++
	}
	rest := raw[level:]
	mod := pyModuleName(importerRel)
	parts := strings.Split(mod, ".")
	if path.Base(importerRel) != "__init__.py" {
		if len(parts) > 0 {
			parts = parts[:len(parts)-1]
		}
	}
	up := level - 1
	if up > len(parts) {
		return ""
	}
	if up > 0 {
		parts = parts[:len(parts)-up]
	}
	if rest != "" {
		parts = append(parts, strings.Split(rest, ".")...)
	}
	// Drop an accidental "__init__" root marker.
	if len(parts) == 1 && parts[0] == "__init__" {
		return ""
	}
	return strings.Join(parts, ".")
}

var pythonBuiltins = map[string]bool{
	"abs": true, "all": true, "any": true, "ascii": true, "bin": true, "bool": true, "breakpoint": true,
	"bytearray": true, "bytes": true, "callable": true, "chr": true, "classmethod": true, "compile": true,
	"complex": true, "delattr": true, "dict": true, "dir": true, "divmod": true, "enumerate": true,
	"eval": true, "exec": true, "filter": true, "float": true, "format": true, "frozenset": true,
	"getattr": true, "globals": true, "hasattr": true, "hash": true, "help": true, "hex": true, "id": true,
	"input": true, "int": true, "isinstance": true, "issubclass": true, "iter": true, "len": true,
	"list": true, "locals": true, "map": true, "max": true, "memoryview": true, "min": true, "next": true,
	"object": true, "oct": true, "open": true, "ord": true, "pow": true, "print": true, "property": true,
	"range": true, "repr": true, "reversed": true, "round": true, "set": true, "setattr": true,
	"slice": true, "sorted": true, "staticmethod": true, "str": true, "sum": true, "super": true,
	"tuple": true, "type": true, "vars": true, "zip": true, "__import__": true, "__name__": true,
	"Exception": true, "ValueError": true, "TypeError": true, "KeyError": true, "RuntimeError": true,
	"OSError": true, "IndexError": true, "StopIteration": true, "NotImplementedError": true,
}

func isPythonBuiltin(name string) bool { return pythonBuiltins[name] }
