# RepoMind

Local, read-only codebase intelligence for Go and Python repositories. RepoMind indexes a Git
repository into SQLite, stores its symbols and relationships, and answers "what is affected if I
change X" with a deterministic impact report. It also searches symbols and renders an interactive
dependency graph.

Everything runs on your machine. RepoMind never executes, imports, or modifies the code it
analyzes, and it never writes to the indexed repository.

## Quick start

Requirements: Go 1.22+, Node.js 20+, Python 3.9+ (for Python repositories; the built-in analyzer
script uses only the standard library).

```bash
# Build the dashboard and binary
npm --prefix web install
npm --prefix web run build
go build -o bin/repomind ./cmd/repomind

# Serve the API and built dashboard on http://localhost:8080
./bin/repomind serve --db repomind.db --web web/dist
```

Or run the backend and Vite dev server separately:

```bash
go run ./cmd/repomind serve --db repomind.db
npm run dev   # http://localhost:3000, proxies /api and /healthz to :8080
```

Index a repository from the command line:

```bash
go run ./cmd/repomind index --repo /path/to/repo --db repomind.db --full
```

You can also register a repository from the dashboard, which starts indexing automatically, or
with the API (`POST /api/v1/repos` then `POST /api/v1/repos/:id/index`).

## CLI

```text
repomind serve [--addr :8080] [--db repomind.db] [--web web/dist]
               [--max-file-bytes 2097152] [--workers 4]
repomind index --repo PATH [--db repomind.db] [--full]
               [--max-file-bytes 2097152] [--workers 4]
repomind version
```

`index` runs an incremental index by default and prints a JSON summary. Pass `--full` to reparse
every file.

Environment variables `REPOMIND_ADDR`, `REPOMIND_DB`, `REPOMIND_WEB_DIR`, `REPOMIND_MAX_FILE_BYTES`,
and `REPOMIND_WORKERS` override the defaults when flags are not passed.

## Supported languages

- **Go**: symbols, methods, types, imports, and calls are parsed with `go/parser` and checked on a
  best-effort basis with `go/types` (source-only; no code execution).
- **Python**: symbols, methods, classes, imports, and calls are parsed with a bundled script that
  uses `ast.parse` and never imports target modules.

Files larger than 2 MB, empty files, symlinks, hidden directories, and common dependency/build
directories (`vendor`, `node_modules`, `venv`, `dist`, `build`, `coverage`) are skipped.

## How relationships are classified

Every edge carries a `confidence` label, a `reason`, and a source `file:line`:

- `confirmed` — the called name's binding is known and exactly one local symbol fits.
- `uncertain` — a plausible match without that proof, such as a unique method name on a receiver of
  unknown type, or a method that a subclass overrides. Shown as a dashed amber edge and excluded from
  confirmed impact results.
- Calls that cannot be linked are stored with a reason rather than guessed.

Impact analysis lists direct callers, transitive callers (shortest path per symbol), and uncertain
paths separately. Traversal is deterministic and bounded.

## API overview

All endpoints are under `/api/v1` except `/healthz`; see `openapi.yaml` for full schemas.

| Method | Path | Purpose |
| --- | --- | --- |
| `GET` | `/healthz` | Liveness and version |
| `POST` | `/api/v1/repos` | Register a local Git repository (`{"path": "..."}`) |
| `GET` | `/api/v1/repos` | List repositories with stats |
| `GET` | `/api/v1/repos/:id` | Repository detail |
| `DELETE` | `/api/v1/repos/:id` | Remove index records only (never touches files) |
| `POST` | `/api/v1/repos/:id/index` | Start an index job (`{"mode":"full"\|"incremental"}`) |
| `GET` | `/api/v1/jobs/:id` | Job progress and status |
| `GET` | `/api/v1/repos/:id/jobs/latest` | Latest job for a repository |
| `GET` | `/api/v1/repos/:id/symbols` | Browse/search symbols (`kind`, `q`, `limit`, `cursor`) |
| `GET` | `/api/v1/symbols/:id` | Symbol detail with callers, callees, imports |
| `GET` | `/api/v1/repos/:id/graph` | Subgraph for the dashboard (`symbol_id`, `depth`, `confidence`, `limit`) |
| `GET` | `/api/v1/repos/:id/impact` | Impact report (`symbol_id`, `direction`, `depth`) |
| `GET` | `/api/v1/repos/:id/search` | Ranked search (`q`, `limit`) |

Errors use the envelope `{"error": {"code": "...", "message": "...", "details": ...}}`.

## Development checks

```bash
go test ./...                              # analyzer, graph, indexer, and API tests
go vet ./...
npm --prefix web run typecheck
npm --prefix web run build
```

## Known limitations

- Incremental indexing re-parses only changed files and skips resolution on a no-op run, but when
  files change it re-resolves the full persisted graph rather than only affected packages.
- Search uses SQLite FTS5 plus deterministic symbol-name and signature matching. The optional
  Tree-sitter parser backend and embedding adapter are not implemented yet.
- Python modules are named from repository-relative paths (`py/app.py` becomes `py.app`); a unique
  suffix match is used for imports such as `from helpers import normalize` when it resolves to one
  module.
- Cross-language call resolution (Go to Python or back), multi-repo workspaces, write-back, auth,
  and remote cloning are out of scope for this version.

More detail: [docs/architecture.md](docs/architecture.md) and [docs/guides.md](docs/guides.md).
