# Status

Last updated 2026-12-26, during Milestone 5. **Works** means it was run and checked.
**Partial** names what is missing. Everything else is planned and has no code.

| Feature | Status | Notes |
| --- | --- | --- |
| Local repositories | Works | One directory, chosen by whoever runs the server |
| GitHub repositories | Works | Any branch or commit. Checked with a public repository on GitHub and with a pretended GitHub; a private one on GitHub is untested |
| Sign-in and accounts | Works | Tested against a pretended GitHub, and one person signed in through GitHub on 2026-12-26. A second real account is untested |
| Workspaces | Partial | One per account. No teams, no API tokens |
| Index after a push | Partial | Tested with signed requests of our own. GitHub has not sent one, because that needs a public server |
| Repository scanner, incremental indexing | Works | Unchanged files reuse cached analysis; links are always recomputed |
| Revisions | Partial | You choose what to index. The API can read older ones; the dashboard shows only the latest |
| Go and Python analysis | Works | |
| JavaScript and TypeScript analysis | Works | Functions that are passed on, such as event handlers, are not followed |
| Java analysis | Works | Generated code (Lombok), method references and framework wiring are not followed |
| C and C++ analysis | Works | Build settings are not read, so code behind some `#if` lines is skipped or read as another platform would |
| Rust analysis | Works | No type checker, so more calls stay unresolved than in Java or C++. Code that macros generate is not seen. Accuracy was checked by reading and by argument counts, not yet against a compiler |
| Dependency graph | Partial | Calls, imports, inheritance. Uses of a type in fields and parameters are not recorded. The city does not show inheritance |
| Inheritance and interfaces | Works | For all languages. A base from a library is not shown |
| Change impact | Partial | Symbols, base types and changes since a commit. Uses of a type and lines outside functions are not traced |
| Related tests | Works | Tests from which calls lead to the code. No coverage is measured |
| Git changes | Works | Local repositories, with edits that are not committed. GitHub comparisons were tested with a pretended GitHub only |
| Git history | Partial | The newest 1,000 commits locally, 100 from GitHub: timeline, most changed, changed together. History of a single function: planned |
| Search | Partial | Names and full text. Context packs also look inside the code |
| Context packs with a token budget | Works | Chooses code by words and relationships, without AI. Tokens are estimated |
| Search by meaning | Partial | Off by default. Tested with a stand-in for Voyage AI, not with the real service. See [MEANING.md](MEANING.md) |
| Explanations by a language model | Planned | None is used, and no code is sent to one |
| MCP server and connector | Planned, M6 | |
| REST API | Works | For the features above; checked against `openapi.yaml` |
| City view | Works | Folders, the files inside them, and their links; draws the 49 largest. Checked in Firefox only |
| Dashboard | Partial | Repositories, city, symbols, graph, impact, changes, context. Other screens: M7 |
| Analysis sandbox | Works | On Linux. Limits are in [SANDBOX.md](SANDBOX.md) |
| Docker Compose on Linux | Works | |
| Docker Compose on Windows | Untested | Needs a Windows machine; final check in M8 |
| Benchmark against a baseline | Planned, M8 | No token savings are claimed until it exists |

## Known limitations

- After access is removed on GitHub, an open session can read the index for up to five more minutes.
- The rate limit counts connection addresses, so all visitors behind one proxy share it.
- Compose serves plain HTTP. A public server needs HTTPS in front of it.
- Callbacks, route handlers, reflection and calls between languages are not tracked.
- A Go name that is declared once for each system is only probable.
- If the analyzer stops during a run, the job fails and must be started again. The previous index
  stays available.
- Impact reports load the whole graph each time. A comparison of gin (105 files) took about 0.2 seconds.
- Functions that a change removed are listed only when the base commit was indexed without other edits.
- Changes since a commit look at source files only, not at settings or documents.
- Repositories with SHA-256 names or with objects stored elsewhere have no history and no comparison.
- An index shows the current commit even when files have uncommitted changes.
- Inside a folder, Go files are linked by calls only.
- The city links folders by imports and calls. It counts test files like any other file.
- The dashboard has no automated tests.
- Repositories that store Git references in the `reftable` format show no commit.
