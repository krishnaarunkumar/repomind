package resolver

import (
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"repomind/internal/domain"
)

// rustResolver builds the module tree of each crate, looks names up in it, and
// follows a receiver through fields and results until its type is known.
type rustResolver struct {
	files   map[string]int64
	paths   map[int64]string
	input   Input
	exports map[int64]map[string][]domain.Export // By file, then inline module.
	symbols map[int64][]domain.Symbol
	inline  map[int64]map[string]bool
	libs    map[string]*rustModule // Libraries by package name.
	modules map[string]*rustModule // The first module of a file and inline path.
	byID    map[int64]domain.Symbol
	home    map[int64]*rustModule // The module that a symbol is in.
	fields  map[int64]map[string]rustType
	aliases map[int64]rustType
	deref   map[int64]rustType
	statics map[*rustModule]map[string]rustType
	methods map[int64]map[string][]rustMethod // By type or trait.
	traits  map[int64][]int64                 // What a type implements, and what a trait requires.
	unsure  map[[2]int64]bool
	outside map[int64]bool // Has traits from other crates.
	impls   map[int64]map[string][]domain.Symbol
	blanket map[int64]bool
	byName  map[string][]domain.Symbol
}

type rustMethod struct {
	symbol domain.Symbol
	trait  int64 // Zero for a method of the type itself, -1 for a foreign trait.
}

type rustModule struct {
	pkg    *domain.RustPackage
	root   *rustModule
	parent *rustModule
	file   int64
	inline string
	items  map[string][]domain.Symbol
	mods   map[string][]*rustModule
	uses   map[string][]string
	globs  []string
	local  []string // Globs inside functions.
}

// rustType is a type as written in a module.
type rustType struct {
	in      *rustModule
	text    string
	certain bool
}

func rustPlace(file int64, inline string) string { return strconv.FormatInt(file, 10) + "|" + inline }

func newRustResolver(input Input) *rustResolver {
	r := &rustResolver{
		files: make(map[string]int64), paths: make(map[int64]string), input: input, exports: make(map[int64]map[string][]domain.Export),
		symbols: make(map[int64][]domain.Symbol), inline: make(map[int64]map[string]bool), libs: make(map[string]*rustModule),
		modules: make(map[string]*rustModule), byID: make(map[int64]domain.Symbol), home: make(map[int64]*rustModule),
		fields: make(map[int64]map[string]rustType), aliases: make(map[int64]rustType), deref: make(map[int64]rustType),
		statics: make(map[*rustModule]map[string]rustType), methods: make(map[int64]map[string][]rustMethod), traits: make(map[int64][]int64),
		unsure: make(map[[2]int64]bool), outside: make(map[int64]bool), impls: make(map[int64]map[string][]domain.Symbol), blanket: make(map[int64]bool), byName: make(map[string][]domain.Symbol),
	}
	var order []domain.FileMeta
	for _, f := range input.Files {
		if f.Language != "rust" {
			continue
		}
		order = append(order, f)
		r.files[f.RelPath], r.paths[f.ID] = f.ID, f.RelPath
		r.exports[f.ID], r.inline[f.ID] = make(map[string][]domain.Export), map[string]bool{"": true}
		for _, e := range input.Exports[f.ID] {
			module, name, _ := strings.Cut(e.Name, "|")
			r.exports[f.ID][module] = append(r.exports[f.ID][module], domain.Export{Name: name, Ref: e.Ref})
			if child, ok := strings.CutPrefix(name, "mod "); ok && e.Ref == "inline" {
				r.inline[f.ID][rustJoin(module, child)] = true
			}
		}
	}
	if len(order) == 0 {
		return r
	}
	for _, s := range input.Symbols {
		if s.Language == "rust" {
			r.symbols[s.FileID] = append(r.symbols[s.FileID], s)
			r.byID[s.ID] = s
			if s.Kind == domain.KindMethod {
				r.byName[s.Name] = append(r.byName[s.Name], s)
			}
		}
	}
	r.buildCrates(order)
	r.buildTypes(order)
	return r
}

func rustJoin(a, b string) string {
	if a == "" || b == "" {
		return a + b
	}
	return a + "::" + b
}

// --- Modules ------------------------------------------------------------------

var rustRoot = regexp.MustCompile(`^(src/main\.rs|src/bin/[^/]+(/main)?\.rs|(tests|examples|benches)/[^/]+(/main)?\.rs|build\.rs)$`)

