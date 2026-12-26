# Working on RepoMind

Read `docs/STATUS.md` for what exists, `docs/architecture.md` for how it fits together, and
`docs/decisions/` for choices already made. The product specification is in `prompts/`, which is not
in Git.

## Commands

```bash
make build                # dashboard, then bin/repomind
make test vet typecheck   # tests need REPOMIND_TEST_DATABASE_URL, see README.md
```

## Rules

- Never run, build or import code from an indexed repository, and never start Git inside one.
- Never add a way to analyse without the sandbox, or a silent fallback of any kind.
- An edge is `confirmed` only with binding evidence. When unsure, use `probable` or leave it
  unresolved with a reason. Measure precision again after changing an analyzer or resolver.
- An empty impact result must never read as "safe".
- `openapi.yaml` is the contract. Change it first, then the API and the generated types.
- Every store query takes a workspace.
- Migrations are append-only once pushed.
- Startup is `docker compose up` on Linux and Windows. Keep code for one system in its own file.
- Mark a feature as working in `docs/STATUS.md` only after running it. Record what was not tested.
- New screens use Tailwind and `web/src/components/ui`. `styles.css` and `legacy.tsx` only shrink.

## Git

Work on `main`. Use conventional commit messages, run the checks first, and add no
`Co-Authored-By` line.
