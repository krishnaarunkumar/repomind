// Package postgres stores repositories, index snapshots and jobs.
package postgres

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"repomind/internal/domain"
	"repomind/migrations"
)

type Store struct {
	pool *pgxpool.Pool
}

// Open connects without changing the schema. An empty url uses the standard
// PG* environment variables. It keeps retrying until ctx ends, because
// container startup order does not cover a database that restarts later.
func Open(ctx context.Context, url string) (*Store, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		// The parse error can repeat the URL, which contains the password.
		return nil, errors.New("the database URL is not valid")
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	for {
		err = pool.Ping(ctx)
		if err == nil {
			return &Store{pool: pool}, nil
		}
		select {
		case <-ctx.Done():
			pool.Close()
			return nil, fmt.Errorf("connect to PostgreSQL: %w", err)
		case <-time.After(500 * time.Millisecond):
		}
	}
}

func (s *Store) Close() { s.pool.Close() }

// Ready reports whether the database is reachable and fully migrated.
func (s *Store) Ready(ctx context.Context) error {
	files, err := migrationFiles()
	if err != nil {
		return err
	}
	var version int
	err = s.pool.QueryRow(ctx, `SELECT COALESCE(max(version), 0) FROM schema_migrations`).Scan(&version)
	if isCode(err, "42P01") {
		return errors.New("the database has not been migrated; run `repomind migrate`")
	}
	if err != nil {
		return err
	}
	if want := files[len(files)-1].version; version != want {
		return fmt.Errorf("the database is at schema version %d and this build needs %d; run `repomind migrate`", version, want)
	}
	return nil
}

const migrationLock = 7_266_021 // Arbitrary, but fixed for every RepoMind process.

func (s *Store) Migrate(ctx context.Context) error {
	files, err := migrationFiles()
	if err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, migrationLock); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
			version INTEGER PRIMARY KEY, applied_at TIMESTAMPTZ NOT NULL DEFAULT now())`); err != nil {
			return err
		}
		for _, f := range files {
			var applied bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM schema_migrations WHERE version = $1)`, f.version).Scan(&applied); err != nil {
				return err
			}
			if applied {
				continue
			}
			body, err := migrations.FS.ReadFile(f.name)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, string(body)); err != nil {
				return fmt.Errorf("migration %s: %w", f.name, err)
			}
			if _, err := tx.Exec(ctx, `INSERT INTO schema_migrations(version) VALUES ($1)`, f.version); err != nil {
				return err
			}
		}
		return nil
	})
}

type migrationFile struct {
	name    string
	version int
}

func migrationFiles() ([]migrationFile, error) {
	entries, err := migrations.FS.ReadDir(".")
	if err != nil {
		return nil, err
	}
	var out []migrationFile
	for _, e := range entries {
		prefix, _, _ := strings.Cut(e.Name(), "_")
		v, err := strconv.Atoi(prefix)
		if err != nil {
			return nil, fmt.Errorf("invalid migration filename %q", e.Name())
		}
		out = append(out, migrationFile{e.Name(), v})
	}
	if len(out) == 0 {
		return nil, errors.New("no migrations are embedded")
	}
	sort.Slice(out, func(i, j int) bool { return out[i].version < out[j].version })
	return out, nil
}

func isCode(err error, code string) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == code
}

const uniqueViolation = "23505"

func notFound(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.ErrNotFound
	}
	return err
}
