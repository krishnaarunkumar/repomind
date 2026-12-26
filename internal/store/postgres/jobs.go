package postgres

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"repomind/internal/domain"
)

const (
	// Lease is how long a worker may be silent before its job is given to
	// another worker.
	Lease       = 60 * time.Second
	maxAttempts = 3
)

const jobColumns = `id, repository_id, mode, status, phase, attempt, files_total, files_done, changed_files,
	error, started_at, finished_at, created_at`

func scanJob(row pgx.Row) (domain.IndexJob, error) {
	var j domain.IndexJob
	err := row.Scan(&j.ID, &j.RepoID, &j.Mode, &j.Status, &j.Phase, &j.Attempt, &j.FilesTotal, &j.FilesDone, &j.ChangedFiles,
		&j.Error, &j.StartedAt, &j.FinishedAt, &j.CreatedAt)
	return j, notFound(err)
}

// EnqueueJob adds a job for any worker to pick up.
func (s *Store) EnqueueJob(ctx context.Context, repoID int64, mode domain.IndexMode) (domain.IndexJob, error) {
	j, err := scanJob(s.pool.QueryRow(ctx, `
		INSERT INTO index_jobs(repository_id, mode, status, phase) VALUES ($1, $2, 'queued', 'queued')
		RETURNING `+jobColumns, repoID, mode))
	if isCode(err, uniqueViolation) {
		return j, domain.ErrBusy
	}
	return j, err
}

// StartJob creates a job that worker is already running.
func (s *Store) StartJob(ctx context.Context, repoID int64, mode domain.IndexMode, worker string) (domain.IndexJob, error) {
	j, err := scanJob(s.pool.QueryRow(ctx, `
		INSERT INTO index_jobs(repository_id, mode, status, phase, attempt, worker, started_at, lease_expires_at)
		VALUES ($1, $2, 'running', 'scanning', 1, $3, now(), now() + $4)
		RETURNING `+jobColumns, repoID, mode, worker, Lease))
	if isCode(err, uniqueViolation) {
		return j, domain.ErrBusy
	}
	return j, err
}

// ClaimJob takes the oldest waiting job, or one whose worker disappeared. It
// returns ErrNotFound when there is nothing to do.
func (s *Store) ClaimJob(ctx context.Context, worker string) (domain.IndexJob, error) {
	// A job that keeps losing its worker is probably what kills it.
	if _, err := s.pool.Exec(ctx, `
		WITH dead AS (
			UPDATE index_jobs SET status = 'failed', phase = 'failed', finished_at = now(),
			  error = 'the worker stopped responding on every attempt'
			WHERE status = 'running' AND lease_expires_at < now() AND attempt >= $1
			RETURNING repository_id)
		UPDATE repositories SET status = 'error' WHERE id IN (SELECT repository_id FROM dead)`, maxAttempts); err != nil {
		return domain.IndexJob{}, err
	}
	return scanJob(s.pool.QueryRow(ctx, `
		UPDATE index_jobs SET status = 'running', phase = 'scanning', attempt = attempt + 1, worker = $1,
		  started_at = now(), lease_expires_at = now() + $2, files_total = 0, files_done = 0, changed_files = 0
		WHERE id = (
			SELECT id FROM index_jobs
			WHERE status = 'queued' OR (status = 'running' AND lease_expires_at < now())
			ORDER BY id LIMIT 1 FOR UPDATE SKIP LOCKED)
		RETURNING `+jobColumns, worker, Lease))
}

// UpdateJob records progress and extends the lease.
func (s *Store) UpdateJob(ctx context.Context, id int64, worker, phase string, done, total, changed int) error {
	return s.ownJob(ctx, `UPDATE index_jobs SET phase = $3, files_done = $4, files_total = $5, changed_files = $6,
		lease_expires_at = now() + $7 WHERE id = $1 AND worker = $2 AND status = 'running'`,
		id, worker, phase, done, total, changed, Lease)
}

func (s *Store) ExtendLease(ctx context.Context, id int64, worker string) error {
	return s.ownJob(ctx, `UPDATE index_jobs SET lease_expires_at = now() + $3
		WHERE id = $1 AND worker = $2 AND status = 'running'`, id, worker, Lease)
}

// ReleaseJob returns a job to the queue when its worker shuts down.
func (s *Store) ReleaseJob(ctx context.Context, id int64, worker string) error {
	return s.ownJob(ctx, `UPDATE index_jobs SET status = 'queued', phase = 'queued', worker = '', lease_expires_at = NULL,
		attempt = attempt - 1 WHERE id = $1 AND worker = $2 AND status = 'running'`, id, worker)
}

// FinishJob ends a job. An empty message means success.
func (s *Store) FinishJob(ctx context.Context, id int64, worker, message string) error {
	status := domain.JobSucceeded
	if message != "" {
		status = domain.JobFailed
	}
	return s.ownJob(ctx, `UPDATE index_jobs SET status = $3, phase = $3, error = $4, finished_at = now(), lease_expires_at = NULL
		WHERE id = $1 AND worker = $2 AND status = 'running'`, id, worker, status, message)
}

func (s *Store) ownJob(ctx context.Context, sql string, args ...any) error {
	tag, err := s.pool.Exec(ctx, sql, args...)
	if err == nil && tag.RowsAffected() == 0 {
		return domain.ErrLeaseLost
	}
	return err
}

// JobRepo loads the repository a claimed job is for. Workers serve every
// workspace, so this is the one lookup that is not scoped to one.
func (s *Store) JobRepo(ctx context.Context, job domain.IndexJob) (domain.Repo, error) {
	repos, err := s.repos(ctx, `id = $1`, job.RepoID)
	if err != nil {
		return domain.Repo{}, err
	}
	if len(repos) == 0 {
		return domain.Repo{}, domain.ErrNotFound
	}
	return repos[0], nil
}

func (s *Store) GetJob(ctx context.Context, workspace, id int64) (domain.IndexJob, error) {
	return scanJob(s.pool.QueryRow(ctx, `SELECT `+jobColumns+` FROM index_jobs
		WHERE id = $2 AND repository_id IN (SELECT id FROM repositories WHERE workspace_id = $1)`, workspace, id))
}

func (s *Store) LatestJob(ctx context.Context, repoID int64) (domain.IndexJob, error) {
	return scanJob(s.pool.QueryRow(ctx, `SELECT `+jobColumns+` FROM index_jobs WHERE repository_id = $1 ORDER BY id DESC LIMIT 1`, repoID))
}

func (s *Store) SetRepoStatus(ctx context.Context, id int64, status domain.RepoStatus) error {
	_, err := s.pool.Exec(ctx, `UPDATE repositories SET status = $2 WHERE id = $1`, id, status)
	return err
}