func (r *rustResolver) buildCrates(files []domain.FileMeta) {
	packages := r.input.RustPackages
	for i := range packages {
		p := &packages[i]
		if id := r.files[p.LibPath]; id != 0 {
			r.libs[p.Name] = r.load(p, id, nil, 0)
		}
	}
	for i := range packages {
		p := &packages[i]
		for _, f := range files {
			rel := f.RelPath
			if p.Dir != "" {
				var inside bool
				if rel, inside = strings.CutPrefix(rel, p.Dir+"/"); !inside {
					continue
				}
			}
			if rustRoot.MatchString(rel) || slices.Contains(p.Roots, f.RelPath) {
				r.load(p, f.ID, nil, 0)
			}
		}
	}
	// A file that no crate includes still has its own names.
	for _, f := range files {
		if r.modules[rustPlace(f.ID, "")] == nil {
			r.load(nil, f.ID, nil, 0)
		}
	}
}

// load reads a file as a module, with everything below it.
func (r *rustResolver) load(p *domain.RustPackage, file int64, parent *rustModule, depth int) *rustModule {
	name := r.paths[file]
	dir := path.Dir(name)
	if base := path.Base(name); parent != nil && base != "mod.rs" {
		dir = path.Join(dir, strings.TrimSuffix(base, ".rs"))
	}
	return r.module(p, file, "", dir, parent, depth)
}

func (r *rustResolver) module(p *domain.RustPackage, file int64, inline, dir string, parent *rustModule, depth int) *rustModule {
	m := &rustModule{pkg: p, parent: parent, file: file, inline: inline, items: make(map[string][]domain.Symbol), mods: make(map[string][]*rustModule), uses: make(map[string][]string)}
	m.root = m
	if parent != nil {
		m.root = parent.root
	}
	place := rustPlace(file, inline)
	first := r.modules[place] == nil
	if first {
		r.modules[place] = m
	}
	for _, s := range r.symbols[file] {
		rest, ok := s.Ref, true
		if inline != "" {
			rest, ok = strings.CutPrefix(s.Ref, inline+"::")
		}
		if ok && !strings.Contains(rest, "::") {
			m.items[rest] = append(m.items[rest], s)
		}
		if first && r.moduleOf(file, s.Ref) == inline {
			r.home[s.ID] = m
		}
	}
	for _, e := range r.exports[file][inline] {
		child, isMod := strings.CutPrefix(e.Name, "mod ")
		switch {
		case isMod && e.Ref == "inline":
			m.mods[child] = append(m.mods[child], r.module(p, file, rustJoin(inline, child), path.Join(dir, child), m, depth+1))
		case isMod && depth < 64:
			candidates := []string{path.Join(dir, child+".rs"), path.Join(dir, child, "mod.rs")}
			if e.Ref != "" {
				candidates = []string{path.Join(path.Dir(r.paths[file]), e.Ref)}
			}
			for _, c := range candidates {
				if id := r.files[c]; id != 0 {
					m.mods[child] = append(m.mods[child], r.load(p, id, m, depth+1))
					break
				}
			}
		case e.Name == "*":
			m.globs = append(m.globs, e.Ref)
		case e.Name == "local *":
			m.local = append(m.local, e.Ref)
		case !isMod && !slices.Contains(m.uses[e.Name], e.Ref):
			m.uses[e.Name] = append(m.uses[e.Name], e.Ref)
		}
	}
	return m
}

// moduleOf returns the inline module that a path in a file is in.
func (r *rustResolver) moduleOf(file int64, ref string) string {
	for at := ref; ; {
		cut := strings.LastIndex(at, "::")
		if cut < 0 {
			return ""
		}
		at = at[:cut]
		if r.inline[file][at] {
			return at
		}
	}
}

// --- Names --------------------------------------------------------------------

// rustFound is what a name means. Several symbols are alternatives, as with
// versions of a function for different platforms.
type rustFound struct {
	symbols  []domain.Symbol
	modules  []*rustModule
	variant  bool // The symbol is the enum of the variant that was named.
	external bool
	certain  bool
}

func (f rustFound) empty() bool { return len(f.symbols) == 0 && len(f.modules) == 0 }

func (f rustFound) kept(keep func(domain.Symbol) bool) []domain.Symbol {
	var out []domain.Symbol
	for _, s := range f.symbols {
		if keep(s) {
			out = append(out, s)
		}
	}
	return out
}

