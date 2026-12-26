import { useQuery } from '@tanstack/react-query';
import { ArrowLeft } from 'lucide-react';
import { useCallback, useMemo, useState } from 'react';
import { Link, useParams, useSearchParams } from 'react-router-dom';
import { api, type FileSymbol, type Repo } from '@/api/client';
import { useApp } from '@/AppContext';
import { CityView, plural } from '@/city/CityView';
import { buildModel, folderName, folderNames } from '@/city/model';
import { foldersQuery } from '@/city/Skyline';
import { EmptyState, ErrorNotice, Spinner } from '@/components/legacy';
import { Button } from '@/components/ui/button';

const title = 'text-[32px] leading-[1.05] font-extrabold tracking-[-0.03em] break-words';

/** The first sentence of a comment. */
const firstSentence = (doc: string) => doc.replace(/\s+/g, ' ').trim().match(/^.*?[.!?](?=\s|$)/)?.[0] ?? doc;

function Declaration({ repoId, item }: { repoId: number; item: FileSymbol }) {
  const { symbol, confirmed_calls: calls, probable_calls: guesses } = item;
  return (
    <li>
      <Link className="block rounded-xl px-3 py-2 hover:bg-muted" to={`/repo/${repoId}/symbols?symbol=${symbol.id}`}>
        <span className="flex items-baseline gap-2">
          <span className="min-w-0 truncate font-medium" title={symbol.qualified_name}>{symbol.name}</span>
          <span className="shrink-0 text-[13px] text-muted-foreground">{symbol.kind}</span>
          <span className="ml-auto shrink-0 text-[13px] text-muted-foreground" title={guesses ? `and ${plural(guesses, 'guessed call')}` : undefined}>
            {calls ? plural(calls, 'call') : guesses ? plural(guesses, 'guess', 'guesses') : ''}
          </span>
        </span>
        {symbol.doc && <span className="mt-0.5 line-clamp-2 text-[13px] text-muted-foreground">{firstSentence(symbol.doc)}</span>}
      </Link>
    </li>
  );
}

function FileContents({ repo, path }: { repo: Repo; path: string }) {
  const [all, setAll] = useState(false);
  const { data, error } = useQuery({ queryKey: ['file-symbols', repo.id, repo.revision!.id, path], queryFn: () => api.getFileSymbols(repo.id, path), staleTime: Infinity });
  const few = 12;
  return (
    <section className="mt-6">
      <h3 className="text-[15px] font-semibold">Inside this file</h3>
      {error && <p className="mt-1 text-sm text-destructive">{error.message}</p>}
      {!data && !error && <p className="mt-1 text-sm text-muted-foreground">Loading…</p>}
      {data?.total === 0 && <p className="mt-1 text-sm text-muted-foreground">No functions or types found.</p>}
      <ul className="-mx-3 mt-1">
        {data?.symbols.slice(0, all ? undefined : few).map((item) => <Declaration key={item.symbol.id} repoId={repo.id} item={item} />)}
      </ul>
      {data && !all && data.symbols.length > few && (
        <Button variant="secondary" size="sm" className="mt-1" onClick={() => setAll(true)}>Show all {data.symbols.length}</Button>
      )}
      {data && all && data.total > data.symbols.length && <p className="mt-1 text-sm text-muted-foreground">Showing the first {data.symbols.length} of {data.total}.</p>}
    </section>
  );
}

