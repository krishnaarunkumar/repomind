package resolver

import (
	"path"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"repomind/internal/domain"
)

// javaResolver finds the class of a receiver by the names it may have, then
// picks the method as the compiler would, by number and types of arguments.
type javaResolver struct {
	files    map[int64]domain.FileMeta
	types    map[string][]domain.Symbol
	byID     map[int64]domain.Symbol
	members  map[int64]map[string][]domain.Symbol // By type, then method name.
	bases    map[int64][]javaType
	children map[int64][]int64
	list     []domain.Symbol
	packages map[string]bool
	methods  map[string][]domain.Symbol
	roots    map[int64]string // The source directory of each file.
	pkgs     map[int64]string
}

// javaType is what a type name leads to. Without a symbol, library tells the
// Java library and external another dependency.
type javaType struct {
	id       int64
	certain  bool
	library  bool
	external bool
}

func newJavaResolver(input Input) *javaResolver {
	r := &javaResolver{
		files: make(map[int64]domain.FileMeta), types: make(map[string][]domain.Symbol), byID: make(map[int64]domain.Symbol),
		members: make(map[int64]map[string][]domain.Symbol), bases: make(map[int64][]javaType), children: make(map[int64][]int64),
		packages: make(map[string]bool), methods: make(map[string][]domain.Symbol), roots: make(map[int64]string), pkgs: make(map[int64]string),
	}
	for _, f := range input.Files {
		if f.Language == "java" {
			r.files[f.ID] = f
		}
	}
	var list []domain.Symbol
	for _, s := range input.Symbols {
		if s.Language != "java" {
			continue
		}
		if s.Kind.IsType() {
			list = append(list, s)
			r.types[s.QualifiedName] = append(r.types[s.QualifiedName], s)
			r.byID[s.ID] = s
			if s.ParentQualifiedName == "" {
				pkg := strings.TrimSuffix(strings.TrimSuffix(s.QualifiedName, s.Name), ".")
				r.packages[pkg], r.pkgs[s.FileID] = true, pkg
				r.roots[s.FileID] = strings.TrimSuffix(path.Dir(s.File), strings.ReplaceAll(pkg, ".", "/"))
			}
			continue
		}
		r.methods[s.Name] = append(r.methods[s.Name], s)
		if s.ParentSymbolID != nil {
			if r.members[*s.ParentSymbolID] == nil {
				r.members[*s.ParentSymbolID] = make(map[string][]domain.Symbol)
			}
			r.members[*s.ParentSymbolID][s.Name] = append(r.members[*s.ParentSymbolID][s.Name], s)
		}
	}
	r.list = list
	for _, s := range list {
		for _, ref := range s.Bases {
			// Bases of other types are not known yet, so an inherited nested
			// type is not found as a base. That is reported, not guessed.
			t := r.find(s.FileID, ref, false)
			r.bases[s.ID] = append(r.bases[s.ID], t)
			if t.id != 0 && t.id != s.ID {
				r.children[t.id] = append(r.children[t.id], s.ID)
			}
		}
	}
	return r
}

func (r *javaResolver) relations() []relation {
	return declaredBases(r.list, func(s domain.Symbol) (out []typeRef) {
		for _, b := range r.bases[s.ID] {
			out = append(out, typeRef{b.id, b.certain})
		}
		return out
	})
}

func (r *javaResolver) importTarget(file domain.FileMeta, imp domain.ImportRecord) (string, int64) {
	name := imp.RawPath
	if imp.ImportedName == "*" {
		name += ".*"
	}
	for _, candidate := range []string{imp.RawPath, imp.RawPath[:max(0, strings.LastIndex(imp.RawPath, "."))]} {
		if t := r.named(file.ID, candidate, false); t.id != 0 {
			if !t.certain {
				return name, 0
			}
			return name, r.byID[t.id].FileID
		}
	}
	return name, 0
}

