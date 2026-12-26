# 5. Impact, graph and search

## Concept

Symbols are dots, calls are arrows. Together they form a **directed graph**. "Who is affected if I change `addTax`?"
means: follow the arrows backwards from `addTax`.

We use **breadth-first search** (BFS): first everything one step away, then two steps, like ripples in water. The first
time BFS reaches a dot is by a shortest path, which is the easiest one for a person to check.

## How it is built

- [`Build`](../../internal/graph/graph.go) makes two maps from the edges: `out` (what I call) and `in` (who calls me).
- [`bfs`](../../internal/graph/graph.go) is the search.
- [`Impact`](../../internal/graph/graph.go) runs it twice and builds the report.
- [`addCallSites`](../../internal/graph/evidence.go) adds what is not an arrow between two symbols: calls at file level and
  unresolved calls. It also sets the outcome.
- [`Subgraph`](../../internal/graph/graph.go) selects the part that the graph page draws.
- [`Searcher`](../../internal/search/searcher.go) ranks search results.

`service.Impact` loads the data and calls this module. The module itself has no database access.

| Direction | Question | Follows |
| --- | --- | --- |
| `downstream` | Who is affected? | Callers |
| `upstream` | What does it rely on? | Callees |

## Walkthrough: the impact of `addTax`

Edges in the example: `Total → addTax` confirmed, `main → Total` probable.

**First search, confirmed edges only**

| Step | Queue | Found |
| --- | --- | --- |
| Start | addTax | |
| Take addTax | Total | Total, distance 1 |
| Take Total | (empty) | `main` is behind a probable edge, so it is skipped |

**Second search, all edges:** Total at distance 1, main at distance 2.

**Report:** `Total` is direct. `main` is only in the second result, so it goes to **probable paths**. The outcome is
`found`, because there is a confirmed direct caller.

A path is as strong as its weakest edge: one probable edge makes everything behind it probable.

### Outcomes

| Outcome | When |
| --- | --- |
| `found` | At least one confirmed direct result, or a confirmed call at file level |
| `possible` | Only probable paths, probable file-level calls or unresolved calls |
| `none_found` | Nothing. The report says that this is not proof of safety |

### Search

[`Search`](../../internal/search/searcher.go) combines PostgreSQL full-text search with substring search, then adds points:
1000 for the exact name, 300 for a prefix, 120 for part of the name, 60 for part of the qualified name.
[`repomind_words`](../../migrations/0001_init.sql) splits `formFile` into words, so "file" finds it.

Searching the example for `cart` gives `Cart` (about 1001), `NewCart` (121), then `Total` and `subtotal` (60), which
match through their qualified names.

## Demonstration

Open **Impact analysis** for `addTax` and draw the two searches on a board. Then open `NewCart`: it is also called at
file level, by `var Default`, which runs when the package loads.

## Trade-offs, limits and failures

- **The graph is loaded for every request.** Simple and always current, but slow: an impact report for gin (92 files, 1,184
  symbols) took about 0.65 seconds on our development computer. Larger repositories will need a cache or narrower queries.
- **Limits:** depth 12 and 1,000 symbols. The report says when it was cut off.
- **Search is by letters, not by meaning.** "authentication" does not find `login`. That is planned.
- **Unresolved calls are matched by name**, so the list can include calls that have nothing to do with the target.

## Questions faculty may ask

**Why BFS and not depth-first search?**
Depth-first search may first reach a symbol by a long path. BFS gives the shortest path and the distance without extra
work.

**What is the complexity?**
O(V + E) for the search, with V symbols and E edges. Sorting neighbours adds a logarithmic factor.

**What about cycles, such as recursion?**
`visited` makes sure that each symbol is handled once, so the search ends.

**Why run it twice?**
With one search, a shorter probable path could hide a longer confirmed one, and the result would look weaker than it is.

**Why are results always in the same order?**
[`lessNode`](../../internal/graph/graph.go) sorts neighbours by file, line and ID. Go's maps have a random order, so
without sorting, two runs could differ.

## Check yourself

1. What is the impact of `main` in the example, and what does the report say?
2. Why is `Announce` with direction `upstream` only `possible`?
3. A is called by B through a confirmed edge, and B by C through a probable one. Where does C appear?

## Exercises

1. Ask for the impact of `addTax` with depth 1. Predict the number of direct and probable results.
2. By hand, run BFS downstream from `Report.load` with the edges `run → load` (confirmed) and `build → run` (confirmed).
   Check with the dashboard.
3. In `bfs`, change `if confirmedOnly &&` to `if false && confirmedOnly &&`. Which test fails, and why does this matter to
   a user? Undo it.

<details><summary>Answers</summary>

**Check yourself.** (1) `none_found`, with "This is not proof that a change is safe." (2) Its only call,
`n.Notify`, is an interface call that could not be resolved. (3) In probable paths, at distance 2.

**Exercise 1.** One direct, no probable. `main` is two steps away.

**Exercise 2.** `run` at distance 1 (direct), `build` at distance 2 (transitive), both confirmed.

**Exercise 3.** `TestImpactDownstreamConfirmedAndUncertain`. Guesses would be shown as confirmed impact.
</details>
