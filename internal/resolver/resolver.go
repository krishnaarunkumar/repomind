// Package resolver links call sites and imports to the symbols they refer to.
//
// An edge is confirmed only when the analyzer established what the called name
// is bound to and exactly one declaration fits. Plausible matches without that
// evidence are probable. Everything else is recorded as an unresolved call
// site rather than guessed or dropped.
package resolver

import (
	"context"
	"strconv"
	"strings"

	"repomind/internal/domain"
)

type Input struct {
	ModulePath   string
	Files        []domain.FileMeta
	Symbols      []domain.Symbol
	Imports      []domain.ImportRecord
	Calls        []domain.CallSite
	Exports      map[int64][]domain.Export
	Values       map[int64][]domain.Value
	JSProjects   []domain.JSProject
	RustPackages []domain.RustPackage
}

type Resolver interface {
	Resolve(ctx context.Context, input Input) (domain.Resolution, error)
}

type StaticResolver struct{}

func New() *StaticResolver { return &StaticResolver{} }

// target is one symbol a call may reach.
type target struct {
	symbol     domain.Symbol
	confidence domain.Confidence
	reason     string
}

// verdict is a language resolver's answer for one call site. With no targets,
// resolution and reason explain why.
type verdict struct {
	targets    []target
	resolution domain.CallResolution
	reason     string
}

func confirmed(sym domain.Symbol, reason string) verdict {
	return verdict{targets: []target{{sym, domain.ConfidenceConfirmed, reason}}}
}

func probable(sym domain.Symbol, reason string) verdict {
	return verdict{targets: []target{{sym, domain.ConfidenceProbable, reason}}}
}

func unresolved(reason string) verdict {
	return verdict{resolution: domain.CallUnresolved, reason: reason}
}

func external() verdict {
	return verdict{resolution: domain.CallExternal, reason: "external_dependency"}
}

func builtin(reason string) verdict {
	return verdict{resolution: domain.CallBuiltin, reason: reason}
}

type languageResolver interface {
	// importTarget returns the imported name to record and the local file that
	// provides it, or zero when the import is external or not certain.
	importTarget(file domain.FileMeta, imp domain.ImportRecord) (string, int64)
	call(file domain.FileMeta, enclosing domain.Symbol, call domain.CallSite) verdict
	// relations returns how types build on each other, in a fixed order.
	relations() []relation
}

// relation says that a type extends or implements another one.
type relation struct {
	child, parent domain.Symbol
	certain       bool
	reason        string
}

// declaredBases turns the bases that the source names into relations.
func declaredBases(symbols []domain.Symbol, bases func(domain.Symbol) []typeRef) []relation {
	byID := make(map[int64]domain.Symbol, len(symbols))
	for _, s := range symbols {
		byID[s.ID] = s
	}
	var out []relation
	for _, s := range symbols {
		if !s.Kind.IsType() {
			continue
		}
		for _, b := range bases(s) {
			if parent, ok := byID[b.id]; ok && b.id != s.ID {
				out = append(out, relation{s, parent, b.certain, "declared_base"})
			}
		}
	}
	return out
}

type typeRef struct {
	id      int64
	certain bool
}