// find returns the first of several possible names that exists.
func (r *javaResolver) find(file int64, ref string, inherited bool) javaType {
	if ref == "" {
		return javaType{}
	}
	missing := javaType{}
	for _, name := range strings.Split(ref, ",") {
		if strings.HasPrefix(name, "java.") {
			missing.library = true
			continue
		}
		if t := r.named(file, name, inherited); t.id != 0 {
			return t
		}
		if pkg := javaPackage(name); pkg != "" && !r.packages[pkg] {
			missing.external = true
		}
	}
	if strings.Contains(ref, ",") {
		// The compiler knows the Java library, so it is not in there.
		missing.library = false
	}
	return missing
}

// javaPackage relies on types starting with a capital letter, as they do in
// practice. It only decides between two reasons for not finding a type.
func javaPackage(name string) string {
	parts := strings.Split(name, ".")
	for i, p := range parts {
		if p != "" && unicode.IsUpper([]rune(p)[0]) {
			return strings.Join(parts[:i], ".")
		}
	}
	return strings.Join(parts[:len(parts)-1], ".")
}

func (r *javaResolver) named(file int64, name string, inherited bool) javaType {
	switch list := r.types[name]; {
	case len(list) == 1:
		return javaType{id: list[0].ID, certain: true}
	case len(list) > 1:
		// Several modules may hold the same class. The one that is compiled
		// together with this file is meant; any other is only likely.
		var same []domain.Symbol
		best, bestLen := list[0], -1
		for _, s := range list {
			if r.roots[s.FileID] == r.roots[file] {
				same = append(same, s)
			}
			if n := commonPrefix(s.File, r.files[file].RelPath); n > bestLen {
				best, bestLen = s, n
			}
		}
		if len(same) == 1 {
			return javaType{id: same[0].ID, certain: true}
		}
		return javaType{id: best.ID}
	}
	if dot := strings.LastIndex(name, "."); inherited && dot > 0 {
		if owner := r.types[name[:dot]]; len(owner) == 1 {
			for _, up := range r.ancestors(owner[0].ID)[1:] {
				if list := r.types[r.byID[up].QualifiedName+name[dot:]]; len(list) == 1 {
					return javaType{id: list[0].ID, certain: true}
				}
			}
		}
	}
	return javaType{}
}

func commonPrefix(a, b string) int {
	n := 0
	for n < len(a) && n < len(b) && a[n] == b[n] {
		n++
	}
	return n
}

// ancestors lists a type and everything above it, nearest first. Parent
// classes come before interfaces.
func (r *javaResolver) ancestors(id int64) []int64 {
	out := []int64{id}
	for i := 0; i < len(out); i++ {
		for _, b := range r.bases[out[i]] {
			if b.id != 0 && !slices.Contains(out, b.id) {
				out = append(out, b.id)
			}
		}
	}
	return out
}

// hidden reports whether part of a hierarchy is outside the repository, so a
// method may exist there. The compiler has already looked in the parts of the
// Java library that a class in the calling file names itself.
func (r *javaResolver) hidden(file, id int64) (hidden, uncertain bool) {
	for _, at := range r.ancestors(id) {
		for _, b := range r.bases[at] {
			if b.id == 0 && !(b.library && r.byID[at].FileID == file) {
				hidden = true
			}
			if b.id != 0 && !b.certain {
				uncertain = true
			}
		}
	}
	return hidden, uncertain
}

// visible collects the methods of one name that a type has, leaving out those
// that a nearer class replaces.
func (r *javaResolver) visible(id int64, name string) []domain.Symbol {
	var out []domain.Symbol
	for _, at := range r.ancestors(id) {
		for _, m := range r.members[at][name] {
			if !slices.ContainsFunc(out, func(near domain.Symbol) bool {
				return near.ParentSymbolID != nil && m.ParentSymbolID != nil && *near.ParentSymbolID != *m.ParentSymbolID && sameParams(near.Params, m.Params)
			}) {
				out = append(out, m)
			}
		}
	}
	return out
}

// sameParams also accepts a type parameter against the type that fills it.
func sameParams(a, b []string) bool {
	return slices.EqualFunc(a, b, func(x, y string) bool {
		x, y = strings.Replace(x, "<", "", 1), strings.Replace(y, "<", "", 1)
		return x == y || strings.HasPrefix(x, "?") || strings.HasPrefix(y, "?")
	})
}

