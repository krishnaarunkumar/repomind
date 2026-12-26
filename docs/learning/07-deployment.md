# 7. Deployment

## Concept

A **container** is a program packed with everything it needs, so it runs the same on every computer. RepoMind has several
programs that must find each other and start in the right order. **Docker Compose** describes them in one file and starts
them with one command.

## How it is built

```mermaid
flowchart TD
    PG[postgres] -->|healthy| M[migrate: runs once]
    M -->|succeeded| API[api]
    M -->|succeeded| W[worker]
    AN[analyzer: no network] -->|healthy| W
    W <-->|socket on a shared volume| AN
```

- [Dockerfile](../../Dockerfile) builds two images. `app` contains only our program and the dashboard, 29 MB, without a shell.
  `analyzer` adds the programs that
  read each language, 850 MB. Each is built in its own stage, and only the result is copied.
- [compose.yaml](../../compose.yaml) describes the services, networks and volumes.
- [main.go](../../cmd/repomind/main.go) is one program with several commands. `migrate`, `serve` and `worker` run in the
  same image.
- [`Load`](../../internal/config/config.go) reads all settings from the environment and reports every mistake at once.

| Service | Network | Has the database password | Sees repositories |
| --- | --- | --- | --- |
| postgres | database | Yes | No |
| api | database and public | Yes | Read-only |
| worker | database and public | Yes | Read-only, and downloads from GitHub |
| analyzer | None | No | No |

## Walkthrough: `docker compose up -d --build --wait`

1. PostgreSQL starts. Its health check runs `pg_isready` until it answers.
2. `migrate` runs [`Migrate`](../../internal/store/postgres/store.go). A lock makes a second migration wait. It ends with
   success.
3. `api` starts. Its health check asks `/readyz`, which checks the database and the schema version.
4. `worker` starts once the analyzer is healthy, and tests the sandbox before it takes jobs.
5. `--wait` returns when all are healthy.

## Demonstration

```bash
docker compose ps
docker compose down
docker compose up -d --wait
```

Show that the repositories are still there: the database is on the volume `postgres-data`. Do **not** use `down -v`, which
deletes it.

## Trade-offs, limits and failures

- **One program, several roles.** One image to build and one version everywhere.
- **Linux containers on Windows.** There is one deployment to maintain. It has not been run on Windows yet, so do not claim
  that it works there.
- **The password is fixed at the first start.** PostgreSQL ignores a later change in `.env`.
- **Only your own computer can connect**, because the port is published on `127.0.0.1`.
- **One database server.** If it is lost, the index is lost, but it can be built again from the source.

## Questions faculty may ask

**What if PostgreSQL restarts while everything runs?**
The programs reconnect. We tried it: the worker logged one error and then continued with the next job.

**Why is migration a separate step?**
Two servers that start together could both change the schema. It also lets the others refuse to start when the schema does
not match, in [`Ready`](../../internal/store/postgres/store.go).

**Why does the image have no shell?**
An attacker who gets in finds no tools, and there is less to update. The health check is a command of our own program.

**Where are secrets kept?**
In `.env`, which Git ignores and which `.dockerignore` keeps out of the images.

## Check yourself

1. Why is waiting for "healthy" better than waiting ten seconds?
2. Which service would you scale to index more repositories at once?
3. How do the worker and the analyzer talk without a network?

## Exercises

1. Remove the password from `.env` and run `docker compose config`. Predict the result. Put it back.
2. Run `docker compose stop analyzer`, start an index job, and predict its result. Then start the analyzer again.
3. Back up the database and restore it with your system's guide.

<details><summary>Answers</summary>

**Check yourself.** (1) It is long enough on a slow computer and no longer than needed on a fast one. (2) The worker. Jobs are
claimed once, so several workers can share the queue. (3) Through a Unix socket, a special file on a shared volume.

**Exercise 1.** Compose stops with `Set REPOMIND_DB_PASSWORD in .env`.

**Exercise 2.** The job fails with `start analyzer sandbox`, and the previous index stays available.

**Exercise 3.** Success means that your repositories and their numbers are unchanged.
</details>
