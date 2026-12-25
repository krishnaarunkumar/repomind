package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	_ "modernc.org/sqlite"

	"repomind/internal/domain"
	"repomind/migrations"
)

var (
	ErrNotFound = errors.New("not found")
	ErrConflict = errors.New("conflict")
)

type Store struct {
	db     *sql.DB
	memory bool
}

var memoryCounter atomic.Int64

func Open(ctx context.Context, path string) (*Store, error) {
	memory := path == ":memory:"
	var dsn string
	if memory {
		dsn = fmt.Sprintf("file:repomind-mem-%d?mode=memory&cache=shared&_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)", memoryCounter.Add(1))
	} else {
		abs, err := filepath.Abs(path)
		if err != nil {
			return nil, err
		}
		if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
			return nil, err
		}
		u := url.URL{Scheme: "file", Path: abs}
		q := u.Query()
		q.Add("_pragma", "busy_timeout(5000)")
		q.Add("_pragma", "journal_mode(WAL)")
		q.Add("_pragma", "foreign_keys(1)")
		q.Add("_pragma", "synchronous(NORMAL)")
		u.RawQuery = q.Encode()
		dsn = u.String()
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	if memory {
		db.SetMaxOpenConns(1)
	} else {
		db.SetMaxOpenConns(8)
		db.SetMaxIdleConns(4)
	}
	s := &Store{db: db, memory: memory}
	if err := s.migrate(ctx); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) Ping(ctx context.Context) error { return s.db.PingContext(ctx) }

func (s *Store) DB() *sql.DB { return s.db }

func (s *Store) migrate(ctx context.Context) error {
	if _, err := s.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		version INTEGER PRIMARY KEY,
		applied_at TEXT NOT NULL
	)`); err != nil {
		return err
	}
	entries, err := migrations.FS.ReadDir(".")
	if err != nil {
		return err
	}
	var files []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".sql") {
			files = append(files, e.Name())
		}
	}
	sort.Strings(files)
	for _, name := range files {
		version, err := migrationVersion(name)
		if err != nil {
			return err
		}
		var exists int
		if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_migrations WHERE version = ?`, version).Scan(&exists); err != nil {
			return err
		}
		if exists > 0 {
			continue
		}
		body, err := migrations.FS.ReadFile(name)
		if err != nil {
			return err
		}
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, string(body)); err != nil {
			tx.Rollback()
			return fmt.Errorf("migration %s: %w", name, err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations(version, applied_at) VALUES(?, ?)`, version, dbTime(time.Now())); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

func migrationVersion(name string) (int, error) {
	prefix, _, _ := strings.Cut(name, "_")
	v, err := strconv.Atoi(prefix)
	if err != nil {
		return 0, fmt.Errorf("invalid migration filename %q", name)
	}
	return v, nil
}

func dbTime(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

func parseTime(v string) time.Time {
	if v == "" {
		return time.Time{}
	}
	t, err := time.Parse(time.RFC3339Nano, v)
	if err != nil {
		t, _ = time.Parse(time.RFC3339, v)
	}
	return t
}

func nullTime(v sql.NullString) *time.Time {
	if !v.Valid || v.String == "" {
		return nil
	}
	t := parseTime(v.String)
	return &t
}

func (s *Store) CreateRepo(ctx context.Context, path, name string) (domain.Repo, error) {
	now := time.Now().UTC()
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO repos(path, name, status, created_at) VALUES(?, ?, 'registered', ?)`,
		path, name, dbTime(now))
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			return domain.Repo{}, ErrConflict
		}
		return domain.Repo{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return domain.Repo{}, err
	}
	return s.GetRepo(ctx, id)
}

func scanRepo(scanner interface{ Scan(...any) error }) (domain.Repo, error) {
	var r domain.Repo
	var created, indexed sql.NullString
	err := scanner.Scan(&r.ID, &r.Path, &r.Name, &r.IndexedCommit, &indexed, &r.Status, &created,
		&r.Files, &r.Symbols, &r.Edges)
	if err != nil {
		return r, err
	}
	r.CreatedAt = parseTime(created.String)
	r.IndexedAt = nullTime(indexed)
	return r, nil
}

func (s *Store) GetRepo(ctx context.Context, id int64) (domain.Repo, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT r.id, r.path, r.name, r.indexed_commit, r.indexed_at, r.status, r.created_at,
		  (SELECT COUNT(*) FROM files f WHERE f.repo_id = r.id),
		  (SELECT COUNT(*) FROM symbols sy WHERE sy.repo_id = r.id),
		  (SELECT COUNT(*) FROM edges e WHERE e.repo_id = r.id)
		FROM repos r WHERE r.id = ?`, id)
	r, err := scanRepo(row)
	if errors.Is(err, sql.ErrNoRows) {
		return r, ErrNotFound
	}
	if err != nil {
		return r, err
	}
	langs, err := s.repoLanguages(ctx, id)
	if err != nil {
		return r, err
	}
	r.Languages = langs
	return r, nil
}

func (s *Store) repoLanguages(ctx context.Context, repoID int64) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT language FROM files WHERE repo_id = ? ORDER BY language`, repoID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var langs []string
	for rows.Next() {
		var l string
		if err := rows.Scan(&l); err != nil {
			return nil, err
		}
		langs = append(langs, l)
	}
	return langs, rows.Err()
}

func (s *Store) ListRepos(ctx context.Context) ([]domain.Repo, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT r.id, r.path, r.name, r.indexed_commit, r.indexed_at, r.status, r.created_at,
		  (SELECT COUNT(*) FROM files f WHERE f.repo_id = r.id),
		  (SELECT COUNT(*) FROM symbols sy WHERE sy.repo_id = r.id),
		  (SELECT COUNT(*) FROM edges e WHERE e.repo_id = r.id)
		FROM repos r ORDER BY r.created_at DESC, r.id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	repos := make([]domain.Repo, 0)
	for rows.Next() {
		r, err := scanRepo(rows)
		if err != nil {
			return nil, err
		}
		repos = append(repos, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range repos {
		langs, err := s.repoLanguages(ctx, repos[i].ID)
		if err != nil {
			return nil, err
		}
		repos[i].Languages = langs
	}
	return repos, nil
}

func (s *Store) DeleteRepo(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM repos WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) SetRepoStatus(ctx context.Context, id int64, status string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE repos SET status = ? WHERE id = ?`, status, id)
	return err
}

func (s *Store) MarkRepoIndexed(ctx context.Context, id int64, commit string, at time.Time) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE repos SET indexed_commit = ?, indexed_at = ?, status = 'ready' WHERE id = ?`,
		commit, dbTime(at), id)
	return err
}

func (s *Store) SetRepoIndexError(ctx context.Context, id int64, message string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE repos SET status = 'error' WHERE id = ?`, id)
	return err
}
