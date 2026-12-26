# 2. Linking calls

## Concept

The analyzer knows that a line calls something named `save`. A project can have ten things named `save`. The
**resolver** decides which one is meant, or admits that it cannot tell.

Think of a court: a matching name is a suspicion, a binding is evidence. Only evidence that points to exactly
one declaration gives a **confirmed** edge.

| Result | Meaning |
| --- | --- |
| Confirmed edge | The binding is known and exactly one declaration fits |
| Probable edge | A likely match without that proof |
| Unresolved | No edge. The call is kept with a reason |
| External or builtin | It calls a library or the language itself |

## How it is built

- [`Resolve`](../../internal/resolver/resolver.go) goes through all calls, asks the resolver of the language for a
  [`verdict`](../../internal/resolver/resolver.go), and records an edge or a reason. Every call gets an outcome.
- [`symbolIndex`](../../internal/resolver/resolver.go) finds symbols by qualified name or by name. Its method `one`
  succeeds only when a name is declared **exactly once**.
- [`goResolver`](../../internal/resolver/golang.go) and [`pyResolver`](../../internal/resolver/python.go) hold the
  language rules. The others are [`jsResolver`](../../internal/resolver/javascript.go), [`javaResolver`](../../internal/resolver/java.go),
  [`clangResolver`](../../internal/resolver/clang.go) and [`rustResolver`](../../internal/resolver/rust.go).
- [`guess`](../../internal/resolver/resolver.go) is used when the receiver is unknown. If exactly one function or
  method in the repository has that name, the edge is probable. Otherwise the call is unresolved.

The resolver has no access to files or the database. It gets lists and returns lists, so it is easy to test.
[`resolve`](../../internal/indexer/indexer.go) in the indexer calls it.

```mermaid
flowchart TD
    C[Call site] --> K{Binding known?}
    K -- yes --> O{Exactly one declaration?}
    O -- yes --> OK[confirmed]
    O -- no --> UN[unresolved, with reason]
    K -- no --> N{One method with this name?}
    N -- yes --> P[probable]
    N -- no --> UN
```

This is the main path. Methods that a type can replace add the rules below.

Each language finds a declaration in another file in its own way:

| Language | How a name leads to another file |
| --- | --- |
| JavaScript, TypeScript | `import` and `export`, with the aliases in `tsconfig.json` |
| Java | Imports, nested types, the package, then `.*` imports, in the order Java uses. Overloads by the types of the arguments |
| C, C++ | Clang's identifier of a declaration, which is the same in the header and in the definition |
| Rust | The module tree from `mod`, `use` and `Cargo.toml` |

## Walkthrough: a method that a subclass overrides

[base.py](example/reports/base.py) and [html.py](example/reports/html.py):

```python
class Report:
    def run(self):
        self.load()
        return self.render()      # which render?

class HtmlReport(Report):
    def render(self): ...
```

`self` may be a `Report` or an `HtmlReport`. [`selfCall`](../../internal/resolver/python.go) does this:

1. Find `render` on `Report`: found.
2. Look at every descendant of `Report`: `HtmlReport` has its own `render`.
3. The answer depends on the object, so record **both** as probable: `overridden_method` and
   `overriding_method`.

For `self.load()` no descendant changes the answer, so it is confirmed. `super().render()` is confirmed too,
because no subclass has several base classes that could change the order.

## Walkthrough: a method known only by its interface

[Shop.java](example-languages/java/shop/Shop.java) calls `put` twice:

```java
store.put(order);        // store is a Store, an interface
new Disk().put(order);   // certainly a Disk
```

1. The first call certainly refers to `Store.put`, so that edge is confirmed: `abstract_method_call`. The code that runs is in some
   implementation. `Disk` is the only one here, but another could be added or loaded later, so `Disk.put` is probable:
   `implementing_method`.
2. The object of the second call was just created, so `Disk.put` is confirmed: `constructed_instance_call`.

[Disk.java](example-languages/java/shop/Disk.java) calls `total()` and `total(2)`. Java allows several methods with one name, and
the arguments select one. Both edges are confirmed, each to a different line of [Order.java](example-languages/java/shop/Order.java).

