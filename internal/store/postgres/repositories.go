package postgres

import (
	"context"

	"github.com/jackc/pgx/v5"

	"repomind/internal/domain"
)

// DefaultWorkspace belongs to whoever runs the server: the first account, or
// everyone when there is no sign-in.
const DefaultWorkspace int64 = 1

const revisionColumns = `v.id, v.repository_id, v.commit_sha, v.tree_hash, v.indexed_at, v.languages, v.files, v.symbols,
	v.edges, v.confirmed_edges, v.probable_edges, v.unresolved_calls, v.external_calls, v.diagnostics`

func revisionFields(v *domain.Revision) []any {
	c := &v.Counts
	return []any{&v.ID, &v.RepoID, &v.Commit, &v.TreeHash, &v.IndexedAt, &v.Languages, &c.Files, &c.Symbols,
		&c.Edges, &c.ConfirmedEdges, &c.ProbableEdges, &c.UnresolvedCalls, &c.ExternalCalls, &c.Diagnostics}
}

func scanRevision(row pgx.CollectableRow) (domain.Revision, error) {
	var v domain.Revision
	err := row.Scan(revisionFields(&v)...)
	return v, err
}

func (s *Store) CreateRepo(ctx context.Context, workspace int64, provider domain.Provider, location, name string) (domain.Repo, error) {
	var id int64
	err := s.pool.QueryRow(ctx, `
		INSERT INTO repositories(workspace_id, provider, location, name) VALUES ($1, $2, $3, $4) RETURNING id`,
		workspace, provider, location, name).Scan(&id)
	if isCode(err, uniqueViolation) {
		return domain.Repo{}, domain.ErrConflict
	}
	if err != nil {
		return domain.Repo{}, err
	}
	return s.GetRepo(ctx, workspace, id)
}

func (s *Store) repos(ctx context.Context, where string, args ...any) ([]domain.Repo, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, provider, location, name, ref, private, COALESCE(github_id, 0), status, created_at, current_revision_id, meaning, meaning_note
		FROM repositories WHERE `+where+` ORDER BY created_at DESC, id DESC`, args...)
	if err != nil {
		return nil, err
	}
	current := make(map[int64]int)
	var ids []int64
	repos := make([]domain.Repo, 0)
	for rows.Next() {
		var r domain.Repo
		var revision *int64
		if err := rows.Scan(&r.ID, &r.Provider, &r.Path, &r.Name, &r.Ref, &r.Private, &r.GitHubID, &r.Status, &r.CreatedAt, &revision, &r.Meaning, &r.MeaningNote); err != nil {
			rows.Close()
			return nil, err
		}
		if revision != nil {
			current[*revision] = len(repos)
			ids = append(ids, *revision)
		}
		repos = append(repos, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows, err = s.pool.Query(ctx, `SELECT `+revisionColumns+` FROM revisions v WHERE v.id = ANY($1)`, ids)
	if err != nil {
		return nil, err
	}
	revisions, err := pgx.CollectRows(rows, scanRevision)
	if err != nil {
		return nil, err
	}
	for i := range revisions {
		repos[current[revisions[i].ID]].Revision = &revisions[i]
	}
	return repos, nil
}

func (s *Store) ListRepos(ctx context.Context, workspace int64) ([]domain.Repo, error) {
	return s.repos(ctx, `workspace_id = $1`, workspace)
}

func (s *Store) GetRepo(ctx context.Context, workspace, id int64) (domain.Repo, error) {
	repos, err := s.repos(ctx, `workspace_id = $1 AND id = $2`, workspace, id)
	if err != nil {
		return domain.Repo{}, err
	}
	if len(repos) == 0 {
		return domain.Repo{}, domain.ErrNotFound
	}
	return repos[0], nil
}

func (s *Store) FindRepo(ctx context.Context, workspace int64, provider domain.Provider, location string) (domain.Repo, error) {
	repos, err := s.repos(ctx, `workspace_id = $1 AND provider = $2 AND location = $3`, workspace, provider, location)
	if err != nil {
		return domain.Repo{}, err
	}
	if len(repos) == 0 {
		return domain.Repo{}, domain.ErrNotFound
	}
	return repos[0], nil
}

// DeleteRepo removes a repository's index. It refuses while a job is active.
func (s *Store) DeleteRepo(ctx context.Context, workspace, id int64) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		// The lock stops a job from being created between the check and the delete.
		var found int64
		err := tx.QueryRow(ctx, `SELECT id FROM repositories WHERE workspace_id = $1 AND id = $2 FOR UPDATE`, workspace, id).Scan(&found)
		if err != nil {
			return notFound(err)
		}
		var busy bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (
			SELECT 1 FROM index_jobs WHERE repository_id = $1 AND status IN ('queued', 'running'))`, id).Scan(&busy); err != nil {
			return err
		}
		if busy {
			return domain.ErrBusy
		}
		_, err = tx.Exec(ctx, `DELETE FROM repositories WHERE id = $1`, id)
		return err
	})
}

// ListRevisions returns a repository's snapshots, newest first.
func (s *Store) ListRevisions(ctx context.Context, repoID int64) ([]domain.Revision, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+revisionColumns+` FROM revisions v WHERE v.repository_id = $1 ORDER BY v.id DESC`, repoID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanRevision)
}