var (
	javaWider = map[string]string{"byte": "short int long float double", "short": "int long float double", "char": "int long float double", "int": "long float double", "long": "float double", "float": "double", "double": "", "boolean": ""}
	javaBoxes = map[string]string{"byte": "Byte", "short": "Short", "char": "Character", "int": "Integer", "long": "Long", "float": "Float", "double": "Double", "boolean": "Boolean"}
)

// How well an argument fits a parameter, following the order in which Java
// looks for a method. Maybe means that the types are not known well enough.
const (
	fitNo = iota
	fitMaybe
	fitBoxed
	fitSure
	fitExact
)

// javaArg is an argument. Unless open is set, supers holds the name of every
// type that it can be passed as.
type javaArg struct {
	name   string
	supers []string
	open   bool
}

// harmless types have nothing above them that a method could ask for.
var javaMarkers = strings.Fields("Comparable Serializable Cloneable Runnable Iterable AutoCloseable")

func (r *javaResolver) args(file int64, call domain.CallSite) []javaArg {
	out := make([]javaArg, len(call.Args))
	for i, text := range call.Args {
		parts := strings.SplitN(text, ";", 3)
		out[i].name = parts[0]
		switch {
		case len(parts) < 3:
		case parts[2] == "":
			out[i].supers = strings.Split(parts[1], ",")
		default:
			t := r.find(file, parts[2], true)
			if t.id == 0 {
				out[i].open = true
				continue
			}
			for _, id := range r.ancestors(t.id) {
				s := r.byID[id]
				out[i].supers = append(out[i].supers, s.Name)
				if s.Kind == domain.KindEnum {
					out[i].supers = append(out[i].supers, "Enum", "Comparable", "Serializable")
				}
				for n, b := range r.bases[id] {
					if b.id == 0 {
						name := lastSegment(s.Bases[n])
						out[i].supers = append(out[i].supers, name)
						out[i].open = out[i].open || !b.library || !slices.Contains(javaMarkers, name)
					}
				}
			}
			out[i].supers = append(out[i].supers, "Object")
		}
	}
	return out
}

func fits(arg javaArg, param string) int {
	argElement, argArray := strings.CutSuffix(arg.name, "[]")
	paramElement, paramArray := strings.CutSuffix(param, "[]")
	_, argPrimitive := javaWider[arg.name]
	_, paramPrimitive := javaWider[param]
	bound, generic := strings.CutPrefix(param, "?")
	switch {
	case arg.name == "":
		return fitMaybe
	case strings.HasSuffix(param, "<"):
		// What is between < and > is not compared, so it only may fit.
		return min(fits(arg, strings.TrimSuffix(param, "<")), fitMaybe)
	case arg.name == "->":
		// A lambda needs an interface.
		if paramPrimitive || paramArray || param == "String" || param == "Object" {
			return fitNo
		}
		return fitMaybe
	case arg.name == "null":
		if paramPrimitive {
			return fitNo
		}
		return fitSure
	case argArray && paramArray:
		_, a := javaWider[argElement]
		_, b := javaWider[paramElement]
		if a || b {
			if argElement == paramElement {
				return fitExact
			}
			return fitNo
		}
		arg.name = argElement
		return fits(arg, paramElement)
	case argArray:
		if param == "Object" || param == "?" || param == "Cloneable" || param == "Serializable" {
			return fitSure
		}
		return fitNo
	case paramArray:
		return fitNo
	case arg.name == param && !generic:
		return fitExact
	case argPrimitive && paramPrimitive:
		if slices.Contains(strings.Fields(javaWider[arg.name]), param) {
			return fitSure
		}
		return fitNo
	case argPrimitive:
		box := javaBoxes[arg.name]
		number := box != "Boolean" && box != "Character"
		switch param {
		case box, "Object", "?", "Comparable", "Serializable", "?Comparable":
			return fitBoxed
		case "Number", "?Number":
			if number {
				return fitBoxed
			}
		}
		return fitNo
	case paramPrimitive:
		for primitive, box := range javaBoxes {
			if box == arg.name && (primitive == param || slices.Contains(strings.Fields(javaWider[primitive]), param)) {
				return fitBoxed
			}
		}
		if arg.open || arg.name == "?" {
			return fitMaybe
		}
		return fitNo
	case param == "Object" || param == "?":
		return fitSure
	case slices.Contains(arg.supers, bound):
		if generic { // The bound may have parameters of its own.
			return fitMaybe
		}
		return fitSure
	case arg.open:
		return fitMaybe
	}
	return fitNo
}

