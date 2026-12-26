# 4. Security sandbox

## Concept

RepoMind reads code written by strangers. We never run it, but parsers are programs too, and programs have bugs.
Imagine a chemist who opens an unknown sample inside a sealed box with gloves. If it explodes, the room is safe.

The box here is a separate process with **no network, no secrets and no files of ours**. It gets the text of a file
and gives back a list.

[SANDBOX.md](../SANDBOX.md) is the reference for guarantees and limits. This page explains the code.

## How it is built

```mermaid
flowchart LR
    subgraph Trusted
      W[Worker: files, database]
    end
    subgraph Isolated
      A[repomind analyze] --> P[python3, node, java, Rust analyzer]
    end
    W -- file contents --> A
    A -- symbols and calls --> W
```

- [`Sandbox`](../../internal/sandbox/sandbox.go) opens a [`Session`](../../internal/sandbox/sandbox.go), which is one
  isolated process.
- [`Bubblewrap`](../../internal/sandbox/bubblewrap.go) builds the box with Linux namespaces.
- [`Container`](../../internal/sandbox/container.go) connects to the analyzer container over a Unix socket, which works
  without a network.
- [`Serve`](../../internal/sandbox/child.go) is the loop inside the box. It first calls
  [`limitSelf`](../../internal/sandbox/limits_linux.go), which limits memory, CPU time and open files, and forbids
  writing files.
- [`writeFrame`](../../internal/sandbox/protocol.go) and [`readFrame`](../../internal/sandbox/protocol.go) send messages:
  four bytes with the length, then JSON.
- [`Verify`](../../internal/sandbox/sandbox.go) tests the box before the worker accepts jobs.

## Walkthrough: one file

1. The worker reads `cart.go` and checks that its hash has not changed.
2. [`roundTrip`](../../internal/sandbox/sandbox.go) sends it and waits at most 30 seconds.
3. The child parses it and answers.
4. [`validate`](../../internal/sandbox/protocol.go) checks the answer. A taken-over analyzer could send anything, so line
   numbers must exist in the file, kinds must be known, and the number of records is limited.
5. If the process died or sent nonsense, the error is `ErrSession`. The file becomes a diagnostic, and a new process
   handles the next file.

Before all this, `Verify` asks the child to try things: find a network, write to system directories, find variables
that look like secrets, list home directories. One success, and the worker refuses to start.

## Demonstration

With the stack running, try to reach out from inside the analyzer:

```bash
docker compose exec analyzer python3 -c "import socket; socket.create_connection(('1.1.1.1', 80), 2)"
docker compose exec analyzer python3 -c "open('/x', 'w')"
docker compose exec analyzer ls /repos
```

Expected: `Network is unreachable`, `Read-only file system`, and no such directory.

## Trade-offs, limits and failures

- **Two mechanisms.** Bubblewrap needs Linux namespaces that containers often forbid. The container version works in
  Docker on Linux and is designed for Docker Desktop on Windows, where it is untested.
- **Shared kernel.** Both share the kernel of the host. A virtual machine would be stronger and slower.
- **Processes in the analyzer container share a user.** A compromised one could disturb another that runs at the same
  time.
- **No unsafe option.** If isolation is missing, indexing does not work at all. This is called failing closed.

## Questions faculty may ask

**Docker already isolates. Why a separate container?**
The worker has the database password and the repositories. If parsing happened there, a parser bug would expose both.

**Why check from the inside?**
A configuration says what should be true. The probe tests what is true. A container with a network was refused this way
when we tried it.

**Why not run the project's own build to get better types?**
Build files can run any command. That would mean executing a stranger's code.

**Why does RepoMind not run Git in a repository?**
Settings inside a repository can name programs that Git starts. `headCommit` reads the files directly instead.

**Can an analyzer lie?**
Yes, about its own repository. `validate` stops impossible answers, not wrong ones.

## Check yourself

1. What does the analyzer receive: a path or contents? Why does it matter?
2. Name two things an attacker who controls the analyzer still cannot reach.
3. What is the difference between failing open and failing closed?

## Exercises

1. Start an analyzer with a network and let a worker check it. On Linux:

   ```bash
   docker run -d --rm --name open-analyzer -v open-sock:/run/repomind \
     -e REPOMIND_ANALYZER_SOCKET=/run/repomind/analyzer.sock repomind-analyzer
   docker compose run --rm -v open-sock:/run/repomind worker worker
   docker stop open-analyzer && docker volume rm open-sock
   ```

   Predict the message.
2. Read `TestHostileRepositoryRunsNothing` in [sandbox_test.go](../../internal/sandbox/sandbox_test.go) and explain each
   trap in its test repository.

<details><summary>Answers</summary>

**Check yourself.** (1) Contents. With a path it would need access to the files. (2) For example the database password,
the internet, other repositories. (3) Failing open continues without protection; failing closed stops.

**Exercise 1.** `container sandbox does not isolate: network is reachable (interfaces: eth0)`

**Exercise 2.** Discuss with a teammate, and check your explanation against the test.
</details>
