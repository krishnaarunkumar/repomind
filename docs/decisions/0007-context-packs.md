# 0007: Context packs are made by rules, and code is read when needed

- Status: accepted and implemented on 2026-12-26

## Decision

A context pack is chosen by fixed rules: words, relationships, tests and history. No language model takes part. Search by meaning can add
candidates, when the owner of a repository allowed it.

RepoMind stores no source code. When a pack is made, code is read from the disk or from GitHub at the indexed commit, and compared
with the hash from the index.

## Reasons

- The same question gives the same answer, and every item can say why it is there.
- It costs nothing and works without a key.
- A copy of private code in our database would be one more thing to protect. On GitHub, reading with the access of the user means that
  somebody who lost access gets nothing.

## Consequences

- A local file that changed after the index run is left out, and the pack says so.
- A pack for a GitHub repository needs one request for each file, at most 40.
- The database holds the different words of each function, sorted. They tell something about private code, but the code cannot be put
  together from them.
- The weights were set by hand with replayed commits. Commits that were not used for this are kept to measure the result.