// member looks a name up in a module, as another module sees it.
func (r *rustResolver) member(m *rustModule, name string, depth int, seen map[string]bool) rustFound {
	key := rustPlace(m.file, m.inline) + "|" + name
	if depth > 40 || seen[key] {
		return rustFound{}
	}
	seen[key] = true
	defer delete(seen, key)
	found := rustFound{symbols: m.items[name], modules: m.mods[name], certain: true}
	for _, use := range m.uses[name] {
		f := r.follow(m, use, depth+1, seen)
		for _, s := range f.symbols {
			if !slices.ContainsFunc(found.symbols, func(o domain.Symbol) bool { return o.ID == s.ID }) {
				found.symbols = append(slices.Clip(found.symbols), s)
			}
		}
		found.modules = append(slices.Clip(found.modules), f.modules...)
		found.external = found.external || f.external
		found.variant = found.variant || f.variant
		found.certain = found.certain && (f.certain || f.empty())
	}
	if !found.empty() || found.external {
		return found
	}
	for _, glob := range m.globs {
		target := r.follow(m, glob, depth+1, seen)
		if target.empty() {
			found.external = found.external || target.external
			continue
		}
		for _, to := range target.modules {
			f := r.member(to, name, depth+1, seen)
			if f.empty() {
				found.external = found.external || f.external
				continue
			}
			for _, s := range f.symbols {
				if !slices.ContainsFunc(found.symbols, func(o domain.Symbol) bool { return o.ID == s.ID }) {
					found.symbols = append(found.symbols, s)
				}
			}
			found.modules = append(found.modules, f.modules...)
			found.certain = found.certain && f.certain
			found.variant = found.variant || f.variant
		}
		for _, s := range target.symbols { // use Shape::*
			if s.Kind == domain.KindEnum && rustVariant(name) && found.empty() {
				// The variants are not listed as symbols, so this is likely only.
				found.symbols, found.variant, found.certain = []domain.Symbol{s}, true, false
			}
		}
	}
	return found
}

// rustPlain removes type arguments, and all bounds after the first.
func rustPlain(text string) string {
	var out strings.Builder
	depth := 0
	for _, c := range text {
		switch {
		case c == '<':
			depth++
		case c == '>':
			depth--
		case depth > 0:
		case c == '+':
			return out.String()
		default:
			out.WriteRune(c)
		}
	}
	return out.String()
}

// bound picks the bound that has the method, for a type with several.
func (r *rustResolver) bound(t rustType, name string) rustType {
	if !strings.HasPrefix(t.text, "dyn ") || !strings.Contains(t.text, "+") {
		return t
	}
	depth := 0
	parts := strings.FieldsFunc(strings.TrimPrefix(t.text, "dyn "), func(c rune) bool {
		switch c {
		case '<':
			depth++
		case '>':
			depth--
		}
		return c == '+' && depth == 0
	})
	for _, part := range parts {
		one := rustType{t.in, "dyn " + part, t.certain}
		if k, ok := r.settle(one); ok && k.symbol.ID != 0 {
			if list, _ := r.find(k, name); len(list) > 0 {
				return one
			}
		}
	}
	return t
}

func rustVariant(name string) bool { return name != "" && name[0] >= 'A' && name[0] <= 'Z' }

// follow resolves a path from a module.
func (r *rustResolver) follow(m *rustModule, text string, depth int, seen map[string]bool) rustFound {
	text = rustPlain(strings.TrimPrefix(text, "dyn "))
	parts := strings.Split(text, "::")
	if parts[0] == "" && len(parts) == 1 {
		return rustFound{}
	}
	at := rustFound{modules: []*rustModule{m}, certain: true}
	switch parts[0] {
	case "crate", "$crate":
		at.modules, parts = []*rustModule{m.root}, parts[1:]
	case "self":
		// A function or type inside a function has a longer path.
		for _, s := range r.symbols[m.file] {
			if len(parts) > 2 && s.Ref == rustJoin(m.inline, strings.Join(parts[1:], "::")) {
				return rustFound{symbols: []domain.Symbol{s}, certain: true}
			}
		}
		parts = parts[1:]
	case "super":
		for len(parts) > 0 && parts[0] == "super" {
			if at.modules[0].parent == nil {
				return rustFound{}
			}
			at.modules, parts = []*rustModule{at.modules[0].parent}, parts[1:]
		}
	case "":
		return r.crate(m, parts[1:], depth, seen)
	default:
		first := r.member(m, parts[0], depth+1, seen)
		if first.empty() {
			if f := r.crate(m, parts, depth, seen); !f.empty() || f.external {
				return f
			}
			for _, glob := range m.local {
				for _, to := range r.follow(m, glob, depth+1, seen).modules {
					if f := r.member(to, parts[0], depth+1, seen); !f.empty() {
						f.certain = false
						return r.rest(f, parts[1:], depth, seen)
					}
				}
			}
			first.external = first.external || slices.Contains(rustStd, parts[0])
			return rustFound{external: first.external}
		}
		return r.rest(first, parts[1:], depth, seen)
	}
	return r.rest(at, parts, depth, seen)
}

