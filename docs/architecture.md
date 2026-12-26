# RepoMind architecture

One Go binary runs every server process. PostgreSQL holds all data. The dashboard is a static React
application served by the API.

```text
browser ──> api ──> service ──> PostgreSQL <── worker ──> analyzer (isolated)
                                               │
                                               └── reads local repositories,
                                                   downloads from GitHub
```

| Process | Command | Does |
| --- | --- | --- |
| Migration | `repomind migrate` | Updates the schema once, before the others start |
| API | `repomind serve` | REST API and dashboard. Never parses code |
| Worker | `repomind worker` | Takes index jobs, downloads or reads files, stores revisions |
| Analyzer | `repomind analyzer` | Parses file contents in the [sandbox](SANDBOX.md) |

## Packages

- `internal/domain`: the shared model of symbols, relationships, revisions and jobs.
- `internal/service`: every operation, with its workspace. The REST API uses it, and the MCP server
  will too.
- `internal/api`: HTTP handlers, errors, dashboard files.
- `internal/github`: sign-in, access checks and downloads.
- `internal/scanner`: finds files, applies limits, computes hashes.
- `internal/analyzer`: the interface, registry and one package per language.
- `internal/sandbox`: runs analyzers in isolation and checks it.
- `internal/resolver`: turns calls and imports into relationships.
- `internal/indexer`: runs the steps below.
- `internal/jobs`: takes jobs from the queue.
- `internal/contextpack`, `internal/words`: choose code for a task. `internal/embed` talks to the embedding service.
- `internal/gitread`: reads Git data without Git.
- `internal/graph`, `internal/search`: impact, graph views and ranking. Links between folders are
  counted in SQL, in `internal/store/postgres/folders.go`.
- `internal/store/postgres`: all SQL.

## Indexing

1. A job is added to a table. A repository has at most one active job.
2. A worker takes it with a 60-second lease that it keeps renewing. If the worker dies, another one
   starts the job again, at most three times.
3. For a GitHub repository, the worker downloads one commit into a temporary directory.
4. The scanner lists files and hashes. Unchanged files reuse their stored analysis.
5. Other files are parsed in the sandbox. A file that fails is recorded, and is tried again next time.
6. All relationships are resolved in memory.
7. The result is written as a new revision in one transaction. Readers see the old revision or the
   new one, never a mixture.
8. Revisions beyond `REPOMIND_KEEP_REVISIONS` are removed.

## Resolver rules

An edge is `confirmed` only when the analyzer recorded what the called name is bound to and exactly
one declaration fits. A matching name is never enough. Every call site is stored with an outcome:
`resolved`, `unresolved`, `external` or `builtin`, and a reason.

| Binding at the call site | Outcome |
| --- | --- |
| A single declaration or import | Confirmed |
| The enclosing method's own receiver | Confirmed on the declaring type |
| A Go method identified by `go/types` | Confirmed |
| A Python local assigned once from a known class | Confirmed on that class |
| `super()` or an inherited Python method | Confirmed when every base involved is known |
| A receiver of unknown type | Probable if one method in the repository has that name, else unresolved |
| A Go interface method | Confirmed for the declaration in the interface, probable for each implementation |
| A parameter or variable holding a function | Unresolved |
| A name bound more than once | Probable or unresolved |

Go: a file is type-checked with its package and the packages of the repository that it imports, which the worker
sends along. A change in one of them makes the files that see it analysed again. The parser's file scopes detect shadowed functions, receivers and import names. A type in call
position is a conversion, not a call. A name that several files declare
for different builds is probable for each of them. Third-party packages are not read, so their types stay
unknown.

Python:

- Calls through `self` become probable when a subclass overrides the method, or when the class
  assigns an attribute with the same name. Known overrides are linked as probable too.
- A class or function whose name is rebound, such as a C-accelerated replacement, is probable.
- Relative imports are certain. An absolute import is certain when the module is at the repository
  root, under `src/`, or beside a script outside any package. Any other unique suffix match is
  probable, and standard library names never match a nested local module.

JavaScript and TypeScript: the TypeScript compiler checks one file at a time and says what each name is
bound to. The resolver then follows imports, re-exports, `module.exports` and aliases from
`tsconfig.json` across files.

- A method is confirmed when the object was constructed from a known class, or is declared to be of one,
  and no subclass replaces the method. Otherwise it is probable.
- A name that is assigned twice, or offered by two `export *`, is never confirmed.
- A package of the same repository is probable, because its entry point is usually a built file.
- Using a component in JSX counts as a call.

