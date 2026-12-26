# 0004: Accounts and GitHub

- Status: accepted and implemented on 2026-12-26

## Decision

One GitHub App provides both sign-in and access to repositories. Each account has one workspace.
Without a GitHub App there is no sign-in and a single workspace, as before.

## Rules

1. **All settings or none.** A server that has only some of the GitHub settings does not start. It never
   falls back to running without sign-in.
2. **GitHub decides who may read.** RepoMind keeps an index of private code, so having added a repository
   once is not enough. Each use asks GitHub again. A positive answer counts for five minutes. If GitHub
   cannot answer, the repository stays closed.
3. **The number identifies a repository, not the name.** A new repository that takes over an old name is
   refused.
4. **No Git.** The worker downloads GitHub's archive of one commit and writes only the source files that
   will be read. They are deleted after the job.
5. **Smallest access.** The worker's token is valid for one repository and can only read. Public
   repositories without the app are read without a token.
6. **Little to steal in the database.** Only a hash of the session cookie is stored. The user's GitHub token
   is encrypted with a key derived from the app's private key, which is not in the database.
7. **Sessions end with the GitHub token**, after eight hours at most. There are no refresh tokens.

## Consequences

- Anyone with a GitHub account can sign in to a server they can reach. They see only their own workspace.
- The first account takes over the default workspace. Whoever runs the server must sign in first.
- Workspaces cannot be shared by a team yet.
- After access is removed on GitHub, an open session can read the index for up to five more minutes.
- The rate limit is counted in memory, by connection address. Behind a proxy all visitors share it, and
  several API processes each count for themselves. A hosted service needs a different limit.
