# 6. API and dashboard

## Concept

The dashboard runs in the browser and knows nothing about databases. It asks the **API** questions over HTTP and gets
JSON. A written **contract**, [openapi.yaml](../../openapi.yaml), lists every question and the shape of each answer. Both
sides are checked against it, like two teams who build a plug and a socket from the same drawing.

## How it is built

```mermaid
flowchart LR
    P[Page] --> C[client.ts] -- HTTP --> R[api: routes]
    R --> S[service: rules] --> DB[(PostgreSQL)]
    S --> G[graph and search]
    O[openapi.yaml] -. generates .-> C
    O -. tested against .-> R
```

**Backend**

- [`Router`](../../internal/api/api.go) lists all routes and sets the security headers.
- [`Service`](../../internal/service/service.go) has one method per operation. It checks input and permissions. The planned
  MCP server will call the same methods, so the rules exist once.
- [`respond`](../../internal/api/api.go) turns a result or an error into HTTP. A
  [`Error`](../../internal/service/service.go) has a code and a message for the user. Any other error is logged, and the user
  only sees `internal_error`.

**Dashboard**

- [`api`](../../web/src/api/client.ts) has a function per request. Its types come from the contract through
  [schema.d.ts](../../web/src/api/schema.d.ts), which is generated.
- [`SessionGate`](../../web/src/session.tsx) shows the sign-in page until someone is signed in.
- [`AppProvider`](../../web/src/AppContext.tsx) keeps the list of repositories and their jobs. It asks every 0.6 seconds while
  a job runs and every 15 seconds otherwise.
- [`AppShell`](../../web/src/components/layout/AppShell.tsx) is the frame: top bar and command palette.
- [`CityPage`](../../web/src/pages/CityPage.tsx) shows the folders of a repository as buildings, or the files inside one folder.
  Both use [`CityView`](../../web/src/city/CityView.tsx).
- [`ChangesPage`](../../web/src/pages/ChangesPage.tsx) shows what changed since a commit ([module 9](09-git-changes.md)).
- [`ImpactOutcomeNotice`](../../web/src/components/impact/ImpactEvidence.tsx) shows the outcome and its limits.

## Walkthrough: `POST /repositories/1/index`

1. `startIndex` in the API reads the number and the mode.
2. [`StartIndex`](../../internal/service/service.go) checks the mode and that the repository is in the workspace.
3. The store adds a job. If one is active, a unique index in the database refuses, and the answer is 409 `repo_busy`.
4. The browser gets the job and polls `index-status`.
5. When the job ends, `AppProvider` reloads the repositories, and the open page reads the new revision.

## Walkthrough: the city

1. The page asks for `/folders`. [`FolderMap`](../../internal/store/postgres/folders.go) groups the files by directory and
   counts the imports and calls that cross from one directory to another.
2. [`buildModel`](../../web/src/city/model.ts) sorts the links by direction. [`isGuess`](../../web/src/city/model.ts) marks a
   link that has neither an import nor a confirmed call.
3. [`plan`](../../web/src/city/model.ts) gives every folder a square. The best connected goes first, and each one takes the
   free square nearest to the folders it is linked to. This is a **greedy** algorithm: quick and good, not perfect.
4. [`useSprings`](../../web/src/city/useSprings.ts) moves the heights. In each frame a spring pulls a building towards its
   goal and friction slows it down, so it overshoots a little and settles.
5. [`ripple`](../../web/src/city/model.ts) is the breadth-first search from [module 5](05-impact-graph-search.md), on folders.

**Going inside a building** asks for `/files?folder=…`. [`FileMap`](../../internal/store/postgres/folders.go) answers in the same
shape, so the steps above run again with files. One rule differs: a Go import names a package and not a file, so
[`fileUses`](../../internal/store/postgres/folders.go) does not count it. Drawing it to one file would claim something the code
does not say. The panel gets the functions of a file from [`FileSymbols`](../../internal/store/postgres/folders.go).

