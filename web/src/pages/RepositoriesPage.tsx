import { ArrowRight, Play, Plus, Trash2 } from 'lucide-react';
import { useState, type FormEvent } from 'react';
import { useNavigate } from 'react-router-dom';
import { useApp } from '../AppContext';
import type { Repo } from '../api/client';
import { Skyline } from '../city/Skyline';
import { EmptyState, ErrorNotice, ProgressBar, Spinner, StatusPill, formatNumber, middleTruncate, phaseLabel, shortSha, timeAgo } from '../components/legacy';
import { Button } from '../components/ui/button';

function RepoCard({
  repo,
  onOpen,
  onIndex,
  onDelete,
  busy,
}: {
  repo: Repo;
  onOpen: () => void;
  onIndex: (mode: 'incremental' | 'full') => void;
  onDelete: () => void;
  busy: boolean;
}) {
  const { jobs } = useApp();
  const job = jobs[repo.id];
  const { revision } = repo;
  const counts = revision?.counts;
  const jobActive = job?.status === 'queued' || job?.status === 'running';
  const indexing = jobActive || repo.status === 'indexing';
  const neverIndexed = repo.status === 'registered' && !counts && !job;
  const failed = job?.status === 'failed' || repo.status === 'error';

  return (
    <article className="flex flex-col overflow-hidden rounded-3xl bg-card shadow-float transition-transform duration-200 hover:-translate-y-1">
      {counts ? (
        <button type="button" onClick={onOpen} aria-label={`Open the city of ${repo.name}`} className="block w-full focus-visible:outline-3 focus-visible:-outline-offset-3">
          <Skyline repo={repo} />
        </button>
      ) : (
        <div className="grid h-32 place-items-center bg-muted text-sm text-muted-foreground">
          {indexing ? 'Building…' : 'Nothing built yet'}
        </div>
      )}
      <div className="flex flex-1 flex-col gap-4 p-6">
        <div className="flex items-start gap-3">
          <div className="min-w-0 flex-1">
            <h3 className="truncate text-xl font-bold tracking-tight">{repo.name}</h3>
            <p className="truncate font-mono text-[13px] text-muted-foreground" title={repo.path}>
              {middleTruncate(repo.path, 48)}
            </p>
          </div>
          <StatusPill status={indexing ? 'indexing' : repo.status} />
        </div>

        {counts && revision && (
          <p className="text-[15px] text-muted-foreground">
            <b className="text-foreground">{formatNumber(counts.files)}</b> files,{' '}
            <b className="text-foreground">{formatNumber(counts.symbols)}</b> symbols,{' '}
            <b className="text-foreground">{formatNumber(counts.edges)}</b> links
            <br />
            {revision.languages.map((lang) => (lang === 'go' ? 'Go' : lang === 'python' ? 'Python' : lang)).join(' and ')}, indexed{' '}
            {timeAgo(revision.indexed_at)}
            {revision.commit && <> at <span className="font-mono text-[13px]" title={revision.commit}>{shortSha(revision.commit)}</span></>}
          </p>
        )}

        {indexing && (
          <div className="space-y-2 text-sm" aria-live="polite">
            <div className="flex justify-between gap-3">
              <span>{phaseLabel(job?.phase ?? 'scanning')}</span>
              <span className="text-muted-foreground">{job && job.files_total > 0 ? `${job.files_done} of ${job.files_total} files` : 'Preparing…'}</span>
            </div>
            <ProgressBar done={job?.files_done ?? 0} total={job?.files_total ?? 0} />
          </div>
        )}
        {failed && !indexing && <ErrorNotice message={job?.error || 'The last index did not complete. Check that the path is still accessible.'} />}

        <div className="mt-auto flex flex-wrap items-center gap-1">
          {neverIndexed ? (
            <Button onClick={() => onIndex('incremental')} disabled={busy}>
              <Play /> Index now
            </Button>
          ) : (
            <>
              <Button onClick={onOpen} disabled={busy || !counts}>
                Open <ArrowRight />
              </Button>
              <Button variant="ghost" className="px-2.5" onClick={() => onIndex('incremental')} disabled={busy || indexing} title="Read only the files that changed">
                Re-index
              </Button>
              <Button variant="ghost" className="px-2.5" onClick={() => onIndex('full')} disabled={busy || indexing} title="Read every source file again">
                Rebuild
              </Button>
            </>
          )}
          <Button
            variant="ghost"
            size="icon"
            className="ml-auto text-muted-foreground hover:text-destructive"
            onClick={onDelete}
            disabled={busy || indexing}
            aria-label={`Remove ${repo.name} from RepoMind`}
            title="Remove index (source files are untouched)"
          >
            <Trash2 />
          </Button>
        </div>
      </div>
    </article>
  );
}

