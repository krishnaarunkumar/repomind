# 0006: Read Git data without Git

- Status: accepted and implemented on 2026-12-26

## Decision

RepoMind reads local Git repositories with a small reader of its own, `internal/gitread`. It does not start Git and does not use a Git
library.

## Reasons

- The configuration of a repository can make Git start other programs, for example as a file monitor or a filter. Switching off each
  known setting is not a protection against the next one.
- The images contain no Git, and stay small.
- RepoMind needs only a small part: names, commits, directories, files, and packs of version 2.
- A library would bring many more functions and dependencies than that.

## Consequences

- We maintain about 1,150 lines. A test compares every result with the real Git, and a second one feeds in random data.
- SHA-256 names, the `reftable` format, partial clones and objects stored elsewhere are not supported. RepoMind says so instead of giving
  a partial answer.
- A comparison of a local repository uses the files on disk, so an agent can ask about edits before a commit.
