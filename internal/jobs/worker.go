// Package jobs runs index jobs from the PostgreSQL queue.
package jobs

import (
	"context"
	"crypto/rand"
	"errors"
	"log/slog"
	"os"
	"sync"
	"time"

	"repomind/internal/domain"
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
	id      string
	store   *postgres.Store
	indexer *indexer.Service
	log     *slog.Logger
}

func NewWorker(store *postgres.Store, ix *indexer.Service, log *slog.Logger) *Worker {
	host, _ := os.Hostname()
	return &Worker{id: host + "-" + rand.Text()[:8], store: store, indexer: ix, log: log}
}

// Run processes jobs until ctx ends. A job interrupted that way goes back to
// the queue.
func (w *Worker) Run(ctx context.Context) error {
	w.log.Info("worker started", "worker", w.id)
	for ctx.Err() == nil {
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
	return w.indexer.Index(ctx, repo, job.Mode, func(phase string, done, total, changed int) {
		if phase == lastPhase && done != total && time.Since(last) < progressInterval {
			return
		}
		last, lastPhase = time.Now(), phase
		if err := w.store.UpdateJob(ctx, job.ID, w.id, phase, done, total, changed); err != nil && ctx.Err() == nil {
			w.log.Warn("could not record progress", "job", job.ID, "error", err)
		}
	})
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
