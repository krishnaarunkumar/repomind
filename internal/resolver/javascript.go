package resolver

import (
	"path"
	"regexp"
	"slices"
	"strings"

	"repomind/internal/domain"
)

// maxExportDepth bounds chains of files that pass exports on.
const maxExportDepth = 16

// jsResolver works with files and paths inside them, not with qualified names,
// because a.js and a.ts may declare the same name.
type jsResolver struct {
	files    map[string]int64 // By path from the root.
	paths    map[int64]string
	symbols  map[int64]map[string]domain.Symbol
	exports  map[int64]map[string][]string
	values   map[int64]map[string]domain.Value
	projects []domain.JSProject
	methods  map[string][]domain.Symbol
	all      []domain.Symbol
	bases    map[int64][]jsClass // By class.
	children map[int64][]int64
	classes  map[int64]domain.Symbol
}

type jsClass struct {
	id      int64 // Zero when it is not in the repository.
	certain bool
}

func isJS(language string) bool { return language == "javascript" || language == "typescript" }

func jsModule(relPath string) string {
	base := strings.TrimSuffix(relPath, path.Ext(relPath))
	return strings.TrimSuffix(base, ".d")
}

func newJSResolver(input Input) *jsResolver {
	r := &jsResolver{
		files: make(map[string]int64), paths: make(map[int64]string), symbols: make(map[int64]map[string]domain.Symbol),
		exports: make(map[int64]map[string][]string), values: make(map[int64]map[string]domain.Value), projects: input.JSProjects,
		methods: make(map[string][]domain.Symbol), bases: make(map[int64][]jsClass), children: make(map[int64][]int64),
		classes: make(map[int64]domain.Symbol),
	}
	for _, f := range input.Files {
		if !isJS(f.Language) {
			continue
		}
		r.files[f.RelPath], r.paths[f.ID] = f.ID, f.RelPath
		r.symbols[f.ID] = make(map[string]domain.Symbol)
		r.exports[f.ID] = make(map[string][]string)
		for _, e := range input.Exports[f.ID] {
			if e.Name == "*" || !slices.Contains(r.exports[f.ID][e.Name], e.Ref) {
				r.exports[f.ID][e.Name] = append(r.exports[f.ID][e.Name], e.Ref)
			}
		}
		r.values[f.ID] = make(map[string]domain.Value)
		for _, v := range input.Values[f.ID] {
			r.values[f.ID][v.Name] = v
		}
	}
	for _, sym := range input.Symbols {
		if !isJS(sym.Language) {
			continue
		}
		r.symbols[sym.FileID][strings.TrimPrefix(sym.QualifiedName, jsModule(sym.File)+".")] = sym
		r.all = append(r.all, sym)
		switch sym.Kind {
		case domain.KindMethod:
			r.methods[sym.Name] = append(r.methods[sym.Name], sym)
		case domain.KindClass:
			r.classes[sym.ID] = sym
		}
	}
	for id, sym := range r.classes {
		for _, ref := range sym.Bases {
			base := jsClass{}
			if t := r.follow(sym.FileID, ref, 0); t.symbol.Kind == domain.KindClass {
				base = jsClass{t.symbol.ID, t.certain}
				r.children[t.symbol.ID] = append(r.children[t.symbol.ID], id)
			}
			r.bases[id] = append(r.bases[id], base)
		}
	}
	for _, list := range r.children {
		slices.Sort(list) // The order of a map must not decide the result.
	}
	return r
}

func (r *jsResolver) relations() []relation {
	return declaredBases(r.all, func(s domain.Symbol) (out []typeRef) {
		for _, b := range r.bases[s.ID] {
			out = append(out, typeRef{b.id, b.certain})
		}
		for _, ref := range s.Implements {
			if t := r.follow(s.FileID, ref, 0); t.symbol.Kind == domain.KindInterface || t.symbol.Kind == domain.KindClass {
				out = append(out, typeRef{t.symbol.ID, t.certain})
			}
		}
		return out
	})
}