type javaMatch struct {
	method domain.Symbol
	fits   []int
	level  int // The worst of fits.
}

// exact reports whether no other method could fit better.
func (m javaMatch) exact() bool { return m.level == fitExact }

// better reports whether Java prefers m for certain.
func (m javaMatch) better(other javaMatch, args []javaArg) bool {
	if len(m.method.Params) != len(other.method.Params) {
		return false
	}
	strict := false
	for i, p := range m.method.Params {
		o := other.method.Params[i]
		switch {
		case p == o:
		case m.fits[i] == fitExact && other.fits[i] < fitExact, o == "Object" && p != "?", slices.Contains(strings.Fields(javaWider[p]), o):
			strict = true
		default:
			return false
		}
	}
	return strict
}

// overloads returns the methods that a call may mean, in the way of the Java
// language: first without boxing, then with it, then with variable lists.
func (r *javaResolver) overloads(file int64, list []domain.Symbol, call domain.CallSite) []javaMatch {
	list = slices.DeleteFunc(slices.Clone(list), func(m domain.Symbol) bool {
		return m.Access == "private" && m.FileID != file || m.Access == "package" && r.pkgs[m.FileID] != r.pkgs[file]
	})
	args := r.args(file, call)
	var fixed, variable []javaMatch
	for _, m := range list {
		n := len(m.Params)
		open := n > 0 && strings.HasSuffix(m.Params[n-1], "...")
		try := func(param func(i int) string) (javaMatch, bool) {
			match := javaMatch{method: m, level: fitExact}
			for i, arg := range args {
				f := fits(arg, param(i))
				match.fits = append(match.fits, f)
				match.level = min(match.level, f)
			}
			return match, match.level > fitNo
		}
		if n == len(args) {
			if match, ok := try(func(i int) string {
				if open && i == n-1 {
					return strings.TrimSuffix(m.Params[i], "...") + "[]"
				}
				return m.Params[i]
			}); ok {
				fixed = append(fixed, match)
				continue
			}
		}
		if open && len(args) >= n-1 {
			if match, ok := try(func(i int) string { return strings.TrimSuffix(m.Params[min(i, n-1)], "...") }); ok {
				match.level = min(match.level, fitBoxed)
				variable = append(variable, match)
			}
		}
	}
	// A phase is final once a method fits for certain. Methods that may fit in
	// an earlier phase stay possible.
	all := fixed
	atLeast := func(level int) bool {
		return slices.ContainsFunc(fixed, func(m javaMatch) bool { return m.level >= level })
	}
	switch {
	case atLeast(fitSure):
		all = slices.DeleteFunc(slices.Clone(fixed), func(m javaMatch) bool { return slices.Contains(m.fits, fitBoxed) })
	case !atLeast(fitBoxed):
		all = append(slices.Clone(fixed), variable...)
	}
	for _, m := range all {
		if m.level >= fitBoxed && !slices.ContainsFunc(all, func(o javaMatch) bool { return o.method.ID != m.method.ID && !m.better(o, args) }) {
			return []javaMatch{m}
		}
	}
	// What is certainly worse than a method that fits is out.
	all = slices.DeleteFunc(slices.Clone(all), func(m javaMatch) bool {
		return slices.ContainsFunc(all, func(o javaMatch) bool { return o.level >= fitBoxed && o.better(m, args) && !m.better(o, args) })
	})
	// The compiler saw this file only, so its choice counts when every
	// possible method is in here.
	if slices.ContainsFunc(all, func(m javaMatch) bool { return m.method.FileID != call.FileID }) {
		return all
	}
	for _, m := range all {
		if call.TargetLine != 0 && m.method.StartLine == call.TargetLine {
			return []javaMatch{m}
		}
	}
	return all
}

