package resolver

import (
	"sort"
	"strings"

	"repomind/internal/domain"
)

// maxImplementers limits how many implementations one interface call links to.
// All of them stay visible as types that implement the interface.
const maxImplementers = 50

// goImplementer is a type whose methods satisfy an interface.
type goImplementer struct {
	symbol  domain.Symbol
	certain bool
}

// goMethods is what the analyzer wrote about the methods of a type.
type goMethods struct {
	symbol  domain.Symbol
	partial bool // Something embedded is unknown.
	methods map[string]string
}

// matchInterfaces finds the types that satisfy each interface, as Go does: by
// the names and signatures of the methods.
func (r *goResolver) matchInterfaces(input Input) {
	r.implementers = make(map[string][]goImplementer)
	var interfaces []goMethods
	types := make(map[string][]goMethods) // By each method name.
	for _, f := range input.Files {
		if f.Language != "go" {
			continue
		}
		for _, v := range input.Values[f.ID] {
			kind, name, _ := strings.Cut(v.Name, " ")
			name, partial := strings.CutSuffix(name, "?")
			var symbol domain.Symbol
			for _, s := range r.idx.byQN[qnKey("go", name)] {
				if s.FileID == f.ID && s.Kind.IsType() {
					symbol = s
				}
			}
			if symbol.ID == 0 {
				continue
			}
			// A type that is declared again for another build is not certain.
			_, only := r.idx.one("go", name)
			m := goMethods{symbol: symbol, partial: partial || !only, methods: make(map[string]string)}
			for _, line := range strings.Split(v.Type, "\n") {
				method, signature, _ := strings.Cut(line, " ")
				m.methods[method] = signature
			}
			if kind == "interface" {
				interfaces = append(interfaces, m)
				continue
			}
			for method := range m.methods {
				types[method] = append(types[method], m)
			}
		}
	}
	for _, i := range interfaces {
		var rarest []goMethods
		first := true
		for method := range i.methods {
			if list := types[method]; first || len(list) < len(rarest) {
				rarest, first = list, false
			}
		}
		for _, t := range rarest {
			if ok, certain := t.satisfies(i); ok {
				r.implementers[i.symbol.QualifiedName] = append(r.implementers[i.symbol.QualifiedName], goImplementer{t.symbol, certain})
				r.related = append(r.related, relation{t.symbol, i.symbol, certain, "method_set_match"})
			}
		}
	}
	for _, s := range input.Symbols {
		if s.Language != "go" || !s.Kind.IsType() {
			continue
		}
		for _, base := range s.Bases {
			if parent, ok := r.idx.one("go", base); ok && parent.ID != s.ID {
				r.related = append(r.related, relation{s, parent, true, "embedded_type"})
			}
		}
	}
	sort.SliceStable(r.related, func(i, j int) bool {
		a, b := r.related[i], r.related[j]
		return a.child.ID < b.child.ID || a.child.ID == b.child.ID && a.parent.ID < b.parent.ID
	})
	for _, list := range r.implementers {
		sort.Slice(list, func(i, j int) bool { return list[i].symbol.ID < list[j].symbol.ID })
	}
}

func (t goMethods) satisfies(i goMethods) (ok, certain bool) {
	certain = !t.partial && !i.partial
	for method, want := range i.methods {
		got, has := t.methods[method]
		if !has {
			return false, false
		}
		if strings.Contains(want, "?") || strings.Contains(got, "?") {
			certain = false // A part of the signature is unknown.
		} else if got != want {
			return false, false
		}
	}
	return true, certain
}

func (r *goResolver) relations() []relation { return r.related }

// method finds the declaration of a method on a type or on what it embeds.
func (r *goResolver) method(owner domain.Symbol, name string, depth int) (domain.Symbol, bool) {
	if s, ok := r.idx.one("go", owner.QualifiedName+"."+name, domain.KindMethod); ok {
		return s, true
	}
	if depth > 0 {
		for _, base := range owner.Bases {
			if parent, ok := r.idx.one("go", base); ok {
				if s, ok := r.method(parent, name, depth-1); ok {
					return s, true
				}
			}
		}
	}
	return domain.Symbol{}, false
}

// interfaceCall links to the declaration in the interface. What runs is one of
// the implementations, so those are probable.
func (r *goResolver) interfaceCall(hint, name string) verdict {
	if hint == "" {
		return unresolved("interface_dispatch") // The interface has no name.
	}
	if !r.isLocal(hint) {
		return external()
	}
	v := r.declared(hint, "interface_method_call")
	if len(v.targets) == 0 {
		return v
	}
	list := r.implementers[strings.TrimSuffix(hint, "."+name)]
	if len(list) > maxImplementers {
		v.targets[0].reason = "interface_with_many_implementations"
		return v
	}
	seen := make(map[int64]bool)
	for _, t := range v.targets {
		seen[t.symbol.ID] = true
	}
	for _, t := range list {
		if m, ok := r.method(t.symbol, name, 8); ok && !seen[m.ID] {
			seen[m.ID] = true
			v.targets = append(v.targets, target{m, domain.ConfidenceProbable, "implementing_method"})
		}
	}
	return v
}