func (r *jsResolver) importTarget(file domain.FileMeta, imp domain.ImportRecord) (string, int64) {
	m := r.module(file.RelPath, imp.RawPath)
	if m.file == 0 || !m.certain {
		return imp.RawPath, 0
	}
	return r.paths[m.file], m.file
}

// jsModuleRef is where an import leads. Without a file, external tells another
// package from a file that is missing.
type jsModuleRef struct {
	file     int64
	external bool
	certain  bool
}

// module follows the rules of TypeScript and bundlers.
func (r *jsResolver) module(from, spec string) jsModuleRef {
	spec, _, _ = strings.Cut(spec, "?")
	if strings.HasPrefix(spec, ".") {
		id := r.find(path.Join(path.Dir(from), spec))
		return jsModuleRef{file: id, certain: true, external: id == 0 && isAsset(spec)}
	}
	if project := r.project(from, func(p domain.JSProject) bool { return p.HasBase || len(p.Paths) > 0 }); project != nil {
		if rest, targets, ok := matchAlias(project.Paths, spec); ok {
			for _, target := range targets {
				if id := r.find(strings.Replace(target, "*", rest, 1)); id != 0 {
					return jsModuleRef{file: id, certain: true}
				}
			}
			// An alias such as "*" also covers packages.
			return jsModuleRef{external: isAsset(spec) || !strings.ContainsAny(spec[:1], "@~#$") && len(r.packageDirs(spec)) == 0}
		}
		if project.HasBase {
			if id := r.find(path.Join(project.BaseURL, spec)); id != 0 {
				return jsModuleRef{file: id, certain: true}
			}
		}
	}
	// Another package of the same repository. Its entry point is usually a file
	// that a build creates, so the source file is only likely.
	for _, dir := range r.packageDirs(spec) {
		for _, p := range r.projects {
			if p.Dir != dir {
				continue
			}
			rest := strings.TrimPrefix(strings.TrimPrefix(spec, p.Package), "/")
			for _, candidate := range []string{path.Join(dir, "src", rest), path.Join(dir, rest), path.Join(dir, "src", rest, "index"), path.Join(dir, "lib", rest)} {
				if id := r.find(candidate); id != 0 {
					return jsModuleRef{file: id}
				}
			}
		}
		return jsModuleRef{}
	}
	return jsModuleRef{external: true}
}

func (r *jsResolver) packageDirs(spec string) []string {
	var out []string
	for _, p := range r.projects {
		if p.Package != "" && (spec == p.Package || strings.HasPrefix(spec, p.Package+"/")) {
			out = append(out, p.Dir)
		}
	}
	return out
}

// project returns the nearest project above a file that fits.
func (r *jsResolver) project(file string, fits func(domain.JSProject) bool) *domain.JSProject {
	var best *domain.JSProject
	for i, p := range r.projects {
		if (p.Dir == "" || strings.HasPrefix(file, p.Dir+"/")) && fits(p) && (best == nil || len(p.Dir) > len(best.Dir)) {
			best = &r.projects[i]
		}
	}
	return best
}

func matchAlias(paths map[string][]string, spec string) (string, []string, bool) {
	best, rest, found := "", "", false
	for pattern := range paths {
		prefix, suffix, star := strings.Cut(pattern, "*")
		if !star {
			if pattern == spec {
				return "", paths[pattern], true
			}
			continue
		}
		if len(spec) >= len(prefix)+len(suffix) && strings.HasPrefix(spec, prefix) && strings.HasSuffix(spec, suffix) && (!found || len(prefix) > len(best)) {
			best, rest, found = prefix, spec[len(prefix):len(spec)-len(suffix)], true
		}
	}
	if !found {
		return "", nil, false
	}
	for pattern, targets := range paths {
		if prefix, _, star := strings.Cut(pattern, "*"); star && prefix == best {
			return rest, targets, true
		}
	}
	return "", nil, false
}