// pick turns the possible methods into a verdict. Nothing is confirmed when a
// better match could be in a class that is not in the repository.
func (r *javaResolver) pick(file, class int64, list []domain.Symbol, call domain.CallSite, certain bool, reason string, dispatch bool) verdict {
	matches := r.overloads(file, list, call)
	hidden, uncertain := r.hidden(file, class)
	if len(matches) == 0 {
		if hidden {
			return external()
		}
		return unresolved("no_matching_overload")
	}
	certain = certain && !uncertain
	if len(matches) > 1 {
		var v verdict
		for _, m := range matches {
			v.targets = append(v.targets, target{m.method, domain.ConfidenceProbable, "possible_overload"})
		}
		return v
	}
	m := matches[0]
	if hidden && !m.exact() {
		certain = false
	}
	confidence := domain.ConfidenceProbable
	if certain {
		confidence = domain.ConfidenceConfirmed
	}
	if !dispatch || m.method.Static {
		return verdict{targets: []target{{m.method, confidence, reason}}}
	}
	others := r.replacements(class, m.method)
	switch {
	case m.method.Abstract:
		// The call is bound to this declaration. Which body runs depends on
		// the object.
		v := verdict{targets: []target{{m.method, confidence, "abstract_method_call"}}}
		for _, o := range others {
			v.targets = append(v.targets, target{o, domain.ConfidenceProbable, "implementing_method"})
		}
		return v
	case len(others) > 0:
		v := verdict{targets: []target{{m.method, domain.ConfidenceProbable, "overridden_method"}}}
		for _, o := range others {
			v.targets = append(v.targets, target{o, domain.ConfidenceProbable, "overriding_method"})
		}
		return v
	}
	return verdict{targets: []target{{m.method, confidence, reason}}}
}

// replacements lists the methods that run instead of m in types below class.
func (r *javaResolver) replacements(class int64, m domain.Symbol) []domain.Symbol {
	var out []domain.Symbol
	seen, done := map[int64]bool{m.ID: true}, map[int64]bool{class: true}
	queue := append([]int64(nil), r.children[class]...)
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		if done[id] {
			continue
		}
		done[id] = true
		for _, other := range r.visible(id, m.Name) {
			if !seen[other.ID] && !other.Static && !other.Abstract && sameParams(other.Params, m.Params) {
				seen[other.ID] = true
				out = append(out, other)
			}
		}
		queue = append(queue, r.children[id]...)
	}
	return out
}

func (r *javaResolver) guess(name, reason string) verdict {
	if list := r.methods[name]; len(list) == 1 {
		return probable(list[0], "unique_method_name")
	}
	return unresolved(reason)
}

// Methods that every object, or every enum, has without declaring them.
var javaInherited = strings.Fields("getClass hashCode equals clone toString notify notifyAll wait finalize values valueOf name ordinal compareTo getDeclaringClass")

func (r *javaResolver) call(file domain.FileMeta, _ domain.Symbol, call domain.CallSite) verdict {
	name := lastSegment(call.Callee)
	hint := strings.Split(call.Hint, "|")
	switch {
	case call.Binding == domain.BindingBuiltin:
		return builtin("builtin")
	case call.Binding == domain.BindingValue || len(hint) != 3 || hint[0] == "":
		return r.guess(name, "unknown_receiver_type")
	}
	switch call.Binding {
	case domain.BindingDirect:
		return r.construct(file, hint, call)
	case domain.BindingSuper:
		return r.super(file, hint, name, call)
	case domain.BindingSelf:
		return r.self(file, hint, name, call)
	}
	t, step := r.find(file.ID, hint[0], true), hint[1]
	if t.id == 0 && call.Binding == domain.BindingPackage {
		// Status.ACTIVE looks like a nested type, but may be an enum constant.
		for _, candidate := range strings.Split(hint[0], ",") {
			dot := strings.LastIndex(candidate, ".")
			if dot < 0 {
				continue
			}
			if owner := r.named(file.ID, candidate[:dot], false); owner.id != 0 && r.byID[owner.id].Kind == domain.KindEnum {
				t = javaType{id: owner.id}
				call.Binding = domain.BindingTyped
				break
			}
		}
	}
	if step != "" {
		if call.Binding == domain.BindingTyped && t.id != 0 && strings.Contains(hint[0], ",") {
			t = r.declaring(file, hint[0], step)
		}
		if t = r.walk(file, t, step); t.id == 0 && !t.library && !t.external {
			return r.guess(name, "unknown_receiver_type")
		}
	}
	switch {
	case t.id == 0 && t.library:
		return builtin("builtin")
	case t.id == 0 && t.external:
		return external()
	case t.id == 0:
		return r.guess(name, "type_not_found")
	}
	return r.member(file, t, name, call)
}

