package graph

import (
	"context"
	"errors"
	"sort"
	"strconv"

	"repomind/internal/domain"
)

var (
	ErrSymbolNotFound   = errors.New("symbol not found")
	ErrInvalidDirection = errors.New("direction must be downstream or upstream")
)

type Graph struct {
	symbols map[int64]domain.Symbol
	out     map[int64][]domain.Edge
	in      map[int64][]domain.Edge

	fileScope     map[int64][]domain.Edge
	unresolved    []domain.CallSite
	unparsedFiles int
}

func Build(symbols []domain.Symbol, edges []domain.Edge) *Graph {
	g := &Graph{
		symbols: make(map[int64]domain.Symbol, len(symbols)),
		out:     make(map[int64][]domain.Edge),
		in:      make(map[int64][]domain.Edge),

		fileScope: make(map[int64][]domain.Edge),
	}
	for _, s := range symbols {
		// Resolver evidence is internal and not part of graph responses.
		s.Bases, s.Implements, s.AssignedAttributes, s.Rebound = nil, nil, nil, false
		g.symbols[s.ID] = s
	}
	for _, e := range edges {
		switch e.Kind {
		case domain.RelationCalls, domain.RelationInherits, domain.RelationImplements:
		default:
			continue
		}
		if e.DstSymbolID == nil {
			continue
		}
		if e.SrcSymbolID == nil {
			g.fileScope[*e.DstSymbolID] = append(g.fileScope[*e.DstSymbolID], e)
			continue
		}
		g.out[*e.SrcSymbolID] = append(g.out[*e.SrcSymbolID], e)
		g.in[*e.DstSymbolID] = append(g.in[*e.DstSymbolID], e)
	}
	return g
}

func (g *Graph) Symbol(id int64) (domain.Symbol, bool) {
	s, ok := g.symbols[id]
	return s, ok
}

func (g *Graph) reachability(ctx context.Context, direction string) (next map[int64][]edgeStep, rev bool) {
	next = make(map[int64][]edgeStep)
	rev = direction == "downstream"
	for src, list := range g.out {
		for _, e := range list {
			if rev {
				// Incoming edges are indexed by destination below.
				continue
			}
			next[src] = append(next[src], edgeStep{edge: e, node: *e.DstSymbolID})
		}
	}
	if rev {
		for dst, list := range g.in {
			for _, e := range list {
				next[dst] = append(next[dst], edgeStep{edge: e, node: *e.SrcSymbolID})
			}
		}
	}
	for k := range next {
		sort.SliceStable(next[k], func(i, j int) bool {
			ni, nj := g.symbols[next[k][i].node], g.symbols[next[k][j].node]
			return lessNode(ni, nj)
		})
	}
	return next, rev
}

type edgeStep struct {
	edge domain.Edge
	node int64
}

type bfsResult struct {
	order        []int64
	distance     map[int64]int
	parent       map[int64]int64
	parentEdge   map[int64]domain.Edge
	probableEdge map[int64]string
	truncated    bool
}

func (g *Graph) bfs(ctx context.Context, targets []int64, next map[int64][]edgeStep, confirmedOnly bool, maxDepth, maxNodes int) bfsResult {
	res := bfsResult{
		distance:     map[int64]int{},
		parent:       map[int64]int64{},
		parentEdge:   map[int64]domain.Edge{},
		probableEdge: map[int64]string{},
	}
	visited := make(map[int64]bool)
	queue := append([]int64{}, targets...)
	for _, id := range targets {
		visited[id], res.distance[id] = true, 0
	}
	for len(queue) > 0 {
		if ctx.Err() != nil {
			break
		}
		cur := queue[0]
		queue = queue[1:]
		if res.distance[cur] >= maxDepth {
			continue
		}
		for _, step := range next[cur] {
			if confirmedOnly && step.edge.Confidence != domain.ConfidenceConfirmed {
				continue
			}
			if visited[step.node] {
				continue
			}
			visited[step.node] = true
			res.distance[step.node] = res.distance[cur] + 1
			res.parent[step.node] = cur
			res.parentEdge[step.node] = step.edge
			if reason, ok := res.probableEdge[cur]; ok && reason != "" {
				res.probableEdge[step.node] = reason
			} else if step.edge.Confidence == domain.ConfidenceProbable {
				res.probableEdge[step.node] = step.edge.Reason
			}
			res.order = append(res.order, step.node)
			if len(res.order) >= maxNodes {
				res.truncated = true
				return res
			}
			queue = append(queue, step.node)
		}
	}
	return res
}

