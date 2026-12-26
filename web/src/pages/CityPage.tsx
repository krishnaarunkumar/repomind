import { useQuery } from '@tanstack/react-query';
import { cn } from 'cn';
import { ArrowLeft, ChevronDown, Play, RotateCcw, Search } from 'lucide-react';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { Link, useParams, useSearchParams } from 'react-router-dom';
import { api, type FolderLink } from '@/api/client';
import { useApp } from '@/AppContext';
import { CityScene, linkKey, type Arc } from '@/city/CityScene';
import { buildModel, colours, folderName, isGuess, plan, ripple, demands, type CityModel } from '@/city/model';
import { foldersQuery } from '@/city/Skyline';
import { prefersStill } from '@/city/useSprings';
import { EmptyState, ErrorNotice, Spinner } from '@/components/legacy';
import { Button } from '@/components/ui/button';

/** More than this is slow to draw and impossible to read. */
const MAX_BUILDINGS = 49;

const plural = (n: number, one: string, many = `${one}s`) => `${n.toLocaleString('en-US')} ${n === 1 ? one : many}`;

function Dot({ colour }: { colour: string }) {
  return <span className="inline-block size-3 shrink-0 rounded-full" style={{ backgroundColor: colour }} aria-hidden />;
}

function Evidence({ repoId, revision, link }: { repoId: number; revision?: number; link: FolderLink }) {
  const { data, error } = useQuery({
    queryKey: ['folder-evidence', repoId, revision, linkKey(link)],
    queryFn: () => api.getFolderEvidence(repoId, link.source, link.target),
  });
  if (error) return <p className="px-3 pb-3 text-sm text-destructive">{error.message}</p>;
  if (!data) return <p className="px-3 pb-3 text-sm text-muted-foreground">Loading…</p>;
  return (
    <ul className="space-y-2.5 px-3 pb-3 text-[13px]">
      {data.uses.map((use, i) => (
        <li key={i} className="min-w-0">
          {use.kind === 'imports' ? (
            <span className="font-medium">Import</span>
          ) : (
            <span className="block break-words">
              <span className="font-medium">{use.caller.split(/[./]/).pop() || 'File'}</span> calls{' '}
              <Link className="font-medium text-info underline-offset-2 hover:underline" to={`/repo/${repoId}/symbols?symbol=${use.callee_id}`}>
                {use.callee.split(/[./]/).pop()}
              </Link>
              {use.confidence === 'probable' && <span className="text-warning"> (a guess)</span>}
            </span>
          )}
          <span className="block break-all font-mono text-[12px] text-muted-foreground">
            {use.file}:{use.line}
          </span>
        </li>
      ))}
      {data.total > data.uses.length && <li className="text-muted-foreground">Showing the first {data.uses.length} of {data.total}.</li>}
    </ul>
  );
}

function Links(props: {
  title: string;
  empty: string;
  colour: string;
  links: FolderLink[];
  other: (link: FolderLink) => string;
  name: (path: string) => string;
  open?: string;
  onOpen: (link?: FolderLink) => void;
  onVisit: (path: string) => void;
  repoId: number;
  revision?: number;
}) {
  return (
    <section className="mt-5">
      <h3 className="flex items-center gap-2 text-[15px] font-semibold">
        <Dot colour={props.colour} /> {props.title}
      </h3>
      {props.links.length === 0 && <p className="mt-1 text-sm text-muted-foreground">{props.empty}</p>}
      <ul className="mt-2 space-y-1">
        {props.links.map((link) => {
          const other = props.other(link);
          const open = linkKey(link) === props.open;
          const calls = link.confirmed_calls + link.probable_calls;
          return (
            <li key={other} className={cn('rounded-xl transition-colors', open && 'bg-muted')}>
              <div className="flex items-center">
                <button
                  type="button"
                  className="flex min-h-10 min-w-0 flex-1 items-center gap-2 rounded-xl px-3 text-left hover:bg-muted"
                  aria-expanded={open}
                  title={other || 'repository root'}
                  onClick={() => props.onOpen(open ? undefined : link)}
                >
                  <ChevronDown className={cn('size-4 shrink-0 text-muted-foreground transition-transform', !open && '-rotate-90')} />
                  <span className="truncate font-medium">{props.name(other)}</span>
                  <span className="ml-auto shrink-0 text-[13px] text-muted-foreground">
                    {isGuess(link) ? 'guess' : calls ? plural(calls, 'call') : 'import'}
                  </span>
                </button>
                <Button variant="ghost" size="sm" onClick={() => props.onVisit(other)} aria-label={`Go to ${props.name(other)}`}>
                  Go
                </Button>
              </div>
              {open && <Evidence repoId={props.repoId} revision={props.revision} link={link} />}
            </li>
          );
        })}
      </ul>
    </section>
  );
}