var rustStd = []string{"std", "core", "alloc", "proc_macro", "test"}

func (r *rustResolver) crate(m *rustModule, parts []string, depth int, seen map[string]bool) rustFound {
	if m.pkg == nil {
		return rustFound{external: true}
	}
	name, known := m.pkg.Deps[parts[0]]
	if parts[0] == m.pkg.Lib {
		name, known = m.pkg.Name, true // Programs and tests use the library.
	}
	if !known {
		return rustFound{external: slices.Contains(rustStd, parts[0])}
	}
	lib := r.libs[name]
	if lib == nil {
		return rustFound{external: true}
	}
	return r.rest(rustFound{modules: []*rustModule{lib}, certain: true}, parts[1:], depth, seen)
}

func (r *rustResolver) rest(at rustFound, parts []string, depth int, seen map[string]bool) rustFound {
	for i, name := range parts {
		if name == "" {
			return rustFound{}
		}
		var next rustFound
		next.certain = at.certain
		for _, m := range at.modules {
			f := r.member(m, name, depth+1, seen)
			next.symbols = append(next.symbols, f.symbols...)
			next.modules = append(next.modules, f.modules...)
			next.external = next.external || f.external
			next.variant = next.variant || f.variant
			next.certain = next.certain && (f.certain || f.empty())
		}
		if next.empty() && i == len(parts)-1 {
			for _, s := range at.symbols {
				if s.Kind == domain.KindEnum && rustVariant(name) {
					return rustFound{symbols: []domain.Symbol{s}, variant: true, certain: at.certain && len(at.symbols) == 1}
				}
			}
		}
		if next.empty() {
			return rustFound{external: next.external || at.external}
		}
		at = next
	}
	return at
}

// --- Types --------------------------------------------------------------------

func (r *rustResolver) buildTypes(files []domain.FileMeta) {
	at := func(file int64, inline string) *rustModule { return r.modules[rustPlace(file, inline)] }
	sure := func(m *rustModule, text string) bool {
		f := r.follow(m, text, 0, map[string]bool{})
		return f.certain && len(f.kept(func(s domain.Symbol) bool { return s.Kind.IsType() })) == 1
	}
	one := func(m *rustModule, text string) (int64, bool) {
		if m == nil || text == "" {
			return 0, false
		}
		f := r.follow(m, text, 0, map[string]bool{})
		types := f.kept(func(s domain.Symbol) bool { return s.Kind.IsType() })
		if len(types) == 0 {
			return 0, f.external
		}
		return types[0].ID, false
	}
	for _, f := range files {
		local := make(map[string]int64)
		for _, s := range r.symbols[f.ID] {
			if s.Kind.IsType() {
				local[s.Ref] = s.ID
			}
		}
		for _, v := range r.input.Values[f.ID] {
			kind, rest, _ := strings.Cut(v.Name, " ")
			switch kind {
			case "field":
				dot := strings.LastIndex(rest, ".")
				if id := local[rest[:max(0, dot)]]; id != 0 {
					if r.fields[id] == nil {
						r.fields[id] = make(map[string]rustType)
					}
					r.fields[id][rest[dot+1:]] = rustType{r.home[id], v.Type, true}
				}
			case "alias":
				if id := local[rest]; id != 0 {
					r.aliases[id] = rustType{r.home[id], v.Type, true}
				}
			case "static":
				m := at(f.ID, r.moduleOf(f.ID, rest))
				if r.statics[m] == nil {
					r.statics[m] = make(map[string]rustType)
				}
				r.statics[m][rest[strings.LastIndex(rest, ":")+1:]] = rustType{m, v.Type, true}
			case "assoc":
				parts := strings.Split(rest, "|")
				if len(parts) == 3 && parts[2] == "Target" {
					m := at(f.ID, parts[0])
					if id, _ := one(m, parts[1]); id != 0 {
						r.deref[id] = rustType{m, v.Type, true}
					}
				}
			case "impl":
				inline, name, _ := strings.Cut(rest, "|")
				m := at(f.ID, inline)
				trait, foreign := one(m, v.Type)
				id, _ := one(m, name)
				switch {
				case trait != 0 && (name == "" || strings.HasPrefix(name, "dyn ")):
					r.blanket[trait] = true
				case id != 0 && trait != 0:
					r.traits[id] = append(r.traits[id], trait)
					r.unsure[[2]int64{id, trait}] = !sure(m, v.Type) || !sure(m, name)
				case id != 0 && (foreign || trait == 0):
					r.outside[id] = true
				}
			}
		}
	}
	for _, f := range files {
		for _, s := range r.symbols[f.ID] {
			m := r.home[s.ID]
			if s.Kind == domain.KindInterface {
				for _, base := range s.Bases {
					if id, _ := one(m, base); id != 0 {
						r.traits[s.ID] = append(r.traits[s.ID], id)
						r.unsure[[2]int64{s.ID, id}] = !sure(m, base)
					} else {
						r.outside[s.ID] = true
					}
				}
			}
			if s.Kind != domain.KindMethod || len(s.Bases) != 2 {
				continue
			}
			trait, _ := one(m, s.Bases[1])
			owner := trait
			if s.Bases[0] != "" {
				owner, _ = one(m, s.Bases[0])
				if trait != 0 {
					if r.impls[trait] == nil {
						r.impls[trait] = make(map[string][]domain.Symbol)
					}
					r.impls[trait][s.Name] = append(r.impls[trait][s.Name], s)
				} else if s.Bases[1] != "" {
					trait = -1
				}
			} else {
				trait = 0
			}
			if owner == 0 {
				continue
			}
			if r.methods[owner] == nil {
				r.methods[owner] = make(map[string][]rustMethod)
			}
			r.methods[owner][s.Name] = append(r.methods[owner][s.Name], rustMethod{s, trait})
		}
	}
}

