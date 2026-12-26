package resolver

import (
	"slices"
	"strconv"
	"strings"

	"repomind/internal/domain"
)

// clangResolver links C and C++. Clang gives each declaration an identifier
// that is the same in every file, so what is left is finding the definition
// and the methods that may run in its place.
type clangResolver struct {
	files     map[string]int64
	byRef     map[string][]domain.Symbol
	byPlace   map[string][]domain.Symbol
	overrides map[string][]domain.Symbol // Methods by what they override.
	methods   map[string][]domain.Symbol
	types     []domain.Symbol
}

func newClangResolver(input Input) *clangResolver {
	r := &clangResolver{
		files: make(map[string]int64), byRef: make(map[string][]domain.Symbol), byPlace: make(map[string][]domain.Symbol),
		overrides: make(map[string][]domain.Symbol), methods: make(map[string][]domain.Symbol),
	}
	for _, f := range input.Files {
		if f.Language == "c" || f.Language == "cpp" {
			r.files[f.RelPath] = f.ID
		}
	}
	for _, s := range input.Symbols {
		if s.Language != "c" && s.Language != "cpp" {
			continue
		}
		r.byRef[s.Ref] = append(r.byRef[s.Ref], s)
		place := s.File + "|" + strconv.Itoa(s.StartLine)
		r.byPlace[place] = append(r.byPlace[place], s)
		if s.Kind.IsType() {
			r.types = append(r.types, s)
		}
		if s.Kind == domain.KindMethod {
			r.methods[s.Name] = append(r.methods[s.Name], s)
			for _, base := range s.Bases {
				r.overrides[base] = append(r.overrides[base], s)
			}
		}
	}
	return r
}

func (r *clangResolver) relations() []relation {
	return declaredBases(r.types, func(s domain.Symbol) (out []typeRef) {
		for _, base := range s.Bases {
			list := r.byRef[base]
			for _, b := range list {
				if base != "" && b.Kind.IsType() {
					out = append(out, typeRef{b.ID, len(list) == 1})
				}
			}
		}
		return out
	})
}

func (r *clangResolver) importTarget(_ domain.FileMeta, imp domain.ImportRecord) (string, int64) {
	if imp.ImportedName != "" {
		return imp.RawPath, r.files[imp.ImportedName]
	}
	return imp.RawPath, 0
}

// definition finds what usr|path|line names. The path is set when Clang had
// the definition in view. Otherwise the linker decides, and it accepts only
// one definition in a program.
func (r *clangResolver) definition(from string, ref []string) ([]domain.Symbol, bool) {
	if ref[1] != "" {
		var here []domain.Symbol
		for _, s := range r.byPlace[ref[1]+"|"+ref[2]] {
			if s.Ref == ref[0] {
				return []domain.Symbol{s}, true
			}
			here = append(here, s)
		}
		// A header that is read as C on its own has other identifiers.
		if len(here) == 1 && strings.Contains(ref[0], here[0].Name) {
			return here, true
		}
	}
	list := r.byRef[ref[0]]
	if len(list) < 2 {
		return list, true
	}
	// A repository can hold several programs. The nearest one is likely.
	best, score := list[0], -1
	for _, s := range list {
		if n := commonPrefix(s.File, from); n > score {
			best, score = s, n
		}
	}
	return []domain.Symbol{best}, false
}

// replacements lists the methods that may run instead of one that is virtual.
func (r *clangResolver) replacements(ref string) []domain.Symbol {
	var out []domain.Symbol
	seen := map[string]bool{ref: true}
	queue := []string{ref}
	for len(queue) > 0 {
		at := queue[0]
		queue = queue[1:]
		for _, s := range r.overrides[at] {
			if !slices.ContainsFunc(out, func(o domain.Symbol) bool { return o.ID == s.ID }) {
				out = append(out, s)
			}
			if !seen[s.Ref] {
				seen[s.Ref] = true
				queue = append(queue, s.Ref)
			}
		}
	}
	return out
}

func (r *clangResolver) call(file domain.FileMeta, _ domain.Symbol, call domain.CallSite) verdict {
	ref := strings.Split(call.Hint, "|")
	name := strings.TrimPrefix(call.Callee[strings.LastIndexAny(call.Callee, ".>:")+1:], "?")
	switch call.Binding {
	case domain.BindingBuiltin:
		return builtin("builtin")
	case domain.BindingFunctionValue:
		return unresolved("function_value")
	case domain.BindingValue:
		if list := r.methods[name]; len(list) == 1 {
			return probable(list[0], "unique_method_name")
		}
		return unresolved("unknown_receiver_type")
	case domain.BindingUnbound:
		// No declaration was seen. In C the linker would still connect the
		// name, unless a library provides it.
		if list := r.byRef["c:@F@"+name]; len(list) == 1 {
			return probable(list[0], "undeclared_function")
		}
		return unresolved("name_not_bound")
	}
	if len(ref) < 3 {
		return unresolved("unknown_binding")
	}
	var v verdict
	add := func(ref []string, reason string) bool { // Reports whether anything was found.
		if ref[0] == "" {
			return false
		}
		list, certain := r.definition(file.RelPath, ref)
		for _, s := range list {
			c := domain.ConfidenceConfirmed
			if !certain || call.Binding == domain.BindingAmbiguous {
				c = domain.ConfidenceProbable
			}
			v.targets = append(v.targets, target{s, c, reason})
		}
		return len(list) > 0
	}
	if len(ref) == 6 { // An object is made: the class, then its constructor.
		add(ref[3:], "object_created")
		add(ref[:3], "constructor_call")
		if len(v.targets) == 0 {
			return unresolved("declared_without_definition")
		}
		return v
	}
	if call.Binding != domain.BindingTyped {
		reason := "declared_function_call"
		if ref[1] == file.RelPath {
			reason = "same_file_call"
		}
		if !add(ref, reason) {
			return unresolved("declared_without_definition")
		}
		return v
	}
	add(ref, "declared_type_call")
	others := r.replacements(ref[0])
	if len(v.targets) > 0 {
		switch {
		case v.targets[0].symbol.Abstract:
			v.targets[0].reason = "abstract_method_call"
		case len(others) > 0:
			v.targets[0].confidence, v.targets[0].reason = domain.ConfidenceProbable, "overridden_method"
		}
	}
	for _, o := range others {
		reason := "overriding_method"
		if len(v.targets) > 0 && v.targets[0].symbol.Abstract {
			reason = "implementing_method"
		}
		v.targets = append(v.targets, target{o, domain.ConfidenceProbable, reason})
	}
	if len(v.targets) == 0 {
		return unresolved("declared_without_definition")
	}
	return v
}
