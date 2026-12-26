import { useQueries, useQuery, useQueryClient } from '@tanstack/react-query';
import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { useLocation } from 'react-router-dom';
import { api, ApiError, type IndexJob, type IndexMode, type NewRepository, type Repo } from './api/client';

interface AppContextValue {
  repos: Repo[];
  reposLoaded: boolean;
  reposError: string;
  refreshRepos: () => Promise<void>;
  selectedRepo: Repo | null;
  /** The latest index job of each repository that has one. */
  jobs: Record<number, IndexJob>;
  startIndex: (repoId: number, mode?: IndexMode, ref?: string) => Promise<void>;
  /** Adds a repository and starts its first index run. */
  addRepo: (repo: NewRepository) => Promise<void>;
  removeRepo: (repoId: number) => Promise<void>;
}

const AppContext = createContext<AppContextValue | null>(null);

export function useApp(): AppContextValue {
  const value = useContext(AppContext);
  if (!value) throw new Error('useApp must be used inside AppProvider');
  return value;
}

export const isActive = (job?: IndexJob | null) => job?.status === 'queued' || job?.status === 'running';

const STORAGE_KEY = 'repomind.selectedRepo';
const reposKey = ['repositories'];
const jobKey = (id: number) => ['index-status', id];

function readStoredRepo(): number | null {
  try {
    return Number(window.localStorage.getItem(STORAGE_KEY)) || null;
  } catch {
    return null; // Storage can be blocked; it is only a convenience.
  }
}

export function AppProvider({ children }: { children: ReactNode }) {
  const { pathname } = useLocation();
  const queries = useQueryClient();
  const [selectedId, setSelectedId] = useState<number | null>(readStoredRepo);

  useEffect(() => {
    const id = Number(pathname.match(/^\/repo\/(\d+)/)?.[1]);
    if (!id) return;
    setSelectedId(id);
    try {
      window.localStorage.setItem(STORAGE_KEY, String(id));
    } catch {
      // See readStoredRepo.
    }
  }, [pathname]);

  const repositories = useQuery({
    queryKey: reposKey,
    queryFn: async () => (await api.listRepositories()).repositories,
    // Another session or the command line can add and index repositories.
    refetchInterval: 15_000,
  });
  const repos = useMemo(() => repositories.data ?? [], [repositories.data]);

  const statuses = useQueries({
    queries: repos.map((repo) => ({
      queryKey: jobKey(repo.id),
      queryFn: async () => (await api.indexStatus(repo.id)).job,
      enabled: repo.access === 'ok',
      refetchInterval: (query: { state: { data?: IndexJob | null } }) => (isActive(query.state.data) ? 600 : 15_000),
    })),
  });
  const jobs: Record<number, IndexJob> = {};
  repos.forEach((repo, i) => {
    const job = statuses[i]?.data;
    if (job) jobs[repo.id] = job;
  });

  // A finished job means a new revision, so everything shown may be outdated.
  const wasActive = useRef(new Set<number>());
  const activity = repos.map((repo) => `${repo.id}:${isActive(jobs[repo.id])}`).join();
  useEffect(() => {
    const now = new Set(repos.filter((repo) => isActive(jobs[repo.id])).map((repo) => repo.id));
    const finished = [...wasActive.current].some((id) => !now.has(id));
    wasActive.current = now;
    if (finished) void queries.invalidateQueries({ queryKey: reposKey });
    // eslint-disable-next-line react-hooks/exhaustive-deps -- activity summarises repos and jobs.
  }, [activity, queries]);

  const startIndex = useCallback(
    async (repoId: number, mode: IndexMode = 'incremental', ref?: string) => {
      try {
        queries.setQueryData(jobKey(repoId), await api.startIndex(repoId, mode, ref));
        if (ref) await queries.invalidateQueries({ queryKey: reposKey });
      } catch (err) {
        if (ref || !(err instanceof ApiError && err.code === 'repo_busy')) throw err;
        // Someone else started it; show that job instead of an error.
        await queries.invalidateQueries({ queryKey: jobKey(repoId) });
      }
    },
    [queries],
  );

  const addRepo = useCallback(
    async (wanted: NewRepository) => {
      const repo = await api.addRepository(wanted);
      await queries.invalidateQueries({ queryKey: reposKey });
      await startIndex(repo.id);
    },
    [queries, startIndex],
  );

  const removeRepo = useCallback(
    async (repoId: number) => {
      await api.deleteRepository(repoId);
      queries.removeQueries({ queryKey: jobKey(repoId) });
      await queries.invalidateQueries({ queryKey: reposKey });
    },
    [queries],
  );

  const value: AppContextValue = {
    repos,
    reposLoaded: !repositories.isPending,
    reposError: repositories.error?.message ?? '',
    refreshRepos: async () => void (await repositories.refetch()),
    selectedRepo: repos.find((repo) => repo.id === selectedId) ?? null,
    jobs,
    startIndex,
    addRepo,
    removeRepo,
  };
  return <AppContext.Provider value={value}>{children}</AppContext.Provider>;
}
