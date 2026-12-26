package postgres

import (
	"context"
	"testing"
)

// ExpireLeases lets tests simulate workers that died.
func (s *Store) ExpireLeases(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, `UPDATE index_jobs SET lease_expires_at = now() - interval '1 second' WHERE status = 'running'`)
	return err
}

func TestInvalidURLErrorHidesThePassword(t *testing.T) {
	_, err := Open(context.Background(), "postgres://user:hunter2@host:notaport/db")
	if err == nil || err.Error() != "the database URL is not valid" {
		t.Fatalf("got %v", err)
	}
}