func rustArgs(text string) (string, []string) {
	open := strings.IndexByte(text, '<')
	if open < 0 || !strings.HasSuffix(text, ">") {
		return text, nil
	}
	var args []string
	depth, start := 0, open+1
	for i := open + 1; i < len(text)-1; i++ {
		switch text[i] {
		case '<':
			depth++
		case '>':
			depth--
		case ',':
			if depth == 0 {
				args = append(args, text[start:i])
				start = i + 1
			}
		}
	}
	return text[:open], append(args, text[start:len(text)-1])
}

// rustPointers behave like what they point to, except for these methods.
var (
	rustPointers = strings.Fields("Box Rc Arc Pin Cow MutexGuard RwLockReadGuard RwLockWriteGuard Ref RefMut OwnedMutexGuard ManuallyDrop CachePadded")
	rustOwn      = strings.Fields("clone as_ref as_mut borrow borrow_mut to_owned deref deref_mut into by_ref pin")
)

// known is a type after aliases and pointers: one of the repository, or one
// of the standard library by its last name.
type rustKnown struct {
	symbol  domain.Symbol
	trait   bool
	std     string
	args    []string
	in      *rustModule
	certain bool
	pointer bool
}

func (r *rustResolver) settle(t rustType) (rustKnown, bool) {
	pointer := false
	for range 12 {
		if t.in == nil || t.text == "" {
			return rustKnown{}, false
		}
		name, args := rustArgs(strings.TrimPrefix(t.text, "dyn "))
		last := name[strings.LastIndex(name, ":")+1:]
		f := r.follow(t.in, name, 0, map[string]bool{})
		types := f.kept(func(s domain.Symbol) bool { return s.Kind.IsType() })
		if len(types) == 0 {
			if slices.Contains(rustPointers, last) && len(args) > 0 {
				t.text, pointer = args[len(args)-1], true
				continue
			}
			return rustKnown{std: last, args: args, in: t.in, certain: t.certain, pointer: pointer}, true
		}
		certain := t.certain && f.certain && len(types) == 1
		if to, ok := r.aliases[types[0].ID]; ok {
			if (last == "Result" || last == "Option") && len(args) > 0 {
				return rustKnown{std: last, args: args, in: t.in, certain: certain}, true
			}
			t = rustType{to.in, to.text, certain}
			continue
		}
		return rustKnown{symbol: types[0], trait: types[0].Kind == domain.KindInterface, args: args, in: t.in, certain: certain, pointer: pointer}, true
	}
	return rustKnown{}, false
}

var (
	rustUnwrap = strings.Fields("unwrap expect unwrap_or unwrap_or_else unwrap_or_default")
	rustSame   = strings.Fields("as_ref as_mut as_deref as_deref_mut cloned copied take clone ok map_err ok_or ok_or_else filter or or_else context with_context inspect iter iter_mut into_iter rev skip step_by chain peekable by_ref to_owned to_vec drain as_slice inspect_err")
	rustLists  = strings.Fields("Vec VecDeque HashSet BTreeSet BinaryHeap IndexSet SmallVec Iter")
	rustMaps   = strings.Fields("HashMap BTreeMap IndexMap DashMap FxHashMap")
	rustPick   = strings.Fields("get get_mut first first_mut last last_mut pop pop_front pop_back next next_back peek front back front_mut back_mut remove find nth max min")
	rustLocks  = strings.Fields("Mutex RwLock RefCell OnceCell OnceLock")
)