func (r *javaResolver) member(file domain.FileMeta, t javaType, name string, call domain.CallSite) verdict {
	list := r.visible(t.id, name)
	if len(list) == 0 {
		if slices.Contains(javaInherited, name) {
			return builtin("builtin")
		}
		if hidden, _ := r.hidden(file.ID, t.id); hidden {
			return external()
		}
		return unresolved("not_found_in_class_hierarchy")
	}
	switch call.Binding {
	case domain.BindingPackage:
		v := r.pick(file.ID, t.id, list, call, t.certain, "static_call", false)
		for i, target := range v.targets {
			if !target.symbol.Static { // It was not a type after all.
				v.targets[i].confidence = domain.ConfidenceProbable
			}
		}
		return v
	case domain.BindingInstance:
		return r.pick(file.ID, t.id, list, call, t.certain, "constructed_instance_call", false)
	}
	return r.pick(file.ID, t.id, list, call, t.certain, "declared_type_call", true)
}

// declaring picks the enclosing type that has the first method of a chain. For
// a chain that starts at another object, the first name that exists is meant.
func (r *javaResolver) declaring(file domain.FileMeta, refs, step string) javaType {
	name, _, _ := strings.Cut(step, "/")
	for _, ref := range strings.Split(refs, ",") {
		if t := r.named(file.ID, ref, true); t.id != 0 && len(r.visible(t.id, name)) > 0 {
			return t
		}
	}
	return r.find(file.ID, refs, true)
}

// javaElements says which type parameter the methods of common containers
// return. The Java library fixes it.
var javaElements = map[string]map[string]int{
	"java.util.List":     {"get/1": 0, "getFirst/0": 0, "getLast/0": 0},
	"java.util.Optional": {"get/0": 0, "orElseThrow/0": 0, "orElseThrow/1": 0, "orElse/1": 0, "orElseGet/1": 0},
	"java.util.Map":      {"get/1": 1, "getOrDefault/2": 1},
	"java.util.Iterator": {"next/0": 0},
}

// walk follows the result types of the calls that lead to a receiver.
func (r *javaResolver) walk(file domain.FileMeta, t javaType, steps string) javaType {
	library, elements, from := "", []string(nil), file.ID // For a result such as List<Order>.
	for _, step := range strings.Split(steps, ",") {
		name, count, _ := strings.Cut(step, "/")
		if t.id == 0 {
			i, known := javaElements[library][step]
			if known && i < len(elements) {
				certain := t.certain
				t = r.find(from, elements[i], true)
				t.certain = t.certain && certain
				library, elements = strings.TrimSuffix(elements[i], ","), nil
				continue
			}
			// The compiler does not know what the library returns here.
			return javaType{external: t.external}
		}
		result, declared, found := "", int64(0), false
		for _, m := range r.visible(t.id, name) {
			n := len(m.Params)
			if strconv.Itoa(n) != count && !(n > 0 && strings.HasSuffix(m.Params[n-1], "...")) {
				continue
			}
			if found && m.Returns != result {
				return javaType{} // Overloads with different results.
			}
			result, declared, found = m.Returns, m.FileID, true
		}
		if !found {
			hidden, _ := r.hidden(file.ID, t.id)
			return javaType{external: hidden}
		}
		certain := t.certain
		parts := strings.Split(result, ";")
		library, elements, from = parts[0], parts[1:], declared
		t = r.find(declared, parts[0], true)
		if t.library {
			t.certain = certain
			continue
		}
		t.certain = t.certain && certain
	}
	return t
}

