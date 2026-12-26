// Package jobs runs index jobs from the PostgreSQL queue.
package jobs

import (
	"context"
	"crypto/rand"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"repomind/internal/domain"
	"repomind/internal/embed"
	"repomind/internal/github"
	"repomind/internal/indexer"
	"repomind/internal/store/postgres"
)

const (
	pollInterval     = 500 * time.Millisecond
	progressInterval = 200 * time.Millisecond
	jobTimeout       = 30 * time.Minute
)

// Worker claims jobs one at a time. Any number of workers can share a queue.
type Worker struct {
	id         string
	store      *postgres.Store
	indexer    *indexer.Service
	log        *slog.Logger
	github     *github.Client
	limits     github.Limits
	workDir    string
	embeddings *embed.Meter
}

// UseGitHub lets the worker index GitHub repositories. Downloads go into
// workDir and are removed after each job.
func (w *Worker) UseGitHub(client *github.Client, limits github.Limits, workDir string) {
	w.github, w.limits, w.workDir = client, limits, workDir
}

func NewWorker(store *postgres.Store, ix *indexer.Service, log *slog.Logger) *Worker {
	host, _ := os.Hostname()
	return &Worker{id: host + "-" + rand.Text()[:8], store: store, indexer: ix, log: log}
}

// Run processes jobs until ctx ends. A job interrupted that way goes back to
// the queue.
func (w *Worker) Run(ctx context.Context) error {
	w.log.Info("worker started", "worker", w.id)
	w.removeLeftovers()
	for ctx.Err() == nil {
		if err := w.store.EnqueuePushed(ctx); err != nil && ctx.Err() == nil {
			w.log.Error("could not queue pushed repositories", "error", err)
		}
		job, err := w.store.ClaimJob(ctx, w.id)
		if err == nil {
			_, _ = w.execute(ctx, job) // The outcome is recorded on the job.
			continue
		}
		if !errors.Is(err, domain.ErrNotFound) && ctx.Err() == nil {
			w.log.Error("could not claim a job", "error", err)
		}
		select {
		case <-ctx.Done():
		case <-time.After(pollInterval):
		}
	}
	w.log.Info("worker stopped", "worker", w.id)
	return nil
}

// RunNow indexes a repository in the calling process, bypassing the queue.
func (w *Worker) RunNow(ctx context.Context, repoID int64, mode domain.IndexMode) (domain.IndexSummary, error) {
	job, err := w.store.StartJob(ctx, repoID, mode, w.id)
	if err != nil {
		return domain.IndexSummary{}, err
	}
	return w.execute(ctx, job)
}

func (w *Worker) execute(parent context.Context, job domain.IndexJob) (domain.IndexSummary, error) {
	log := w.log.With("job", job.ID, "repository", job.RepoID, "attempt", job.Attempt)
	log.Info("index job started", "mode", job.Mode)
	ctx, cancel := context.WithCancelCause(parent)
	defer cancel(nil)
	ctx, cancelTimeout := context.WithTimeout(ctx, jobTimeout)
	defer cancelTimeout()

	var heartbeat sync.WaitGroup
	heartbeatDone := make(chan struct{})
	heartbeat.Go(func() {
		ticker := time.NewTicker(postgres.Lease / 4)
		defer ticker.Stop()
		for {
			select {
			case <-heartbeatDone:
				return
			case <-ticker.C:
				if err := w.store.ExtendLease(ctx, job.ID, w.id); errors.Is(err, domain.ErrLeaseLost) {
					cancel(err)
					return
				}
			}
		}
	})
	summary, err := w.index(ctx, job)
	close(heartbeatDone)
	heartbeat.Wait()

	// Record the outcome even when the job was cancelled.
	record, stop := context.WithTimeout(context.WithoutCancel(parent), 10*time.Second)
	defer stop()
	switch {
	case err == nil:
		log.Info("index job succeeded", "files", summary.FilesTotal, "analysed", summary.FilesChanged,
			"failed_files", summary.FilesFailed, "duration_ms", summary.DurationMS)
		return summary, w.store.FinishJob(record, job.ID, w.id, "")
	case errors.Is(context.Cause(ctx), domain.ErrLeaseLost):
		log.Warn("index job was taken over by another worker")
		return summary, err
	case parent.Err() != nil:
		log.Info("index job returned to the queue")
		w.restoreStatus(record, job, log)
		if releaseErr := w.store.ReleaseJob(record, job.ID, w.id); releaseErr != nil {
			log.Error("could not release the job", "error", releaseErr)
		}
		return summary, err
	}
	log.Error("index job failed", "error", err)
	if statusErr := w.store.SetRepoStatus(record, job.RepoID, domain.RepoError); statusErr != nil {
		log.Error("could not record the failure", "error", statusErr)
	}
	if finishErr := w.store.FinishJob(record, job.ID, w.id, err.Error()); finishErr != nil {
		log.Error("could not finish the job", "error", finishErr)
	}
	return summary, err
}