func (g *Graph) Impact(ctx context.Context, targetID int64, direction string, maxDepth, maxNodes int) (domain.ImpactReport, error) {
	target, ok := g.symbols[targetID]
	if !ok {
		return domain.ImpactReport{}, ErrSymbolNotFound
	}
	report, err := g.ImpactOf(ctx, []int64{targetID}, direction, maxDepth, maxNodes)
	node := pathNode(target)
	report.Target = &node
	return report, err
}

// ImpactOf reports what a change of all targets together can affect. The
// targets themselves are not part of the result.
func (g *Graph) ImpactOf(ctx context.Context, targets []int64, direction string, maxDepth, maxNodes int) (domain.ImpactReport, error) {
	for _, id := range targets {
		if _, ok := g.symbols[id]; !ok {
			return domain.ImpactReport{}, ErrSymbolNotFound
		}
	}
	if direction == "" {
		direction = "downstream"
	}
	if direction != "downstream" && direction != "upstream" {
		return domain.ImpactReport{}, ErrInvalidDirection
	}
	if maxDepth <= 0 {
		maxDepth = 5
	}
	if maxDepth > 12 {
		maxDepth = 12
	}
	if maxNodes <= 0 || maxNodes > 5000 {
		maxNodes = 1000
	}
	next, _ := g.reachability(ctx, direction)
	confirmed := g.bfs(ctx, targets, next, true, maxDepth, maxNodes)
	all := g.bfs(ctx, targets, next, false, maxDepth, maxNodes)

	report := domain.ImpactReport{
		Direction:     direction,
		MaxDepth:      maxDepth,
		Direct:        make([]domain.ImpactItem, 0),
		Transitive:    make([]domain.ImpactItem, 0),
		ProbablePaths: make([]domain.ImpactItem, 0),
		Truncated:     confirmed.truncated || all.truncated,
	}
	for _, id := range confirmed.order {
		item := g.impactItem(id, confirmed, domain.ConfidenceConfirmed, "")
		if item.Distance == 1 {
			report.Direct = append(report.Direct, item)
		} else {
			report.Transitive = append(report.Transitive, item)
		}
	}
	for _, id := range all.order {
		if _, ok := confirmed.distance[id]; ok {
			continue
		}
		reason := all.probableEdge[id]
		if reason == "" {
			reason = "path_contains_probable_edge"
		}
		report.ProbablePaths = append(report.ProbablePaths, g.impactItem(id, all, domain.ConfidenceProbable, reason))
	}
	report.ScannedNodes = len(report.Direct) + len(report.Transitive) + len(report.ProbablePaths)
	report.RelatedTests = make([]domain.RelatedTest, 0)
	if direction == "downstream" {
		report.RelatedTests = g.relatedTests(targets, confirmed, all)
	}
	report.RelatedTestsTotal = len(report.RelatedTests)
	report.RelatedTests = report.RelatedTests[:min(len(report.RelatedTests), maxRelatedTests)]
	g.addCallSites(&report, append(append([]int64{}, targets...), confirmed.order...), len(targets))
	return report, nil
}

func (g *Graph) impactItem(id int64, res bfsResult, confidence domain.Confidence, reason string) domain.ImpactItem {
	sym := g.symbols[id]
	if reason == "" {
		if e, ok := res.parentEdge[id]; ok {
			reason = e.Reason
		}
	}
	return domain.ImpactItem{
		Symbol: sym, File: sym.File, Line: sym.StartLine,
		Distance: res.distance[id], Path: g.buildPath(id, res.parent),
		Confidence: confidence, Reason: reason, Test: g.inTest(sym),
	}
}

func (g *Graph) buildPath(id int64, parent map[int64]int64) []domain.ImpactPathNode {
	var ids []int64
	for cur := id; ; {
		ids = append(ids, cur)
		prev, ok := parent[cur]
		if !ok {
			break
		}
		cur = prev
	}
	for i, j := 0, len(ids)-1; i < j; i, j = i+1, j-1 {
		ids[i], ids[j] = ids[j], ids[i]
	}
	out := make([]domain.ImpactPathNode, 0, len(ids))
	for _, nodeID := range ids {
		out = append(out, pathNode(g.symbols[nodeID]))
	}
	return out
}

func pathNode(s domain.Symbol) domain.ImpactPathNode {
	return domain.ImpactPathNode{SymbolID: s.Key, QualifiedName: s.QualifiedName, File: s.File, Line: s.StartLine}
}

