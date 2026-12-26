package graph

import (
	"fmt"
	"sort"
	"strings"

	"repomind/internal/domain"
)

const maxUnresolvedCalls = 100

// WithCallSites adds the calls that could not be linked, and the number of
// files that could not be parsed, so impact reports can state what is missing.
func (g *Graph) WithCallSites(calls []domain.CallSite, unparsedFiles int) *Graph {
	g.unresolved = nil
	for _, c := range calls {
		if c.Resolution == domain.CallUnresolved {
			g.unresolved = append(g.unresolved, c)
		}
	}
	g.unparsedFiles = unparsedFiles
	return g
}

// addCallSites completes a report with evidence that is not a path between two
// symbols. nodes holds the targets followed by the confirmed results.
func (g *Graph) addCallSites(report *domain.ImpactReport, nodes []int64, targets int) {
	report.FileScopeCallers = make([]domain.ImpactCallSite, 0)
	report.UnresolvedCalls = make([]domain.ImpactCallSite, 0)
	downstream := report.Direction == "downstream"

	if downstream {
		for _, id := range nodes {
			callee := pathNode(g.symbols[id])
			for _, e := range g.fileScope[id] {
				report.FileScopeCallers = append(report.FileScopeCallers, domain.ImpactCallSite{
					File: e.SrcFile, Line: e.Line, Col: e.Col, Callee: g.symbols[id].Name,
					MayCall: &callee, Confidence: e.Confidence, Reason: e.Reason,
				})
			}
		}
		report.UnresolvedCalls = g.callsNaming(nodes, targets)
	} else {
		report.UnresolvedCalls = g.callsFrom(nodes)
	}
	report.UnresolvedTotal = len(report.UnresolvedCalls)
	if report.UnresolvedTotal > maxUnresolvedCalls {
		report.UnresolvedCalls = report.UnresolvedCalls[:maxUnresolvedCalls]
	}

	confirmedFileScope := false
	for _, c := range report.FileScopeCallers {
		confirmedFileScope = confirmedFileScope || c.Confidence == domain.ConfidenceConfirmed
	}
	switch {
	case len(report.Direct) > 0 || confirmedFileScope:
		report.Outcome = domain.ImpactFound
	case len(report.ProbablePaths) > 0 || len(report.FileScopeCallers) > 0 || report.UnresolvedTotal > 0:
		report.Outcome = domain.ImpactPossible
	default:
		report.Outcome = domain.ImpactNoneFound
	}
	report.Limitations = g.limitations(*report, downstream)
}

// callsNaming finds unresolved calls whose name matches one of nodes, listing
// matches for the targets first.
func (g *Graph) callsNaming(nodes []int64, targets int) []domain.ImpactCallSite {
	byName := make(map[string]int64)
	rank := make(map[int64]int, len(nodes))
	for i, id := range nodes {
		rank[id] = i
		sym := g.symbols[id]
		names := []string{sym.Name}
		if sym.Name == "__init__" && sym.ParentSymbolID != nil {
			// Constructors are called through the class name.
			names = append(names, g.symbols[*sym.ParentSymbolID].Name)
		}
		for _, name := range names {
			key := sym.Language + "\x00" + name
			if _, taken := byName[key]; !taken {
				byName[key] = id
			}
		}
	}
	type match struct {
		rank int
		site domain.ImpactCallSite
	}
	var matches []match
	for _, c := range g.unresolved {
		name := c.Callee[strings.LastIndex(c.Callee, ".")+1:]
		id, ok := byName[c.Language+"\x00"+name]
		if !ok {
			continue
		}
		site := g.callSite(c)
		node := pathNode(g.symbols[id])
		site.MayCall = &node
		matches = append(matches, match{rank[id], site})
	}
	sort.SliceStable(matches, func(i, j int) bool {
		a, b := matches[i], matches[j]
		if (a.rank < targets) != (b.rank < targets) {
			return a.rank < targets
		}
		if a.site.File != b.site.File {
			return a.site.File < b.site.File
		}
		return a.site.Line < b.site.Line
	})
	out := make([]domain.ImpactCallSite, 0, len(matches))
	for _, m := range matches {
		out = append(out, m.site)
	}
	return out
}

func (g *Graph) callsFrom(nodes []int64) []domain.ImpactCallSite {
	from := make(map[int64]bool, len(nodes))
	for _, id := range nodes {
		from[id] = true
	}
	out := make([]domain.ImpactCallSite, 0)
	for _, c := range g.unresolved {
		if c.EnclosingSymbolID != nil && from[*c.EnclosingSymbolID] {
			out = append(out, g.callSite(c))
		}
	}
	return out
}

func (g *Graph) callSite(c domain.CallSite) domain.ImpactCallSite {
	site := domain.ImpactCallSite{File: c.File, Line: c.Line, Col: c.Col, Callee: c.Callee, Reason: c.ResolutionReason}
	if c.EnclosingSymbolID != nil {
		caller := pathNode(g.symbols[*c.EnclosingSymbolID])
		site.Caller = &caller
	}
	return site
}

func (g *Graph) limitations(report domain.ImpactReport, downstream bool) []string {
	var out []string
	if downstream && report.Outcome == domain.ImpactNoneFound {
		out = append(out, "No callers were found. This is not proof that a change is safe.")
	}
	if n := report.UnresolvedTotal; n > 0 {
		text := "%d unresolved call(s) share a name with these symbols and may reach them. Review them manually."
		if !downstream {
			text = "%d call(s) made by these symbols could not be resolved."
		}
		out = append(out, fmt.Sprintf(text, n))
		if n > len(report.UnresolvedCalls) {
			out = append(out, fmt.Sprintf("Only the first %d unresolved calls are listed.", len(report.UnresolvedCalls)))
		}
	}
	if downstream && report.RelatedTestsTotal == 0 && len(report.FileScopeCallers)+report.ScannedNodes > 0 {
		out = append(out, "No test was found that leads to these symbols through calls. A test may still cover them, for example through a server or a callback.")
	}
	if report.Truncated {
		out = append(out, "The traversal reached its size limit, so results are incomplete.")
	}
	if g.unparsedFiles > 0 {
		out = append(out, fmt.Sprintf("%d file(s) could not be read or parsed and are not covered.", g.unparsedFiles))
	}
	return append(out, "Only direct calls and base types are tracked. Uses of a type in fields, parameters and variables, functions passed as values (callbacks, route handlers), reflection and calls from other languages are not.")
}
