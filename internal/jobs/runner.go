package jobs

import (
	"context"
	"errors"
	"sync"
	"time"

	"repomind/internal/domain"
	"repomind/internal/indexer"
	"repomind/internal/store/sqlite"
)

var ErrRepoBusy = errors.New("a job is already running for this repository")

type Runner struct {
	store   *sqlite.Store
	indexer indexer.Indexer
	baseCtx context.Context
	cancel  context.CancelFunc
	mu      sync.Mutex
	active  map[int64]bool
	wg      sync.WaitGroup
}

func New(store *sqlite.Store, ix indexer.Indexer) *Runner {
	ctx, cancel := context.WithCancel(context.Background())
	return &Runner{
		store: store, indexer: ix, baseCtx: ctx, cancel: cancel, active: make(map[int64]bool),
	}
}

func (r *Runner) Start(repoID int64, mode domain.IndexMode) (domain.IndexJob, error) {
	r.mu.Lock()
	if r.active[repoID] {
		r.mu.Unlock()
		return domain.IndexJob{}, ErrRepoBusy
	}
	r.active[repoID] = true
	r.mu.Unlock()

	job, err := r.store.CreateJob(context.Background(), repoID, mode)
	if err != nil {
		r.mu.Lock()
		delete(r.active, repoID)
		r.mu.Unlock()
		return domain.IndexJob{}, err
	}
	r.wg.Add(1)
	go r.run(job, repoID, mode)
	return job, nil
}

func (r *Runner) run(job domain.IndexJob, repoID int64, mode domain.IndexMode) {
	defer r.wg.Done()
	defer func() {
		r.mu.Lock()
		delete(r.active, repoID)
		r.mu.Unlock()
	}()
	ctx := r.baseCtx
	bg := context.Background()
	_ = r.store.StartJob(bg, job.ID, 0)
	repo, err := r.store.GetRepo(bg, repoID)
	if err != nil {
		_ = r.store.FinishJob(bg, job.ID, "failed", err.Error())
		return
	}
	lastUpdate := time.Time{}
	lastPhase := ""
	progress := func(phase string, done, total, changed int) {
		now := time.Now()
		if phase == lastPhase && done != total && now.Sub(lastUpdate) < 120*time.Millisecond {
			return
		}
		lastUpdate = now
		lastPhase = phase
		_ = r.store.UpdateJobProgress(bg, job.ID, phase, done, total, changed)
	}
	_, indexErr := r.indexer.Index(ctx, repo, mode, progress)
	if indexErr != nil {
		message := indexErr.Error()
		if errors.Is(indexErr, context.Canceled) {
			message = "interrupted by server shutdown"
		}
		_ = r.store.FinishJob(bg, job.ID, "failed", message)
		return
	}
	_ = r.store.FinishJob(bg, job.ID, "succeeded", "")
}

func (r *Runner) IsActive(repoID int64) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.active[repoID]
}

func (r *Runner) Close() {
	r.cancel()
	done := make(chan struct{})
	go func() {
		r.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
	}
}