func (g *Graph) Subgraph(ctx context.Context, rootID int64, depth int, confidence string, limit int) (domain.GraphData, error) {
	if depth <= 0 {
		depth = 1
	}
	if depth > 6 {
		depth = 6
	}
	if limit <= 0 || limit > 400 {
		limit = 160
	}
	if confidence == "" {
		confidence = "all"
	}
	if confidence != "all" && confidence != "confirmed" && confidence != "probable" {
		return domain.GraphData{}, errors.New("confidence must be all, confirmed or probable")
	}
	allow := func(e domain.Edge) bool {
		return confidence == "all" || string(e.Confidence) == confidence
	}
	include := make(map[int64]bool)
	data := domain.GraphData{Nodes: make([]domain.GraphNode, 0), Edges: make([]domain.GraphEdge, 0)}
	if rootID != 0 {
		if _, ok := g.symbols[rootID]; !ok {
			return data, ErrSymbolNotFound
		}
		data.Root = g.symbols[rootID].Key
		include[rootID] = true
		visited := map[int64]bool{rootID: true}
		distance := map[int64]int{rootID: 0}
		queue := []int64{rootID}
		for len(queue) > 0 && !data.Truncated {
			if ctx.Err() != nil {
				break
			}
			cur := queue[0]
			queue = queue[1:]
			if distance[cur] >= depth {
				continue
			}
			var neighbors []int64
			for _, e := range g.in[cur] {
				if allow(e) && e.SrcSymbolID != nil {
					neighbors = append(neighbors, *e.SrcSymbolID)
				}
			}
			for _, e := range g.out[cur] {
				if allow(e) && e.DstSymbolID != nil {
					neighbors = append(neighbors, *e.DstSymbolID)
				}
			}
			sort.SliceStable(neighbors, func(i, j int) bool {
				return lessNode(g.symbols[neighbors[i]], g.symbols[neighbors[j]])
			})
			for _, nb := range neighbors {
				if visited[nb] {
					continue
				}
				visited[nb] = true
				include[nb] = true
				distance[nb] = distance[cur] + 1
				queue = append(queue, nb)
				if len(include) >= limit {
					data.Truncated = true
					break
				}
			}
		}
	} else {
		type ranked struct {
			id     int64
			degree int
		}
		all := make([]ranked, 0, len(g.symbols))
		for id := range g.symbols {
			all = append(all, ranked{id: id, degree: len(g.in[id]) + len(g.out[id])})
		}
		sort.Slice(all, func(i, j int) bool {
			if all[i].degree != all[j].degree {
				return all[i].degree > all[j].degree
			}
			return lessNode(g.symbols[all[i].id], g.symbols[all[j].id])
		})
		if len(all) > limit {
			data.Truncated = true
			all = all[:limit]
		}
		for _, r := range all {
			if len(g.in[r.id])+len(g.out[r.id]) == 0 && len(all) > limit/2 {
				continue
			}
			include[r.id] = true
		}
	}

	edgeSet := make(map[int64]domain.Edge)
	for id := range include {
		for _, e := range g.in[id] {
			if allow(e) && e.SrcSymbolID != nil && include[*e.SrcSymbolID] {
				edgeSet[e.ID] = e
			}
		}
		for _, e := range g.out[id] {
			if allow(e) && e.DstSymbolID != nil && include[*e.DstSymbolID] {
				edgeSet[e.ID] = e
			}
		}
	}
	edges := make([]domain.Edge, 0, len(edgeSet))
	for _, e := range edgeSet {
		edges = append(edges, e)
	}
	sort.Slice(edges, func(i, j int) bool { return edges[i].ID < edges[j].ID })
	inDeg := make(map[int64]int)
	outDeg := make(map[int64]int)
	for _, e := range edges {
		if e.SrcSymbolID != nil && e.DstSymbolID != nil {
			outDeg[*e.SrcSymbolID]++
			inDeg[*e.DstSymbolID]++
		}
	}
	ids := make([]int64, 0, len(include))
	for id := range include {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return lessNode(g.symbols[ids[i]], g.symbols[ids[j]]) })
	for _, id := range ids {
		s := g.symbols[id]
		data.Nodes = append(data.Nodes, domain.GraphNode{
			ID: s.Key, Label: s.Name, Kind: s.Kind,
			QualifiedName: s.QualifiedName, File: s.File, Line: s.StartLine,
			Language: s.Language, InDegree: inDeg[id], OutDegree: outDeg[id],
		})
	}
	for _, e := range edges {
		data.Edges = append(data.Edges, domain.GraphEdge{
			ID:     "e-" + strconv.FormatInt(e.ID, 10),
			Source: g.symbols[*e.SrcSymbolID].Key, Target: g.symbols[*e.DstSymbolID].Key,
			Kind: e.Kind, Confidence: e.Confidence, Reason: e.Reason, File: e.SrcFile, Line: e.Line,
		})
	}
	return data, nil
}

func lessNode(a, b domain.Symbol) bool {
	if a.File != b.File {
		return a.File < b.File
	}
	if a.StartLine != b.StartLine {
		return a.StartLine < b.StartLine
	}
	return a.ID < b.ID
}
