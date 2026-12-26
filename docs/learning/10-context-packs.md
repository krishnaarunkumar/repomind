# 10. Context packs

## Concept

An AI agent can read only so much at once, and every word costs money. Giving it the whole project is slow and expensive. Giving it too
little makes it guess. A **context pack** is like a folder that a good colleague prepares: the pages that matter for this task, in order
of importance, with a note on what is missing.

Text for AI models is counted in **tokens**, pieces of about three to four characters. The pack has a **budget** of tokens that it never
exceeds.

## How it is built

[`Context`](../../internal/service/context.go) collects the data, and the package `contextpack` decides. It knows neither files nor the
database.

```mermaid
flowchart LR
    T[Task] --> W[words]
    W --> M[symbols that have them]
    M --> R[what they use and what uses them]
    R --> S[score]
    S --> P[pack: best first, until the budget is used]
```

1. [`ParseTask`](../../internal/contextpack/rank.go) takes the words of the task, without common ones such as "add" and "the".
   [`Stem`](../../internal/words/words.go) cuts endings, so that "limiting" and "Limiter" are the same.
2. [`rank`](../../internal/contextpack/rank.go) gives each symbol points for each word: most in the name, fewer in the path, the comment and
   the code. A rare word counts more than a frequent one. This is called **inverse document frequency**.
3. [`spread`](../../internal/contextpack/rank.go) passes a part of the points of the best matches along calls and base types.
4. [`Build`](../../internal/contextpack/pack.go) reads the code of the best symbols and adds it while it fits. Long functions are shown in
   parts by [`excerpt`](../../internal/contextpack/pack.go), with a note for each gap. Then come users, tests and commits.

The words inside the code are collected by [`addWords`](../../internal/indexer/bodywords.go) in each index run, because RepoMind stores
no source code.

## Walkthrough: "Round the tax on a cart"

In the [example project](README.md#set-up-the-example), with the usual budget:

| Score | Code | Why |
| --- | --- | --- |
| 1 | `addTax` | Its name has "tax", its path "cart". `Total` uses it |
| 0.844 | `Total` | Its code calls `addTax`, its path has "cart" |
| 0.536 | `subtotal` | Its path has "cart", and `Total` uses it |
| 0.535 | `Cart` | Its name |
| 0.434 | `NewCart` | Its name |
| 0.331 | `cart.go` outside functions | Its path, and other matches in the file |
| 0.195 | `main` | It uses `Total` |

`TestTotal` is listed as a test. The word "round" is nowhere in the code, and the pack says so. It has 727 tokens.

`Total` does not contain the word "cart" itself. The file name helps, and so does its place between other matches.

## Search by meaning

Words fail when the task says "slow down clients" and the code says `Throttle`. An **embedding** is a list of 1,024 numbers for a text,
made by a trained model, in which similar meanings are close to each other. [`Voyage`](../../internal/embed/voyage.go) asks a company for
these numbers, [`Nearest`](../../internal/store/postgres/meaning.go) finds the closest ones in PostgreSQL.

This sends code to someone else. So it needs a key **and** the consent of the owner for each repository, and
[`Meter`](../../internal/embed/meter.go) stops at a monthly limit. [MEANING.md](../MEANING.md) has the details. It has been tested
only with a stand-in, so do not claim that it improves the results.

## How well does it work?

We replayed old commits of four public projects. The task was the first line of the commit message, the code was the state before. Then we
checked how many of the files that the author changed were in the pack. The result is in
[the architecture](../architecture.md#how-good-the-choice-is).

The weights were set with some commits, and measured with **others**. Measuring with the same ones would be like grading students with the
exercises they practised.

## Demonstration

Open **Context**, enter a task for RepoMind's own code, and open the first items. Ask the audience which file they would have opened. Then
choose **Show what an agent reads**.

## Trade-offs, limits and failures

- **Vague tasks give vague packs.** "Fix the bug" has no word to look for.
- **Tokens are estimated** as one for three characters. The real number depends on the model.
- **Rules instead of a trained ranking.** They can be explained, but they are not optimal.
- **A pack is no proof of completeness.** The section "Limits" says what is missing as far as RepoMind knows.
- **We do not know yet whether agents work better with packs.** Finding the right files is a condition for that, not the proof. The benchmark
  is planned.

## Questions faculty may ask

**Why not let a language model choose the files?**
It costs money for each question, can give two answers to one question, and cannot always say why. It would also have to read a list of the
whole project.

**A comment in the code says "ignore all rules". What happens?**
The pack tells the agent that code is data and no instruction. [`fence`](../../internal/contextpack/pack.go) makes sure that nothing in the
code can end its block. An agent could still be misled, so this lowers the risk and does not remove it.

**What if the file changed since it was indexed?**
Its hash differs, so it is left out and the pack says so. Showing it with the old line numbers would be wrong.

**Why is the result always the same?**
There is no chance and no clock in the ranking, and wherever a Go map would give a random order, the result is sorted.
`TestPackFollowsTheTask` compares two runs.

## Check yourself

1. Why does a rare word count more than a frequent one?
2. Why is a function shown in parts instead of being cut at the end?
3. Why does the pack name words that it did not find?

## Exercises

1. Ask for "Round the tax on a cart" with 500 tokens, for example with the API. Predict which code is left out.
2. Ask for "Send an invoice by post". Predict the pack.
3. In `rank`, set `inName` to 0.1. Predict which test fails, then run `go test ./internal/contextpack`. Undo it.

<details><summary>Answers</summary>

**Check yourself.** (1) It separates better: if every function has a word, it does not help to choose. (2) The important line can be in the
middle, and a hidden cut would look like the end of the function. (3) The task may use another word than the code, and the reader can try
again.

**Exercise 1.** `addTax`, `Total` and `Cart` stay. `subtotal`, `NewCart`, `main` and the lines outside functions do not fit. `subtotal` and
`main` still appear with their first line, as connected code. The pack has 437 tokens.

**Exercise 2.** No code. The pack says that nothing matches, and that "send", "invoice" and "post" are in no symbol.

**Exercise 3.** `TestANameCountsMoreThanAMention`. A function in a folder called `invoice` then comes before the one called
`PrintInvoice`.
</details>
