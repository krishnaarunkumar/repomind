# 1. Reading source code

## Concept

A program is text, but it has structure. A **parser** turns the text into a tree, the abstract syntax tree
(AST). In the tree, `addTax(c.subtotal())` is not a line of characters but a call that contains another
call. RepoMind walks this tree and writes down three lists: what is declared (**symbols**), what is imported
(**imports**), and what is called (**call sites**).

For each call it also records the **binding**: what the called name refers to at that place. Two calls can
look the same and mean different things, and the binding is the evidence that separates them.

This module only collects evidence from one file at a time. [Module 2](02-resolution.md) decides what it means.

## How it is built

```mermaid
flowchart LR
    Dir[Repository] --> Scan[scanner: list and hash files]
    Scan --> Reg[registry: pick the language]
    Reg --> Go[Go analyzer]
    Reg --> Py[Python analyzer]
    Reg --> More[JavaScript, Java, Clang and Rust analyzers]
    Go --> PR[ParseResult]
    Py --> PR
    More --> PR
```

- [`Scan`](../../internal/scanner/scanner.go) walks the directory. It ignores links, hidden directories and
  dependency directories, reports files that are too large, and computes a SHA-256 hash of each file.
- [`Analyzer`](../../internal/analyzer/analyzer.go) is the interface that every language implements:
  `Descriptor` says what it can do, `Parse` turns one file into a
  [`ParseResult`](../../internal/domain/types.go).
- [`Registry`](../../internal/analyzer/analyzer.go) maps a language to its analyzer. Adding a language means
  adding one implementation and registering it.

### Go

[`Parse`](../../internal/analyzer/golang/golang.go) uses Go's own parser and type checker. A type can be declared in another
file, so [`check`](../../internal/analyzer/golang/packages.go) reads the whole package together, with the packages of the
repository that it imports. [`goPackages`](../../internal/indexer/gopackages.go) finds those files, and they are sent along.
Files for another operating system are left out, because they declare the same names again.

The type checker also needs the standard library. RepoMind embeds its declarations, in
[`Importer`](../../internal/analyzer/golang/stdlib/stdlib.go), so it never runs the Go command.

[`classify`](../../internal/analyzer/golang/binding.go) decides the binding of each call.

### Python

[`Parse`](../../internal/analyzer/python/python.go) starts Python with a script of ours, sends the source
through standard input and reads JSON back. The script, [`parse.py`](../../internal/analyzer/python/parse.py),
calls `ast.parse`, which builds a tree and does not run the code.

[`Scope`](../../internal/analyzer/python/parse.py) records every place where a name gets a value.
[`lookup`](../../internal/analyzer/python/parse.py) finds a name the way Python does, from the inner scope
outwards, skipping class scopes.

### The other languages

Each has a program that stays open and reads one file per line of JSON. [`Process`](../../internal/analyzer/helper/helper.go)
starts it, sends a file, waits at most 25 seconds and starts it again after a failure.

| Language | Program | What it knows |
| --- | --- | --- |
| JavaScript, TypeScript | [analyze.cjs](../../analyzers/javascript/analyze.cjs), with the TypeScript compiler | Scopes, and types within the file |
| Java | [Analyzer.java](../../analyzers/java/src/Analyzer.java), with the Eclipse compiler | Scopes, types within the file and the Java library |
| C, C++ | [analyze.py](../../analyzers/cpp/analyze.py), with Clang | Everything in the file and in the headers it includes |
| Rust | [main.rs](../../analyzers/rust/src/main.rs), with the parser of rust-analyzer | Scopes. No types at all |

When a type comes from another file, the program cannot look it up. It writes a **hint** instead, and the
resolver follows it later. For `order.total()` in [lib.rs](example-languages/rust/src/lib.rs) the hint says: a value of type `Till`,
its field `orders`, the result of `iter`, one element of that. [Decision 0005](../decisions/0005-language-analyzers.md)
explains why these programs were chosen.

## Walkthrough: calls and their bindings

From [cart.go](example/shop/cart.go), [notify.go](example/shop/notify.go) and [main.go](example/main.go):

