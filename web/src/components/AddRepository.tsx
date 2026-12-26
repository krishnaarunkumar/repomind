import { useQuery } from '@tanstack/react-query';
import { ArrowLeft, Check, ExternalLink, FolderGit2, Lock, Plus, Search } from 'lucide-react';
import { useState, type FormEvent } from 'react';
import { api, type NewRepository } from '@/api/client';
import { useApp } from '@/AppContext';
import { useSession } from '@/session';
import { BranchField } from './BranchField';
import { GitHubMark } from './GitHubMark';
import { ErrorNotice } from './legacy';
import { Button } from './ui/button';

/** Runs an action and keeps its error for display. */
function useAdd(onDone: () => void) {
  const { addRepo } = useApp();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const add = async (repo: NewRepository) => {
    setBusy(true);
    setError('');
    try {
      await addRepo(repo);
      onDone();
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Could not add the repository.');
    } finally {
      setBusy(false);
    }
  };
  return { add, busy, error, setError };
}

function LocalForm() {
  const [path, setPath] = useState('');
  const { add, busy, error, setError } = useAdd(() => setPath(''));
  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (path.trim()) void add({ provider: 'local', path: path.trim() });
    else setError('Enter the path of a Git repository.');
  };
  return (
    <>
      <form className="flex flex-col gap-2 rounded-3xl bg-card p-2 text-left shadow-float sm:flex-row sm:rounded-full" onSubmit={submit}>
        <label htmlFor="repo-path" className="sr-only">Path of a Git repository on this server</label>
        <input
          id="repo-path"
          autoComplete="off"
          spellCheck={false}
          placeholder="Path to a repository, such as /repos/my-project"
          className="h-12 w-full min-w-0 shrink-0 rounded-full bg-transparent px-5 text-base outline-none placeholder:text-muted-foreground focus-visible:ring-2 focus-visible:ring-ring sm:w-auto sm:flex-1 sm:shrink"
          value={path}
          onChange={(event) => setPath(event.target.value)}
          disabled={busy}
        />
        <Button type="submit" size="lg" disabled={busy}>{busy ? 'Adding…' : <><Plus /> Add repository</>}</Button>
      </form>
      <p className="mt-3 text-sm">It must be a Git repository in a folder this server allows.</p>
      {error && <div className="mt-3 text-left"><ErrorNotice message={error} /></div>}
    </>
  );
}

