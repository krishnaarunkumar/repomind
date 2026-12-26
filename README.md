# RepoMind

Codebase intelligence for AI coding agents. RepoMind maps the symbols, calls and dependencies of a
repository, records the evidence for each relationship, and reports what a change may affect.

It packs the code that matters for a task into a small, evidence-backed context for an agent. Agents cannot connect to it by
themselves yet; you copy the pack. It indexes Go, Python, JavaScript, TypeScript, Java, C, C++ and Rust repositories from GitHub or a local disk and shows
the result in a dashboard and a REST API. [docs/STATUS.md](docs/STATUS.md) lists what works, what is
partial and what is planned.

## Start

You need Docker with Compose. Follow the guide for your system:

- [Linux](docs/DEPLOYMENT-LINUX.md)
- [Windows 10 or 11](docs/DEPLOYMENT-WINDOWS.md) (not yet tested on a Windows machine)

In short: copy `.env.example` to `.env`, set `REPOMIND_DB_PASSWORD`, run
`docker compose up -d --build --wait`, and open <http://localhost:8080>.

To sign in and use repositories from GitHub, follow [docs/GITHUB.md](docs/GITHUB.md). Either way, the server
accepts connections from your own computer only.
[docs/guides.md](docs/guides.md) explains the dashboard and the API.

## Language support

| Language | Status | Symbols and imports | Calls |
| --- | --- | --- | --- |
| Go | Works | Yes | Linked by the Go type checker across files and packages |
| Python | Works | Yes | Linked by scope, import and class |
| JavaScript, TypeScript | Works | Yes | Linked by the TypeScript compiler within a file, and across files by imports and declared types |
| Java | Works | Yes | Linked by the Eclipse compiler within a file, and across files by types and overload rules |
| C, C++ | Works | Yes | Linked by Clang with the headers of the repository; library types get stand-ins |
| Rust | Works | Yes | Linked by module paths, declared types and traits; code from macros is not seen |

## How far to trust a result

- **Confirmed**: the code shows what the called name refers to, and one declaration fits.
- **Probable**: a likely match without that proof. Never counted as confirmed impact.
- **Unresolved**: RepoMind could not link the call. It is listed with the reason.

No result proves that a change is safe. Dynamic calls, callbacks and calls between languages are not
tracked. [docs/architecture.md](docs/architecture.md#measured-accuracy) has measured accuracy.

## Security

RepoMind reads repositories and never runs their code. Parsing happens in a separate process without
network, secrets or access to the repository, and RepoMind refuses to work if that isolation is
missing. [docs/SANDBOX.md](docs/SANDBOX.md) describes the mechanism and its limits.

## Understanding the code

[docs/learning](docs/learning/README.md) teaches each module with examples, exercises and questions.

## Development

You need Go 1.27, Node.js 26, Python 3.9 or later, Docker, and bubblewrap (Linux) for the sandbox.

```bash
npm --prefix web ci
make analyzers                     # programs that read other languages, built in Docker
make build                         # dashboard and bin/repomind
```

Start a database, then run the server with its worker. This database is separate from the Compose one
and is lost when the container stops:

```bash
docker run -d --rm --name repomind-dev-db -p 127.0.0.1:55432:5432 \
  -e POSTGRES_PASSWORD=dev pgvector/pgvector:1.0.0-pg18-trixie
export REPOMIND_DATABASE_URL=postgres://postgres:dev@127.0.0.1:55432/postgres
export REPOMIND_LOCAL_ROOTS=$HOME/code
export REPOMIND_ANALYZERS_DIR=$PWD/analyzers
./bin/repomind migrate
./bin/repomind serve --with-worker
```

`npm run dev` serves the dashboard on port 3000 with live reload. `.env.example` lists every setting.

### Running the tests

The tests create and drop their own databases on the server you name:

```bash
export REPOMIND_TEST_DATABASE_URL=postgres://postgres:dev@127.0.0.1:55432/postgres
make test vet typecheck
```

`go test -short ./...` skips the tests that need a database.

`openapi.yaml` is the API contract, and a test compares it with the running API. After changing it, run
`npm --prefix web/tools/api-types ci` once and then `npm --prefix web run generate`.
