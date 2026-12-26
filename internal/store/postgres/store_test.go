package postgres_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"

	"repomind/internal/domain"
	"repomind/internal/store/postgres"
	"repomind/internal/testkit"
)

const workspace = postgres.DefaultWorkspace

func newRepo(t *testing.T, s *postgres.Store, name string) domain.Repo {
	t.Helper()
	repo, err := s.CreateRepo(context.Background(), workspace, domain.ProviderLocal, "/repos/"+name, name)
	if err != nil {
		t.Fatal(err)
	}
	return repo
}

func snapshot(name string) domain.Snapshot {
	return domain.Snapshot{
		Files: []domain.FileMeta{{ID: 1, RelPath: "a.go", Language: "go", ParseStatus: domain.ParseStatusParsed}},
		Symbols: []domain.Symbol{{
			ID: 1, Key: "sym_" + name, FileID: 1, Kind: domain.KindFunction, Name: name, QualifiedName: "m." + name, StartLine: 1, EndLine: 1,
		}},
	}
}

func save(t *testing.T, s *postgres.Store, repo domain.Repo, commit, symbol string, keep int) domain.Revision {
	t.Helper()
	v, err := s.SaveSnapshot(context.Background(), domain.Revision{RepoID: repo.ID, Commit: commit}, snapshot(symbol), keep)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestReadyRequiresMigration(t *testing.T) {
	s := testkit.Store(t)
	if err := s.Ready(context.Background()); err != nil {
		t.Fatalf("migrated store is not ready: %v", err)
	}
	if err := s.Migrate(context.Background()); err != nil {
		t.Fatalf("migrating twice must be harmless: %v", err)
	}
}

func TestFailedSnapshotLeavesTheCurrentOne(t *testing.T) {
	ctx := context.Background()
	s := testkit.Store(t)
	repo := newRepo(t, s, "r")
	first := save(t, s, repo, "c1", "one", 5)

	broken := snapshot("two")
	missing := int64(99)
	broken.Edges = []domain.Edge{{ID: 1, Kind: domain.RelationCalls, Confidence: domain.ConfidenceConfirmed, DstSymbolID: &missing, FileID: 1}}
	if _, err := s.SaveSnapshot(ctx, domain.Revision{RepoID: repo.ID, Commit: "c2"}, broken, 5); err == nil {
		t.Fatal("an edge to a missing symbol was accepted")
	}
	repo, err := s.GetRepo(ctx, workspace, repo.ID)
	if err != nil || repo.Revision == nil || repo.Revision.ID != first.ID {
		t.Fatalf("the current revision changed: %+v, %v", repo.Revision, err)
	}
	if revisions, _ := s.ListRevisions(ctx, repo.ID); len(revisions) != 1 {
		t.Fatalf("a partial revision was left behind: %+v", revisions)
	}
}

func TestRevisionRetention(t *testing.T) {
	ctx := context.Background()
	s := testkit.Store(t)
	repo := newRepo(t, s, "r")
	for i := range 4 {
		save(t, s, repo, fmt.Sprintf("commit%d", i), "f", 3)
	}
	latest := save(t, s, repo, "commit2", "again", 3)
	revisions, err := s.ListRevisions(ctx, repo.ID)
	if err != nil {
		t.Fatal(err)
	}
	var commits []string
	for _, v := range revisions {
		commits = append(commits, v.Commit)
	}
	if fmt.Sprint(commits) != "[commit2 commit3 commit1]" || revisions[0].ID != latest.ID {
		t.Fatalf("kept %v", commits)
	}
	if _, err := s.Symbol(ctx, latest.ID, "sym_again"); err != nil {
		t.Fatal(err)
	}
}

func TestWorkspacesAreIsolated(t *testing.T) {
	ctx := context.Background()
	s := testkit.Store(t)
	repo := newRepo(t, s, "private")
	job, err := s.EnqueueJob(ctx, repo.ID, domain.IndexFull)
	if err != nil {
		t.Fatal(err)
	}
	const other = workspace + 1
	if _, err := s.GetRepo(ctx, other, repo.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("GetRepo: %v", err)
	}
	if repos, err := s.ListRepos(ctx, other); err != nil || len(repos) != 0 {
		t.Errorf("ListRepos: %v, %v", repos, err)
	}
	if _, err := s.GetJob(ctx, other, job.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("GetJob: %v", err)
	}
	if err := s.DeleteRepo(ctx, other, repo.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("DeleteRepo: %v", err)
	}
}

func TestJobsAreClaimedOnce(t *testing.T) {
	ctx := context.Background()
	s := testkit.Store(t)
	for i := range 5 {
		if _, err := s.EnqueueJob(ctx, newRepo(t, s, fmt.Sprint(i)).ID, domain.IndexIncremental); err != nil {
			t.Fatal(err)
		}
	}
	var mu sync.Mutex
	claimed := map[int64]int{}
	var wg sync.WaitGroup
	for w := range 6 {
		wg.Go(func() {
			for {
				job, err := s.ClaimJob(ctx, fmt.Sprint("w", w))
				if err != nil {
					if !errors.Is(err, domain.ErrNotFound) {
						t.Error(err)
					}
					return
				}
				mu.Lock()
				claimed[job.ID]++
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	if len(claimed) != 5 {
		t.Fatalf("claimed %v", claimed)
	}
	for id, n := range claimed {
		if n != 1 {
			t.Errorf("job %d ran %d times", id, n)
		}
	}
}

func TestJobLifecycle(t *testing.T) {
	ctx := context.Background()
	s := testkit.Store(t)
	repo := newRepo(t, s, "r")
	job, err := s.EnqueueJob(ctx, repo.ID, domain.IndexFull)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.EnqueueJob(ctx, repo.ID, domain.IndexFull); !errors.Is(err, domain.ErrBusy) {
		t.Fatalf("second job: %v", err)
	}
	if err := s.DeleteRepo(ctx, workspace, repo.ID); !errors.Is(err, domain.ErrBusy) {
		t.Fatalf("delete while busy: %v", err)
	}
	if _, err := s.ClaimJob(ctx, "a"); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateJob(ctx, job.ID, "b", "parsing", 1, 2, 2); !errors.Is(err, domain.ErrLeaseLost) {
		t.Fatalf("another worker updated the job: %v", err)
	}
	if err := s.ReleaseJob(ctx, job.ID, "a"); err != nil {
		t.Fatal(err)
	}
	again, err := s.ClaimJob(ctx, "b")
	if err != nil || again.ID != job.ID || again.Attempt != 1 {
		t.Fatalf("released job: %+v, %v", again, err)
	}
	if err := s.FinishJob(ctx, job.ID, "b", ""); err != nil {
		t.Fatal(err)
	}
	done, err := s.GetJob(ctx, workspace, job.ID)
	if err != nil || done.Status != domain.JobSucceeded || done.FinishedAt == nil {
		t.Fatalf("finished job: %+v, %v", done, err)
	}
	if err := s.DeleteRepo(ctx, workspace, repo.ID); err != nil {
		t.Fatal(err)
	}
}

func TestAbandonedJobsAreRetriedThenFailed(t *testing.T) {
	ctx := context.Background()
	s := testkit.Store(t)
	repo := newRepo(t, s, "r")
	job, err := s.EnqueueJob(ctx, repo.ID, domain.IndexFull)
	if err != nil {
		t.Fatal(err)
	}
	for attempt := 1; attempt <= 3; attempt++ {
		got, err := s.ClaimJob(ctx, fmt.Sprint("w", attempt))
		if err != nil || got.Attempt != attempt {
			t.Fatalf("attempt %d: %+v, %v", attempt, got, err)
		}
		if _, err := s.ClaimJob(ctx, "eager"); !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("a leased job was taken: %v", err)
		}
		if err := s.ExpireLeases(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.ClaimJob(ctx, "w4"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("a job that kills workers was retried again: %v", err)
	}
	if got, _ := s.GetJob(ctx, workspace, job.ID); got.Status != domain.JobFailed || got.Error == "" {
		t.Fatalf("job: %+v", got)
	}
	if got, _ := s.GetRepo(ctx, workspace, repo.ID); got.Status != domain.RepoError {
		t.Fatalf("repository status: %s", got.Status)
	}
}
