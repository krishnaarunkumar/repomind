# Run RepoMind on Linux

Tested on 2026-12-26 on CachyOS (Arch) with Docker Compose 5.8, on amd64. Other distributions and
arm64 are untested.

## Before you start

- Docker Engine with the Compose plugin, and permission to use it (`docker run --rm hello-world`).
- About 4 GB of memory and 5 GB of disk space.

## Start

```bash
git clone https://github.com/krishnaarunkumar/repomind.git
cd repomind
cp .env.example .env
sed -i "s/^REPOMIND_DB_PASSWORD=.*/REPOMIND_DB_PASSWORD=$(openssl rand -hex 24)/" .env
docker compose up -d --build --wait
```

The first build downloads base images and takes a few minutes. The command returns when every service
is healthy. Open <http://localhost:8080>.

## Add a repository

RepoMind reads one directory of your choice, mounted read-only. Set it in `.env`:

```bash
REPOMIND_LOCAL_REPOS=/home/you/code
```

Run `docker compose up -d --wait` again. In the dashboard, a project in `/home/you/code/my-project` is
`/repos/my-project`. Without this setting, the directory is this checkout and its path is `/repos`.

The containers run as user 10001, so that user must be able to read the files. If a repository is
private to you, `chmod -R o+rX my-project` allows it, and also allows other users of the computer.

On systems with SELinux, such as Fedora, the mount may need a label. This is untested.

## Everyday commands

```bash
docker compose ps                          # health of each service
docker compose logs -f api worker          # logs
docker compose down                        # stop, keep the data
docker compose up -d --wait                # start again
git pull && docker compose up -d --build --wait   # update
```

The services start again after a reboot if Docker itself starts at boot.

`docker compose down -v` deletes the database.

## Back up and restore

```bash
docker compose exec postgres pg_dump -U repomind -Fc -f /tmp/repomind.dump repomind
docker compose cp postgres:/tmp/repomind.dump .
```

To replace the current data with a backup:

```bash
docker compose stop api worker
docker compose cp repomind.dump postgres:/tmp/repomind.dump
docker compose exec postgres pg_restore -U repomind -d repomind --clean --if-exists /tmp/repomind.dump
docker compose up -d --wait
```

## Problems

| What you see | What to do |
| --- | --- |
| `Set REPOMIND_DB_PASSWORD in .env` | Fill in the setting in `.env` |
| `password authentication failed` | The database keeps its first password. Put that one back, or delete the data with `docker compose down -v` |
| `port is already allocated` | Set `REPOMIND_PORT` in `.env` |
| `path must be an existing directory inside a directory this server allows` | Use the path as the container sees it, under `/repos` |
| The worker keeps restarting | `docker compose logs worker`. It stops when the analyzer is not isolated or the database is missing |

Do not put this server on a network yet. Compose publishes it to `127.0.0.1` only, without HTTPS, and it has no
sign-in until you [connect GitHub](GITHUB.md).
