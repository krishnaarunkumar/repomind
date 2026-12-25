# RepoMind usage guide

## 1. Run RepoMind locally

```bash
npm --prefix web install
npm --prefix web run build
go build -o bin/repomind ./cmd/repomind
./bin/repomind serve --db repomind.db --web web/dist
```

Open `http://localhost:8080`. For frontend development, run `go run ./cmd/repomind serve --db
repomind.db` and `npm run dev` in parallel, then open `http://localhost:3000` (Vite proxies `/api`
and `/healthz` to port 8080).

## 2. Register and index a repository

From the dashboard:

1. Enter an absolute path to a local Git repository in the registration form.
2. Choose **Register & index**. RepoMind validates the path, creates the index records, and starts
   an incremental index job.
3. Watch the job progress in the sidebar or on the repository card.

From the CLI:

```bash
go run ./cmd/repomind index --repo /path/to/repo --db repomind.db --full
```

From the API:

```bash
curl -s -X POST http://localhost:8080/api/v1/repos \
  -H 'Content-Type: application/json' \
  -d '{"path":"/path/to/repo"}'

curl -s -X POST http://localhost:8080/api/v1/repos/1/index \
  -H 'Content-Type: application/json' \
  -d '{"mode":"full"}'

curl -s http://localhost:8080/api/v1/jobs/1
```

Only Go and Python files up to 2 MB are indexed. Use `--max-file-bytes`, `--workers`, and
`REPOMIND_*` environment variables to tune behavior.

## 3. Explore symbols

Open a repository workspace and use **Symbols & search**:

- Type a name, qualified name, or term found in signatures/docstrings. Results show a match reason
  (`exact symbol name`, `symbol name prefix`, `symbol name`, `qualified name`, `full text`, or
  `signature or doc match`).
- Filter by kind: function, method, class, or type.
- Select a symbol to see its signature, documentation, callers, callees, and imports. Each
  relationship shows a confidence badge and source location. Select a related symbol to jump to it.

## 4. Read the dependency graph

Open **Dependency graph**:

- Without a focus symbol, the graph shows the most connected symbols in the repository.
- Choose a focus symbol, depth (1-3), confidence filter (`All`, `Confirmed`, `Uncertain`), and
  layout (force directed, hierarchy, concentric).
- Solid teal edges are confirmed calls; dashed amber edges are uncertain matches.
- Select a node to see details and direct relationships, and jump to its symbol page or impact
  analysis. Zoom and fit controls are in the graph header.

## 5. Analyze impact

Open **Impact analysis**:

- Pick a target symbol with the searchable symbol picker.
- Choose **Callers affected** (downstream: who depends on this symbol) or **Dependencies**
  (upstream: what this symbol relies on), plus a max depth of 1, 2, 3, 5, or 8 hops.
- Direct and transitive confirmed impacts are listed with shortest-path breadcrumbs.
- Uncertain paths are listed separately for manual review and never count toward confirmed impact.
- Use **Trace from here** on any impacted symbol to re-center the analysis, or **Explore graph** to
  view its neighborhood.

## 6. Interpret confidence

- **Confirmed** edges were resolved to one local symbol by scope, import, alias, receiver/class, or
  type information.
- **Uncertain** edges have one plausible name match but incomplete evidence. Verify them before
  relying on them.
- Calls that could not be resolved statically are counted in the index summary but left unlinked,
  so missing edges are visible rather than fabricated.

## 7. Maintain indexes

- **Re-index** runs an incremental index.
- **Full rebuild** reparses every file.
- Deleting a repository removes only its RepoMind index records; repository files are untouched.
- Editing a file and re-indexing reparses changed files, removes records for deleted files, and
  refreshes resolution so stale edges are dropped.

## Troubleshooting

- **"must be a local Git repository"**: the path must exist and contain a `.git` entry.
- **Index job fails**: check the job error in the sidebar or repository card; a single unparseable
  file is reported as `files_failed` without failing the whole job.
- **No callers or callees**: the relationship may be external, ambiguous, or dynamic; inspect the
  counted unresolved calls and use search or the graph to verify manually.
- **Dashboard shows API errors**: confirm the backend is running on port 8080 (or that `--addr`
  matches the Vite proxy target).