var assetName = regexp.MustCompile(`\.(css|scss|sass|less|json|svg|png|jpe?g|gif|webp|wasm|html|txt|md|vue|svelte|graphql|node)$`)

func isAsset(spec string) bool { return assetName.MatchString(spec) }

var jsExtensions = []string{".ts", ".tsx", ".mts", ".cts", ".js", ".jsx", ".mjs", ".cjs", ".d.ts"}

func (r *jsResolver) find(name string) int64 {
	if strings.HasPrefix(name, "..") {
		return 0
	}
	if id := r.files[name]; id != 0 {
		return id
	}
	// TypeScript imports name the file that will be generated.
	switch ext := path.Ext(name); ext {
	case ".js", ".jsx", ".mjs", ".cjs":
		stem := strings.TrimSuffix(name, ext)
		for _, other := range map[string][]string{".js": {".ts", ".tsx"}, ".jsx": {".tsx"}, ".mjs": {".mts"}, ".cjs": {".cts"}}[ext] {
			if id := r.files[stem+other]; id != 0 {
				return id
			}
		}
	}
	for _, base := range []string{name, path.Join(name, "index")} {
		for _, ext := range jsExtensions {
			if id := r.files[base+ext]; id != 0 {
				return id
			}
		}
	}
	return 0
}

// jsTarget is what a reference leads to: a symbol, an object of a class, or
// something outside the repository.
type jsTarget struct {
	symbol   domain.Symbol
	object   bool // The symbol is the class of the object.
	exact    bool
	external bool
	certain  bool
}

func (t jsTarget) found() bool { return t.symbol.ID != 0 }

func (t jsTarget) weakened(certain bool) jsTarget {
	t.certain = t.certain && certain
	return t
}

// follow resolves "local|declaration|members" or "import|module|name|members".
func (r *jsResolver) follow(file int64, ref string, depth int) jsTarget {
	parts := strings.Split(ref, "|")
	switch {
	case depth > maxExportDepth:
	case len(parts) == 3 && parts[0] == "local":
		return r.member(file, parts[1], splitPath(parts[2]), depth)
	case len(parts) == 4 && parts[0] == "import":
		m := r.module(r.paths[file], parts[1])
		if m.file == 0 {
			return jsTarget{external: m.external}
		}
		return r.exported(m.file, parts[2], splitPath(parts[3]), depth+1).weakened(m.certain)
	}
	return jsTarget{}
}

// member finds a declaration, then walks along members of it.
func (r *jsResolver) member(file int64, name string, members []string, depth int) jsTarget {
	for i := len(members); i >= 0; i-- {
		at := strings.Join(append([]string{name}, members[:i]...), ".")
		rest := members[i:]
		if sym, ok := r.symbols[file][at]; ok {
			t := jsTarget{symbol: sym, certain: !sym.Rebound}
			switch {
			case len(rest) == 0:
				return t
			case sym.Kind == domain.KindClass && len(rest) == 1:
				found := r.method(sym.ID, rest[0], 0)
				return found.weakened(t.certain)
			}
			return jsTarget{}
		}
		if v, ok := r.values[file][at]; ok && len(rest) <= 1 {
			class := r.follow(file, v.Type, depth+1)
			if class.symbol.Kind != domain.KindClass {
				return jsTarget{external: class.external}
			}
			class.object, class.exact = true, v.Exact
			if len(rest) == 0 {
				return class
			}
			found := r.method(class.symbol.ID, rest[0], 0).weakened(class.certain)
			if found.found() && !v.Exact {
				found.object = true
			}
			return found
		}
	}
	return jsTarget{}
}

