package jobs

import (
	"context"
	"errors"
	"fmt"

	"repomind/internal/domain"
	"repomind/internal/gitread"
)

const localCommits = 1000

// saveHistory stores the commits that read returns. The index is useful
// without them, so a failure to read is recorded and shown, not fatal.
func (w *Worker) saveHistory(ctx context.Context, repo domain.Repo, read func() ([]domain.Commit, string, error)) error {
	commits, note, err := read()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		w.log.Warn("could not read the Git history", "repository", repo.ID, "error", err)
		commits, note = nil, "The Git history could not be read: "+err.Error()+"."
	}
	return w.store.SaveHistory(ctx, repo.ID, commits, note)
}

func localHistory(ctx context.Context, dir string) ([]domain.Commit, string, error) {
	r, err := gitread.Open(dir)
	if err != nil {
		return nil, "", err
	}
	defer r.Close()
	head, err := r.Resolve("HEAD")
	if errors.Is(err, gitread.ErrNotFound) {
		return nil, "There are no commits yet.", nil
	}
	if err != nil {
		return nil, "", err
	}
	log, complete, err := r.Log(ctx, head, localCommits)
	if err != nil {
		return nil, "", err
	}
	out := make([]domain.Commit, 0, len(log))
	for _, l := range log {
		c := domain.Commit{Hash: l.ID, Author: l.Author, Time: l.Time, Subject: l.Subject}
		for _, f := range l.Files {
			c.Files = append(c.Files, domain.CommitFile{Path: gitread.Text(f.Path), OldPath: gitread.Text(f.OldPath), Status: string(f.Status)})
		}
		out = append(out, c)
	}
	if complete {
		return out, "", nil
	}
	return out, fmt.Sprintf("Only the newest %d commits were read. Older ones exist or are not on this computer.", len(out)), nil
}
