import { useState } from 'react';
import { Link, NavLink, Outlet } from 'react-router-dom';
import { useApp } from '../AppContext';
import { BrandMark, Icon } from './Icon';
import { ErrorNotice, ProgressBar, middleTruncate, phaseLabel } from './ui';

export function Layout() {
  const { reposError, refreshRepos, selectedRepo, jobs, startIndex } = useApp();
  const [busy, setBusy] = useState(false);
  const [actionError, setActionError] = useState('');

  const selectedJob = selectedRepo ? jobs[selectedRepo.id] : undefined;
  const jobActive = selectedJob?.status === 'queued' || selectedJob?.status === 'running';
  const repoIndexing = selectedRepo?.status === 'indexing';

  const handleReindex = async () => {
    if (!selectedRepo) return;
    setBusy(true);
    setActionError('');
    try {
      await startIndex(selectedRepo.id, 'incremental');
    } catch (err) {
      setActionError(err instanceof Error ? err.message : 'Could not start indexing.');
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="app-shell">
      <a className="skip-link" href="#main-content">
        Skip to content
      </a>
      <aside className="sidebar">
        <Link to="/" className="brand" aria-label="RepoMind home">
          <BrandMark size={40} />
          <span className="brand-copy">
            <span className="brand-name">RepoMind</span>
            <span className="brand-tagline">local code atlas</span>
          </span>
        </Link>

        <nav className="primary-nav" aria-label="Primary navigation">
          <NavLink to="/" end className={({ isActive }) => `nav-link ${isActive ? 'active' : ''}`}>
            <Icon name="repos" size={18} />
            <span>Repositories</span>
          </NavLink>
        </nav>

        {selectedRepo && (
          <div className="workspace-block">
            <div className="side-kicker">Current workspace</div>
            <Link to={`/repo/${selectedRepo.id}/symbols`} className="workspace-repo" title={selectedRepo.path}>
              <span className="workspace-repo-name">{selectedRepo.name}</span>
              <span className="workspace-repo-path">{middleTruncate(selectedRepo.path, 32)}</span>
            </Link>
            <nav className="workspace-links" aria-label="Repository workspace">
              <NavLink
                to={`/repo/${selectedRepo.id}/symbols`}
                className={({ isActive }) => `nav-link sub ${isActive ? 'active' : ''}`}
              >
                <Icon name="search" size={17} />
                <span>Symbols &amp; search</span>
              </NavLink>
              <NavLink
                to={`/repo/${selectedRepo.id}/graph`}
                className={({ isActive }) => `nav-link sub ${isActive ? 'active' : ''}`}
              >
                <Icon name="graph" size={17} />
                <span>Dependency graph</span>
              </NavLink>
              <NavLink
                to={`/repo/${selectedRepo.id}/impact`}
                className={({ isActive }) => `nav-link sub ${isActive ? 'active' : ''}`}
              >
                <Icon name="impact" size={17} />
                <span>Impact analysis</span>
              </NavLink>
            </nav>

            <div className="side-index">
              <button
                type="button"
                className="btn btn-side"
                onClick={handleReindex}
                disabled={busy || jobActive || repoIndexing}
              >
                <Icon name="refresh" size={15} className={jobActive || repoIndexing ? 'spin' : ''} />
                {jobActive || repoIndexing ? 'Indexing…' : 'Re-index'}
              </button>
              {(jobActive || repoIndexing) && (
                <div className="side-job" aria-live="polite">
                  <div className="side-job-row">
                    <span>{phaseLabel(selectedJob?.phase ?? 'scanning')}</span>
                    <span>
                      {selectedJob && selectedJob.files_total > 0
                        ? `${selectedJob.files_done}/${selectedJob.files_total}`
                        : '…'}
                    </span>
                  </div>
                  <ProgressBar
                    done={selectedJob?.files_done ?? 0}
                    total={selectedJob?.files_total ?? 0}
                  />
                </div>
              )}
              {selectedJob?.status === 'failed' && !jobActive && (
                <p className="side-job-error" title={selectedJob.error}>
                  Last index failed: {selectedJob.error || 'unknown error'}
                </p>
              )}
              {actionError && <p className="side-job-error">{actionError}</p>}
            </div>
          </div>
        )}

        <div className="sidebar-footer">
          <span className="pulse-dot" aria-hidden="true" />
          <span>Read-only · runs on this machine</span>
        </div>
      </aside>

      <main className="main-area" id="main-content" tabIndex={-1}>
        {reposError && (
          <div className="global-error-wrap">
            <ErrorNotice message={reposError} onRetry={() => void refreshRepos().catch(() => undefined)} />
          </div>
        )}
        <Outlet />
      </main>
    </div>
  );
}