// exported finds what a file offers under a name. "*" is the whole module, and
// "=" is module.exports.
func (r *jsResolver) exported(file int64, name string, members []string, depth int) jsTarget {
	if depth > maxExportDepth {
		return jsTarget{}
	}
	all := r.exports[file]
	switch name {
	case "*", "=":
		if len(members) > 0 {
			if t := r.exported(file, members[0], members[1:], depth+1); t.found() || t.external {
				return t
			}
		}
		if refs := all["="]; len(refs) == 1 {
			return r.follow(file, withMembers(refs[0], members), depth+1)
		}
		return jsTarget{}
	}
	if refs := all[name]; len(refs) > 0 {
		t := r.follow(file, withMembers(refs[0], members), depth+1)
		return t.weakened(len(refs) == 1)
	}
	if refs := all["="]; len(refs) == 1 {
		if name != "default" {
			members = append([]string{name}, members...)
		}
		return r.follow(file, withMembers(refs[0], members), depth+1)
	}
	if name == "default" {
		if len(members) > 0 { // A bundler offers a CommonJS module as its default.
			if t := r.exported(file, members[0], members[1:], depth+1); t.found() {
				return t.weakened(false)
			}
		}
		return jsTarget{}
	}
	var found jsTarget
	for _, ref := range all["*"] {
		module := strings.Split(ref, "|")
		m := r.module(r.paths[file], module[1])
		if m.file == 0 {
			found.external = found.external || m.external && !found.found()
			continue
		}
		t := r.exported(m.file, name, members, depth+1).weakened(m.certain)
		switch {
		case !t.found():
		case found.found() && found.symbol.ID != t.symbol.ID:
			return found.weakened(false)
		default:
			found = t
		}
	}
	return found
}

func withMembers(ref string, members []string) string {
	if len(members) == 0 {
		return ref
	}
	if !strings.HasSuffix(ref, "|") {
		ref += "."
	}
	return ref + strings.Join(members, ".")
}

// method finds a member of a class or of its bases.
func (r *jsResolver) method(class int64, name string, depth int) jsTarget {
	sym, ok := r.classes[class]
	if !ok || depth > maxClassDepth {
		return jsTarget{}
	}
	own := strings.TrimPrefix(sym.QualifiedName, jsModule(sym.File)+".")
	if m, ok := r.symbols[sym.FileID][own+"."+name]; ok && m.Kind == domain.KindMethod {
		return jsTarget{symbol: m, certain: !m.Rebound}
	}
	return r.inherited(class, name, depth)
}

func (r *jsResolver) inherited(class int64, name string, depth int) jsTarget {
	for _, base := range r.bases[class] {
		if base.id == 0 {
			return jsTarget{external: true}
		}
		return r.method(base.id, name, depth+1).weakened(base.certain)
	}
	return jsTarget{}
}

// overrides lists the methods that subclasses put in the place of found, and
// reports whether code replaces it on an object.
func (r *jsResolver) overrides(class int64, name string, found domain.Symbol) ([]target, bool) {
	var out []target
	replaced := false
	seen, done := map[int64]bool{found.ID: true}, map[int64]bool{class: true}
	queue := append([]int64(nil), r.children[class]...)
	assigns := func(id int64) bool { return slices.Contains(r.classes[id].AssignedAttributes, name) }
	replaced = assigns(class)
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		if done[id] {
			continue
		}
		done[id] = true
		replaced = replaced || assigns(id)
		if m := r.method(id, name, 0); m.found() && !seen[m.symbol.ID] {
			seen[m.symbol.ID] = true
			out = append(out, target{m.symbol, domain.ConfidenceProbable, "overriding_method"})
		}
		queue = append(queue, r.children[id]...)
	}
	return out, replaced
}

func (r *jsResolver) verdictFor(t jsTarget, reason string) verdict {
	if t.certain {
		return confirmed(t.symbol, reason)
	}
	return probable(t.symbol, reason)
}

// dispatched resolves a method on an object whose class is class or one of its
// subclasses.
func (r *jsResolver) dispatched(class int64, name, reason string) verdict {
	found := r.method(class, name, 0)
	if !found.found() {
		if found.external {
			return external()
		}
		return unresolved("not_found_in_class_hierarchy")
	}
	overrides, replaced := r.overrides(class, name, found.symbol)
	switch {
	case len(overrides) > 0:
		return verdict{targets: append([]target{{found.symbol, domain.ConfidenceProbable, "overridden_method"}}, overrides...)}
	case replaced:
		return probable(found.symbol, "attribute_may_replace_method")
	}
	return r.verdictFor(found, reason)
}

