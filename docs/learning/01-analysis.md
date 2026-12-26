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
    Go --> PR[ParseResult]
    Py --> PR
```

- [`Scan`](../../internal/scanner/scanner.go) walks the directory. It ignores links, hidden directories and
  dependency directories, reports files that are too large, and computes a SHA-256 hash of each file.
- [`Analyzer`](../../internal/analyzer/analyzer.go) is the interface that every language implements:
  `Descriptor` says what it can do, `Parse` turns one file into a
  [`ParseResult`](../../internal/domain/types.go).
- [`Registry`](../../internal/analyzer/analyzer.go) maps a language to its analyzer. Adding a language means
  adding one implementation and registering it.

### Go

[`Parse`](../../internal/analyzer/golang/golang.go) uses Go's own parser and type checker. The type checker
needs the declarations of imported packages. RepoMind embeds those of the standard library, in
[`Importer`](../../internal/analyzer/golang/stdlib/stdlib.go), so it never runs the Go command.

[`classify`](../../internal/analyzer/golang/binding.go) decides the binding of each call.

### Python

[`Parse`](../../internal/analyzer/python/python.go) starts Python with a script of ours, sends the source
through standard input and reads JSON back. The script, [`parse.py`](../../internal/analyzer/python/parse.py),
calls `ast.parse`, which builds a tree and does not run the code.

[`Scope`](../../internal/analyzer/python/parse.py) records every place where a name gets a value.
[`lookup`](../../internal/analyzer/python/parse.py) finds a name the way Python does, from the inner scope
outwards, skipping class scopes.

## Walkthrough: three calls

From [cart.go](example/shop/cart.go), [notify.go](example/shop/notify.go) and [main.go](example/main.go):

| Call | Binding | Why |
| --- | --- | --- |
| `addTax(...)` | `direct` | The name is a function declared in this package |
| `c.subtotal()` | `typed` | The type checker knows that `c` is a `*Cart`, declared in this file |
| `n.Notify("paid")` | `interface` | `n` is a `Notifier`; the real type is known only when the program runs |
| `cart.Total()` | `value` | `cart` comes from another package, which is not loaded, so its type is unknown |

The last row shows the main limit of the Go analyzer: it checks each file alone.

## Demonstration

Set up [the example](README.md#set-up-the-example), then run the calls query. Show the four rows above and
explain each binding from the source.

## Trade-offs, limits and failures

- **One file at a time.** This allows caching per file and works on code that does not build. The cost is
  that Go types from other files are unknown.
- **Two parsers, one per language.** Each language's own parser is the most accurate. The cost is that Python
  must be installed where the analyzer runs, and that the source must be valid for that version.
- **Nothing is guessed here.** An unknown receiver is recorded as `value`.
- **A file with a syntax error** gives no symbols. It becomes a diagnostic, and other files continue.

## Questions faculty may ask

**Why not use regular expressions?**
They cannot follow nesting or scope. They would also match names in comments and strings.

**Could parsing a malicious file run its code?**
Parsing does not run code. A bug in the parser could still be exploited, which is why parsing happens in
[the sandbox](04-sandbox.md).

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

## Exercises

1. In `reports/html.py`, add the line `report = report` before `return report.run()`. Predict the new binding
   of `report.run`, then re-index and look.
2. Create `bad.py` containing `def broken(` and re-index. Predict the status of the repository. Then open
   `http://localhost:8080/api/v1/repositories/1/diagnostics`, using your repository's number.

<details><summary>Answers</summary>

**Check yourself.** (1) To tell which files changed, and to detect a file that changes during indexing. (2) A
symbol is declared once; a call site is one use, and there can be many. (3) `instance`: `report` is assigned
once, from a known class.

**Exercise 1.** The name now has two bindings, so it is `ambiguous`. The edge from `build` to `run` drops from
confirmed to probable, with the reason `unique_method_name`.

**Exercise 2.** The repository is still `ready`. There is one diagnostic: `parse_failed`,
`'(' was never closed`.
</details>
