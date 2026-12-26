import { useMemo, useState, type FormEvent } from 'react';
import { useNavigate } from 'react-router-dom';
import { useApp } from '../AppContext';
import type { Repo } from '../api/client';
import { Icon } from '../components/Icon';
import {
  EmptyState,
  ErrorNotice,
  Metric,
  ProgressBar,
  SectionHeading,
  Spinner,
  StatusPill,
  formatNumber,
  middleTruncate,
  phaseLabel,
  shortSha,
  timeAgo,
} from '../components/legacy';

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
    <article className={`repo-card ${indexing ? 'is-indexing' : ''}`}>
      <div className="repo-card-head">
        <div className="repo-identity">
          <div className="repo-glyph">
            <Icon name="repos" size={21} />
          </div>
          <div className="repo-title">
            <h3>{repo.name}</h3>
            <p className="mono path-line" title={repo.path}>
              {middleTruncate(repo.path, 54)}
            </p>
          </div>
        </div>
        <StatusPill status={indexing ? 'indexing' : repo.status} />
      </div>

      <div className="repo-meta-row">
        <div className="chip-row">
          {(revision?.languages.length ? revision.languages : ['no files yet']).map((lang) => (
            <span className="lang-chip" key={lang}>
              {lang === 'go' ? 'Go' : lang === 'python' ? 'Python' : lang}
            </span>
          ))}
        </div>
        <div className="repo-meta-facts">
          {revision?.commit && (
            <span className="meta-fact mono" title={revision.commit}>
              <Icon name="branch" size={13} />
              {shortSha(revision.commit)}
            </span>
          )}
          <span className="meta-fact">{revision ? `Indexed ${timeAgo(revision.indexed_at)}` : 'Never indexed'}</span>
        </div>
      </div>

      <div className="repo-stats">
        <div>
          <span className="repo-stat-value">{formatNumber(counts?.files ?? 0)}</span>
          <span className="repo-stat-label">files</span>
        </div>
        <div>
          <span className="repo-stat-value">{formatNumber(counts?.symbols ?? 0)}</span>
          <span className="repo-stat-label">symbols</span>
        </div>
        <div>
          <span className="repo-stat-value">{formatNumber(counts?.edges ?? 0)}</span>
          <span className="repo-stat-label">relationships</span>
        </div>
      </div>

      {indexing && (
        <div className="repo-job" aria-live="polite">
          <div className="repo-job-top">
            <span>
              <Spinner /> {phaseLabel(job?.phase ?? 'scanning')}
            </span>
            <span className="mono">
              {job && job.files_total > 0 ? `${job.files_done}/${job.files_total} files` : 'preparing…'}
            </span>
          </div>
          <ProgressBar done={job?.files_done ?? 0} total={job?.files_total ?? 0} />
        </div>
      )}

      {failed && !indexing && (
        <div className="repo-job failed" role="alert">
          <Icon name="alert" size={15} />
          <span>{job?.error || 'The last index did not complete. Check that the path is still accessible.'}</span>
        </div>
      )}

      <div className="repo-actions">
        {neverIndexed ? (
          <button type="button" className="btn btn-primary btn-sm" onClick={() => onIndex('incremental')} disabled={busy}>
            <Icon name="play" size={14} />
            Index now
          </button>
        ) : (
          <button type="button" className="btn btn-primary btn-sm" onClick={onOpen} disabled={busy}>
            Open workspace
            <Icon name="arrowRight" size={15} />
          </button>
        )}
        {!neverIndexed && (
          <>
            <button
              type="button"
              className="btn btn-outline btn-sm"
              onClick={() => onIndex('incremental')}
              disabled={busy || indexing}
              title="Reparse only files whose content changed"
            >
              <Icon name="refresh" size={14} className={indexing ? 'spin' : ''} />
              Re-index
            </button>
            <button
              type="button"
              className="btn btn-ghost btn-sm"
              onClick={() => onIndex('full')}
              disabled={busy || indexing}
              title="Reparse every supported source file"
            >
              Full rebuild
            </button>
          </>
        )}
        <button
          type="button"
          className="icon-btn danger"
          onClick={onDelete}
          disabled={busy || indexing}
          aria-label={`Remove ${repo.name} from RepoMind`}
          title="Remove index (source files are untouched)"
        >
          <Icon name="trash" size={16} />
        </button>
      </div>
    </article>
  );
}

