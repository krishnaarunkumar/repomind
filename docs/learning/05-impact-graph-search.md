# 5. Impact, graph and search

## Concept

Symbols are dots, calls are arrows. A type that extends or implements another one is an arrow too. Together they form a **directed graph**. "Who is affected if I change `addTax`?"
means: follow the arrows backwards from `addTax`.

We use **breadth-first search** (BFS): first everything one step away, then two steps, like ripples in water. The first
time BFS reaches a dot is by a shortest path, which is the easiest one for a person to check.

## How it is built

- [`Build`](../../internal/graph/graph.go) makes two maps from the edges: `out` (what I call) and `in` (who calls me).
- [`bfs`](../../internal/graph/graph.go) is the search.
- [`ImpactOf`](../../internal/graph/graph.go) runs it twice and builds the report. It accepts several targets, for a change of many
  functions. [`Impact`](../../internal/graph/graph.go) is the same for one.
- [`relatedTests`](../../internal/graph/tests.go) picks the tests among the results ([module 9](09-git-changes.md)).
- [`addCallSites`](../../internal/graph/evidence.go) adds what is not an arrow between two symbols: calls at file level and
  unresolved calls. It also sets the outcome.
- [`Subgraph`](../../internal/graph/graph.go) selects the part that the graph page draws.
- [`Searcher`](../../internal/search/searcher.go) ranks search results.

`service.Impact` loads the data and calls this module. The module itself has no database access.

| Direction | Question | Follows |
| --- | --- | --- |
| `downstream` | Who is affected? | Callers and derived types |
| `upstream` | What does it rely on? | Callees and base types |

## Walkthrough: the impact of `addTax`

Edges in the example, all confirmed: `Total → addTax`, `main → Total`, `TestTotal → Total`.

| Step | Queue | Found |
| --- | --- | --- |
| Start | addTax | |
| Take addTax | Total | Total, distance 1 |
| Take Total | main, TestTotal | both, distance 2 |
| Take both | (empty) | nothing calls them |

**Report:** `Total` is direct, `main` and `TestTotal` are transitive. The outcome is `found`. `TestTotal` is also listed as a
related test.

## Walkthrough: the impact of `SMS.Notify`

`Announce` calls `Notify` through an interface, so `Announce → SMS.Notify` is only probable. `main → Announce` is confirmed.

- **First search, confirmed edges only:** nothing. The probable edge is skipped.
- **Second search, all edges:** `Announce` at distance 1, `main` at distance 2.

**Report:** both are only in the second result, so they go to **probable paths**. The outcome is `possible`.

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

- **The graph is loaded for every request.** Simple and always current. A comparison of gin with an older version (105 files) took
  about 0.2 seconds on our development computer. Much larger repositories will need a cache or narrower queries.
- **Uses of a type are not followed.** A function that only has a type as a parameter does not appear when the type changes.
- **Limits:** depth 12 and 1,000 symbols. The report says when it was cut off.
- **Search is by letters, not by meaning.** "authentication" does not find `login`. [Context packs](10-context-packs.md) know some such pairs.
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
2. The impact of the interface `Notifier` lists `Email` and `SMS`, although neither calls it. Why?
3. A is called by B through a confirmed edge, and B by C through a probable one. Where does C appear?

## Exercises

1. Ask for the impact of `addTax` with depth 1. Predict the number of direct and probable results.
2. By hand, run BFS downstream from `Report.load` with the edges `run → load` (confirmed) and `build → run` (confirmed).
   Check with the dashboard.
3. In `bfs`, change `if confirmedOnly &&` to `if false && confirmedOnly &&`. Which test fails, and why does this matter to
   a user? Undo it.

<details><summary>Answers</summary>

**Check yourself.** (1) `none_found`, with "This is not proof that a change is safe." (2) They implement it. If the
interface asks for another method, they have to change. (3) In probable paths, at distance 2.

**Exercise 1.** One direct, no probable. `main` is two steps away. The related test is missing too, for the same reason.

**Exercise 2.** `run` at distance 1 (direct), `build` at distance 2 (transitive), both confirmed.

**Exercise 3.** `TestImpactDownstreamConfirmedAndUncertain`. Guesses would be shown as confirmed impact.
</details>