In C, both [main.c](example-languages/c/main.c) and [tax.c](example-languages/c/tax.c) have a `static` function `rate`. Each call goes to the one in its own
file, although the names are equal.

## Demonstration

In the dashboard, open `run` in **Symbols**. Show one confirmed and two probable callees, and explain
them from the source.

## Trade-offs, limits and failures

- **Correct before complete.** In gin, 93% of the calls that Go's type checker links to local functions are
  confirmed here. Most others are probable. A wrong confirmed edge would mislead; a missing one is reported.
- **The whole project is resolved again on every run.** One changed file can change the meaning of a call in
  another. This is simple and correct, but it costs time in large repositories.
- **Python imports depend on `sys.path`**, which source code does not show. Only conventional locations count as
  certain, in [`locate`](../../internal/resolver/python.go).
- **Not covered:** callbacks, reflection, calls between languages.

## Questions faculty may ask

**Why not link by name when the name is unique?**
A unique name is still not proof. In `cache.save()`, `cache` can be a library object while the project has one
`save` of its own. An earlier version made this mistake: it linked `self.cache.save()` to the caller's own class.
In gin, 34 of 1,525 confirmed edges were wrong.

**How is an interface call handled in Go?**
The call certainly refers to the method in the interface, so that edge is confirmed: `interface_method_call`. Each type that
satisfies the interface may be the one that runs, so its method is probable: `implementing_method`. Go code never says which
types satisfy an interface. [`matchInterfaces`](../../internal/resolver/gointerfaces.go) compares the names and complete
signatures of all methods, as the compiler does.

**What are `inherits` and `implements` edges?**
They join types, not calls. `HtmlReport` inherits `Report`, and `Email` implements `Notifier`. Each resolver returns them from
`relations`, as in [`declaredBases`](../../internal/resolver/resolver.go).

**Was an error found while testing the new languages?**
Yes, several. In Rust, `handle.into_service()` was first recorded as a call to the function `handle`, and `.await` kept
the wrong type. A comparison of argument counts showed both. They are now cases in
[`TestRustCallResolution`](../../internal/indexer/rust_test.go).

**What happens with circular inheritance in broken code?**
[`maxClassDepth`](../../internal/resolver/python.go) limits the walk to 32 levels.

**What is the cost?**
Building the index is linear in the number of symbols, and most lookups take constant time. Python's search for
an import by its ending compares all module names, which is the slowest step.

## Check yourself

1. Why does `one` count every kind of symbol, and not only functions?
2. Why does a type conversion such as `Celsius(20)` in Go not become an edge?
3. Why is an unresolved call stored?
4. Why is `Disk.put` only probable for `store.put(order)`, although it is the only implementation?

## Exercises

1. In `reports/html.py`, delete the `render` method of `HtmlReport` and put `pass` in the class. Predict the edges
   from `run`, then check.
2. In `shop/notify.go`, give the `Notify` of `SMS` a second parameter: `Notify(message string, loud bool)`. Predict what happens
   to the edges of `SMS` and of `Announce`.
3. In `guess`, return `confirmed` instead of `probable`. Predict which tests fail, then run
   `go test ./internal/indexer` (see [Running the tests](../../README.md#running-the-tests)). Undo the change.

4. In the second project, remove `static` from `rate` in both C files. Predict what happens to the two calls, then re-index and look.

<details><summary>Answers</summary>

**Check yourself.** (1) If a function and a class share a name, the name alone does not say which is meant.
(2) It changes a value's type and runs no function. (3) So that an impact report can show it as a possible
caller. (4) The type allows any implementation, also one outside this repository.

**Exercise 1.** Nothing overrides `render` any more. `run` to `render` is one confirmed edge,
`same_class_call`.

**Exercise 2.** `SMS` no longer has the method that `Notifier` asks for. Its `implements` edge and the probable edge from
`Announce` disappear. Those of `Email` stay.

**Exercise 3.** `TestPythonCallResolution` and `TestGoAcrossFiles` fail, for example in the case `rebound_self`.

**Exercise 4.** Nothing changes: both stay confirmed, `same_file_call`, because each file sees its own definition. A real
linker would refuse the program, since it now has two functions `rate`. RepoMind does not link, so it cannot notice.
</details>
