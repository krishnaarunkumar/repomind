package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"repomind/internal/domain"
)

const accountLock = 7_266_023 // Arbitrary, but fixed for every RepoMind process.

// SignIn finds or creates the account of a GitHub user. The first account takes
// over the default workspace, and with it everything that was indexed before
// there were accounts. Every other account gets a workspace of its own.
func (s *Store) SignIn(ctx context.Context, githubID int64, login, name string) (domain.User, error) {
	user := domain.User{Login: login, Name: name}
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, accountLock); err != nil {
			return err
		}
		err := tx.QueryRow(ctx, `UPDATE users SET login = $2, name = $3 WHERE github_id = $1 RETURNING id, workspace_id`,
			githubID, login, name).Scan(&user.ID, &user.Workspace)
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		var first bool
		if err := tx.QueryRow(ctx, `SELECT NOT EXISTS (SELECT 1 FROM users)`).Scan(&first); err != nil {
			return err
		}
		user.Workspace = DefaultWorkspace
		if !first {
			if err := tx.QueryRow(ctx, `INSERT INTO workspaces(name) VALUES ($1) RETURNING id`, login).Scan(&user.Workspace); err != nil {
				return err
			}
		}
		return tx.QueryRow(ctx, `INSERT INTO users(github_id, login, name, workspace_id) VALUES ($1, $2, $3, $4) RETURNING id`,
			githubID, login, name, user.Workspace).Scan(&user.ID)
	})
	return user, err
}

// CreateSession also removes sessions that have ended.
func (s *Store) CreateSession(ctx context.Context, user int64, tokenHash, githubToken []byte, expires time.Time) error {
	if _, err := s.pool.Exec(ctx, `DELETE FROM sessions WHERE expires_at < now()`); err != nil {
		return err
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO sessions(token_hash, user_id, github_token, expires_at) VALUES ($1, $2, $3, $4)`,
		tokenHash, user, githubToken, expires)
	return err
}

// Session returns the user and the encrypted GitHub token of a live session.
func (s *Store) Session(ctx context.Context, tokenHash []byte) (domain.User, []byte, error) {
	var u domain.User
	var token []byte
	err := s.pool.QueryRow(ctx, `
		SELECT u.id, u.login, u.name, u.workspace_id, s.github_token
		FROM sessions s JOIN users u ON u.id = s.user_id
		WHERE s.token_hash = $1 AND s.expires_at > now()`, tokenHash).Scan(&u.ID, &u.Login, &u.Name, &u.Workspace, &token)
	return u, token, notFound(err)
}

func (s *Store) DeleteSession(ctx context.Context, tokenHash []byte) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM sessions WHERE token_hash = $1`, tokenHash)
	return err
}

func (s *Store) CreateGitHubRepo(ctx context.Context, workspace, githubID int64, fullName, name, ref string, private bool) (domain.Repo, error) {
	var id int64
	err := s.pool.QueryRow(ctx, `
		INSERT INTO repositories(workspace_id, provider, location, name, github_id, ref, private)
		VALUES ($1, 'github', $2, $3, $4, $5, $6) RETURNING id`, workspace, fullName, name, githubID, ref, private).Scan(&id)
	if isCode(err, uniqueViolation) {
		return domain.Repo{}, domain.ErrConflict
	}
	if err != nil {
		return domain.Repo{}, err
	}
	return s.GetRepo(ctx, workspace, id)
}

// EnqueueJobFor changes the branch or commit and adds a job for it. When a job
// is already active, neither happens.
func (s *Store) EnqueueJobFor(ctx context.Context, repoID int64, mode domain.IndexMode, ref string) (domain.IndexJob, error) {
	var job domain.IndexJob
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE repositories SET ref = $2 WHERE id = $1`, repoID, ref); err != nil {
			return err
		}
		var err error
		job, err = scanJob(tx.QueryRow(ctx, `
			INSERT INTO index_jobs(repository_id, mode, status, phase) VALUES ($1, $2, 'queued', 'queued')
			RETURNING `+jobColumns, repoID, mode))
		return err
	})
	if isCode(err, uniqueViolation) {
		return job, domain.ErrBusy
	}
	return job, err
}

// MarkPushed notes that a branch changed on GitHub. A push concerns every
// workspace that follows the branch, so this is not limited to one.
func (s *Store) MarkPushed(ctx context.Context, githubID int64, branch string) error {
	_, err := s.pool.Exec(ctx, `UPDATE repositories SET update_pending = true WHERE github_id = $1 AND ref = $2`, githubID, branch)
	return err
}

// EnqueuePushed adds a job for every changed repository without an active one.
// The others keep their mark, because their job may have read older code.
func (s *Store) EnqueuePushed(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, `
		WITH due AS (
			UPDATE repositories r SET update_pending = false
			WHERE update_pending AND NOT EXISTS (
				SELECT 1 FROM index_jobs j WHERE j.repository_id = r.id AND j.status IN ('queued', 'running'))
			RETURNING id)
		INSERT INTO index_jobs(repository_id, mode, status, phase)
		SELECT id, 'incremental', 'queued', 'queued' FROM due ON CONFLICT DO NOTHING`)
	return err
}
