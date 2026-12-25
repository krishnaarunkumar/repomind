package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"repomind/internal/domain"
)

func (s *Store) CreateJob(ctx context.Context, repoID int64, mode domain.IndexMode) (domain.IndexJob, error) {
	now := time.Now().UTC()
	res, err := s.db.ExecContext(ctx, `
		INSERT INTO index_jobs(repo_id, mode, status, phase, created_at)
		VALUES(?, ?, 'queued', 'queued', ?)`, repoID, mode, dbTime(now))
	if err != nil {
		return domain.IndexJob{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return domain.IndexJob{}, err
	}
	return s.GetJob(ctx, id)
}

func scanJob(scanner interface{ Scan(...any) error }) (domain.IndexJob, error) {
	var j domain.IndexJob
	var mode, created string
	var started, finished sql.NullString
	err := scanner.Scan(&j.ID, &j.RepoID, &mode, &j.Status, &j.Phase, &j.FilesTotal, &j.FilesDone,
		&j.ChangedFiles, &j.Error, &started, &finished, &created)
	if err != nil {
		return j, err
	}
	j.Mode = domain.IndexMode(mode)
	j.StartedAt = nullTime(started)
	j.FinishedAt = nullTime(finished)
	j.CreatedAt = parseTime(created)
	return j, nil
}

func (s *Store) GetJob(ctx context.Context, id int64) (domain.IndexJob, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, repo_id, mode, status, phase, files_total, files_done, changed_files, error, started_at, finished_at, created_at
		FROM index_jobs WHERE id = ?`, id)
	j, err := scanJob(row)
	if errors.Is(err, sql.ErrNoRows) {
		return j, ErrNotFound
	}
	return j, err
}

func (s *Store) StartJob(ctx context.Context, id int64, total int) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE index_jobs SET status = 'running', phase = 'scanning', files_total = ?, started_at = ? WHERE id = ?`,
		total, dbTime(time.Now()), id)
	return err
}

func (s *Store) UpdateJobProgress(ctx context.Context, id int64, phase string, done, total, changed int) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE index_jobs SET phase = ?, files_done = ?, files_total = ?, changed_files = ? WHERE id = ?`,
		phase, done, total, changed, id)
	return err
}

func (s *Store) FinishJob(ctx context.Context, id int64, status, message string) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE index_jobs SET status = ?, error = ?, phase = ?, finished_at = ? WHERE id = ?`,
		status, message, status, dbTime(time.Now()), id)
	return err
}

func (s *Store) ResetInterruptedJobs(ctx context.Context) error {
	now := dbTime(time.Now())
	if _, err := s.db.ExecContext(ctx, `
		UPDATE index_jobs SET status = 'failed', phase = 'failed', error = 'interrupted by server restart', finished_at = ?
		WHERE status IN ('queued', 'running')`, now); err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE repos SET status = 'registered' WHERE status = 'indexing'`); err != nil {
		return err
	}
	return nil
}

func (s *Store) LatestJob(ctx context.Context, repoID int64) (domain.IndexJob, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, repo_id, mode, status, phase, files_total, files_done, changed_files, error, started_at, finished_at, created_at
		FROM index_jobs WHERE repo_id = ? ORDER BY id DESC LIMIT 1`, repoID)
	j, err := scanJob(row)
	if errors.Is(err, sql.ErrNoRows) {
		return j, ErrNotFound
	}
	return j, err
}