// step moves from a value to a part or a result of it.
func (r *rustResolver) step(t rustType, step string) rustType {
	k, ok := r.settle(t)
	if !ok {
		return rustType{}
	}
	arg := func(i int) rustType {
		if i >= len(k.args) {
			return rustType{}
		}
		return rustType{k.in, k.args[i], k.certain}
	}
	wrap := func(name string, i int) rustType {
		if i >= len(k.args) || k.args[i] == "" {
			return rustType{}
		}
		return rustType{k.in, name + "<" + k.args[i] + ">", k.certain}
	}
	method, isMethod := strings.CutPrefix(step, ".")
	if k.symbol.ID != 0 {
		switch {
		case strings.HasPrefix(step, ":"):
			f, ok := r.fields[k.symbol.ID][step[1:]]
			if !ok {
				if to, has := r.deref[k.symbol.ID]; has {
					to.certain = k.certain
					return r.step(to, step)
				}
				return rustType{}
			}
			f.certain = k.certain
			return f
		case isMethod:
			list, _ := r.find(k, method)
			if len(list) == 0 || k.pointer && slices.Contains(rustOwn, method) {
				if slices.Contains(rustOwn, method) {
					return t
				}
				return rustType{}
			}
			for _, m := range list {
				if m.symbol.Returns != list[0].symbol.Returns {
					return rustType{}
				}
			}
			return rustType{r.home[list[0].symbol.ID], list[0].symbol.Returns, k.certain}
		}
		return rustType{}
	}
	switch {
	case k.std == "Async":
		if step == "await" {
			return arg(0)
		}
	case k.std == "Option" || k.std == "Result":
		if step == "?" || isMethod && slices.Contains(rustUnwrap, method) || step == "each" {
			return arg(0)
		}
		if method == "ok" || method == "take" {
			return wrap("Option", 0)
		}
		if isMethod && slices.Contains(rustSame, method) && !strings.Contains(method, "iter") {
			return rustType{k.in, k.std + "<" + strings.Join(k.args, ",") + ">", k.certain}
		}
		if strings.Contains(method, "iter") {
			return wrap("Iter", 0)
		}
	case k.std == "LockResult":
		if step == "?" || step == "await" || isMethod && slices.Contains(rustUnwrap, method) {
			return arg(0)
		}
	case slices.Contains(rustLocks, k.std):
		switch method {
		case "lock", "read", "write", "try_lock", "into_inner", "get_mut", "lock_owned", "blocking_lock":
			return wrap("LockResult", 0)
		case "borrow", "borrow_mut":
			return arg(0)
		}
	case slices.Contains(rustLists, k.std):
		switch {
		case step == "[]" || step == "each":
			return arg(0)
		case isMethod && slices.Contains(rustPick, method):
			if method == "remove" && k.std == "Vec" {
				return arg(0)
			}
			return wrap("Option", 0)
		case isMethod && slices.Contains(rustSame, method):
			return wrap("Iter", 0)
		}
	case slices.Contains(rustMaps, k.std):
		switch method {
		case "get", "get_mut", "remove", "insert":
			return wrap("Option", 1)
		case "values", "values_mut", "into_values":
			return wrap("Iter", 1)
		}
		if step == "[]" {
			return arg(1)
		}
	}
	return rustType{}
}

// origin follows the notation of the analyzer to the type of a value.
func (r *rustResolver) origin(m *rustModule, text string) rustType {
	steps := strings.Split(text, "|")
	kind, name, _ := strings.Cut(steps[0], ":")
	var t rustType
	switch kind {
	case "type":
		t = rustType{m, name, true}
	case "call":
		list, f := r.function(m, name)
		if len(list) == 1 {
			t = rustType{r.home[list[0].symbol.ID], list[0].symbol.Returns, f.certain}
		} else if types := f.kept(func(s domain.Symbol) bool { return s.Kind.IsType() }); len(list) == 0 && len(types) == 1 {
			t = rustType{r.home[types[0].ID], types[0].Name, f.certain}
		}
	case "path":
		f := r.follow(m, name, 0, map[string]bool{})
		if types := f.kept(func(s domain.Symbol) bool { return s.Kind.IsType() }); len(types) == 1 {
			t = rustType{r.home[types[0].ID], types[0].Name, f.certain}
		} else if s, ok := r.statics[m][name]; ok {
			t = s
		}
	}
	for _, step := range steps[1:] {
		if t.text == "" {
			return rustType{}
		}
		t = r.step(t, step)
	}
	return t
}

// --- Methods ------------------------------------------------------------------