function Inside({ repo, folder }: { repo: Repo; folder: string }) {
  const [params, setParams] = useSearchParams();
  const { data, error, refetch } = useQuery({
    queryKey: ['files', repo.id, repo.revision!.id, folder],
    queryFn: () => api.getFiles(repo.id, folder),
    staleTime: Infinity,
  });
  const model = useMemo(() => data && buildModel(data.files, data.links), [data]);
  const files = useMemo(() => new Map(data?.files.map((file) => [file.path, file])), [data]);
  const requested = params.get('file');
  const select = useCallback(
    (path?: string) => setParams(path === undefined ? { inside: folder } : { inside: folder, file: path }, { replace: true }),
    [setParams, folder],
  );
  const leave = useCallback(() => setParams({ folder }), [setParams, folder]);
  const back = (
    <button type="button" className="-ml-1 flex min-h-8 items-center gap-1.5 rounded-lg px-1 text-sm font-medium text-muted-foreground hover:text-foreground" onClick={leave}>
      <ArrowLeft className="size-4" /> Back to the city
    </button>
  );

  if (error) return <div className="space-y-3 p-10">{back}<ErrorNotice message={error.message} onRetry={() => void refetch()} /></div>;
  if (!data || !model) return <div className="p-10"><Spinner label="Opening the building…" /></div>;
  const name = folder.split('/').slice(-2).join('/') || repo.name;
  const go = data.files.some((file) => file.language === 'go');
  const unread = data.files.filter((file) => !file.parsed).length;
  return (
    <CityView
      repo={repo}
      model={model}
      places={data.files}
      unit="file"
      selected={requested !== null && files.has(requested) ? requested : undefined}
      onSelect={select}
      onLeave={leave}
      name={(path) => folderName(path, path)}
      facts={(path) => {
        const file = files.get(path)!;
        return file.parsed ? `${plural(file.lines, 'line')}, ${plural(file.functions, 'function')}, ${plural(file.types, 'type')}` : `${plural(file.lines, 'line')}. This file could not be analysed, so its links are missing.`;
      }}
      intro={
        <>
          {back}
          <h1 className={`mt-1 ${title}`}>Inside {name}</h1>
          <p className="mt-3 text-muted-foreground">Now each building is a file. Click one to see its functions and which files it works with.</p>
          {go && <p className="mt-2 text-sm text-muted-foreground">For Go, links here come from calls only. Files that share just a type show no link.</p>}
          {unread > 0 && <p className="mt-2 text-sm text-warning">{plural(unread, 'file')} could not be analysed.</p>}
        </>
      }
      whole={`Inside ${name}`}
      emptyUsedBy="No link from a file in this folder found. That does not mean nothing uses it."
      emptyUses="No link to a file in this folder found."
      beyond={(path) => {
        const outside = files.get(path)!.outside_users;
        return outside > 0 && <p className="mt-4 rounded-xl bg-muted px-3 py-2.5 text-sm">Also used by <strong>{plural(outside, 'file')}</strong> in other folders, which are not drawn here.</p>;
      }}
      details={(path) => <FileContents key={path} repo={repo} path={path} />}
      loadEvidence={api.getFileEvidence}
    />
  );
}

function City({ repo }: { repo: Repo }) {
  const [params, setParams] = useSearchParams();
  const { data, error, refetch } = useQuery(foldersQuery(repo));
  const model = useMemo(() => data && buildModel(data.folders, data.links), [data]);
  const folders = useMemo(() => new Map(data?.folders.map((folder) => [folder.path, folder])), [data]);
  const names = useMemo(() => folderNames(data?.folders.map((folder) => folder.path) ?? [], repo.name), [data, repo.name]);
  const requested = params.get('folder');
  const select = useCallback((path?: string) => setParams(path === undefined ? {} : { folder: path }, { replace: true }), [setParams]);

  if (error) return <div className="p-10"><ErrorNotice message={error.message} onRetry={() => void refetch()} /></div>;
  if (!data || !model) return <div className="p-10"><Spinner label="Building the city…" /></div>;
  if (data.folders.length === 0) {
    return <div className="p-10"><EmptyState title="No source files found" icon="info"><p>This repository has no files in a language that RepoMind reads.</p></EmptyState></div>;
  }
  return (
    <CityView
      repo={repo}
      model={model}
      places={data.folders}
      unit="folder"
      selected={requested !== null && folders.has(requested) ? requested : undefined}
      onSelect={select}
      onEnter={(path) => setParams({ inside: path })}
      name={(path) => names.get(path) ?? path}
      facts={(path) => {
        const folder = folders.get(path)!;
        return `${plural(folder.files, 'file')}, ${plural(folder.lines, 'line')}, ${plural(folder.functions, 'function')}, ${plural(folder.types, 'type')}`;
      }}
      intro={
        <>
          <h1 className={title}>{repo.name} as a city</h1>
          <p className="mt-3 text-muted-foreground">Each building is a folder. Taller means more code. Point at one to see its connections, click to look closer, or double-click to go inside.</p>
        </>
      }
      whole="Whole city"
      emptyUsedBy="No link found. That does not mean nothing uses it."
      emptyUses="No link to another folder found."
      loadEvidence={api.getFolderEvidence}
    />
  );
}

export function CityPage() {
  const repoId = Number(useParams().repoId);
  const { repos, reposLoaded } = useApp();
  const repo = repos.find((item) => item.id === repoId);
  const inside = useSearchParams()[0].get('inside');

  if (!reposLoaded) return <div className="p-10"><Spinner label="Loading…" /></div>;
  if (!repo) return <div className="p-10"><EmptyState title="Repository not found" icon="info"><Link to="/">See all repositories</Link></EmptyState></div>;
  if (!repo.revision) {
    return (
      <div className="p-10">
        <EmptyState title="Nothing is built here yet" icon="repos">
          <p>The city appears when {repo.name} has been indexed. Use the index button at the top.</p>
        </EmptyState>
      </div>
    );
  }
  const key = `${repo.id} ${repo.revision.id}`;
  return inside === null ? <City key={key} repo={repo} /> : <Inside key={`${key} ${inside}`} repo={repo} folder={inside} />;
}