Java: the Eclipse compiler reads one file with the Java library. A type from another file is described by
every name it could have, in the order in which Java looks: imports, nested types, the package, wildcards.
The resolver takes the first that exists, then chooses among overloads by the types of the arguments.

- A call to an abstract or interface method is confirmed for the declaration. The methods that may run
  are probable.
- A method that a subclass replaces is probable, together with the replacements.
- When a parent class is outside the repository, an overload that does not match exactly is probable,
  because a better one could be in that parent.
- A class that exists in several modules is confirmed only for the module of the calling file.

C and C++: Clang reads one file together with the headers of the repository that it includes, which the
worker sends along. Standard headers are replaced by our own
[stand-ins](../analyzers/cpp/std.h), and other unknown types get a generated one. Clang gives each
declaration an identifier that is the same in every file, so a prototype in a header leads to its definition.

- A virtual method follows the same rules as in Java, unless the object is held by value.
- When an argument has a stand-in type, or one overload contains an error, the choice between overloads is
  probable. Clang drops what it cannot understand, so its choice would prove nothing.
- A function whose name is also defined as a macro, for another platform for example, is probable.
- A function with several definitions, as in a repository with several programs, is probable.
- A `.h` file counts as C++ when it contains C++ syntax.

Rust: only the parser of rust-analyzer is used, because the rest of it runs build scripts and macros. It
knows no types. It describes each receiver by where it comes from, for example "the field `repo` of `Shop`,
then the result of `find`, without its error". The resolver builds the module tree from `mod`, `use` and
`Cargo.toml`, and follows that description through fields, results, aliases and common library types.

- A method called through a trait follows the rule for interfaces in Java. On a known type, its own method
  wins over one of a trait.
- Only `.await` gives the value of an `async` function. After `.await` on any other type of the repository,
  the type is unknown.
- A call in the input of a macro is confirmed for known macros such as `println!`. For others it is probable,
  because the macro may change it.
- A function with a version for each platform is probable.
- `Cargo.toml` is read line by line for names, paths and dependencies. Unusual TOML layouts are missed, which
  leaves calls unresolved.

### Inheritance and interfaces

`inherits` and `implements` edges join types. They are confirmed when the source names the base and one
declaration fits. In Go no source line names an interface, so the names and full signatures of the methods are
compared, as the compiler does, also when neither package knows the other. An embedded type from a library
could add or hide methods, so then the edge is probable. A Go interface that only embeds interfaces from
libraries has no edges.

### Git

RepoMind never starts Git in a repository, because its configuration can run other programs. `internal/gitread` reads
commits, directories and files itself, with limits on size and depth. For a GitHub repository, GitHub is asked for the
comparison and the commits, with the access of the user or of the app.