// find returns the methods of a type with a name. Methods of the type itself
// win over those of its traits.
func (r *rustResolver) find(k rustKnown, name string) ([]rustMethod, bool) {
	id := k.symbol.ID
	var own, traits []rustMethod
	for _, m := range r.methods[id][name] {
		if m.trait == 0 {
			own = append(own, m)
		} else {
			traits = append(traits, m)
		}
	}
	if len(own) > 0 {
		return own, true
	}
	if len(traits) > 0 {
		return traits, true
	}
	seen := map[int64]bool{id: true}
	queue := slices.Clone(r.traits[id])
	var out []rustMethod
	for len(queue) > 0 {
		at := queue[0]
		queue = queue[1:]
		if seen[at] {
			continue
		}
		seen[at] = true
		for _, m := range r.methods[at][name] {
			if m.trait == 0 {
				out = append(out, rustMethod{m.symbol, at})
			}
		}
		queue = append(queue, r.traits[at]...)
	}
	return out, true
}

// function resolves a path in a call: a function, or a method by its type.
func (r *rustResolver) function(m *rustModule, name string) ([]rustMethod, rustFound) {
	f := r.follow(m, name, 0, map[string]bool{})
	functions := f.kept(func(s domain.Symbol) bool { return s.Kind == domain.KindFunction })
	if len(functions) > 0 {
		out := make([]rustMethod, len(functions))
		for i, s := range functions {
			out[i] = rustMethod{symbol: s}
		}
		return out, f
	}
	cut := strings.LastIndex(name, "::")
	if cut < 0 || len(f.symbols) > 0 && !f.variant {
		return nil, f
	}
	k, ok := r.settle(r.bound(rustType{m, name[:cut], true}, name[cut+2:]))
	if !ok || k.symbol.ID == 0 {
		return nil, f
	}
	list, _ := r.find(k, name[cut+2:])
	if len(list) == 0 {
		if !f.variant {
			f = rustFound{external: r.outside[k.symbol.ID] || slices.Contains(rustDerived, name[cut+2:])}
		}
		return nil, f
	}
	return list, rustFound{certain: k.certain}
}

var (
	// Methods that derived or common traits give to a type.
	rustDerived = strings.Fields("clone fmt eq ne cmp partial_cmp hash default into try_into from try_from to_string to_owned borrow borrow_mut as_ref as_mut type_id serialize deserialize parse into_iter map filter collect next iter boxed read write flush poll")
	rustPrelude = strings.Fields("Some Ok Err None Box String Vec Option Result Default drop From Into Iterator ToString Clone")
)

func (r *rustResolver) relations() []relation {
	var list []domain.Symbol
	for _, s := range r.input.Symbols {
		if s.Language == "rust" {
			list = append(list, s)
		}
	}
	return declaredBases(list, func(s domain.Symbol) (out []typeRef) {
		for _, id := range r.traits[s.ID] {
			out = append(out, typeRef{id, !r.unsure[[2]int64{s.ID, id}]})
		}
		return out
	})
}

func (r *rustResolver) importTarget(file domain.FileMeta, imp domain.ImportRecord) (string, int64) {
	m := r.modules[rustPlace(file.ID, imp.ImportedName)]
	if m == nil {
		return imp.RawPath, 0
	}
	f := r.follow(m, imp.RawPath, 0, map[string]bool{})
	switch {
	case !f.certain:
	case len(f.symbols) > 0:
		for _, s := range f.symbols {
			if s.FileID != f.symbols[0].FileID {
				return imp.RawPath, 0
			}
		}
		return imp.RawPath, f.symbols[0].FileID
	case len(f.modules) == 1:
		return imp.RawPath, f.modules[0].file
	}
	return imp.RawPath, 0
}

func (r *rustResolver) guess(name, reason string) verdict {
	if list := r.byName[name]; len(list) == 1 && !slices.Contains(rustDerived, name) {
		return probable(list[0], "unique_method_name")
	}
	return unresolved(reason)
}

func (r *rustResolver) call(file domain.FileMeta, _ domain.Symbol, call domain.CallSite) verdict {
	name := call.Callee[strings.LastIndexAny(call.Callee, ".:")+1:]
	switch call.Binding {
	case domain.BindingFunctionValue:
		return unresolved("function_value")
	case domain.BindingValue:
		return r.guess(name, "unknown_receiver_type")
	}
	inline, hint, _ := strings.Cut(call.Hint, "|")
	m := r.modules[rustPlace(file.ID, inline)]
	if m == nil {
		return unresolved("unknown_binding")
	}
	var v verdict
	if target, ok := strings.CutPrefix(hint, "target:"); ok {
		v = r.path(file, m, target)
	} else {
		v = r.method(m, hint, name)
	}
	if call.Binding == domain.BindingAmbiguous {
		for i := range v.targets {
			v.targets[i].confidence = domain.ConfidenceProbable
		}
	}
	return v
}

