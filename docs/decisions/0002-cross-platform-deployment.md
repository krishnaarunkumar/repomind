# 0002: Linux and Windows deployment

- Status: requirement accepted on 2026-12-26; the design below is not implemented yet
- Scope: how RepoMind runs on Linux and on Windows 10/11

## Decision

The supported deployment on both systems is the same Docker Compose stack of Linux containers. On
Windows it runs in Docker Desktop with the WSL2 backend. There is no separate Windows build of the
application, so operating system differences stay in the setup instructions.

The Go binaries and the frontend also build natively on each system. The connector (Milestone 6)
runs on the user's own machine, so it must work natively on Windows as well as build there.

## Rules

1. **Start with Compose only.** `docker compose up` is the whole startup. `make` and shell scripts
   may be developer shortcuts, never a required step.
2. **Configuration comes from the environment.** No host path is hardcoded. An example environment
   file lists every setting, and the same file works on both systems.
3. **Named volumes hold all persistent data**: the database, and any fetched source that is kept.
   Repositories are not placed on a Windows drive mount, which is slow, case-insensitive, and
   rejects some file names that are valid in Git.
4. **Startup follows health, not timing.** PostgreSQL has a health check, migrations run once and
   must succeed, then the API and worker start. The API has a health check of its own. Services also
   retry the database connection, because ordering does not cover a later database restart.
5. **OS-specific code is isolated.** It sits behind an interface in its own package, with build tags
   where needed. Today that means only the analysis sandbox.
6. **Text files use LF**, enforced by `.gitattributes`.
7. **Image versions are pinned**, and every image must be available for amd64.

## Analysis sandbox

Bubblewrap exists only on Linux, and containers often block the nested namespaces it needs. The
sandbox is therefore an interface with two planned implementations:

| Where the worker runs | Isolation |
| --- | --- |
| Directly on Linux (development) | Bubblewrap |
| Compose, on Linux or Windows | A separate analyzer container: no network, read-only root, no capabilities, resource limits, no secrets |

The worker and analyzer container exchange data over a shared volume, because the analyzer has no
network. Milestone 1 must prove this with the hostile-repository test. If isolation is unavailable,
analysis is refused; it never falls back to running without a sandbox. Running the worker natively
on Windows, outside Compose, is not supported for this reason.

## Known portability issues

Found by reviewing the code on 2026-12-26:

| Issue | Fix in |
| --- | --- |
| The Python interpreter is hardcoded as `python3`, a name that Windows installs may not have | Milestone 1, as a setting |
| The Python parser script is passed as a command-line argument, and Windows limits a command line to 32,767 characters. It is about 15,000 today, so it fits but has little room to grow | Milestone 1, with the sandbox change |
| The build instructions rely on `bin/repomind` and `make` | Milestone 1, with Compose |

`go build` for Windows, Linux (both amd64 and arm64) and macOS (arm64) succeeds with
`CGO_ENABLED=0`, and `go vet` passes for Windows. Nothing has been run on Windows. The tree-sitter
bindings planned for Milestone 3 need cgo, which ends simple cross-compiling for the analyzer. It is
built inside its Linux image; the connector must not depend on it.

## Work by milestone

- **1:** Compose stack with PostgreSQL + pgvector, migration, API and worker services, health checks
  and volumes; analyzer container; first versions of `docs/DEPLOYMENT-LINUX.md` and
  `docs/DEPLOYMENT-WINDOWS.md`, written from commands that were run where possible and marked
  untested where not.
- **3 and 5:** Analyzer runtimes and provider settings added to the images, example environment file
  and both guides.
- **6:** Connector built and tested natively for Windows, with PowerShell setup instructions.
- **8:** Full verification on both systems.

## Acceptance criteria

These add to the final acceptance criteria. Each must pass on Linux and on a real Windows 10 or 11
machine with Docker Desktop and WSL2:

1. A fresh clone starts by following only that system's guide, using PowerShell on Windows.
2. Every service becomes healthy from a cold start, without manual restarts.
3. A repository can be added, indexed and searched, and an impact report opened in the dashboard.
4. The data is still there after `docker compose down` and `up`, and after a reboot.
5. The hostile-repository test passes inside the deployed stack.
6. The connector works from an AI coding client on the host.

Cross-compiling, or testing under Linux, does not count as Windows verification. Until a Windows run
is recorded, the status table and Windows guide say that Windows is untested.
