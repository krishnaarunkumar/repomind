# Run RepoMind on Windows

**Untested.** These steps have not been run on a Windows machine. They use the same Linux containers
and Compose file that were tested on Linux. Windows is supported only once
[the checks](decisions/0002-cross-platform-deployment.md#acceptance-criteria) have passed there.

## Before you start

- Windows 10 (22H2) or Windows 11, with virtualization turned on.
- WSL2: run `wsl --install` in an administrator PowerShell window, then restart.
- Docker Desktop with **Settings > General > Use the WSL 2 based engine** turned on.
- Git for Windows.
- About 4 GB of free memory and 5 GB of disk space.

## Start

In PowerShell:

```powershell
git clone https://github.com/krishnaarunkumar/repomind.git
cd repomind
Copy-Item .env.example .env
[guid]::NewGuid().ToString("N")
notepad .env
```

Copy the printed value after `REPOMIND_DB_PASSWORD=`, save the file, then:

```powershell
docker compose up -d --build --wait
```

The first build takes a few minutes. The command returns when every service is healthy. Open
<http://localhost:8080>.

## Add a repository

RepoMind reads one directory of your choice, mounted read-only. Set it in `.env`, with forward
slashes:

```text
REPOMIND_LOCAL_REPOS=C:/Users/you/code
```

Run `docker compose up -d --wait` again. In the dashboard, the project `C:\Users\you\code\my-project`
is `/repos/my-project`. Without this setting, the directory is this checkout and its path is `/repos`.

Reading a Windows drive from a container is slow for large repositories. The database is not affected,
because it uses a Docker volume.

## Everyday commands

```powershell
docker compose ps                    # health of each service
docker compose logs -f api worker    # logs
docker compose down                  # stop, keep the data
docker compose up -d --wait          # start again
```

To update, run `git pull` and then `docker compose up -d --build --wait`.

The services start with Docker Desktop. To have that happen when you sign in, turn on **Settings >
General > Start Docker Desktop when you sign in**.

`docker compose down -v` deletes the database.

## Back up and restore

```powershell
docker compose exec postgres pg_dump -U repomind -Fc -f /tmp/repomind.dump repomind
docker compose cp postgres:/tmp/repomind.dump .
```

To replace the current data with a backup:

```powershell
docker compose stop api worker
docker compose cp repomind.dump postgres:/tmp/repomind.dump
docker compose exec postgres pg_restore -U repomind -d repomind --clean --if-exists /tmp/repomind.dump
docker compose up -d --wait
```

## Problems

| What you see | What to do |
| --- | --- |
| `Set REPOMIND_DB_PASSWORD in .env` | Fill in the setting. Check that the file is named `.env`, not `.env.txt` |
| `error during connect` or a missing pipe | Start Docker Desktop and wait until it is running |
| `password authentication failed` | The database keeps its first password. Put that one back, or delete the data with `docker compose down -v` |
| `port is already allocated` or `access permissions` for the port | Set `REPOMIND_PORT` in `.env` to another number |
| `path must be an existing directory inside a directory this server allows` | Use the path as the container sees it, under `/repos` |

Do not put this server on a network yet. Compose publishes it to `127.0.0.1` only, without HTTPS, and it has no
sign-in until you [connect GitHub](GITHUB.md).