func (r *rustResolver) path(file domain.FileMeta, m *rustModule, target string) verdict {
	list, f := r.function(m, target)
	if len(list) == 0 {
		types := f.kept(func(s domain.Symbol) bool { return s.Kind.IsType() })
		switch {
		case len(types) == 1 && types[0].Kind != domain.KindInterface:
			if f.certain {
				return confirmed(types[0], "object_created")
			}
			return probable(types[0], "object_created")
		case f.external:
			return external()
		case slices.Contains(rustPrelude, strings.Split(target, "::")[0]):
			return builtin("builtin")
		}
		if cut := strings.LastIndex(target, "::"); cut > 0 {
			if k, ok := r.settle(rustType{m, target[:cut], true}); ok && k.symbol.ID == 0 {
				return external()
			}
		}
		return unresolved("target_not_found")
	}
	if len(list) == 1 && list[0].symbol.Kind == domain.KindMethod && r.inTrait(list[0].symbol) {
		return r.dispatched(list[0], f.certain, strings.HasPrefix(target, "dyn ") || r.namesTrait(m, target))
	}
	reason := "imported_call"
	if list[0].symbol.FileID == file.ID {
		reason = "same_file_call"
	}
	return rustVerdict(list, f.certain, reason)
}

// namesTrait reports whether a path such as Store::put names a trait.
func (r *rustResolver) namesTrait(m *rustModule, target string) bool {
	k, ok := r.settle(rustType{m, target[:max(0, strings.LastIndex(target, "::"))], true})
	return ok && k.trait
}

func (r *rustResolver) inTrait(s domain.Symbol) bool { return len(s.Bases) == 2 && s.Bases[0] == "" }

func rustVerdict(list []rustMethod, certain bool, reason string) verdict {
	var v verdict
	for _, m := range list {
		c := domain.ConfidenceProbable
		if len(list) == 1 && certain {
			c = domain.ConfidenceConfirmed
		} else if len(list) > 1 {
			reason = "several_versions"
		}
		v.targets = append(v.targets, target{m.symbol, c, reason})
	}
	return v
}

// dispatched resolves a method that a trait declares. When only the trait is
// known, every implementation may run.
func (r *rustResolver) dispatched(m rustMethod, certain, open bool) verdict {
	if !open {
		return rustVerdict([]rustMethod{m}, certain, "trait_default_call")
	}
	trait := m.trait
	if trait == 0 && m.symbol.ParentSymbolID != nil {
		trait = *m.symbol.ParentSymbolID
	}
	others := r.impls[trait][m.symbol.Name]
	c := domain.ConfidenceProbable
	if certain && (m.symbol.Abstract || len(others) == 0) {
		c = domain.ConfidenceConfirmed
	}
	first, other := "abstract_method_call", "implementing_method"
	if !m.symbol.Abstract {
		first, other = "overridden_method", "overriding_method"
		if len(others) == 0 {
			first = "declared_type_call"
		}
	}
	v := verdict{targets: []target{{m.symbol, c, first}}}
	for _, o := range others {
		v.targets = append(v.targets, target{o, domain.ConfidenceProbable, other})
	}
	return v
}

func (r *rustResolver) method(m *rustModule, hint, name string) verdict {
	t := r.bound(r.origin(m, hint), name)
	for range 6 {
		k, ok := r.settle(t)
		switch {
		case !ok:
			return r.guess(name, "unknown_receiver_type")
		case k.symbol.ID == 0:
			if k.std == "LockResult" && !slices.Contains(rustUnwrap, name) { // Some locks give the value directly.
				t = rustType{k.in, k.args[0], false}
				continue
			}
			return external()
		case k.pointer && slices.Contains(rustOwn, name):
			return external()
		}
		list, _ := r.find(k, name)
		if len(list) == 0 {
			if to, ok := r.deref[k.symbol.ID]; ok {
				to.certain = k.certain
				t = to
				continue
			}
			if slices.Contains(rustDerived, name) || r.outside[k.symbol.ID] {
				return external()
			}
			for _, s := range r.byName[name] {
				if s.ParentSymbolID != nil && r.blanket[*s.ParentSymbolID] {
					return probable(s, "trait_for_every_type")
				}
			}
			return unresolved("not_found_in_class_hierarchy")
		}
		if len(list) == 1 && r.inTrait(list[0].symbol) {
			return r.dispatched(list[0], k.certain, k.trait)
		}
		return rustVerdict(list, k.certain, "declared_type_call")
	}
	return unresolved("unknown_receiver_type")
}