In the example project the root folder uses `shop`, by one import and by confirmed calls. `reports` has no link to
another folder.

## Demonstration

Open the city of RepoMind's own code and select `domain`. Show the ripple. Then select an arc and read its evidence.

Open the network tab of the browser's developer tools and re-index. Show the POST request, the polling, and how it slows
down after the job. Then open an address with an error:
`http://localhost:8080/api/v1/repositories/1/symbols?limit=500`.

## Trade-offs, limits and failures

- **Polling instead of a live connection.** Simple, and it survives restarts. Progress arrives up to 0.6 seconds late.
- **Without a GitHub App there is no sign-in.** Everyone who reaches the server then shares one workspace, so it is published
  to your own computer only. [Module 8](08-accounts-and-github.md) covers accounts.
- **A ripple over folders is too wide.** If one function in a folder uses another folder, the whole folder counts. The
  impact report works on single functions.
- **The city shows imports and calls only.** Go files that share just a type show no link, and inheritance is drawn in the graph,
  not here. "None found" does not mean unused.
- **Old styles remain.** Pages from the prototype use `styles.css`; new parts use Tailwind.
- **The dashboard has no automated tests.** It was checked by looking at screenshots.
- **The dashboard shows only the current revision**, although the API can read older ones.

## Questions faculty may ask

**How do you stop a user from adding `/etc` as a repository?**
[`insideRoots`](../../internal/service/service.go) resolves links first and then checks that the directory is inside an allowed
one. A missing and a forbidden path give the same answer, so nobody can test which paths exist.

**How do you prevent SQL injection?**
Values are always sent as parameters (`$1`), never joined into the SQL text.

**How do you know the contract is right?**
`TestRoutesMatchTheContract` compares the routes, and the API tests compare real answers with the described shapes.

**Why a cursor and not page numbers?**
A cursor says where to continue. It also contains the revision. If the repository was indexed in between, the answer is
`stale_cursor` instead of a wrong page.

**Is the city only decoration?**
No. Height, colour and arcs are data, and every arc opens its evidence. Trees and clouds are decoration.

**Why are some links hidden?**
They rest only on probable calls. In RepoMind's own code such guesses say that the store uses the scanner, because
database rows also have a method called `Scan`. The number of hidden links is always shown.

**What does the content security policy do?**
The browser loads scripts only from our own server, so injected code from elsewhere does not run.

## Check yourself

1. Which layer decides that `depth` must be between 1 and 12?
2. Why are internal error texts not sent to the browser?
3. What must you do after changing `openapi.yaml`?

## Exercises

1. Add `/etc` and then `/nope` as repositories. Predict both messages.
2. Remove the line for `/revisions` from `Router`. Which tests fail? Undo it.
3. Without running it, find what the command palette asks the server for and from how many letters on. Look in
   [`CommandPalette`](../../web/src/components/layout/CommandPalette.tsx).
4. In the city of the example project, predict the colour of `shop` and of `reports`. Then check.
5. Go inside `reports`. Predict which of its two files is used by the other, and what the evidence is.

<details><summary>Answers</summary>

**Check yourself.** (1) The service, in `Impact`. (2) They can reveal paths, queries or settings. (3) Change the API, run
`npm --prefix web run generate`, and run the tests.

**Exercise 1.** The same message twice: `path must be an existing directory inside a directory this server allows`.

**Exercise 2.** `TestRoutesMatchTheContract` and `TestAPIRoutes`.

**Exercise 3.** The symbol search with a limit of 8, from two letters on, and only for an indexed repository.

**Exercise 4.** `shop` is green, because one folder uses it. `reports` is blue, because no use of it was found.

**Exercise 5.** `base.py` is green: `html.py` uses it, by one import and two confirmed calls (`super().render()` and
`report.run()`). `html.py` is blue. There is also a guessed link the other way: `run` in `base.py` may call the `render` of
`HtmlReport`, because that class overrides it.
</details>
