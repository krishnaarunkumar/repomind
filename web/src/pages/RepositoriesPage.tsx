import { ArrowRight, GitBranch, Lock, Play, Trash2 } from 'lucide-react';
import { useState } from 'react';
import { useNavigate } from 'react-router-dom';
import { languageList } from '../lib/languages';
import { useApp } from '../AppContext';
import type { Repo } from '../api/client';
import { AddRepository } from '../components/AddRepository';
import { BranchField } from '../components/BranchField';
import { Skyline } from '../city/Skyline';
import { EmptyState, ErrorNotice, ProgressBar, Spinner, StatusPill, formatNumber, middleTruncate, phaseLabel, shortSha, timeAgo } from '../components/legacy';
import { MeaningSwitch } from '@/components/MeaningSwitch';
import { Button } from '../components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle, DialogTrigger } from '../components/ui/dialog';

/** Shows the branch and switches to another one. */
function ChangeBranch({ repo, disabled }: { repo: Repo; disabled: boolean }) {
  const { startIndex } = useApp();
  const [open, setOpen] = useState(false);
  const [ref, setRef] = useState('');
  const [error, setError] = useState('');
  const label = /^[0-9a-f]{40}$/.test(repo.ref) ? shortSha(repo.ref) : repo.ref;
  return (
    <Dialog open={open} onOpenChange={(next) => { setOpen(next); setRef(''); setError(''); }}>
      <DialogTrigger asChild>
        <button type="button" disabled={disabled} title="Choose another branch or commit"
          className="mt-1.5 -ml-2 flex min-h-8 max-w-full items-center gap-1.5 rounded-full px-2 text-sm font-semibold text-info enabled:hover:bg-muted">
          <GitBranch className="size-4 shrink-0" /> <span className="truncate">{label}</span>
        </button>
      </DialogTrigger>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>Which version of {repo.name}?</DialogTitle>
          <DialogDescription>Now: {label}. The current city stays until the new one is ready.</DialogDescription>
        </DialogHeader>
        <form onSubmit={(event) => {
          event.preventDefault();
          const next = ref.trim();
          if (!next) return setError('Enter a branch or a commit ID.');
          startIndex(repo.id, 'incremental', next).then(() => setOpen(false), (err: Error) => setError(err.message));
        }}>
          <BranchField repository={repo.path} value={ref} onChange={setRef} />
          {error && <div className="mt-3"><ErrorNotice message={error} /></div>}
          <Button type="submit" size="lg" className="mt-4 w-full">Switch</Button>
        </form>
      </DialogContent>
    </Dialog>
  );
}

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
          {repo.access !== 'ok' ? 'Closed' : indexing ? 'Building…' : 'Nothing built yet'}
        </div>
      )}
      <div className="flex flex-1 flex-col gap-4 p-6">
        <div className="flex items-start gap-3">
          <div className="min-w-0 flex-1">
            <h3 className="flex items-center gap-2 text-xl font-bold tracking-tight">
              <span className="truncate">{repo.name}</span>
              {repo.private && <Lock className="size-4 shrink-0 text-muted-foreground" aria-label="Private" />}
            </h3>
            <p className="truncate text-sm text-muted-foreground" title={repo.path}>{middleTruncate(repo.path, 48)}</p>
            {repo.provider === 'github' && repo.access === 'ok' && <ChangeBranch repo={repo} disabled={busy || indexing} />}
          </div>
          {repo.access === 'ok' && <StatusPill status={indexing ? 'indexing' : repo.status} />}
        </div>
        {repo.access !== 'ok' && (
          <ErrorNotice message={repo.access === 'denied' ? 'GitHub does not give you access to this repository any more.' : 'GitHub could not confirm your access. This page tries again by itself.'} />
        )}

        {counts && revision && (
          <p className="text-[15px] text-muted-foreground">
            <b className="text-foreground">{formatNumber(counts.files)}</b> files,{' '}
            <b className="text-foreground">{formatNumber(counts.symbols)}</b> symbols,{' '}
            <b className="text-foreground">{formatNumber(counts.edges)}</b> links
            <br />
            {languageList(revision.languages)}, indexed{' '}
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

        {repo.access === 'ok' && counts && <MeaningSwitch repo={repo} disabled={busy || indexing} />}

        <div className="mt-auto flex flex-wrap items-center gap-1">
          {repo.access !== 'ok' ? null : neverIndexed ? (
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
  const { repos, reposLoaded, startIndex, removeRepo } = useApp();
  const navigate = useNavigate();
  const [cardError, setCardError] = useState('');
  const [busyRepo, setBusyRepo] = useState<number | null>(null);
  const [deletingRepo, setDeletingRepo] = useState<number | null>(null);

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
      <section className="city-sky relative z-10 px-4 pt-14 pb-24 sm:px-7">
        <div className="city-clouds high" aria-hidden><i /><i /><i /></div>
        <div className="relative mx-auto max-w-2xl text-center">
          <h1 className="text-[clamp(36px,6vw,56px)] leading-[1.04] font-extrabold tracking-[-0.04em] text-balance">See your codebase like a city</h1>
          <p className="mx-auto mt-4 max-w-lg text-[17px]">
            RepoMind maps what your code uses and what depends on it, with evidence for every link. It never runs the code it reads.
          </p>
          <div className="mt-8"><AddRepository /></div>
        </div>
      </section>

      <section className="relative z-20 mx-auto -mt-10 max-w-6xl px-4 pb-16 sm:px-7" aria-label="Your repositories">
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