| Call | Binding | Why |
| --- | --- | --- |
| `addTax(...)` | `direct` | The name is a function declared in this package |
| `c.subtotal()` | `typed` | The type checker knows that `c` is a `*Cart` |
| `n.Notify("paid")` | `interface` | `n` is a `Notifier`; the real type is known only when the program runs |
| `cart.Total()` in `main.go` | `typed` | `NewCart` is in another package, which is read too, so `cart` is a `*Cart` |

The main limit of the Go analyzer: packages from outside the repository are not read. A value of such a type gets the binding
`value`, because its type is unknown.

Rust shows a similar limit in [lib.rs](example-languages/rust/src/lib.rs). In `sum`, a loop over `self.orders` gives `order` a known origin, so
`order.total()` is `typed`. In `largest`, `order` is the parameter of a closure without a written type, so the same call is `value`.

## Demonstration

Set up [the example](README.md#set-up-the-example), then run the calls query. Show the four rows above and
explain each binding from the source.

## Trade-offs, limits and failures

- **A result per file.** It can be cached, and code that does not build can still be read. For Go, C and C++ the
  files around it count too, so an edit makes more files be read again.
- **An established parser for each language.** It knows the language better than anything we could write. The cost is an image of
  850 MB, and that the source must be valid for the version of that parser.
- **Headers matter in C and C++.** A C file means little without them, so [`headerIndex`](../../internal/indexer/headers.go) sends them
  along. After a change in a header, every file that includes it is read again.
- **Nothing is guessed here.** An unknown receiver is recorded as `value`.
- **A file with a syntax error** gives no symbols. It becomes a diagnostic, and other files continue.

## Questions faculty may ask

**Why not use regular expressions?**
They cannot follow nesting or scope. They would also match names in comments and strings.

**Could parsing a malicious file run its code?**
Parsing does not run code. A bug in the parser could still be exploited, which is why parsing happens in
[the sandbox](04-sandbox.md).

**Why not run the full rust-analyzer, which knows types?**
It runs build scripts and macros of the project to find them. That would run a stranger's code.

**Why does a shadowed name matter?**
A local variable can have the same name as a function. `Lookup` in
[`identBinding`](../../internal/analyzer/golang/binding.go) checks that the name still refers to the package's
declaration. If not, the call is bound to a value and is never confirmed.

**What does `python3 -I -S` do?**
It makes Python ignore the current directory, user settings and installed packages, so a file in the
repository called `ast.py` cannot replace the real module.

## Check yourself

1. Why does the scanner hash files?
2. What is the difference between a symbol and a call site?
3. Which binding does `report.run()` in [html.py](example/reports/html.py) get, and why?
4. Why do the two calls of `order.total()` in [lib.rs](example-languages/rust/src/lib.rs) get different bindings?

## Exercises

1. In `reports/html.py`, add the line `report = report` before `return report.run()`. Predict the new binding
   of `report.run`, then re-index and look.
2. Create `bad.py` containing `def broken(` and re-index. Predict the status of the repository. Then open
   `http://localhost:8080/api/v1/repositories/1/diagnostics`, using your repository's number.
3. In the second project, change `|order|` in `largest` to `|order: &Order|`. Predict the binding and the confidence of the
   edge, then re-index and look.

<details><summary>Answers</summary>

**Check yourself.** (1) To tell which files changed, and to detect a file that changes during indexing. (2) A
symbol is declared once; a call site is one use, and there can be many. (3) `instance`: `report` is assigned
once, from a known class. (4) In the loop its origin is known. In the closure nothing nearby says what it is.

**Exercise 1.** The name now has two bindings, so it is `ambiguous`. The edge from `build` to `run` drops from
confirmed to probable, with the reason `unique_method_name`.

**Exercise 2.** The repository is still `ready`. There is one diagnostic: `parse_failed`,
`'(' was never closed`.

**Exercise 3.** The binding becomes `typed`. The edge to `total` changes from probable, `unique_method_name`, to confirmed,
`declared_type_call`.
</details>