- After each index run the worker stores the newest commits: 1,000 of a local repository, 100 of one on GitHub (15 without
  the app, because of GitHub's limit). Names of authors are stored, addresses are not. When the history cannot be read, the
  index stays usable and the reason is shown.
- A comparison goes from a branch, tag or commit to the indexed files. Locally these are the files on disk. A file that
  changed after it was indexed is reported and not linked to symbols.
- Each changed line belongs to the innermost symbol around it. Lines outside symbols are counted and not traced.
- Files that changed together are an observation. They never become edges.

### Related tests

An impact report lists tests from which calls lead to the target, with the path as evidence. Test code is recognised
by the usual names and directories of each language. Names alone never relate a test to code, and a test that
reaches the code through a server, a callback or a fixture is missed. RepoMind does not measure coverage.

### Measured accuracy

For `confirmed` call edges, measured on 2026-12-26:

| Code | Method | Result |
| --- | --- | --- |
| gin v1.10.1, Caddy, RepoMind (Go) | Every edge compared with the Go type checker on the whole project with its real dependencies | 14,740 of 14,740 correct, 98 not comparable |
| The same, `implements` edges | The same | 669 of 669 correct. 8 not comparable: Windows-only files and a nested module, correct by reading. 1 missing |
| Express 5.1, Zod 3.24, Excalidraw 0.18, RepoMind's dashboard | Every edge compared with the TypeScript compiler on the whole project | 18,772 of 18,773 correct, then the cause was fixed |
| Gson 2.13, Commons Lang 3.18, Spring Petclinic (Java) | Every edge compared with `javac` on the whole project | 39,890 of 39,890 correct, 2,044 not comparable. In 5 more, RepoMind names the method of the constructed object where `javac` names the interface |
| Redis 7.4 (C), LevelDB 1.23 (C++) | Every edge compared with a newer Clang that has the real system headers and include paths | 31,632 of 31,632 correct |
| Redis 7.4, cJSON 1.7 (C), after `../` includes were added | Every edge compared with Clang and the real system headers | 36,337 of 36,337 correct, 5,011 not comparable because the comparison lacked build settings |
| fmt 11.1 (C++) | The same | 22,731 of 22,748 correct. 9 differ by a branch of an `#if`, 8 are a wrong constructor in the bundled test library |
| ripgrep, axum, fd, mini-redis (Rust), December 2026 | More than 200 sampled edges read by hand. For all 13,143 edges to functions and methods, the name, the number of arguments and the form compared with the declaration | All correct. Before that, the comparison found 18 wrong edges with two causes, which were fixed. 717 edges that create an object were only sampled |
| CPython 3.14 asyncio | 200 random edges read by hand | 196 of 200 correct, then the cause was fixed |

The Rust row is weaker evidence than the rows that use a compiler: a wrong method with the same name and
number of arguments would pass the comparison, and only reading would find it.

Edges that could not be compared are in files that the Go toolchain leaves out, such as `testdata`. The Python row is from Milestone 0 and was not
repeated. After its fix, 60 newly sampled edges from the riskier categories were all correct.

Precision is not completeness. Of the calls that the Go type checker links to functions of the project, 93% are
confirmed in gin, 98% in Caddy and 99% in RepoMind. Most of the rest in gin go through an interface that it
declares once for each of two builds, so they are probable.

## Impact and graph

- `downstream` follows caller edges ("who is affected if I change the target").
- `upstream` follows callee edges ("what does this symbol depend on").
- Confirmed traversal uses only `confirmed` call edges; paths that need a probable edge are
  computed separately and reported in `probable_paths`.
- Every report has an `outcome` (`found`, `possible` or `none_found`) and `limitations`. An empty
  result is never presented as proof that a change is safe.
- `unresolved_calls` lists calls that share a name with the target or a confirmed result but could
  not be linked. `file_scope_callers` lists calls made while a file loads.
- Shortest paths are deterministic; neighbor ordering breaks ties by file, line, and symbol ID.
- Traversal is capped by depth (max 12) and scanned nodes, with a `truncated` flag.

## Context packs

A pack is chosen by rules, without a language model ([decision 0007](decisions/0007-context-packs.md)).

1. The words of the task are reduced to stems. Common words are dropped, and a few groups of related words are added with less weight.
2. Every symbol gets points for words in its name, path, signature, comment and code. Rare words count more. Lines outside symbols compete
   as one entry for each file.
3. The best 14 matches pass a share of their points along calls and base types, less when the relationship is only probable. Files that
   often changed together with a match help a little.
4. Code is added from the best match down, at most 78% of the budget and 30% of that for one piece. Long pieces are shown in parts.
   Tests, connected code and commits follow. What did not fit is listed.

Tokens are estimated as one for three characters, and the text never exceeds the budget by this count.

### How good the choice is

Measured on 2026-12-26 by replaying commits. The task was the first line of the commit message, the code was the state before the commit, the
budget 8,000 tokens. Counted are the source files, without tests, that the author modified.

| Project | Commits | Changed files in the pack | Plain search, same number of files |
| --- | --- | --- | --- |
| click (Python) | 20 | 92% | 50% |
| Hono (TypeScript) | 20 | 85% | 48% |
| gin (Go) | 20 | 83% | 54% |
| Gson (Java) | 20 | 72% | 25% |

In 62 of the 80 commits every changed file was in the pack, in 11 none was. These commits were not used to set the weights. Left out were commits
with fewer than four words, with more than five changed files, and about versions, documents or formatting. Plain search is RepoMind's own symbol
search with the same words.

This shows that the right files are usually found. It does not show that an agent works better or uses fewer tokens; that is for the benchmark.

## Security properties

- Repositories are mounted read-only and their code never runs. See [SANDBOX.md](SANDBOX.md).
- Local repositories must be inside `REPOMIND_LOCAL_ROOTS`, checked after resolving links.
- SQL uses parameters. Dashboard files are served from one directory, with a content security policy.
- With a GitHub App, every private route needs a session, and GitHub is asked whether the user may still
  read a repository. See [decision 0004](decisions/0004-accounts-and-github.md).
- Without one there is no authentication. The server listens on `127.0.0.1` unless told otherwise, and
  Compose publishes it to this computer only.

Current gaps are in [STATUS.md](STATUS.md).