func (r *jsResolver) guess(name, reason string) verdict {
	if list := r.methods[name]; len(list) == 1 {
		return probable(list[0], "unique_method_name")
	}
	return unresolved(reason)
}

func (r *jsResolver) call(file domain.FileMeta, _ domain.Symbol, call domain.CallSite) verdict {
	name := lastSegment(call.Callee)
	switch call.Binding {
	case domain.BindingDirect:
		return r.direct(file, call)
	case domain.BindingSelf, domain.BindingTyped, domain.BindingInstance, domain.BindingSuper:
		class := r.follow(file.ID, call.Hint, 0)
		if class.external {
			return external()
		}
		if class.symbol.Kind != domain.KindClass || class.object {
			if class.symbol.Kind == domain.KindInterface || class.symbol.Kind == domain.KindType {
				return r.guess(name, "interface_dispatch")
			}
			return r.guess(name, "unknown_receiver_type")
		}
		id := class.symbol.ID
		switch call.Binding {
		case domain.BindingSelf:
			return r.dispatched(id, name, "same_class_call")
		case domain.BindingTyped:
			return r.dispatched(id, name, "declared_type_call")
		}
		found, reason := jsTarget{}, "constructed_instance_call"
		if call.Binding == domain.BindingSuper {
			reason = "super_call"
			if name == "super" {
				name = "constructor"
			}
			found = r.inherited(id, name, 0)
		} else {
			found = r.method(id, name, 0)
		}
		if found.external {
			return external()
		}
		if !found.found() {
			if name == "constructor" {
				return builtin("default_constructor")
			}
			return unresolved("not_found_in_class_hierarchy")
		}
		replaced := call.Binding == domain.BindingInstance && slices.Contains(class.symbol.AssignedAttributes, name)
		return r.verdictFor(found.weakened(class.certain && !replaced), reason)
	case domain.BindingInterface:
		return r.guess(name, "interface_dispatch")
	case domain.BindingValue:
		return r.guess(name, "unknown_receiver_type")
	case domain.BindingAmbiguous:
		return unresolved("multiple_bindings")
	case domain.BindingFunctionValue:
		return unresolved("function_value")
	case domain.BindingBuiltin:
		return builtin("builtin")
	case domain.BindingUnbound:
		return unresolved("name_not_bound")
	}
	return unresolved("unknown_binding")
}

func (r *jsResolver) direct(file domain.FileMeta, call domain.CallSite) verdict {
	t := r.follow(file.ID, call.Hint, 0)
	switch {
	case t.external:
		return external()
	case !t.found():
		if name := lastSegment(call.Callee); name != call.Callee {
			return r.guess(name, "target_not_found")
		}
		return unresolved("target_not_found")
	case t.symbol.Kind == domain.KindClass && t.object:
		return unresolved("function_value")
	case t.symbol.Kind != domain.KindClass && t.symbol.Kind.IsType():
		return unresolved("target_not_found")
	}
	if t.object { // A method on an object that may be of a subclass.
		for id, class := range r.classes {
			if class.FileID == t.symbol.FileID && class.QualifiedName == t.symbol.ParentQualifiedName {
				return r.dispatched(id, t.symbol.Name, "declared_type_call")
			}
		}
	}
	reason := "same_file_call"
	if t.symbol.FileID != file.ID {
		reason = "imported_call"
	}
	v := r.verdictFor(t, reason)
	if t.symbol.Kind == domain.KindClass {
		if made := r.method(t.symbol.ID, "constructor", 0); made.found() {
			v.targets = append(v.targets, r.verdictFor(made.weakened(t.certain), "constructor_call").targets...)
		}
	}
	return v
}
