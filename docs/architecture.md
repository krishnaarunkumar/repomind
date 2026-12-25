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

Go:

- Imports are matched by module path from `go.mod`; local aliases, dot imports, same-package
  declarations, receiver type hints, and same-type methods are resolved.
- A unique same-package name match is `uncertain`; ambiguous matches stay unresolved.

Python:

- Modules are named from repository-relative paths (`pkg/app.py` -> `pkg.app`; package
  `__init__.py` maps to the package).
- Same-module symbols, `from` imports, aliases, star imports, class scopes, and unique method name
  matches are resolved. A unique module suffix match supports imports such as
  `from helpers import normalize` when exactly one module ends with `helpers`.
- Builtins are ignored. Dynamic dispatch (`getattr`, unknown decorators) is not guessed.

## Impact and graph

- `downstream` follows caller edges ("who is affected if I change the target").
- `upstream` follows callee edges ("what does this symbol depend on").
- Confirmed traversal uses only `confirmed` call edges; uncertain-only paths are computed
  separately and reported in `uncertain_paths`.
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
