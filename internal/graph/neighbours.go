package graph

import "repomind/internal/domain"

// Neighbours returns the relationships that lead to a symbol and from it.
func (g *Graph) Neighbours(id int64) (in, out []domain.Edge) { return g.in[id], g.out[id] }

// InTest reports whether a symbol is code of a test.
func (g *Graph) InTest(s domain.Symbol) bool { return g.inTest(s) }

// Symbols calls fn for every symbol, in no fixed order.
func (g *Graph) Symbols(fn func(domain.Symbol)) {
	for _, s := range g.symbols {
		fn(s)
	}
}
