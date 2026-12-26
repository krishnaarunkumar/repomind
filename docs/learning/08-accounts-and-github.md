# 8. Accounts and GitHub

## Concept

**Authentication** asks who you are. **Authorisation** asks what you may do. RepoMind never sees a password: GitHub confirms
who someone is, and GitHub also decides which repositories that person may read.

Think of a hotel. The reception (GitHub) checks your passport and gives you a card. The card opens your room, not the others,
and stops working after a day.

## How it is built

```mermaid
sequenceDiagram
    participant B as Browser
    participant R as RepoMind API
    participant G as GitHub
    B->>R: Continue with GitHub
    R-->>B: go to GitHub (state), cookie (state, verifier)
    B->>G: approve
    G-->>B: go back (code, state)
    B->>R: code, state, cookie
    R->>G: code, client secret, verifier
    G-->>R: user token
    R-->>B: session cookie
```

- [`startSignIn`](../../internal/api/auth.go) and [`finishSignIn`](../../internal/api/auth.go) are the two ends of this
  exchange, which is called **OAuth**.
- [`authenticate`](../../internal/api/auth.go) runs before every private route. It turns the cookie into an
  [`Actor`](../../internal/service/accounts.go): a user and a workspace.
- [`checkAccess`](../../internal/service/accounts.go) asks GitHub whether the user may still read a repository.
- [`Download`](../../internal/github/archive.go) fetches one commit for the worker.
- [The migration](../../migrations/0002_accounts_and_github.sql) adds `users` and `sessions`.

RepoMind uses three kinds of credentials:

| Credential | Held by | Can |
| --- | --- | --- |
| User token | API, encrypted in `sessions` | See what both the user and the app may see |
| App key | API and worker, as a file | Prove to GitHub that this is our app |
| Installation token | Worker, only in memory | Read one repository |

## Walkthrough: signing in

1. `startSignIn` makes two random values. The **state** goes to GitHub and into a cookie. The **verifier** goes only into the
   cookie; GitHub gets its hash.
2. GitHub sends the browser back with a code and the state.
3. `finishSignIn` compares the state with the cookie. If they differ, this browser did not start the sign-in.
4. [`Exchange`](../../internal/github/github.go) trades the code for a token. It sends the verifier, so a stolen code alone is
   useless. This is called **PKCE**.
5. The store's [`SignIn`](../../internal/store/postgres/accounts.go) finds the user by GitHub's number, or creates the user and
   a workspace.
6. The service creates a random cookie. The database gets only its SHA-256 hash and the encrypted token.

## Walkthrough: indexing a GitHub repository

1. The API checks that the branch exists and adds a job. The worker takes it.
2. [`repositoryToken`](../../internal/github/github.go) asks GitHub for a token for this one repository.
3. `Download` compares the repository's number, finds the commit and downloads its archive.
4. [`unpack`](../../internal/github/archive.go) writes only ordinary files that the scanner wants. Links are skipped, and
   sizes are limited.
5. [`IndexSource`](../../internal/indexer/indexer.go) does the rest, as in [module 3](03-indexing-and-storage.md). The files are
   deleted.

## Demonstration

Without a GitHub account, against a pretended GitHub ([`Hub`](../../internal/testkit/github.go)):

```bash
go test ./internal/api -v -run 'TestSignIn|TestWorkspaces|TestLosingAccess|TestWebhook'
```

With a configured server, open the developer tools and sign in. Show the address of GitHub's page with `state` and
`code_challenge`, and the cookie `repomind_session`, marked `HttpOnly`. Then sign out and open
`http://localhost:8080/api/v1/repositories`: the answer is `sign_in_required`.

## Trade-offs, limits and failures

- **GitHub is asked often.** A page can wait for GitHub, and when GitHub is down, its repositories are closed. The alternative
  is to show private code to someone who lost access.
- **Five minutes of delay.** Positive answers are remembered that long, in the memory of the API.
- **Sign in again after eight hours at most.** Keeping people signed in longer would mean storing refresh tokens.
- **No teams.** A workspace belongs to one account.
- **Pushes need a public server.** The webhook was tested with signed requests that we made, not with GitHub itself.
- **An archive has no history.** Comparing commits is planned for a later milestone and needs another way.

## Questions faculty may ask

**What if someone copies your database?**
They get hashes of cookies, which cannot be turned back, and tokens they cannot decrypt without the app's key file. They would
get the index of the code, which is not encrypted.

**Why is a plain hash enough for the cookie? Passwords need slow hashes.**
A password can be guessed. The cookie holds more than 250 random bits, so guessing is hopeless at any speed.

**How do you stop another website from using my session?**
The cookie is `SameSite=Lax`, and the API refuses requests that a browser marks as coming from another site.

**How does the server know that a webhook comes from GitHub?**
[`ValidSignature`](../../internal/github/github.go) computes an HMAC of the exact bytes with a shared secret and compares it in
constant time.

**What is dangerous about an archive?**
A name such as `../../file` tries to leave the directory, a link can point elsewhere, and a small file can unpack to a huge one.

**How do you know that no private route was forgotten?**
`TestEveryPrivateRouteNeedsASession` takes the list of routes from the router itself. A new route fails the test until it is
protected or listed as public.

## Check yourself

1. Which value proves that the browser that returns is the one that started?
2. Why does `checkAccess` compare numbers when the name was found?
3. Why does the worker not use the user's token?

## Exercises

Undo each change afterwards. Run `go test ./internal/api ./internal/github`, which needs the test database from the
[README](../../README.md).

1. In `finishSignIn`, put `false && ` before the `subtle.ConstantTimeCompare` and delete `state == "" ||`. Which test fails?
2. In `checkAccess`, replace `found.ID != repo.GitHubID` by `found.ID < 0`. Which test fails, and what could an attacker do?
3. In `unpack`, delete `|| !filepath.IsLocal(filepath.FromSlash(name))`. Is a file written outside the directory?
4. In `Router`, remove `s.authenticate` from the group. Does the server show data to strangers?

<details><summary>Answers</summary>

**Check yourself.** (1) The state. (2) The name can belong to a new repository of someone else. (3) A job can run after the user
signed out, and the user's token can read more than one repository.

**Exercise 1.** `TestSignIn`. The code is now sent to GitHub although this browser never started a sign-in.

**Exercise 2.** `TestLosingAccess`. Suppose you added a private repository and later lost access. If its name becomes free and
someone creates a public repository with that name, GitHub says that you may read it, and RepoMind would show you the old
private index again.

**Exercise 3.** No. The job fails with `path escapes from parent`, because every write goes through `os.OpenRoot`. There are two
barriers, and the second one held.

**Exercise 4.** No. [`actor`](../../internal/api/auth.go) stops with a panic when nobody was identified, and the answer is an error 500.
`TestEveryPrivateRouteNeedsASession` and `TestSignIn` fail.
</details>