func (r *StaticResolver) Resolve(ctx context.Context, input Input) (domain.Resolution, error) {
	res := domain.Resolution{
		Edges: make([]domain.Edge, 0), ImportFiles: make(map[int64]int64),
		Calls: make(map[int64]domain.CallOutcome, len(input.Calls)), TotalCalls: len(input.Calls),
	}
	files := make(map[int64]domain.FileMeta, len(input.Files))
	for _, f := range input.Files {
		files[f.ID] = f
	}
	symbolsByID := make(map[int64]domain.Symbol, len(input.Symbols))
	for _, sym := range input.Symbols {
		symbolsByID[sym.ID] = sym
	}
	idx := newSymbolIndex(input.Symbols)
	js := newJSResolver(input) // One for both, because they import each other.
	clang := newClangResolver(input)
	languages := map[string]languageResolver{
		"go":         newGoResolver(input, idx, files),
		"python":     newPythonResolver(input, idx, files),
		"javascript": js,
		"typescript": js,
		"java":       newJavaResolver(input),
		"rust":       newRustResolver(input),
		"c":          clang,
		"cpp":        clang,
	}

	order := []languageResolver{languages["go"], languages["python"], js, languages["java"], languages["rust"], clang}

	seen := make(map[string]bool)
	addEdge := func(e domain.Edge) {
		key := edgeKey(e)
		if !seen[key] {
			seen[key] = true
			res.Edges = append(res.Edges, e)
		}
	}

	for _, imp := range input.Imports {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		f := files[imp.FileID]
		lang, ok := languages[f.Language]
		if !ok {
			continue
		}
		name, fileID := lang.importTarget(f, imp)
		if fileID != 0 {
			res.ImportFiles[imp.ID] = fileID
		}
		addEdge(domain.Edge{
			DstExternal: &name, Kind: domain.RelationImports,
			Confidence: domain.ConfidenceConfirmed, Reason: "explicit_import",
			FileID: f.ID, Line: imp.Line, Col: 1,
		})
	}

	for _, lang := range order {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		for _, rel := range lang.relations() {
			kind, confidence := domain.RelationInherits, domain.ConfidenceProbable
			if rel.parent.Kind == domain.KindInterface && rel.child.Kind != domain.KindInterface {
				kind = domain.RelationImplements
			}
			if rel.certain {
				confidence = domain.ConfidenceConfirmed
			}
			addEdge(domain.Edge{
				SrcSymbolID: &rel.child.ID, DstSymbolID: &rel.parent.ID, Kind: kind, Confidence: confidence, Reason: rel.reason,
				FileID: rel.child.FileID, Line: rel.child.StartLine, Col: 1,
			})
		}
	}

	for _, call := range input.Calls {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		f := files[call.FileID]
		lang, ok := languages[f.Language]
		if !ok {
			continue
		}
		var enclosing domain.Symbol
		if call.EnclosingSymbolID != nil {
			enclosing = symbolsByID[*call.EnclosingSymbolID]
		}
		v := lang.call(f, enclosing, call)
		if len(v.targets) == 0 {
			switch v.resolution {
			case domain.CallUnresolved:
				res.UnresolvedCalls++
			case domain.CallExternal:
				res.ExternalCalls++
			}
			res.Calls[call.ID] = domain.CallOutcome{Resolution: v.resolution, Reason: v.reason}
			continue
		}
		res.Calls[call.ID] = domain.CallOutcome{Resolution: domain.CallResolved, Reason: v.targets[0].reason}
		for _, t := range v.targets {
			dst := t.symbol.ID
			addEdge(domain.Edge{
				SrcSymbolID: call.EnclosingSymbolID, DstSymbolID: &dst,
				Kind: domain.RelationCalls, Confidence: t.confidence, Reason: t.reason,
				FileID: f.ID, Line: call.Line, Col: call.Col,
			})
		}
	}
	return res, nil
}

type symbolIndex struct {
	byQN   map[string][]domain.Symbol
	byName map[string][]domain.Symbol
}

func newSymbolIndex(symbols []domain.Symbol) symbolIndex {
	idx := symbolIndex{byQN: make(map[string][]domain.Symbol), byName: make(map[string][]domain.Symbol)}
	for _, sym := range symbols {
		idx.byQN[qnKey(sym.Language, sym.QualifiedName)] = append(idx.byQN[qnKey(sym.Language, sym.QualifiedName)], sym)
		idx.byName[qnKey(sym.Language, sym.Name)] = append(idx.byName[qnKey(sym.Language, sym.Name)], sym)
	}
	return idx
}

func qnKey(language, name string) string { return language + "\x00" + name }

// one returns the only declaration of qn, considering every kind, so a name
// declared twice never counts as known.
func (idx symbolIndex) one(language, qn string, kinds ...domain.SymbolKind) (domain.Symbol, bool) {
	list := idx.byQN[qnKey(language, qn)]
	if len(list) != 1 || !matchesKind(list[0].Kind, kinds) {
		return domain.Symbol{}, false
	}
	return list[0], true
}

func (idx symbolIndex) uniqueByName(language, name string, kinds ...domain.SymbolKind) (domain.Symbol, bool) {
	var found domain.Symbol
	count := 0
	for _, s := range idx.byName[qnKey(language, name)] {
		if matchesKind(s.Kind, kinds) {
			found = s
			count++
		}
	}
	return found, count == 1
}

// guess offers the only method or function with this name as a probable
// match for a receiver whose type is unknown.
func (idx symbolIndex) guess(language, name, reason string) verdict {
	if sym, ok := idx.uniqueByName(language, name, domain.KindMethod, domain.KindFunction); ok {
		return probable(sym, "unique_method_name")
	}
	return unresolved(reason)
}

func lastSegment(callee string) string {
	return callee[strings.LastIndex(callee, ".")+1:]
}

func matchesKind(kind domain.SymbolKind, kinds []domain.SymbolKind) bool {
	if len(kinds) == 0 {
		return true
	}
	for _, k := range kinds {
		if kind == k {
			return true
		}
	}
	return false
}

func edgeKey(e domain.Edge) string {
	src, dst := int64(0), int64(0)
	if e.SrcSymbolID != nil {
		src = *e.SrcSymbolID
	}
	if e.DstSymbolID != nil {
		dst = *e.DstSymbolID
	}
	ext := ""
	if e.DstExternal != nil {
		ext = *e.DstExternal
	}
	return strings.Join([]string{
		strconv.FormatInt(src, 10), strconv.FormatInt(dst, 10), ext, string(e.Kind), string(e.Confidence), e.Reason,
		strconv.FormatInt(e.FileID, 10), strconv.Itoa(e.Line), strconv.Itoa(e.Col),
	}, "|")
}
