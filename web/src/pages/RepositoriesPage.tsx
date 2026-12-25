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
} from '../components/ui';

function AtlasGraphic() {
  return (
    <div className="atlas-graphic" aria-hidden="true">
      <svg viewBox="0 0 440 268" role="presentation">
        <defs>
          <marker id="arrow-solid" viewBox="0 0 10 10" refX="8.5" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse">
            <path d="M 0 1 L 9 5 L 0 9 z" fill="#155e63" />
          </marker>
          <marker id="arrow-amber" viewBox="0 0 10 10" refX="8.5" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse">
            <path d="M 0 1 L 9 5 L 0 9 z" fill="#c47a24" />
          </marker>
          <pattern id="dot-grid" width="18" height="18" patternUnits="userSpaceOnUse">
            <circle cx="1.5" cy="1.5" r="1" fill="#d8cfbf" />
          </pattern>
        </defs>
        <rect x="1" y="1" width="438" height="266" rx="18" fill="#fbf8f1" stroke="#d8cfbf" />
        <rect x="18" y="18" width="404" height="232" rx="12" fill="url(#dot-grid)" opacity="0.75" />
        <path d="M121 77 C 164 46, 188 46, 232 63" fill="none" stroke="#155e63" strokeWidth="2.2" markerEnd="url(#arrow-solid)" />
        <path d="M112 103 C 112 151, 148 174, 190 190" fill="none" stroke="#155e63" strokeWidth="2.2" markerEnd="url(#arrow-solid)" />
        <path d="M252 103 C 272 132, 291 145, 308 159" fill="none" stroke="#155e63" strokeWidth="2.2" markerEnd="url(#arrow-solid)" />
        <path d="M243 80 C 309 55, 366 98, 373 153" fill="none" stroke="#c47a24" strokeWidth="1.8" strokeDasharray="5 6" markerEnd="url(#arrow-amber)" />
        <path d="M282 214 C 314 233, 345 232, 366 220" fill="none" stroke="#c47a24" strokeWidth="1.8" strokeDasharray="5 6" markerEnd="url(#arrow-amber)" />

        <g className="atlas-node">
          <rect x="28" y="52" width="96" height="54" rx="10" fill="#142024" />
          <circle cx="43" cy="68" r="4" fill="#e45b2d" />
          <text x="53" y="72" fill="#f8f4ea" fontSize="11" fontFamily="ui-monospace, monospace">handle</text>
          <text x="42" y="92" fill="#c7bfaf" fontSize="9" fontFamily="ui-monospace, monospace">HTTP POST</text>
        </g>
        <g className="atlas-node">
          <rect x="220" y="36" width="112" height="54" rx="10" fill="#155e63" />
          <circle cx="235" cy="52" r="4" fill="#f0bd4c" />
          <text x="245" y="56" fill="#f8f4ea" fontSize="11" fontFamily="ui-monospace, monospace">LoadProfile</text>
          <text x="234" y="76" fill="#bdd6d2" fontSize="9" fontFamily="ui-monospace, monospace">service/users</text>
        </g>
        <g className="atlas-node">
          <rect x="188" y="180" width="108" height="54" rx="10" fill="#2c4a7c" />
          <circle cx="203" cy="196" r="4" fill="#f0bd4c" />
          <text x="213" y="200" fill="#f8f4ea" fontSize="11" fontFamily="ui-monospace, monospace">Store.Query</text>
          <text x="202" y="220" fill="#bdcce3" fontSize="9" fontFamily="ui-monospace, monospace">internal/store</text>
        </g>
        <g className="atlas-node">
          <rect x="308" y="158" width="104" height="52" rx="10" fill="#fbf8f1" stroke="#c47a24" strokeDasharray="5 4" strokeWidth="1.6" />
          <circle cx="323" cy="174" r="4" fill="#c47a24" />
          <text x="333" y="178" fill="#142024" fontSize="11" fontFamily="ui-monospace, monospace">cache.Get</text>
          <text x="322" y="197" fill="#8b6a3d" fontSize="9" fontFamily="ui-monospace, monospace">uncertain</text>
        </g>

        <g>
          <rect x="138" y="34" width="72" height="20" rx="10" fill="#fbf8f1" stroke="#d8cfbf" />
          <text x="174" y="48" textAnchor="middle" fill="#6d665b" fontSize="9" fontFamily="ui-monospace, monospace">calls</text>
        </g>
        <g>
          <rect x="314" y="44" width="92" height="20" rx="10" fill="#fbf8f1" stroke="#e2cfb6" />
          <text x="360" y="58" textAnchor="middle" fill="#9a6528" fontSize="9" fontFamily="ui-monospace, monospace">review manually</text>
        </g>
        <g>
          <circle cx="398" cy="216" r="16" fill="#e45b2d" />
          <text x="398" y="220" textAnchor="middle" fill="#fbf8f1" fontSize="10" fontWeight="700" fontFamily="ui-sans-serif, sans-serif">3</text>
          <text x="398" y="247" textAnchor="middle" fill="#8b8377" fontSize="9" fontFamily="ui-monospace, monospace">hops</text>
        </g>
      </svg>
    </div>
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
  const jobActive = job?.status === 'queued' || job?.status === 'running';
  const indexing = jobActive || repo.status === 'indexing';
  const neverIndexed = repo.status === 'registered' && repo.files === 0 && !job;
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
          {(repo.languages?.length ? repo.languages : ['no files yet']).map((lang) => (
            <span className="lang-chip" key={lang}>
              {lang === 'go' ? 'Go' : lang === 'python' ? 'Python' : lang}
            </span>
          ))}
        </div>
        <div className="repo-meta-facts">
          {repo.indexed_commit && (
            <span className="meta-fact mono" title={repo.indexed_commit}>
              <Icon name="branch" size={13} />
              {shortSha(repo.indexed_commit)}
            </span>
          )}
          <span className="meta-fact">{repo.indexed_at ? `Indexed ${timeAgo(repo.indexed_at)}` : 'Never indexed'}</span>
        </div>
      </div>

      <div className="repo-stats">
        <div>
          <span className="repo-stat-value">{formatNumber(repo.files)}</span>
          <span className="repo-stat-label">files</span>
        </div>
        <div>
          <span className="repo-stat-value">{formatNumber(repo.symbols)}</span>
          <span className="repo-stat-label">symbols</span>
        </div>
        <div>
          <span className="repo-stat-value">{formatNumber(repo.edges)}</span>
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
          files: acc.files + repo.files,
          symbols: acc.symbols + repo.symbols,
          edges: acc.edges + repo.edges,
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
      `Remove the RepoMind index for "${repo.name}"?\n\nThis only deletes RepoMind's local index data. Your source files are never modified.`,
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
      <section className="hero">
        <div className="hero-copy">
          <div className="eyebrow">
            <span className="eyebrow-rule" />
            LOCAL · READ-ONLY · DETERMINISTIC
          </div>
          <h1>
            Know what breaks
            <br />
            <em>before</em> you change it.
          </h1>
          <p className="hero-lede">
            RepoMind maps your Go and Python repositories into a queryable graph of symbols, calls and
            dependencies — then shows the blast radius of every change, with evidence for each edge.
          </p>
          <div className="hero-notes">
            <span>
              <Icon name="check" size={14} /> No code execution
            </span>
            <span>
              <Icon name="check" size={14} /> Confirmed vs. uncertain edges
            </span>
            <span>
              <Icon name="check" size={14} /> SQLite, entirely local
            </span>
          </div>
        </div>
        <AtlasGraphic />
      </section>

      <section className="ledger-strip" aria-label="Workspace totals">
        <Metric value={formatNumber(repos.length)} label="Repositories" hint="registered locally" />
        <Metric value={formatNumber(totals.files)} label="Source files" hint="Go and Python" />
        <Metric value={formatNumber(totals.symbols)} label="Symbols" hint="functions, methods, types" tone="teal" />
        <Metric value={formatNumber(totals.edges)} label="Relationships" hint="calls and imports" tone="accent" />
      </section>

      <section className="register-card" aria-labelledby="register-title">
        <div className="register-copy">
          <div className="eyebrow">Add to the atlas</div>
          <h2 id="register-title">Register a local repository</h2>
          <p>
            Point RepoMind at the root of a Git repository on this machine. It reads supported source
            files, hashes them, and builds the index — nothing leaves your computer.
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
              placeholder="/absolute/path/to/your/repo"
              value={path}
              onChange={(event) => setPath(event.target.value)}
              disabled={submitting}
              aria-describedby={formError ? 'repo-path-error' : 'repo-path-hint'}
            />
          </div>
          <button type="submit" className="btn btn-accent" disabled={submitting}>
            {submitting ? <Spinner label="Registering…" /> : (
              <>
                <Icon name="plus" size={17} />
                Register &amp; index
              </>
            )}
          </button>
          <p id="repo-path-hint" className="field-hint">
            Must contain a <code>.git</code> entry. Files over 2 MB and ignored folders (vendor,
            node_modules, .venv) are skipped.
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
          eyebrow={activeJobs > 0 ? `${activeJobs} indexing ${activeJobs === 1 ? 'job' : 'jobs'} running` : 'Index library'}
          title="Your repositories"
          description={
            repos.length === 0
              ? 'Registered repositories and their index health will appear here.'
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
          <EmptyState icon="repos" title="Your atlas is empty">
            <p>
              Register a repository above to start mapping symbols and calls. The workspace comes with
              itself as a handy first test — use this project’s folder path.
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

      <footer className="home-footer">
        <span>RepoMind 0.1 · static analysis with Go AST + Python AST</span>
        <span>Relationships carry a source location and confidence label.</span>
      </footer>
    </div>
  );
}
