# Analysis sandbox

Repositories are untrusted. A crafted file could exploit a parser, and build files could run
commands. RepoMind therefore never builds, imports or runs repository code, and it parses in a
process that has nothing worth stealing.

## What never happens

- No build tool, package manager, test, hook or Git command runs on a repository. RepoMind reads the Git data itself. This
  happens outside the analyzer, in the worker and the server, in Go code with limits on every size.
- The Go toolchain is not used. Go files are parsed by Go's own library, and standard library types
  come from data embedded in RepoMind.
- JavaScript and TypeScript are read by the TypeScript compiler and Java by the Eclipse compiler, as
  libraries. C and C++ are read by Clang, which gets the headers of the
  repository as text. Rust is read by the parser of rust-analyzer alone. Plugins, build scripts, macros, annotation processors and build files of the repository are ignored.
- Python files are parsed with `ast.parse`. They are never imported or evaluated.

## How it works

The worker reads the files, skips symbolic links and sends the contents to an analyzer process over a
pipe or socket. The analyzer returns symbols and calls. It never gets a path it could open.

| Where the worker runs | Isolation |
| --- | --- |
| Compose, on Linux or Windows | A separate container: no network, read-only file system, no capabilities, no privilege gain, memory and process limits, no secrets |
| Directly on Linux | Bubblewrap: new namespaces, no network, read-only system files, empty environment |

Each session gets its own process with limits on memory, CPU time and output. Each file has a time
limit. A file that breaks its analyzer is recorded as a failure, and the rest continues.

Before the worker accepts jobs, it asks an analyzer to report what it can reach. If the analyzer finds
a network, a writable system directory, something that looks like a secret, or home directories, the
worker stops. No setting turns this off.

## Downloads from GitHub

The worker downloads GitHub's archive of one commit and unpacks it outside the analyzer. No Git runs.

- Only ordinary files that the scanner accepts are written, without permission to execute. Links, devices
  and names that leave the directory are skipped, and every write goes through a handle that cannot leave
  the directory.
- The archive may have 1 GB, 4 GB unpacked and 500,000 entries.
- Connections go to GitHub only, also after a redirect.
- The files are deleted after the job. If the worker is killed, a later start deletes them.

## What leaves the server

No code, unless the owner of a repository turns on search by meaning. Then it goes to Voyage AI. See
[MEANING.md](MEANING.md).

## Checked

On Linux on 2026-12-26, with both kinds of isolation:

- A repository with code that writes files on import or start-up, a Git setting that starts a program,
  a link to `/etc/passwd` and a deeply nested file was indexed. Nothing ran.
- An analyzer container that had a network was refused.
- From inside the analyzer container, the internet, the database and the repositories were out of
  reach, and the file system was read-only.

Automated tests cover the bubblewrap case and hostile archives. The container checks were run by hand and are not automated
yet.

## Limits

- The analyzer shares the host's kernel. A kernel flaw could defeat both kinds of isolation. A
  virtual machine would be stronger, and is worth revisiting before untrusted users can submit
  repositories.
- Analyzer processes in one container run as the same user and share a temporary directory. A
  compromised one could interfere with another repository that is being parsed at the same time.
- A compromised analyzer can return false symbols for its own repository.
- The worker is outside the sandbox and, for GitHub, has internet access. It unpacks archives, lists files, computes hashes and reads the current commit.
- The worker and the API can read everything under `REPOMIND_LOCAL_REPOS`.
