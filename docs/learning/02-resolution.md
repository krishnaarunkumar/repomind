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
  language rules.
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

This is the main path. Python inheritance adds the rules below.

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

## Demonstration

In the dashboard, open `run` in **Symbols & search**. Show one confirmed and two probable callees, and explain
them from the source.

## Trade-offs, limits and failures

- **Correct before complete.** In gin, 54% of the calls that Go's type checker links to local functions are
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
The target is chosen at run time. The edge is probable if one method has that name, otherwise the call is
unresolved with the reason `interface_dispatch`.

**What happens with circular inheritance in broken code?**
[`maxClassDepth`](../../internal/resolver/python.go) limits the walk to 32 levels.

**What is the cost?**
Building the index is linear in the number of symbols, and most lookups take constant time. Python's search for
an import by its ending compares all module names, which is the slowest step.

## Check yourself

1. Why does `one` count every kind of symbol, and not only functions?
2. Why does a type conversion such as `Celsius(20)` in Go not become an edge?
3. Why is an unresolved call stored?

## Exercises

1. In `reports/html.py`, delete the `render` method of `HtmlReport` and put `pass` in the class. Predict the edges
   from `run`, then check.
2. Append a second type with a `Total` method to `shop/notify.go`:
   `type Invoice struct{}` and `func (Invoice) Total() int { return 0 }`.
   Predict what happens to `cart.Total()` in `main.go`.
3. In `guess`, return `confirmed` instead of `probable`. Predict which tests fail, then run
   `go test ./internal/indexer` (see [Running the tests](../../README.md#running-the-tests)). Undo the change.

<details><summary>Answers</summary>

**Check yourself.** (1) If a function and a class share a name, the name alone does not say which is meant.
(2) It changes a value's type and runs no function. (3) So that an impact report can show it as a possible
caller.

**Exercise 1.** Nothing overrides `render` any more. `run` to `render` is one confirmed edge,
`same_class_call`.

**Exercise 2.** Two methods have the name, so the guess is gone. The call is unresolved,
`unknown_receiver_type`, and there is no edge. The impact of `Cart.Total` changes to "possible" with one
unresolved call.

**Exercise 3.** `TestPythonCallResolution` and `TestGoCallResolution` fail, for example in the case
`receiver_shadowed_inside_the_method`.
</details>
