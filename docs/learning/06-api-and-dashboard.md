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
- [`AppProvider`](../../web/src/AppContext.tsx) keeps the list of repositories and their jobs. It asks every 0.6 seconds while
  a job runs and every 15 seconds otherwise.
- [`AppShell`](../../web/src/components/layout/AppShell.tsx) is the frame: sidebar, top bar and command palette.
- [`ImpactOutcomeNotice`](../../web/src/components/impact/ImpactEvidence.tsx) shows the outcome and its limits.

## Walkthrough: `POST /repositories/1/index`

1. `startIndex` in the API reads the number and the mode.
2. [`StartIndex`](../../internal/service/service.go) checks the mode and that the repository is in the workspace.
3. The store adds a job. If one is active, a unique index in the database refuses, and the answer is 409 `repo_busy`.
4. The browser gets the job and polls `index-status`.
5. When the job ends, `AppProvider` reloads the repositories, and the open page reads the new revision.

## Demonstration

Open the network tab of the browser's developer tools and re-index. Show the POST request, the polling, and how it slows
down after the job. Then open an address with an error:
`http://localhost:8080/api/v1/repositories/1/symbols?limit=500`.

## Trade-offs, limits and failures

- **Polling instead of a live connection.** Simple, and it survives restarts. Progress arrives up to 0.6 seconds late.
- **There is no sign-in yet.** [`workspace`](../../internal/api/api.go) always returns the same workspace. The server is
  therefore published to your own computer only.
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

<details><summary>Answers</summary>

**Check yourself.** (1) The service, in `Impact`. (2) They can reveal paths, queries or settings. (3) Change the API, run
`npm --prefix web run generate`, and run the tests.

**Exercise 1.** The same message twice: `path must be an existing directory inside a directory this server allows`.

**Exercise 2.** `TestRoutesMatchTheContract` and `TestAPIRoutes`.

**Exercise 3.** The symbol search with a limit of 8, from two letters on, and only for an indexed repository.
</details>