function FolderList({ model, name, onSelect }: { model: CityModel; name: (path: string) => string; onSelect: (path: string) => void }) {
  const [text, setText] = useState('');
  const users = (path: string) => model.usedBy.get(path)!.filter((link) => !isGuess(link)).length;
  const query = text.trim().toLowerCase();
  const matches = [...model.folders.keys()]
    .filter((path) => (path || name(path)).toLowerCase().includes(query))
    .sort((a, b) => users(b) - users(a) || a.localeCompare(b));
  return (
    <>
      <label className="mt-4 flex h-11 items-center gap-2 rounded-xl bg-muted px-3 focus-within:ring-2 focus-within:ring-ring">
        <Search className="size-4 text-muted-foreground" aria-hidden />
        <span className="sr-only">Find a folder</span>
        <input
          id="folder-filter"
          className="w-full bg-transparent text-base outline-none placeholder:text-muted-foreground"
          placeholder="Find a folder"
          value={text}
          onChange={(event) => setText(event.target.value)}
        />
      </label>
      <h3 className="mt-5 text-[15px] font-semibold">{query ? 'Matches' : 'Most depended on'}</h3>
      <ul className="mt-1">
        {matches.slice(0, query ? 30 : 6).map((path) => (
          <li key={path}>
            <button type="button" className="flex min-h-10 w-full items-center gap-2.5 rounded-xl px-2 text-left hover:bg-muted" title={path || 'repository root'} onClick={() => onSelect(path)}>
              <Dot colour={demands[model.demand.get(path)!].colour} />
              <span className="truncate font-medium">{name(path)}</span>
              <span className="ml-auto shrink-0 text-[13px] text-muted-foreground">used by {users(path)}</span>
            </button>
          </li>
        ))}
        {matches.length === 0 && <li className="px-2 py-2 text-sm text-muted-foreground">No folder matches.</li>}
      </ul>
    </>
  );
}

