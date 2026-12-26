# 9. Git changes and tests

## Concept

Before you hand in a change, two questions matter: what else can it break, and which tests should I run? RepoMind answers in four
steps, like dominoes: **files** that differ, **functions** in those lines, **code that uses** them, and **tests** among that code.

A Git repository is a store of **objects**, each named by a hash of its content:

| Object | Holds |
| --- | --- |
| Blob | The content of one file |
| Tree | One directory: names, each with the hash of a blob or tree |
| Commit | The hash of a tree, the commits before it, author, time and message |

Two directories with the same hash are equal, so a comparison can skip them without looking inside.

## How it is built

- [`Open`](../../internal/gitread/repo.go) opens a repository **without starting Git**, because its configuration can make Git run other
  programs. [`Resolve`](../../internal/gitread/repo.go) turns `HEAD`, a branch, a tag or a short ID into a commit.
- [`packed`](../../internal/gitread/objects.go) reads objects from packs. Git stores many objects there as the difference to a similar
  one, and [`patch`](../../internal/gitread/objects.go) rebuilds them.
- [`Lines`](../../internal/gitread/lines.go) compares two texts and returns **hunks**: places where lines differ. It uses the algorithm
  of Myers, which finds the smallest number of added and removed lines.
- [`Changes`](../../internal/service/changes.go) joins it all. [`compareLocal`](../../internal/service/changes.go) reads the files on
  disk, so edits without a commit count. [`compareGitHub`](../../internal/service/changes.go) asks GitHub for the difference.
- [`changedSymbols`](../../internal/service/changes.go) finds the innermost function or type around each changed line.
- [`relatedTests`](../../internal/graph/tests.go) looks for tests in the result of the impact search.
- [`History`](../../internal/store/postgres/history.go) answers from two tables, `commits` and `commit_files`. The worker fills them in
  each index run.

## Walkthrough: one edited line

In [cart.go](example/shop/cart.go) you change `118` to `119`, save, re-index and open **Changes**.

1. The base is `HEAD`. Every source file on disk is hashed as Git would do it. Only `cart.go` differs from the commit.
2. `Lines` gives one hunk: one line removed, one added.
3. The line is inside `addTax`, so `addTax` is modified.
4. The impact search starts there: `Total` is direct, `main` and `TestTotal` are transitive.
5. `TestTotal` is a test, because of its name and because its file ends in `_test.go`. It is the test to run.

## How a test is recognised

[`IsTestFile`](../../internal/graph/tests.go) knows the usual names, such as `test_cart.py`, `cart.test.ts` and `CartTest.java`, and
directories such as `tests`. A test is **related** only when calls lead from it to the changed code. The path is the evidence. An equal
name, as in `cart` and `test_cart`, is never enough.

In JavaScript a test is often a function without a name: `it('adds', () => { total(); })`. Then the file is listed.

## Demonstration

Do the walkthrough on the screen. Then choose an earlier commit of a repository with a longer history, open the arrow next to a file, and
show which files often changed in the same commits.

## Trade-offs, limits and failures

- **Our own reader instead of Git.** It is safe, but it is code that we maintain. It does not read repositories that use SHA-256, the
  `reftable` format or objects stored elsewhere, and says so.
- **Removed functions** can be listed only when the base commit has an index whose files equal the commit. Otherwise the report says that
  they are missing.
- **Lines outside functions**, such as constants and imports, are reported, but what depends on them is not traced.
- **Changing together is a habit, not a dependency.** Two files can change together because one person works on both. Commits with more
  than 30 files are left out, because a reformat would join everything.
- **RepoMind does not measure coverage.** A related test may not check the changed line, and an unrelated one may, for example through a
  running server.
- **Earlier names of a file are not followed** in its history.

## Questions faculty may ask

**How do you know that your Git reader is right?**
`TestSameAsGit` makes a repository with 62 commits and compares every commit, file list and file content with the real Git, before and
after packing. `FuzzPack` feeds it random data, which must give an error and never a crash.

**Could a crafted repository make you open another one?**
A `.git` file can point to another directory. [`linked`](../../internal/gitread/repo.go) accepts that only when the other directory points
back, which a stranger cannot arrange.

**Why SHA-1, which is broken?**
Git names files that way, and RepoMind only compares names. It protects nothing with it.

**A new function often shares its last brace with the one before. How do you avoid blaming the wrong function?**
The same difference can be described in several ways. [`slide`](../../internal/gitread/lines.go) moves it so that it begins at an empty
line, as Git does.

**Why are merges left out of the history?**
Their changes are already in the commits that they join, and would count twice.

## Check yourself

1. Why does a file with Windows line ends not count as changed?
2. Why can the list of removed functions be missing?
3. A test calls the changed function through an interface. How is it listed?

## Exercises

1. In `shop/cart.go`, add only the comment `// addTax adds 18 percent.` above `addTax`, and re-index. Predict the changed files, the
   changed functions and the note.
2. Ask for the impact of `addTax` with depth 1. Predict the related tests.
3. In `slide`, return 0 at the start. Predict which test fails, then run `go test ./internal/gitread`. Undo it.

<details><summary>Answers</summary>

**Check yourself.** (1) `compareLocal` also compares the text with plain line ends, because Git on Windows can write other ones than it
stores. (2) The base has no index, or its index was made with edits that were not in the commit. (3) As probable.

**Exercise 1.** One file, one added line, no changed function. The comment is above the function and not inside it, so the note says that
one file also changed outside functions and types.

**Exercise 2.** None. `TestTotal` is two steps away. The report says that no test was found.

**Exercise 3.** `TestLines`, in the case of a new function that begins like the next one.
</details>
