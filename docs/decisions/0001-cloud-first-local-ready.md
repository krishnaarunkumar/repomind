# 0001: Cloud-first, ready for local deployment

- Status: accepted on 2026-12-26
- Scope: design constraints for Milestones 1 to 8. Local deployment itself is not implemented.

## Decision

RepoMind ships as a cloud service using Voyage embeddings and, optionally, the Claude API. The same
binaries and API must later run entirely on one machine, for example for a faculty demonstration, by
changing configuration and adding provider implementations. No core package may need changes.

## Rules

1. **Core packages have no cloud dependency.** Scanner, analyzers, resolver, graph, Git
   intelligence, retrieval and the context engine use only Go interfaces, PostgreSQL and the local
   filesystem. Vendor SDKs and URLs appear only in provider packages, which are chosen at startup.
2. **An LLM is optional.** Indexing, search, graph, impact, context packs and MCP work without one.
   Only repository Q&A and written explanations need it, and they report `not_configured` otherwise.
3. **No silent substitution.** With no embedding provider, semantic search reports `not_configured`
   and lexical results are labelled as lexical. A provider is never switched automatically.
4. **One API.** REST and MCP contracts are the same in every deployment. Differences are reported by
   a capabilities endpoint, not by different routes or response shapes.
5. **Configuration comes from the environment**, is validated at startup, and never logs secrets.

## Interfaces

These are the planned shapes. Each is added in the milestone that first needs it.

```go
// Milestone 5
type Embedder interface {
	// Profile identifies the vector space. Vectors from different profiles are never compared.
	Profile() EmbeddingProfile // provider, model, dimensions
	EmbedDocuments(ctx context.Context, texts []string) ([][]float32, error)
	EmbedQuery(ctx context.Context, text string) ([]float32, error)
}

type LLM interface {
	Complete(ctx context.Context, req CompletionRequest) (Completion, error) // includes token usage
}

type TokenCounter interface {
	Count(ctx context.Context, text string) (n int, exact bool, err error)
}

// Milestone 2
type SourceProvider interface {
	Resolve(ctx context.Context, ref SourceRef) (Revision, error)
	Fetch(ctx context.Context, rev Revision, dst string) error
}

type Authenticator interface {
	Authenticate(ctx context.Context, r *http.Request) (Principal, error)
}
```

| Interface | Cloud (this beta) | Local (later) |
| --- | --- | --- |
| `Embedder` | Voyage | A local embedding server |
| `LLM` | Claude, or none | A local model, or none |
| `TokenCounter` | Local estimate; exact Claude count with consent | Local estimate |
| `SourceProvider` | GitHub | A repository on disk, limited to configured directories |
| `Authenticator` | GitHub login and API tokens | A single local account |

## Embedding storage

Switching embedding models changes both vector size and meaning, so this is the hardest part to add
later and must be right from the start:

- Each embedding row references a profile (provider, model, dimensions).
- The vector column has no fixed dimension. Each profile gets its own partial index, cast to that
  profile's dimension.
- Queries filter by the active profile. Changing provider means re-embedding, not re-indexing:
  symbols, edges and chunks are kept.

## Configuration

| Variable | Values |
| --- | --- |
| `REPOMIND_DATABASE_URL` | PostgreSQL URL, managed or from Docker Compose |
| `REPOMIND_PUBLIC_URL` | Base URL used in links and MCP configuration |
| `REPOMIND_EMBEDDING_PROVIDER` | `none`, `voyage`; later a local provider |
| `REPOMIND_EMBEDDING_MODEL`, `_DIMENSIONS`, `_BASE_URL` | Provider settings |
| `REPOMIND_LLM_PROVIDER` | `none`, `anthropic`; later a local provider |
| `REPOMIND_LLM_MODEL`, `_BASE_URL` | Provider settings |
| `REPOMIND_AUTH_MODE` | `github`; later `local` |
| `VOYAGE_API_KEY`, `ANTHROPIC_API_KEY` | Required only by the matching provider |

The defaults for both AI providers are `none`, so nothing is sent to a third party until configured.
The cloud deployment sets `voyage` and `anthropic` explicitly.

## What each milestone must preserve

- **1:** Docker Compose runs PostgreSQL with pgvector locally. Jobs use PostgreSQL, not a hosted queue.
- **2:** Core code receives a source directory and a principal, never a GitHub or session type.
- **5:** Providers sit behind the interfaces above. A test provider covers the contract in tests only.
- **6:** The connector takes its server URL from configuration, so it can point at localhost.
- **7:** The dashboard uses the capabilities endpoint and same-origin requests. Fonts and scripts are
  bundled, so it works offline.
- **8:** A test checks that core packages do not import provider packages.

## Remaining work for a local deployment

A local embedding provider, local account mode, the on-disk source provider with path restrictions,
an all-in-one Compose profile, and a retrieval quality comparison, since a local model may rank
results differently.