export function CityPage() {
  const repoId = Number(useParams().repoId);
  const { repos, reposLoaded } = useApp();
  const repo = repos.find((item) => item.id === repoId);
  const [params, setParams] = useSearchParams();
  const { data, error, refetch } = useQuery(foldersQuery(repo));
  const model = useMemo(() => data && buildModel(data), [data]);
  const requested = params.get('folder');
  const selected = requested !== null && model?.folders.has(requested) ? requested : undefined;

  const [hovered, setHovered] = useState<string>();
  const [openLink, setOpenLink] = useState<FolderLink>();
  const [guesses, setGuesses] = useState(false);
  const [step, setStep] = useState<number>();
  const jump = useRef<((paths: Iterable<string>) => void) | null>(null);

  const name = useCallback((path: string) => folderName(path, repo?.name ?? 'root'), [repo?.name]);
  const select = useCallback(
    (path?: string) => {
      setOpenLink(undefined);
      setStep(undefined);
      setHovered(undefined);
      setParams(path === undefined ? {} : { folder: path }, { replace: true });
      if (path !== undefined) jump.current?.([path]);
    },
    [setParams],
  );

  useEffect(() => {
    const onKey = (event: KeyboardEvent) => {
      if (event.key === 'Escape' && !event.defaultPrevented) select(undefined);
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [select]);

  const shown = useMemo(() => {
    if (!data) return [];
    if (data.folders.length <= MAX_BUILDINGS) return data.folders;
    const largest = [...data.folders].sort((a, b) => b.lines - a.lines).slice(0, MAX_BUILDINGS);
    const wanted = data.folders.find((folder) => folder.path === selected);
    return wanted && !largest.includes(wanted) ? [...largest.slice(0, -1), wanted] : largest;
  }, [data, selected]);
  const city = useMemo(() => model && plan(model, shown), [model, shown]);

  const hops = useMemo(
    () => (model && selected !== undefined ? ripple(model, selected, guesses) : new Map<string, number>()),
    [model, selected, guesses],
  );
  const lastHop = Math.max(0, ...hops.values());
  const rippling = step !== undefined;

  useEffect(() => {
    if (step === undefined) return;
    jump.current?.([...hops].filter(([, hop]) => hop === step).map(([path]) => path));
    if (step >= lastHop) return;
    const timer = setTimeout(() => setStep(step + 1), 850);
    return () => clearTimeout(timer);
  }, [step, hops, lastHop]);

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
  if (error) return <div className="p-10"><ErrorNotice message={error.message} onRetry={() => void refetch()} /></div>;
  if (!model || !city) return <div className="p-10"><Spinner label="Building the city…" /></div>;
  if (model.folders.size === 0) {
    return <div className="p-10"><EmptyState title="No Go or Python files found" icon="info"><p>RepoMind reads Go and Python today.</p></EmptyState></div>;
  }

  const visible = (links: FolderLink[]) => links.filter((link) => guesses || !isGuess(link));
  const focus = selected ?? hovered;
  const usedBy = focus === undefined ? [] : visible(model.usedBy.get(focus) ?? []);
  const uses = focus === undefined ? [] : visible(model.uses.get(focus) ?? []);
  const userSet = new Set(usedBy.map((link) => link.source));
  const useSet = new Set(uses.map((link) => link.target));

  const paint = (path: string) => {
    const usual = demands[model.demand.get(path)!].colour;
    if (rippling) {
      const hop = hops.get(path);
      if (hop === undefined || hop > step) return { roof: colours.quiet, sunk: true };
      return { roof: colours.hops[Math.min(hop, colours.hops.length - 1)], sunk: false };
    }
    if (selected === undefined) return { roof: usual, sunk: false };
    if (path === selected) return { roof: colours.selected, sunk: false };
    const [user, used] = [userSet.has(path), useSet.has(path)];
    if (user) return { roof: colours.usedBy, walls: used ? colours.uses : undefined, sunk: false };
    return used ? { roof: colours.uses, sunk: false } : { roof: colours.quiet, sunk: true };
  };

  let arcs: Arc[];
  if (rippling) {
    arcs = [...hops].flatMap(([path, hop]) =>
      hop === 0 || hop > step
        ? []
        : visible(model.uses.get(path)!)
            .filter((link) => hops.get(link.target) === hop - 1)
            .map((link) => ({ link, from: link.target, to: path, colour: hop === 1 ? colours.usedBy : '#e5952a', guess: isGuess(link) })),
    );
  } else {
    // A change travels from the folder that is used to the one that uses it.
    arcs = [
      ...usedBy.map((link) => ({ link, from: link.target, to: link.source, colour: colours.usedBy, guess: isGuess(link) })),
      ...uses.map((link) => ({ link, from: link.target, to: link.source, colour: colours.uses, guess: isGuess(link) })),
    ];
  }

  const folder = selected === undefined ? undefined : model.folders.get(selected);
  const hidden = selected === undefined ? 0 : [...model.usedBy.get(selected)!, ...model.uses.get(selected)!].filter(isGuess).length;
  const unresolved = repo.revision.counts.unresolved_calls;
  const describe = (path: string) =>
    `${name(path)}: ${plural(model.folders.get(path)!.lines, 'line')}, used by ${plural(visible(model.usedBy.get(path)!).length, 'folder')}, uses ${visible(model.uses.get(path)!).length}`;
  const reach = hops.size - 1;

  return (
    <div className="city-sky relative flex min-h-full flex-col lg:block lg:h-[calc(100dvh-4.5rem)] lg:min-h-[560px]">
      <div className="city-clouds" aria-hidden><i /><i /><i /></div>
      <div className="relative h-[62vw] min-h-72 lg:absolute lg:inset-y-0 lg:right-0 lg:left-[392px] lg:h-auto">
        <CityScene
          key={repo.revision.id}
          plots={city.plots}
          size={city.size}
          name={name}
          describe={describe}
          paint={paint}
          arcs={arcs}
          selected={selected}
          openLink={openLink && linkKey(openLink)}
          onSelect={select}
          onHover={selected === undefined ? setHovered : () => undefined}
          onOpenLink={setOpenLink}
          jumpRef={jump}
        />
      </div>
      <aside className="relative m-4 flex flex-col overflow-hidden rounded-3xl bg-card shadow-float lg:absolute lg:top-0 lg:left-0 lg:max-h-[calc(100%-2rem)] lg:w-[360px]" aria-label="Folder details">
        <div className="overflow-y-auto p-6" aria-live="polite">
          {folder === undefined ? (
            <>
              <h1 className="text-[32px] leading-[1.05] font-extrabold tracking-[-0.03em] break-words">{repo.name} as a city</h1>
              <p className="mt-3 text-muted-foreground">Each building is a folder. Taller means more code. Point at one to see its connections, or click to look closer.</p>
              <FolderList model={model} name={name} onSelect={select} />
              <h3 className="mt-5 text-[15px] font-semibold">Colour shows how many folders use it</h3>
              <ul className="mt-2 space-y-1.5 text-sm">
                {Object.values(demands).map((demand) => (
                  <li key={demand.label} className="flex items-center gap-2.5">
                    <Dot colour={demand.colour} /> {demand.label}
                  </li>
                ))}
              </ul>
              {data!.folders.length > shown.length && (
                <p className="mt-5 text-sm text-muted-foreground">Showing the {shown.length} largest of {data!.folders.length} folders. Search finds the rest.</p>
              )}
            </>
          ) : (
            <>
              <button type="button" className="-ml-1 flex min-h-8 items-center gap-1.5 rounded-lg px-1 text-sm font-medium text-muted-foreground hover:text-foreground" onClick={() => select(undefined)}>
                <ArrowLeft className="size-4" /> Whole city
              </button>
              <h1 className="mt-1 text-[32px] leading-[1.05] font-extrabold tracking-[-0.03em] break-words">{name(folder.path)}</h1>
              <p className="mt-2 text-sm text-muted-foreground">
                <span className="break-all">{folder.path || 'Repository root'}</span>
                <br />
                {plural(folder.files, 'file')}, {plural(folder.lines, 'line')}, {plural(folder.functions, 'function')}, {plural(folder.types, 'type')}
              </p>
              {rippling ? (
                <>
                  <h2 className="mt-5 text-xl leading-snug font-bold">
                    {reach ? `A change here can reach ${plural(reach, 'folder')}` : 'No folder was found that uses this one'}
                  </h2>
                  <ol className="mt-3 space-y-3">
                    {Array.from({ length: Math.min(step, lastHop) }, (_, i) => i + 1).map((hop) => (
                      <li key={hop} className="city-late flex gap-2.5">
                        <span className="mt-1.5"><Dot colour={colours.hops[Math.min(hop, colours.hops.length - 1)]} /></span>
                        <span className="min-w-0 break-words">
                          <span className="font-semibold">{hop === 1 ? 'First' : hop === 2 ? 'Then' : `Step ${hop}`}</span>{' '}
                          {[...hops].filter(([, h]) => h === hop).map(([path]) => name(path)).join(', ')}
                        </span>
                      </li>
                    ))}
                  </ol>
                  <p className="mt-4 text-sm text-muted-foreground">
                    {reach ? 'This shows where to look, not what will break.' : 'That does not mean a change is safe.'} {plural(unresolved, 'call')} in this repository could not be traced
                    {!guesses && hidden > 0 && `, and ${plural(hidden, 'guessed link')} here ${hidden === 1 ? 'is' : 'are'} hidden`}. For exact functions, use{' '}
                    <Link className="font-medium text-info underline" to={`/repo/${repo.id}/impact`}>impact analysis</Link>.
                  </p>
                  <div className="mt-5 flex flex-wrap gap-2">
                    <Button onClick={() => setStep(0)}><RotateCcw /> Play again</Button>
                    <Button variant="secondary" onClick={() => setStep(undefined)}>Show connections</Button>
                  </div>
                </>
              ) : (
                <>
                  <Button className="mt-5 w-full" size="lg" onClick={() => { setOpenLink(undefined); setStep(prefersStill() ? lastHop : 0); }}>
                    <Play /> Show the ripple of a change
                  </Button>
                  <Links title="Used by" empty="No link found. That does not mean nothing uses it." colour={colours.usedBy} links={usedBy} other={(link) => link.source}
                    name={name} open={openLink && linkKey(openLink)} onOpen={setOpenLink} onVisit={select} repoId={repo.id} revision={repo.revision.id} />
                  <Links title="Uses" empty="No link to another folder found." colour={colours.uses} links={uses} other={(link) => link.target}
                    name={name} open={openLink && linkKey(openLink)} onOpen={setOpenLink} onVisit={select} repoId={repo.id} revision={repo.revision.id} />
                  <p className="mt-5 text-sm text-muted-foreground">Dots travel the way a change spreads.</p>
                </>
              )}
              {hidden > 0 && (
                <label className="mt-3 flex min-h-10 cursor-pointer items-center gap-2.5 text-sm">
                  <input id="show-guesses" type="checkbox" className="size-4 accent-primary" checked={guesses} onChange={(event) => { setGuesses(event.target.checked); if (rippling) setStep(0); }} />
                  Include {plural(hidden, 'guessed link')} (dotted, can be wrong)
                </label>
              )}
            </>
          )}
        </div>
      </aside>
    </div>
  );
}