// self resolves a call without a receiver. The innermost class that has a
// method of this name is meant, then static imports.
func (r *javaResolver) self(file domain.FileMeta, hint []string, name string, call domain.CallSite) verdict {
	certain, outside := true, false
	for _, ref := range strings.Split(hint[0], ",") {
		t := r.named(file.ID, ref, true)
		if t.id == 0 {
			continue
		}
		if list := r.visible(t.id, name); len(list) > 0 {
			return r.pick(file.ID, t.id, list, call, certain && t.certain, "same_class_call", true)
		}
		if hidden, _ := r.hidden(file.ID, t.id); hidden {
			certain, outside = false, true
		}
	}
	if hint[2] != "" {
		for _, ref := range strings.Split(hint[2], ",") {
			t := r.find(file.ID, ref, true)
			if t.id == 0 {
				outside = outside || t.external || t.library
				continue
			}
			if list := r.visible(t.id, name); len(list) > 0 {
				return r.pick(file.ID, t.id, list, call, certain && t.certain, "static_import_call", false)
			}
		}
	}
	switch {
	case slices.Contains(javaInherited, name):
		return builtin("builtin")
	case outside:
		return external()
	}
	return unresolved("not_found_in_class_hierarchy")
}

func (r *javaResolver) super(file domain.FileMeta, hint []string, name string, call domain.CallSite) verdict {
	t := r.find(file.ID, hint[0], true)
	if t.id == 0 {
		return unresolved("type_not_found")
	}
	if hint[1] == "super" {
		for _, b := range r.bases[t.id] {
			switch {
			case b.id == 0:
				return external()
			case r.byID[b.id].Kind == domain.KindClass:
				return r.constructor(file, b, call)
			}
		}
		return builtin("default_constructor")
	}
	// Api.super.run() names the interface itself.
	starts := r.bases[t.id]
	if r.byID[t.id].Kind == domain.KindInterface && strings.Contains(call.Hint, ",") {
		starts = []javaType{t}
	}
	outside := false
	for _, b := range starts {
		if b.id == 0 {
			outside = true
			continue
		}
		if list := r.visible(b.id, name); len(list) > 0 {
			return r.pick(file.ID, b.id, list, call, b.certain && !outside, "super_call", false)
		}
	}
	if outside {
		return external()
	}
	if slices.Contains(javaInherited, name) {
		return builtin("builtin")
	}
	return unresolved("not_found_in_class_hierarchy")
}

func (r *javaResolver) construct(file domain.FileMeta, hint []string, call domain.CallSite) verdict {
	t := r.find(file.ID, hint[0], true)
	switch {
	case t.id == 0 && t.library:
		return builtin("builtin")
	case t.id == 0 && t.external:
		return external()
	case t.id == 0:
		return unresolved("type_not_found")
	}
	made := r.constructor(file, t, call)
	if hint[1] == "this" {
		return made
	}
	v := probable(r.byID[t.id], "object_created")
	if t.certain {
		v = confirmed(r.byID[t.id], "object_created")
	}
	v.targets = append(v.targets, made.targets...)
	return v
}

// constructor picks among the constructors, which are never inherited.
func (r *javaResolver) constructor(file domain.FileMeta, t javaType, call domain.CallSite) verdict {
	list := r.members[t.id][r.byID[t.id].Name]
	if len(list) == 0 {
		return builtin("default_constructor")
	}
	matches := r.overloads(file.ID, list, call)
	if len(matches) == 0 {
		return unresolved("no_matching_overload")
	}
	var v verdict
	for _, m := range matches {
		c := domain.ConfidenceProbable
		reason := "possible_overload"
		if len(matches) == 1 {
			reason = "constructor_call"
			if t.certain {
				c = domain.ConfidenceConfirmed
			}
		}
		v.targets = append(v.targets, target{m.method, c, reason})
	}
	return v
}
