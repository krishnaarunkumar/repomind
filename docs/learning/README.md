# Learning track

For the team that builds and defends RepoMind. Everything here describes code that exists. Planned
features are in [STATUS.md](../STATUS.md) and are not taught until they are built.

Reading these pages does not show that someone understands a module. That is checked by a person, with
[ASSESSMENT.md](ASSESSMENT.md).

## Modules

| # | Module | Code | Read first |
| --- | --- | --- | --- |
| 1 | [Reading source code](01-analysis.md) | `scanner`, `analyzer` | |
| 2 | [Linking calls](02-resolution.md) | `resolver` | 1 |
| 3 | [Indexing and storage](03-indexing-and-storage.md) | `indexer`, `jobs`, `store/postgres` | 1 |
| 4 | [Security sandbox](04-sandbox.md) | `sandbox` | |
| 5 | [Impact, graph and search](05-impact-graph-search.md) | `graph`, `search` | 2 |
| 6 | [API and dashboard](06-api-and-dashboard.md) | `service`, `api`, `web` | |
| 7 | [Deployment](07-deployment.md) | `Dockerfile`, `compose.yaml` | 4 |
| 8 | [Accounts and GitHub](08-accounts-and-github.md) | `github`, `service/accounts.go`, `api/auth.go` | 3, 6 |
| 9 | [Git changes and tests](09-git-changes.md) | `gitread`, `service/changes.go`, `graph/tests.go` | 5 |
| 10 | [Context packs](10-context-packs.md) | `contextpack`, `words`, `embed` | 5, 9 |

Every member should know this page and the basics of all modules. The owner of a module should also be
able to explain its code and change it. Owners are recorded in [ASSESSMENT.md](ASSESSMENT.md).

| Milestone | Taught in |
| --- | --- |
| 0: correct call edges and honest impact reports | 1, 2, 5 |
| 1: PostgreSQL, sandbox, API contract, dashboard, Compose | 3, 4, 6, 7 |
| 2: accounts, workspaces, GitHub repositories | 8 |
| 3: JavaScript, TypeScript, Java, C, C++ and Rust | 1, 2, and changes in 4 and 7 |
| 4: Go across files, inheritance, related tests, Git | 9, and changes in 1, 2, 3 and 5 |
| 5: context packs, search by meaning (not finished) | 10 |

## The idea in one minute

Before changing a function, a developer or an AI agent asks: who uses this? Text search finds the name,
including unrelated functions with the same name. RepoMind reads the structure of the code, works out
which declaration each call refers to, and stores the reason. When it cannot tell, it says so.

## What happens when you index

```mermaid
sequenceDiagram
    participant B as Browser
    participant A as API
    participant D as PostgreSQL
    participant W as Worker
    participant S as Analyzer (isolated)
    B->>A: POST /repositories/1/index
    A->>D: add a job (queued)
    A-->>B: 202 and the job
    W->>D: claim the job
    opt repository on GitHub
        W->>W: download one commit
    end
    W->>W: scan and hash files
    loop each new or changed file
        W->>S: file contents
        S-->>W: symbols, imports, calls
    end
    W->>W: resolve calls into edges
    W->>D: save the revision in one transaction
    B->>A: poll index-status
    A-->>B: succeeded
```

## What happens when you ask for impact

```mermaid
flowchart LR
    R[POST impact] --> S[service: check input, find revision and symbol]
    S --> L[load symbols, edges, unresolved calls]
    L --> B1[search over confirmed edges]
    L --> B2[search over all edges]
    B1 --> D[direct and transitive]
    B1 --> T[tests on the way]
    B2 --> P[probable paths: the rest]
    L --> U[unresolved calls with a matching name]
    T --> O
    D --> O[outcome and limitations]
    P --> O
    U --> O
```

## Set up the example

The modules use a small Go and Python project in [example](example). Copy it out of this repository, so
that it is a Git repository of its own:

```bash
mkdir -p ~/repomind-demo
cp -r docs/learning/example ~/repomind-demo/shop
cd ~/repomind-demo/shop
git init && git add . && git commit -m demo
```

Set `REPOMIND_LOCAL_REPOS` in `.env` to the full path of `repomind-demo`, start RepoMind with the guide
for [Linux](../DEPLOYMENT-LINUX.md) or [Windows](../DEPLOYMENT-WINDOWS.md), and add `/repos/shop` in the
dashboard. You should see 6 files, 21 symbols and 24 relationships.

Modules 1 and 2 also use a second small project, [example-languages](example-languages), with C, Java and Rust.
Copy it the same way and add `/repos/languages`:

```bash
cd -
cp -r docs/learning/example-languages ~/repomind-demo/languages
cd ~/repomind-demo/languages
git init && git add . && git commit -m demo
```

You should see 9 files, 19 symbols and 16 relationships.

To look inside the database:

```bash
docker compose exec postgres psql -U repomind
```

This query shows how every call in the newest revision was judged. The modules refer to it as **the
calls query**:

```sql
SELECT f.path, c.line, c.callee, c.binding, c.resolution, c.resolution_reason
FROM call_sites c JOIN files f ON f.revision_id = c.revision_id AND f.id = c.file_id
WHERE c.revision_id = (SELECT max(id) FROM revisions)
ORDER BY c.id;
```

After an exercise, `git checkout .` in the example undoes your change. Choose **Re-index** after every
change.

## Words used everywhere

| Word | Meaning | Defined in |
| --- | --- | --- |
| Symbol | A function, method, class or other named declaration | [`Symbol`](../../internal/domain/types.go) |
| Call site | One place where something is called | [`CallSite`](../../internal/domain/types.go) |
| Binding | What the called name refers to at that place | [`CallBinding`](../../internal/domain/types.go) |
| Edge | A stored relationship with a reason and a confidence | [`Edge`](../../internal/domain/types.go) |
| Revision | One complete result of indexing | [`Revision`](../../internal/domain/types.go) |

## Questions about the whole project

**How is this different from text search or an editor's "find references"?**
Text search matches letters. An editor needs a project that builds, and usually shows only what it is sure
of. RepoMind works on code that does not build, covers several languages with one model, and lists what it
could not resolve. It is less complete than a full compiler for a single language.

**Does it use AI?**
Not unless you turn it on. Everything else is deterministic: the same files give the same result. Search by meaning uses an embedding
model of another company. It is off by default, and has not been tried with the real service yet.

**Does it reduce the tokens an agent uses?**
That is the goal, but nobody has measured it here yet. The benchmark is planned for Milestone 8. Do not
claim a number.

**How do you know that the results are correct?**
Confirmed Go edges were compared with Go's own type checker: 14,740 of 14,740 in gin, Caddy and RepoMind agreed. 98 more could
not be compared. For Python, 200 edges were read by hand once, 196 were
correct, and the cause of the four errors was fixed. JavaScript, TypeScript, Java, C and C++ were compared with their own
compilers. Rust was not: its edges were sampled by hand and compared by argument count, which is weaker evidence.
[The table](../architecture.md#measured-accuracy) has every number. This measures whether confirmed edges are right, not
whether every call was found.

## Keeping this in step with the code

A milestone is finished only when its module pages are updated. Links such as
[`Graph`](../../internal/graph/graph.go) are checked by [a test](../references_test.go), which fails when the
file or name is gone. The test cannot tell whether an explanation is still true, so whoever changes a module
rereads its page.