func (w *Worker) index(ctx context.Context, job domain.IndexJob) (domain.IndexSummary, error) {
	repo, err := w.store.JobRepo(ctx, job)
	if err != nil {
		return domain.IndexSummary{}, err
	}
	if err := w.store.SetRepoStatus(ctx, repo.ID, domain.RepoIndexing); err != nil {
		return domain.IndexSummary{}, err
	}
	var last time.Time
	lastPhase := ""
	progress := func(phase string, done, total, changed int) {
		if phase == lastPhase && done != total && time.Since(last) < progressInterval {
			return
		}
		last, lastPhase = time.Now(), phase
		if err := w.store.UpdateJob(ctx, job.ID, w.id, phase, done, total, changed); err != nil && ctx.Err() == nil {
			w.log.Warn("could not record progress", "job", job.ID, "error", err)
		}
	}
	if repo.Provider == domain.ProviderLocal {
		summary, err := w.indexer.Index(ctx, repo, job.Mode, progress)
		if err == nil {
			err = w.saveHistory(ctx, repo, func() ([]domain.Commit, string, error) { return localHistory(ctx, repo.Path) })
		}
		if err == nil {
			err = w.saveMeaning(ctx, repo, repo.Path, summary.RevisionID, progress)
		}
		return summary, err
	}
	if w.github == nil {
		return domain.IndexSummary{}, errors.New("GitHub is not set up on this worker")
	}
	progress("downloading", 0, 0, 0)
	dir, err := os.MkdirTemp(w.workDir, downloadPrefix)
	if err != nil {
		return domain.IndexSummary{}, err
	}
	defer os.RemoveAll(dir)
	commit, err := w.github.Download(ctx, repo.Path, repo.GitHubID, repo.Ref, dir, w.indexer.Wanted, w.limits)
	if err != nil {
		return domain.IndexSummary{}, err
	}
	summary, err := w.indexer.IndexSource(ctx, repo, indexer.Source{Dir: dir, Commit: commit}, job.Mode, progress)
	if err == nil {
		err = w.saveHistory(ctx, repo, func() ([]domain.Commit, string, error) {
			known, err := w.store.StoredCommits(ctx, repo.ID)
			if err != nil {
				return nil, "", err
			}
			return w.github.History(ctx, repo.Path, repo.GitHubID, commit, known)
		})
	}
	if err == nil {
		err = w.saveMeaning(ctx, repo, dir, summary.RevisionID, progress)
	}
	return summary, err
}

const downloadPrefix = "repomind-source-"

// removeLeftovers deletes source code that a killed worker could not. Another
// worker may be using the same directory, so only what is older than any job
// can be is removed.
func (w *Worker) removeLeftovers() {
	if w.workDir == "" {
		return
	}
	entries, err := os.ReadDir(w.workDir)
	if err != nil {
		w.log.Warn("could not look for old downloads", "error", err)
		return
	}
	for _, e := range entries {
		info, err := e.Info()
		if err != nil || !strings.HasPrefix(e.Name(), downloadPrefix) || time.Since(info.ModTime()) < 2*jobTimeout {
			continue
		}
		if err := os.RemoveAll(filepath.Join(w.workDir, e.Name())); err != nil {
			w.log.Warn("could not remove an old download", "error", err)
		}
	}
}

func (w *Worker) restoreStatus(ctx context.Context, job domain.IndexJob, log *slog.Logger) {
	status := domain.RepoRegistered
	if repo, err := w.store.JobRepo(ctx, job); err == nil && repo.Revision != nil {
		status = domain.RepoReady
	}
	if err := w.store.SetRepoStatus(ctx, job.RepoID, status); err != nil {
		log.Error("could not restore the repository status", "error", err)
	}
}