export function RepositoriesPage() {
  const { repos, reposLoaded, refreshRepos, registerRepo, startIndex, removeRepo, jobs } = useApp();
  const navigate = useNavigate();
  const [path, setPath] = useState('');
  const [submitting, setSubmitting] = useState(false);
  const [formError, setFormError] = useState('');
  const [cardError, setCardError] = useState('');
  const [busyRepo, setBusyRepo] = useState<number | null>(null);
  const [deletingRepo, setDeletingRepo] = useState<number | null>(null);

  const totals = useMemo(
    () =>
      repos.reduce(
        (acc, repo) => ({
          files: acc.files + (repo.revision?.counts.files ?? 0),
          symbols: acc.symbols + (repo.revision?.counts.symbols ?? 0),
          edges: acc.edges + (repo.revision?.counts.edges ?? 0),
        }),
        { files: 0, symbols: 0, edges: 0 },
      ),
    [repos],
  );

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

  const activeJobs = Object.values(jobs).filter((job) => job.status === 'queued' || job.status === 'running').length;

  return (
    <div className="page home-page">
      <header className="page-head">
        <div>
          <h1>Repositories</h1>
          <p className="page-lede">
            RepoMind maps symbols, calls and dependencies, and records the evidence for each one. It never runs
            the code it reads.
          </p>
        </div>
      </header>

      <section className="ledger-strip" aria-label="Workspace totals">
        <Metric value={formatNumber(repos.length)} label="Repositories" hint="in this workspace" />
        <Metric value={formatNumber(totals.files)} label="Source files" hint="Go and Python" />
        <Metric value={formatNumber(totals.symbols)} label="Symbols" hint="functions, methods, types" tone="teal" />
        <Metric value={formatNumber(totals.edges)} label="Relationships" hint="calls and imports" tone="accent" />
      </section>

      <section className="register-card" aria-labelledby="register-title">
        <div className="register-copy">
          <h2 id="register-title">Add a local repository</h2>
          <p>
            Give the root of a Git repository inside a directory this server allows. Adding repositories from
            GitHub is not available yet.
          </p>
        </div>
        <form className="register-form" onSubmit={handleSubmit}>
          <label htmlFor="repo-path" className="sr-only">
            Repository path
          </label>
          <div className="path-input-wrap">
            <Icon name="branch" size={17} />
            <input
              id="repo-path"
              name="path"
              type="text"
              autoComplete="off"
              spellCheck={false}
              placeholder="/repos/my-project"
              value={path}
              onChange={(event) => setPath(event.target.value)}
              disabled={submitting}
              aria-describedby={formError ? 'repo-path-error' : 'repo-path-hint'}
            />
          </div>
          <button type="submit" className="btn btn-accent" disabled={submitting}>
            {submitting ? <Spinner label="Adding…" /> : (
              <>
                <Icon name="plus" size={17} />
                Add and index
              </>
            )}
          </button>
          <p id="repo-path-hint" className="field-hint">
            Large files and dependency folders such as <code>node_modules</code> are skipped.
          </p>
          {formError && (
            <div id="repo-path-error" className="form-error" role="alert">
              <Icon name="alert" size={15} />
              <span>{formError}</span>
            </div>
          )}
        </form>
      </section>

      <section className="repos-section" aria-labelledby="repos-title">
        <SectionHeading
          eyebrow={activeJobs > 0 ? `${activeJobs} indexing ${activeJobs === 1 ? 'job' : 'jobs'} running` : undefined}
          title="All repositories"
          description={
            repos.length === 0
              ? undefined
              : 'Open a workspace to search symbols, trace the call graph, and run impact analysis.'
          }
          actions={
            <button
              type="button"
              className="btn btn-ghost btn-sm"
              onClick={() => void refreshRepos().catch(() => undefined)}
            >
              <Icon name="refresh" size={14} />
              Refresh
            </button>
          }
        />

        {cardError && <ErrorNotice message={cardError} />}

        {!reposLoaded ? (
          <div className="loading-panel">
            <Spinner label="Loading repositories…" />
          </div>
        ) : repos.length === 0 ? (
          <EmptyState icon="repos" title="No repositories yet">
            <p>
              Add one above to map its symbols and calls.
            </p>
          </EmptyState>
        ) : (
          <div className="repo-grid">
            {repos.map((repo) => (
              <RepoCard
                key={repo.id}
                repo={repo}
                busy={busyRepo === repo.id || deletingRepo === repo.id}
                onOpen={() => navigate(`/repo/${repo.id}/symbols`)}
                onIndex={(mode) => void handleIndex(repo.id, mode)}
                onDelete={() => void handleDelete(repo)}
              />
            ))}
          </div>
        )}
      </section>

    </div>
  );
}
