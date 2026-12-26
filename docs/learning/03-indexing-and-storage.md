# 3. Indexing and storage

## Concept

Indexing takes seconds or minutes, so it cannot happen while a browser waits. The API writes a **job** in a
table, and a **worker** picks it up. This is like an order slip in a kitchen: the waiter does not cook.

The result is a **revision**: a complete photograph of the code. It is never edited. A new run makes a new
photograph, and readers move from the old one to the new one at once.

## How it is built

[`Index`](../../internal/indexer/indexer.go) runs the steps:

1. Scan the files and read the current commit with [`headCommit`](../../internal/indexer/head.go).
2. Compute a [`cacheKey`](../../internal/indexer/indexer.go) per file from its language, analyzer version, module
   path, file path and content hash, and the files around it for Go, C and C++. Files with a cached result are not parsed again.
3. Parse the others in the sandbox with several workers in parallel, in
   [`analyse`](../../internal/indexer/indexer.go).
4. [`assemble`](../../internal/indexer/assemble.go) numbers the records and connects methods to their types.
5. Resolve calls ([module 2](02-resolution.md)).
6. [`SaveSnapshot`](../../internal/store/postgres/snapshots.go) writes everything in one transaction. Then `ANALYZE` counts the
   rows, so that PostgreSQL chooses fast ways to read them.
7. [`saveHistory`](../../internal/jobs/history.go) stores the newest commits ([module 9](09-git-changes.md)).

### The job queue

[`ClaimJob`](../../internal/store/postgres/jobs.go) gives a job to one worker. `FOR UPDATE SKIP LOCKED` locks the
chosen row, and other workers skip it instead of waiting.

A worker holds a **lease** of 60 seconds and renews it while it works, in
[`execute`](../../internal/jobs/worker.go). If it dies, nobody renews, and another worker may take the job.

```mermaid
stateDiagram-v2
    [*] --> queued
    queued --> running: claimed
    running --> succeeded
    running --> failed: error
    running --> queued: worker shuts down
    running --> running: lease expired, next attempt
    running --> failed: third attempt lost
```

### The tables

[The schema](../../migrations/0001_init.sql) has a `workspaces` table at the top. A workspace has `repositories`, a
repository has `revisions`, and a revision has `files`, `symbols`, `imports`, `call_sites`, `edges` and
`diagnostics`. `analysis_cache` and `index_jobs` belong to a repository.

Symbols are numbered from 1 in every revision, so the key is the pair `(revision_id, id)`.
[`symbolKey`](../../internal/indexer/assemble.go) gives the public ID, such as `sym_b77e…`: a hash of language, file,
kind, qualified name and position among equal names.

## Walkthrough: editing one file

You change `shop/cart.go` and re-index the example:

1. Six files are hashed. The Python files are in the cache. The three files of the package `shop` and `main.go`, which imports it,
   have new keys, because a changed type could change their meaning.
2. Four files are parsed. The job shows `changed_files: 4`. An edit of a Python file would give 1.
3. All calls are resolved again, because the change could affect other files.
4. A new revision is written, and `current_revision_id` points to it.
5. The old revision had the same commit, so it is removed.

If you undo the edit and re-index, `changed_files` is 0: the earlier result is still in the cache.

## Demonstration

Re-index the example without changes, then after an edit, and show `changed_files` at
`/api/v1/repositories/1/index-status`. Then stop a worker while it holds a job:

```sql
SELECT id, status, attempt, worker, lease_expires_at FROM index_jobs ORDER BY id DESC LIMIT 3;
```

Start a full rebuild of a larger repository, run `docker kill repomind-worker-1`, then
`docker compose up -d worker`. After the lease ends, the same job runs with `attempt` 2.

## Trade-offs, limits and failures

- **PostgreSQL as the queue.** No second system to run, and a job and its data share a database. A message broker
  would handle far more jobs per second, which RepoMind does not need.
- **Whole revisions instead of updates.** Readers never see a mixture, and a failed run changes nothing. The cost
  is disk space, limited by keeping five revisions.
- **Failures are not cached**, so a file that failed is tried again.
- **An analyzer that cannot start fails the job.** It is not retried automatically. The previous revision stays.
- **The commit does not show uncommitted edits.** Two runs with different files can show the same commit.
  `tree_hash` differs.

## Questions faculty may ask

**Two workers ask for a job at the same moment. What prevents both from getting it?**
The row lock. The second worker skips the locked row. `TestJobsAreClaimedOnce` checks this.

**A worker was only slow, and its job was given away. Can it overwrite the new result?**
It learns that the lease is lost when it next renews, and stops. Progress and the end of a job are written only
where `worker` is still its own name, in [`ownJob`](../../internal/store/postgres/jobs.go). A small gap remains: a
worker that loses the lease while it is saving can still publish its revision. That revision is complete, only
possibly older.

**What if the server crashes while saving?**
PostgreSQL rolls the transaction back. `TestFailedSnapshotLeavesTheCurrentOne` checks this.

**Why hash symbols instead of using database numbers?**
Numbers change in every revision. A link to a symbol should keep working.

**Why was a report slow right after indexing?**
Without statistics, PostgreSQL expected one row where there were thousands, and compared all with all. The same query on gin
took 2 seconds before `ANALYZE` was added, and 0.2 seconds after.

**Why not a graph database?**
Storage is a list of edges, and RepoMind loads one revision and searches it in memory. A graph database would be a second
system to run and keep consistent. We have not compared their speed.

## Check yourself

1. Why is the analyzer version in the cache key?
2. What stops one repository from having two active jobs?
3. Which edits change a symbol's public ID?

## Exercises

1. Note the ID of `addTax` from the page address. Add a comment line above it and re-index. Then rename the function
   and re-index. Predict both IDs.
2. Start two full rebuilds quickly after each other with the API. Predict the second answer.
3. In `ClaimJob`, remove the condition about `lease_expires_at` from the second query. Which test fails? Undo it.

<details><summary>Answers</summary>

**Check yourself.** (1) A better analyzer gives other results for the same file. (2) The unique index
`index_jobs_one_active`. (3) Renaming or moving it, changing its kind, or adding an equal declaration before it.

**Exercise 1.** The comment changes nothing: line numbers are not part of the ID. The rename gives a new ID.

**Exercise 2.** Error `repo_busy`, HTTP status 409, if the first has not finished yet.

**Exercise 3.** `TestAbandonedJobsAreRetriedThenFailed`.
</details>
