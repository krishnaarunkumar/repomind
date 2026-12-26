# Status

Last updated 2026-12-26, after Milestone 1 and the interface redesign. **Works** means it was run and checked.
**Partial** names what is missing. Everything else is planned and has no code.

| Feature | Status | Notes |
| --- | --- | --- |
| Local repositories | Works | One directory, chosen by whoever runs the server |
| GitHub repositories, revision selection | Planned, M2 | |
| Accounts and workspaces | Planned, M2 | Every query already takes a workspace; there is only one |
| Repository scanner, incremental indexing | Works | Unchanged files reuse cached analysis; links are always recomputed |
| Revisions | Partial | The API can read older ones; the dashboard shows only the latest |
| Go and Python analysis | Works | |
| JavaScript, TypeScript, Java, C, C++ analysis | Planned, M3 | |
| Dependency graph | Partial | Calls and imports. Inheritance, tests and other relationships: M4 |
| Go calls on types from another file | Partial | Reported as probable or unresolved, because each file is checked alone. M4 |
| Change impact | Partial | Symbols only. Git changes and related tests: M4 |
| Search | Partial | Names and full text. Search by meaning: M5 |
| Context packs with a token budget | Planned, M5 | |
| AI provider | Planned, M5 | No provider is configured and no code leaves the server |
| MCP server and connector | Planned, M6 | |
| REST API | Works | For the features above; checked against `openapi.yaml` |
| City view | Works | Folders and the links between them; draws the 49 largest. Checked in Firefox only |
| Dashboard | Partial | Repositories, city, symbols, graph, impact. Other screens: M7 |
| Analysis sandbox | Works | On Linux. Limits are in [SANDBOX.md](SANDBOX.md) |
| Docker Compose on Linux | Works | |
| Docker Compose on Windows | Untested | Needs a Windows machine; final check in M8 |
| Benchmark against a baseline | Planned, M8 | No token savings are claimed until it exists |

## Known limitations

- Callbacks, route handlers, reflection and calls between languages are not tracked.
- Go files excluded by build tags are indexed, but names declared twice because of them stay
  unresolved.
- If the analyzer stops during a run, the job fails and must be started again. The previous index
  stays available.
- Impact reports load the whole graph each time. On gin (92 files) one took about 0.65 seconds.
- An index shows the current commit even when files have uncommitted changes.
- The city links folders by imports and calls. It counts test files like any other file.
- The dashboard has no automated tests.
- Repositories that store Git references in the `reftable` format show no commit.
