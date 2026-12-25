# RepoMind architecture

RepoMind is a single Go binary plus a static React dashboard. It indexes local Git repositories
into SQLite and serves a read-only HTTP API. Static analysis is deterministic; no target code is
executed or imported.

## Components and data flow

```text
React/TS dashboard -> HTTP /api/v1 -> Gin API -> jobs.Runner -> indexer.Service
                                                             |
                                      scanner -> analyzer registry (Go, Python)
                                                -> resolver -> store (SQLite)
                                                             |
                                   graph impact / FTS5 search / API handlers
```

Packages:

- `cmd/repomind`: CLI (`serve`, `index`, `version`).
- `internal/config`: defaults and environment overrides.
- `internal/domain`: shared symbol, edge, import, job, graph, impact, and search types.
- `internal/scanner`: walks the repository, skips ignored directories, filters files by language and
  size, and computes SHA-256 hashes.
- `internal/analyzer`: analyzer registry plus language backends.
  - `golang`: `go/parser`, best-effort `go/types` with the default importer, AST extraction of
    functions, methods, types, imports, and call sites.
  - `python`: bundled `parse.py` invoked with `python3 -I -S`; parses with `ast.parse` and sends
    JSON over stdin/stdout. Target modules are never imported.
- `internal/resolver`: deterministic symbolic resolution of imports and call sites into edges with
  `confidence`, `reason`, and source location.
- `internal/store/sqlite`: schema/migrations, repository and file persistence, resolution storage,
  FTS index maintenance, job records, and queries.
- `internal/graph`: call-graph construction, bounded impact traversal, and subgraph extraction.
- `internal/search`: FTS5 ranking merged with name/signature matching.
- `internal/indexer`: per-file worker pool, content-hash skipping, persistence, resolution, and
  cleanup of deleted files.
- `internal/jobs`: background runner enforcing one active index job per repository.
- `internal/api`: Gin handlers, error envelope, and static SPA serving.

## Indexing pipeline

1. Register repository: validates an existing directory containing `.git`.
2. Scan: collect `.go` and `.py` files with streaming SHA-256 hashes.
3. Diff: full mode reparses everything; incremental mode skips files with unchanged hashes and
   removes records for deleted files.
4. Parse: changed files are parsed concurrently with a bounded worker pool. Per-file parse errors
   are recorded without aborting the job.
5. Persist per-file symbols, imports, and call sites in a transaction per file.
6. Link parents across files (for example receiver types declared in another file of the package).
7. Resolve: build import and call edges for persisted symbols. Unresolved calls are counted and not
   linked; ambiguous or weakly evidenced matches become `uncertain`.
8. Commit index state, record git `HEAD` when available, and report a summary.

## Resolver rules

An edge is `confirmed` only when the analyzer recorded what the called name is bound to and exactly
one declaration fits. A matching name is never enough. Every call site is stored with an outcome:
`resolved`, `unresolved`, `external` or `builtin`, and a reason.

| Binding at the call site | Outcome |
| --- | --- |
| A single declaration or import | Confirmed |
| The enclosing method's own receiver | Confirmed on the declaring type |
| A Go method identified by `go/types` | Confirmed |
| A Python local assigned once from a known class | Confirmed on that class |
| `super()` or an inherited Python method | Confirmed when every base involved is known |
| A receiver of unknown type | Uncertain if one method in the repository has that name, else unresolved |
| A Go interface method | Uncertain or unresolved; the target is dynamic |
| A parameter or variable holding a function | Unresolved |
| A name bound more than once | Uncertain or unresolved |

Go: the parser's file scopes detect shadowed functions, receivers and import names. A type in call
position is a conversion, not a call. Names declared more than once (build tags) stay unresolved.

Python:

- Calls through `self` become uncertain when a subclass overrides the method, or when the class
  assigns an attribute with the same name. Known overrides are linked as uncertain too.
- A class or function whose name is rebound, such as a C-accelerated replacement, is uncertain.
- Relative imports are certain. An absolute import is certain when the module is at the repository
  root, under `src/`, or beside a script outside any package. Any other unique suffix match is
  uncertain, and standard library names never match a nested local module.

### Measured accuracy

Measured on 2026-12-26 at Milestone 0, for `confirmed` call edges:

| Code | Method | Before | After |
| --- | --- | --- | --- |
| gin v1.10.1 (Go) | Every edge compared with the Go type checker | 1491/1525 (97.8%) | 1496/1496 |
| RepoMind (Go) | Every edge compared with the Go type checker | 294/324 (90.7%) | 294/294 |
| CPython 3.14 asyncio | 200 random edges read by hand | not measured | 196/200, then the cause was fixed |

After the asyncio fix, the four wrong edges were no longer confirmed, and 60 newly sampled edges from
the riskier categories were all correct. One edge in a file excluded by build tags could not be compared.

Precision is not completeness. In gin, 54% of the calls the type checker resolves to local functions
are confirmed; most of the others are reported as uncertain. Files are type-checked one at a time, so
receivers typed in another file are usually unknown.

## Impact and graph

- `downstream` follows caller edges ("who is affected if I change the target").
- `upstream` follows callee edges ("what does this symbol depend on").
- Confirmed traversal uses only `confirmed` call edges; uncertain-only paths are computed
  separately and reported in `uncertain_paths`.
- Every report has an `outcome` (`found`, `possible` or `none_found`) and `limitations`. An empty
  result is never presented as proof that a change is safe.
- `unresolved_calls` lists calls that share a name with the target or a confirmed result but could
  not be linked. `file_scope_callers` lists calls made while a file loads.
- Shortest paths are deterministic; neighbor ordering breaks ties by file, line, and symbol ID.
- Traversal is capped by depth (max 12) and scanned nodes, with a `truncated` flag.

## Security properties

- Read-only with respect to indexed repositories.
- Python analysis uses a bundled script with `-I -S` and never imports target files.
- Go analysis uses source parsing and type checking only; it does not build or run target code.
- SQLite queries are parameterized; static file serving guards against path traversal.
- No authentication is implemented; the server is intended for local use.

## Current limitations

- Incremental runs reparse changed files but re-resolve the whole persisted graph when any file
  changes; no-op runs skip resolution.
- Only Go and Python are supported. Cross-language calls, multi-repo indexing, write-back, remote
  cloning, and authentication are out of scope.
- Optional Tree-sitter and embedding adapters are not implemented; search uses SQLite FTS5 and
  deterministic boosts.