export function RepositoriesPage() {
  const { repos, reposLoaded, registerRepo, startIndex, removeRepo } = useApp();
  const navigate = useNavigate();
  const [path, setPath] = useState('');
  const [submitting, setSubmitting] = useState(false);
  const [formError, setFormError] = useState('');
  const [cardError, setCardError] = useState('');
  const [busyRepo, setBusyRepo] = useState<number | null>(null);
  const [deletingRepo, setDeletingRepo] = useState<number | null>(null);

  const handleSubmit = async (event: FormEvent) => {
    event.preventDefault();
    const trimmed = path.trim();
    if (!trimmed) {
      setFormError('Enter the path to a local Git repository.');
      return;
    }
    setSubmitting(true);
    setFormError('');
    try {
      const repo = await registerRepo(trimmed);
      setPath('');
      try {
        await startIndex(repo.id, 'incremental');
      } catch (err) {
        setFormError(
          `Repository registered, but indexing could not start: ${
            err instanceof Error ? err.message : 'unknown error'
          }`,
        );
      }
    } catch (err) {
      setFormError(err instanceof Error ? err.message : 'Could not register repository.');
    } finally {
      setSubmitting(false);
    }
  };

  const handleIndex = async (repoId: number, mode: 'incremental' | 'full') => {
    setBusyRepo(repoId);
    setCardError('');
    try {
      await startIndex(repoId, mode);
    } catch (err) {
      setCardError(err instanceof Error ? err.message : 'Could not start indexing.');
    } finally {
      setBusyRepo(null);
    }
  };

  const handleDelete = async (repo: Repo) => {
    const confirmed = window.confirm(
      `Remove the RepoMind index for "${repo.name}"?\n\nThis deletes RepoMind's records only. Your source files are not changed.`,
    );
    if (!confirmed) return;
    setDeletingRepo(repo.id);
    setCardError('');
    try {
      await removeRepo(repo.id);
    } catch (err) {
      setCardError(err instanceof Error ? err.message : 'Could not remove repository.');
    } finally {
      setDeletingRepo(null);
    }
  };

  return (
    <>
      <section className="city-sky relative px-4 pt-14 pb-24 sm:px-7">
        <div className="city-clouds high" aria-hidden><i /><i /><i /></div>
        <div className="relative mx-auto max-w-2xl text-center">
          <h1 className="text-[clamp(36px,6vw,56px)] leading-[1.04] font-extrabold tracking-[-0.04em] text-balance">See your codebase like a city</h1>
          <p className="mx-auto mt-4 max-w-lg text-[17px]">
            RepoMind maps what your code uses and what depends on it, with evidence for every link. It never runs the code it reads.
          </p>
          <form className="mt-8 flex flex-col gap-2 rounded-3xl bg-card p-2 text-left shadow-float sm:flex-row sm:rounded-full" onSubmit={handleSubmit}>
            <label htmlFor="repo-path" className="sr-only">Path of a Git repository on this server</label>
            <input
              id="repo-path"
              name="path"
              type="text"
              autoComplete="off"
              spellCheck={false}
              placeholder="Path to a repository, such as /repos/my-project"
              className="h-12 w-full min-w-0 shrink-0 rounded-full sm:w-auto sm:flex-1 sm:shrink bg-transparent px-5 text-base outline-none placeholder:text-muted-foreground focus-visible:ring-2 focus-visible:ring-ring"
              value={path}
              onChange={(event) => setPath(event.target.value)}
              disabled={submitting}
              aria-describedby={formError ? 'repo-path-error' : 'repo-path-hint'}
            />
            <Button type="submit" size="lg" disabled={submitting}>
              {submitting ? 'Adding…' : <><Plus /> Add repository</>}
            </Button>
          </form>
          <p id="repo-path-hint" className="mt-3 text-sm">It must be a Git repository in a folder this server allows. GitHub is not connected yet.</p>
          {formError && <div id="repo-path-error" className="mt-3 text-left"><ErrorNotice message={formError} /></div>}
        </div>
      </section>

      <section className="relative mx-auto -mt-10 max-w-6xl px-4 pb-16 sm:px-7" aria-label="Your repositories">
        {cardError && <div className="mb-5"><ErrorNotice message={cardError} /></div>}
        {!reposLoaded ? (
          <div className="rounded-3xl bg-card p-10 shadow-float"><Spinner label="Loading repositories…" /></div>
        ) : repos.length === 0 ? (
          <div className="rounded-3xl bg-card shadow-float">
            <EmptyState icon="repos" title="No repositories yet"><p>Add one above and watch its city rise.</p></EmptyState>
          </div>
        ) : (
          <div className="grid gap-6 md:grid-cols-2 lg:grid-cols-3">
            {repos.map((repo) => (
              <RepoCard
                key={repo.id}
                repo={repo}
                busy={busyRepo === repo.id || deletingRepo === repo.id}
                onOpen={() => navigate(`/repo/${repo.id}/city`)}
                onIndex={(mode) => void handleIndex(repo.id, mode)}
                onDelete={() => void handleDelete(repo)}
              />
            ))}
          </div>
        )}
      </section>
    </>
  );
}
