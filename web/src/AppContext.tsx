import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from 'react';
import { useLocation } from 'react-router-dom';
import { api, ApiError, type IndexJob, type Repo } from './api/client';

interface AppContextValue {
  repos: Repo[];
  reposLoaded: boolean;
  reposError: string;
  refreshRepos: () => Promise<Repo[]>;
  refreshTick: number;
  selectedRepoId: number | null;
  selectedRepo: Repo | null;
  jobs: Record<number, IndexJob>;
  startIndex: (repoId: number, mode?: 'incremental' | 'full') => Promise<void>;
  registerRepo: (path: string) => Promise<Repo>;
  removeRepo: (repoId: number) => Promise<void>;
}

const AppContext = createContext<AppContextValue | null>(null);

export function useApp(): AppContextValue {
  const value = useContext(AppContext);
  if (!value) {
    throw new Error('useApp must be used inside AppProvider');
  }
  return value;
}

const STORAGE_KEY = 'repomind.selectedRepo';

function readStoredRepo(): number | null {
  try {
    const raw = window.localStorage.getItem(STORAGE_KEY);
    const parsed = raw ? Number(raw) : NaN;
    return Number.isFinite(parsed) && parsed > 0 ? parsed : null;
  } catch {
    return null;
  }
}

export function AppProvider({ children }: { children: ReactNode }) {
  const location = useLocation();
  const [repos, setRepos] = useState<Repo[]>([]);
  const [reposLoaded, setReposLoaded] = useState(false);
  const [reposError, setReposError] = useState('');
  const [selectedRepoId, setSelectedRepoId] = useState<number | null>(() => readStoredRepo());
  const [jobs, setJobs] = useState<Record<number, IndexJob>>({});
  const [refreshTick, setRefreshTick] = useState(0);

  const aliveRef = useRef(true);
  const timersRef = useRef<Record<number, number>>({});
  const jobsRef = useRef(jobs);
  jobsRef.current = jobs;

  useEffect(() => {
    const match = location.pathname.match(/^\/repo\/(\d+)/);
    if (match) {
      const id = Number(match[1]);
      setSelectedRepoId(id);
      try {
        window.localStorage.setItem(STORAGE_KEY, String(id));
      } catch {
        // Local storage is optional; ignore private-mode failures.
      }
    }
  }, [location.pathname]);

  const refreshRepos = useCallback(async (): Promise<Repo[]> => {
    try {
      const payload = await api.listRepos();
      setRepos(payload.repos);
      setReposError('');
      return payload.repos;
    } catch (err) {
      setReposError(err instanceof Error ? err.message : 'Could not load repositories.');
      throw err;
    } finally {
      setReposLoaded(true);
    }
  }, []);

  const pollJob = useCallback(
    (repoId: number, jobId: number) => {
      const existing = timersRef.current[repoId];
      if (existing) {
        window.clearTimeout(existing);
      }
      const tick = async () => {
        if (!aliveRef.current) return;
        try {
          const job = await api.getJob(jobId);
          if (!aliveRef.current) return;
          setJobs((prev) => ({ ...prev, [repoId]: job }));
          if (job.status === 'queued' || job.status === 'running') {
            timersRef.current[repoId] = window.setTimeout(tick, 550);
          } else {
            delete timersRef.current[repoId];
            try {
              await refreshRepos();
            } catch {
              // The page-level error banner reports connectivity failures.
            }
            setRefreshTick((v) => v + 1);
          }
        } catch {
          if (!aliveRef.current) return;
          timersRef.current[repoId] = window.setTimeout(tick, 1500);
        }
      };
      void tick();
    },
    [refreshRepos],
  );

  useEffect(() => {
    aliveRef.current = true;
    const timers = timersRef.current;
    (async () => {
      try {
        const list = await refreshRepos();
        if (!aliveRef.current) return;
        for (const repo of list) {
          if (repo.status === 'indexing' && !jobsRef.current[repo.id]) {
            try {
              const job = await api.getLatestJob(repo.id);
              if (!aliveRef.current) return;
              setJobs((prev) => ({ ...prev, [repo.id]: job }));
              if (job.status === 'queued' || job.status === 'running') {
                pollJob(repo.id, job.id);
              }
            } catch {
              // No prior job metadata (for example after a server restart).
            }
          }
        }
      } catch {
        // reposError is set by refreshRepos.
      }
    })();
    return () => {
      aliveRef.current = false;
      Object.values(timers).forEach((timer) => window.clearTimeout(timer));
    };
  }, [refreshRepos, pollJob]);

  const startIndex = useCallback(
    async (repoId: number, mode: 'incremental' | 'full' = 'incremental') => {
      try {
        const { job_id } = await api.startIndex(repoId, mode);
        setJobs((prev) => ({
          ...prev,
          [repoId]: {
            id: job_id,
            repo_id: repoId,
            mode,
            status: 'queued',
            phase: 'queued',
            files_total: 0,
            files_done: 0,
            changed_files: 0,
            created_at: new Date().toISOString(),
          },
        }));
        pollJob(repoId, job_id);
      } catch (err) {
        if (err instanceof ApiError && err.code === 'repo_busy') {
          try {
            const job = await api.getLatestJob(repoId);
            setJobs((prev) => ({ ...prev, [repoId]: job }));
            pollJob(repoId, job.id);
            return;
          } catch {
            // Fall through and surface the original busy error.
          }
        }
        throw err;
      }
    },
    [pollJob],
  );

  const registerRepo = useCallback(
    async (path: string) => {
      const repo = await api.createRepo(path);
      try {
        await refreshRepos();
      } catch {
        // Repository was created; the next refresh will pick it up.
      }
      return repo;
    },
    [refreshRepos],
  );

  const removeRepo = useCallback(
    async (repoId: number) => {
      await api.deleteRepo(repoId);
      const timer = timersRef.current[repoId];
      if (timer) {
        window.clearTimeout(timer);
        delete timersRef.current[repoId];
      }
      setJobs((prev) => {
        const next = { ...prev };
        delete next[repoId];
        return next;
      });
      await refreshRepos();
    },
    [refreshRepos],
  );

  const selectedRepo = useMemo(
    () => repos.find((repo) => repo.id === selectedRepoId) ?? null,
    [repos, selectedRepoId],
  );

  const value = useMemo<AppContextValue>(
    () => ({
      repos,
      reposLoaded,
      reposError,
      refreshRepos,
      refreshTick,
      selectedRepoId,
      selectedRepo,
      jobs,
      startIndex,
      registerRepo,
      removeRepo,
    }),
    [
      repos,
      reposLoaded,
      reposError,
      refreshRepos,
      refreshTick,
      selectedRepoId,
      selectedRepo,
      jobs,
      startIndex,
      registerRepo,
      removeRepo,
    ],
  );

  return <AppContext.Provider value={value}>{children}</AppContext.Provider>;
}