function GitHubPicker() {
  const [text, setText] = useState('');
  const [open, setOpen] = useState(false);
  const [chosen, setChosen] = useState<string>();
  const [ref, setRef] = useState('');
  const { data, error: listError, refetch } = useQuery({ queryKey: ['github-repositories'], queryFn: api.githubRepositories, staleTime: 30_000, refetchOnWindowFocus: 'always' });
  const reset = () => {
    setChosen(undefined);
    setText('');
    setRef('');
    setOpen(false);
  };
  const { add, busy, error, setError } = useAdd(() => {
    reset();
    void refetch();
  });
  const query = text.trim();
  const matches = (data?.repositories ?? []).filter((repo) => repo.full_name.toLowerCase().includes(query.toLowerCase()));
  // Any public repository can be added by name, shared with the app or not.
  const typed = /^(https:\/\/github\.com\/|github\.com\/)?[\w-]+\/[\w.-]+\/?$/.test(query) && !matches.some((repo) => repo.full_name.toLowerCase() === query.toLowerCase());
  const choose = (name: string) => {
    setError('');
    setRef('');
    setChosen(name);
  };

  if (chosen) {
    return (
      <form
        className="rounded-3xl bg-card p-6 text-left shadow-float"
        onSubmit={(event) => {
          event.preventDefault();
          void add({ provider: 'github', repository: chosen, ref: ref.trim() || undefined });
        }}
      >
        <button type="button" onClick={reset} className="-ml-1 flex min-h-8 items-center gap-1.5 rounded-lg px-1 text-sm font-medium text-muted-foreground hover:text-foreground">
          <ArrowLeft className="size-4" /> Choose another
        </button>
        <h2 className="mt-1 mb-4 text-2xl font-extrabold tracking-tight break-all">{chosen.replace(/^(https:\/\/)?github\.com\//, '')}</h2>
        <BranchField repository={chosen} value={ref} onChange={setRef} />
        {error && <div className="mt-3"><ErrorNotice message={error} /></div>}
        <Button type="submit" size="lg" className="mt-4 w-full" disabled={busy}>{busy ? 'Adding…' : 'Build its city'}</Button>
      </form>
    );
  }
  return (
    <div
      className="rounded-3xl bg-card p-2 text-left shadow-float"
      onFocus={() => setOpen(true)}
      onBlur={(event) => {
        if (!event.currentTarget.contains(event.relatedTarget)) setOpen(false);
      }}
      onKeyDown={(event) => {
        if (event.key === 'Escape') setOpen(false);
      }}
    >
      <label className="flex h-13 items-center gap-3 rounded-full px-4">
        <Search className="size-5 shrink-0 text-muted-foreground" aria-hidden />
        <span className="sr-only">Find a GitHub repository</span>
        <input
          id="github-repository"
          autoComplete="off"
          spellCheck={false}
          className="w-full min-w-0 bg-transparent text-base outline-none placeholder:text-muted-foreground"
          placeholder="Find your repository, or paste a GitHub link"
          value={text}
          onChange={(event) => {
            setText(event.target.value);
            setOpen(true);
          }}
        />
      </label>
      {open && (
        <div className="border-t px-1 pt-2">
          {listError && <div className="p-2"><ErrorNotice message={listError.message} onRetry={() => void refetch()} /></div>}
          <ul className="max-h-72 overflow-y-auto">
            {typed && (
              <li>
                <button type="button" className="flex min-h-11 w-full items-center gap-3 rounded-xl px-3 text-left hover:bg-muted" onClick={() => choose(query)}>
                  <Plus className="size-4 shrink-0" /> <span className="truncate font-medium">Use {query}</span>
                </button>
              </li>
            )}
            {matches.map((repo) => (
              <li key={repo.full_name}>
                <button type="button" disabled={repo.added} className="flex min-h-11 w-full items-center gap-3 rounded-xl px-3 text-left enabled:hover:bg-muted disabled:text-muted-foreground" onClick={() => choose(repo.full_name)}>
                  {repo.private ? <Lock className="size-4 shrink-0" aria-label="Private" /> : <FolderGit2 className="size-4 shrink-0" aria-hidden />}
                  <span className="truncate font-medium">{repo.full_name}</span>
                  {repo.added && <span className="ml-auto flex shrink-0 items-center gap-1 text-sm"><Check className="size-4" /> Added</span>}
                </button>
              </li>
            ))}
            {!data && !listError && <li className="px-3 py-3 text-sm text-muted-foreground">Asking GitHub…</li>}
            {data && matches.length === 0 && !typed && (
              <li className="px-3 py-3 text-sm text-muted-foreground">
                {data.repositories.length ? 'Nothing matches. Paste a link to use a public repository.' : 'You have not shared any repository with RepoMind yet.'}
              </li>
            )}
            {data?.truncated && <li className="px-3 py-2 text-sm text-muted-foreground">You have more repositories than fit here. Type owner/name to use another one.</li>}
          </ul>
          {data && (
            <a href={data.install_url} target="_blank" rel="noreferrer" className="mt-1 flex min-h-11 items-center gap-3 rounded-xl px-3 font-semibold text-primary hover:bg-muted">
              <ExternalLink className="size-4" /> {data.repositories.length ? 'Share more repositories on GitHub' : 'Choose repositories on GitHub'}
            </a>
          )}
        </div>
      )}
    </div>
  );
}

export function AddRepository() {
  const { sign_in_required: github, local_sources: local } = useSession();
  const [source, setSource] = useState<'github' | 'local'>(github ? 'github' : 'local');
  if (!github) return local ? <LocalForm /> : <p>This server has no source of repositories. Set up GitHub or allow a local directory.</p>;
  return (
    <>
      {local && (
        <div className="mb-3 inline-flex rounded-full bg-white/60 p-1" role="group" aria-label="Where the repository is">
          {([['github', 'GitHub'], ['local', 'This computer']] as const).map(([value, label]) => (
            <button key={value} type="button" aria-pressed={source === value} onClick={() => setSource(value)}
              className="flex h-10 items-center gap-2 rounded-full px-4 text-sm font-semibold aria-pressed:bg-foreground aria-pressed:text-white [&_svg]:size-4">
              {value === 'github' ? <GitHubMark /> : <FolderGit2 />} {label}
            </button>
          ))}
        </div>
      )}
      {source === 'github' ? <GitHubPicker /> : <LocalForm />}
    </>
  );
}
