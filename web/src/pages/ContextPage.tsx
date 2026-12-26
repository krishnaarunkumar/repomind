import { useMutation } from '@tanstack/react-query';
import { cn } from 'cn';
import { Check, ChevronDown, Copy, Download, FlaskConical, FolderTree, PackageOpen, Sparkles, TriangleAlert } from 'lucide-react';
import { useState, type FormEvent, type ReactNode } from 'react';
import { Link, useParams, useSearchParams } from 'react-router-dom';
import { api, type ContextItem, type ContextPack, type Repo, type Symbol } from '@/api/client';
import { useApp } from '@/AppContext';
import { ConfidenceBadge, EmptyState, ErrorNotice, Spinner, formatLocation, shortSha } from '@/components/legacy';
import { SymbolPicker } from '@/components/SymbolPicker';
import { Button } from '@/components/ui/button';
import { languageName } from '@/lib/languages';

type Section = keyof ContextPack['sections'];

const sections: { id: Section; label: string; colour: string }[] = [
  { id: 'source', label: 'Code', colour: '#ff9d80' },
  { id: 'relationships', label: 'Where it is used', colour: '#7cc4ff' },
  { id: 'tests', label: 'Tests', colour: '#6fd6ae' },
  { id: 'history', label: 'Commits', colour: '#ffd35c' },
  { id: 'notes', label: 'Title and limits', colour: '#c9b8e8' },
];

const budgets = [2000, 4000, 8000, 16000, 32000];
const examples = ['Add rate limiting to the login', 'Show a clear error when a file is too large', 'Make the search faster'];
const number = (value: number) => value.toLocaleString('en');
const plural = (count: number, word: string) => `${number(count)} ${word}${count === 1 ? '' : 's'}`;

function Panel({ children, className }: { children: ReactNode; className?: string }) {
  return <section className={cn('rounded-3xl bg-card p-5 shadow-float', className)}>{children}</section>;
}

function BudgetBar({ pack }: { pack: ContextPack }) {
  const width = (tokens: number) => `${(100 * tokens) / pack.token_budget}%`;
  return (
    <Panel>
      <div className="flex flex-wrap items-baseline justify-between gap-2">
        <h2 className="text-base font-bold">How the budget is used</h2>
        <p className="text-sm tabular-nums">
          <strong className="text-lg">{pack.tokens_exact ? '' : 'about '}{number(pack.tokens)}</strong>
          <span className="text-muted-foreground"> of {number(pack.token_budget)} tokens</span>
        </p>
      </div>
      <div className="mt-3 flex h-7 overflow-hidden rounded-full bg-muted" role="img" aria-label={`${number(pack.tokens)} of ${number(pack.token_budget)} tokens used`}>
        {sections.map(({ id, label, colour }) => (
          <span key={id} title={`${label}: ${number(pack.sections[id] ?? 0)}`} className="h-full origin-left motion-safe:animate-grow" style={{ width: width(pack.sections[id] ?? 0), background: colour }} />
        ))}
      </div>
      <ul className="mt-3 flex flex-wrap gap-x-4 gap-y-1.5 text-[13px]">
        {sections.filter(({ id }) => pack.sections[id]).map(({ id, label, colour }) => (
          <li key={id} className="flex items-center gap-1.5">
            <span className="size-3 rounded-full" style={{ background: colour }} /> {label} <span className="text-muted-foreground tabular-nums">{number(pack.sections[id]!)}</span>
          </li>
        ))}
      </ul>
      {!pack.tokens_exact && <p className="mt-2.5 text-xs text-muted-foreground">Estimated as one token for three characters. Your agent may count a little less.</p>}
    </Panel>
  );
}

/** Code of an item without the title and fence that an agent sees. */
const codeOf = (text = '') => text.split('\n').slice(3).join('\n').replace(/\n`{3,}\n?$/, '');

function Evidence({ item, repo, open, onToggle }: { item: ContextItem; repo: Repo; open: boolean; onToggle: () => void }) {
  const name = item.symbol?.name ?? 'Code outside functions';
  return (
    <li className="rounded-2xl border bg-card transition-shadow hover:shadow-float">
      <button type="button" aria-expanded={open} onClick={onToggle} className="flex w-full items-start gap-3 rounded-2xl p-3.5 text-left">
        <span className="mt-0.5 grid h-9 w-12 shrink-0 place-items-center rounded-xl bg-secondary text-[13px] font-bold tabular-nums" title="Compared with the best match">{Math.round(item.score * 100)}%</span>
        <span className="min-w-0 flex-1">
          <span className="flex flex-wrap items-center gap-x-2 gap-y-1">
            <strong className="break-all">{name}</strong>
            {item.confidence === 'probable' && <ConfidenceBadge confidence="probable" compact />}
            {item.detail === 'excerpt' && <span className="rounded-full bg-[#fff0c9] px-2 py-0.5 text-xs font-medium text-warning">in parts</span>}
          </span>
          <span className="mt-0.5 block font-mono text-xs break-all text-muted-foreground">{item.file}{item.symbol && `:${item.start_line}-${item.end_line}`}</span>
          <span className="mt-1.5 block text-[13px]">{item.reasons.join(' · ')}</span>
        </span>
        <span className="shrink-0 text-xs text-muted-foreground tabular-nums">{number(item.tokens)}</span>
        <ChevronDown className={cn('mt-0.5 size-4 shrink-0 transition-transform', open && 'rotate-180')} />
      </button>
      {open && (
        <div className="border-t p-3.5">
          <pre className="max-h-96 overflow-auto rounded-xl bg-muted p-3 font-mono text-xs leading-relaxed"><code>{codeOf(item.text)}</code></pre>
          {item.symbol && (
            <p className="mt-2.5 flex gap-4 text-[13px] font-medium">
              <Link className="text-primary hover:underline" to={`/repo/${repo.id}/symbols?symbol=${item.symbol.id}`}>Open symbol</Link>
              <Link className="text-primary hover:underline" to={`/repo/${repo.id}/impact?symbol=${item.symbol.id}`}>See its impact</Link>
            </p>
          )}
        </div>
      )}
    </li>
  );
}

function save(name: string, type: string, content: string) {
  const link = document.createElement('a');
  link.href = URL.createObjectURL(new Blob([content], { type }));
  link.download = name;
  link.click();
  URL.revokeObjectURL(link.href);
}

function CopyButton({ text }: { text: string }) {
  const [state, setState] = useState<'idle' | 'done' | 'failed'>('idle');
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(text);
      setState('done');
    } catch {
      setState('failed'); // Browsers refuse on addresses without HTTPS, except localhost.
    }
    window.setTimeout(() => setState('idle'), 2500);
  };
  return (
    <Button onClick={() => void copy()}>
      {state === 'done' ? <Check /> : <Copy />} {state === 'done' ? 'Copied' : state === 'failed' ? 'Could not copy, use download' : 'Copy for an agent'}
    </Button>
  );
}

function Result({ pack, repo }: { pack: ContextPack; repo: Repo }) {
  const [open, setOpen] = useState<number | null>(0);
  const [preview, setPreview] = useState(false);
  const of = (section: Section) => pack.items.filter((item) => item.section === section);
  const code = of('source');
  const missing = pack.omitted.filter((item) => item.reason !== 'excerpted');
  return (
    <div className="space-y-5" aria-live="polite">
      <BudgetBar pack={pack} />
      <div className="flex flex-wrap items-center gap-2.5">
        <CopyButton text={pack.text} />
        <Button variant="outline" onClick={() => save('context.md', 'text/markdown', pack.text)}><Download /> Markdown</Button>
        <Button variant="outline" onClick={() => save('context.json', 'application/json', JSON.stringify(pack, null, 2))}><Download /> JSON</Button>
        <Button variant="ghost" aria-pressed={preview} onClick={() => setPreview(!preview)}>{preview ? 'Show the evidence' : 'Show what an agent reads'}</Button>
        <span className="ml-auto text-xs text-muted-foreground">Commit {shortSha(pack.commit)}, made in {number(pack.duration_ms)} ms</span>
      </div>
      {preview ? (
        <Panel><pre className="max-h-[70vh] overflow-auto font-mono text-xs leading-relaxed whitespace-pre-wrap">{pack.text}</pre></Panel>
      ) : (
        <div className="grid grid-cols-[minmax(0,1fr)] items-start gap-5 xl:grid-cols-[minmax(0,3fr)_minmax(0,2fr)]">
          <Panel>
            <h2 className="text-base font-bold">{code.length ? `${plural(code.length, 'piece')} of code` : 'No code matches'}</h2>
            <p className="mt-1 text-sm text-muted-foreground">
              {code.length ? 'The best match is on top. Each says why it is here.' : 'Try names that appear in the code, or choose a starting point above.'}
            </p>
            <ul className="mt-3 space-y-2.5">
              {code.map((item, index) => <Evidence key={`${item.file}:${item.start_line}:${index}`} item={item} repo={repo} open={open === index} onToggle={() => setOpen(open === index ? null : index)} />)}
            </ul>
          </Panel>
          <div className="space-y-5">
            <Panel>
              <h2 className="flex items-center gap-2 text-base font-bold"><Sparkles className="size-4 text-primary" /> Words searched for</h2>
              <ul className="mt-2.5 flex flex-wrap gap-1.5">
                {pack.terms.map((term) => (
                  <li key={term.word} className={cn('rounded-full px-2.5 py-1 text-[13px]', term.matches ? 'bg-secondary' : 'bg-muted text-muted-foreground line-through')} title={term.matches ? `In ${plural(term.matches, 'symbol')}` : 'Not in the code'}>
                    {term.word} <span className="text-xs tabular-nums opacity-70">{number(term.matches)}</span>
                  </li>
                ))}
              </ul>
            </Panel>
            {of('tests').length > 0 && <Short title="Tests to run" icon={<FlaskConical className="size-4 text-success" />} items={of('tests')} repo={repo} />}
            {of('relationships').length > 0 && <Short title="Also connected" icon={<FolderTree className="size-4 text-info" />} items={of('relationships')} repo={repo} />}
            {pack.affected.length > 0 && (
              <Panel>
                <h2 className="text-base font-bold">Folders that use this code</h2>
                <ul className="mt-2 space-y-1 text-sm">
                  {pack.affected.map((folder) => <li key={folder.path} className="flex justify-between gap-3"><span className="font-mono text-[13px] break-all">{folder.path || repo.name}</span><span className="shrink-0 text-muted-foreground">{plural(folder.symbols, 'place')}</span></li>)}
                </ul>
              </Panel>
            )}
            <section className="rounded-3xl bg-[#fff6dc] p-5 text-sm">
              <h2 className="flex items-center gap-2 text-base font-bold"><TriangleAlert className="size-4 text-warning" /> What is missing</h2>
              <ul className="mt-2 list-disc space-y-1.5 pl-5">
                {pack.limitations.map((text) => <li key={text}>{text}</li>)}
                {pack.omitted_total > missing.length && pack.omitted.length > missing.length && <li>{plural(pack.omitted.length - missing.length, 'long piece')} shown in parts.</li>}
              </ul>
              {missing.length > 0 && (
                <details className="mt-3">
                  <summary className="cursor-pointer font-medium">{plural(missing.length, 'weaker match')} left out</summary>
                  <ul className="mt-2 space-y-1.5">
                    {missing.map((item) => (
                      <li key={`${item.symbol_id}${item.file}${item.start_line}`} className="text-[13px]">
                        {item.symbol_id ? <Link className="font-medium break-all hover:underline" to={`/repo/${repo.id}/symbols?symbol=${item.symbol_id}`}>{item.name}</Link> : item.name}
                        <span className="block font-mono text-xs break-all text-muted-foreground">{formatLocation(item.file, item.start_line)}</span>
                      </li>
                    ))}
                  </ul>
                </details>
              )}
            </section>
          </div>
        </div>
      )}
    </div>
  );
}

function Short({ title, icon, items, repo }: { title: string; icon: ReactNode; items: ContextItem[]; repo: Repo }) {
  const [all, setAll] = useState(false);
  return (
    <Panel>
      <h2 className="flex items-center gap-2 text-base font-bold">{icon} {title}</h2>
      <ul className="mt-2 divide-y">
        {(all ? items : items.slice(0, 6)).map((item) => (
          <li key={item.symbol!.id} className="py-2 text-sm">
            <Link className="font-medium break-all hover:underline" to={`/repo/${repo.id}/symbols?symbol=${item.symbol!.id}`}>{item.symbol!.name}</Link>
            <span className="text-muted-foreground"> {item.reasons[0]}</span> {item.confidence === 'probable' && <ConfidenceBadge confidence="probable" compact />}
            <span className="block font-mono text-xs break-all text-muted-foreground">{formatLocation(item.file, item.start_line)}</span>
          </li>
        ))}
      </ul>
      {items.length > 6 && !all && <Button variant="ghost" size="sm" onClick={() => setAll(true)}>Show all {items.length}</Button>}
    </Panel>
  );
}

function Explorer({ repo }: { repo: Repo }) {
  const [params, setParams] = useSearchParams();
  const [task, setTask] = useState(params.get('task') ?? '');
  const [budget, setBudget] = useState(8000);
  const [start, setStart] = useState<Symbol | null>(null);
  const [languages, setLanguages] = useState<string[]>([]);
  const known = repo.revision!.languages;
  const build = useMutation({ mutationFn: (text: string) => api.buildContext(repo.id, { task: text, token_budget: budget, symbol: start?.id, languages }) });
  const run = (text: string) => {
    if (!text.trim()) return;
    setTask(text);
    setParams({ task: text }, { replace: true });
    build.mutate(text);
  };
  const submit = (event: FormEvent) => {
    event.preventDefault();
    run(task);
  };
  return (
    <div className="-mx-4 -my-8 min-h-[calc(100dvh-72px)] bg-linear-to-b from-sky via-[#eaf5fc] via-45% to-peach px-4 py-8 sm:-mx-7 sm:px-7">
      <div className="mx-auto max-w-[1320px] space-y-5">
        <div>
          <h1 className="text-[34px] leading-none font-extrabold tracking-[-0.03em]">What do you want to build?</h1>
          <p className="mt-2.5 max-w-2xl text-[15px] text-foreground/75">Describe a task. RepoMind packs the code, tests and history that matter for it into the size you choose, ready for an AI agent.</p>
        </div>
        <form onSubmit={submit} className="rounded-3xl bg-card p-5 shadow-float">
          <label className="sr-only" htmlFor="task">Task</label>
          <textarea
            id="task"
            rows={3}
            maxLength={4000}
            value={task}
            onChange={(event) => setTask(event.target.value)}
            onKeyDown={(event) => { if (event.key === 'Enter' && (event.ctrlKey || event.metaKey)) run(task); }}
            placeholder="Add rate limiting to the login without breaking existing clients"
            className="w-full resize-y rounded-2xl bg-muted p-4 text-base outline-none placeholder:text-muted-foreground focus-visible:ring-2 focus-visible:ring-ring"
          />
          {!task && (
            <p className="mt-2 flex flex-wrap items-center gap-1.5 text-[13px] text-muted-foreground">
              Try: {examples.map((text) => <button key={text} type="button" className="rounded-full bg-secondary px-3 py-1 text-foreground hover:bg-secondary/70" onClick={() => setTask(text)}>{text}</button>)}
            </p>
          )}
          <div className="mt-4 grid grid-cols-[minmax(0,1fr)] gap-4 lg:grid-cols-[auto_minmax(0,1fr)_auto] lg:items-end">
            <fieldset>
              <legend className="mb-1.5 text-sm font-medium">Size in tokens</legend>
              <div className="flex flex-wrap gap-1 rounded-2xl bg-muted p-1 lg:rounded-full">
                {budgets.map((value) => (
                  <label key={value} className={cn('cursor-pointer rounded-full px-3 py-1.5 text-sm font-medium tabular-nums has-focus-visible:ring-2 has-focus-visible:ring-ring', budget === value && 'bg-card shadow-sm')}>
                    <input type="radio" name="budget" className="sr-only" checked={budget === value} onChange={() => setBudget(value)} />{value / 1000}k
                  </label>
                ))}
              </div>
            </fieldset>
            <div className="min-w-0">
              <span className="mb-1.5 block text-sm font-medium">Start from (optional)</span>
              <SymbolPicker repoId={repo.id} currentLabel={start?.qualified_name} onSelect={setStart} onClear={() => setStart(null)} placeholder="A function or class you already know…" />
            </div>
            <Button size="lg" type="submit" disabled={!task.trim() || build.isPending}><PackageOpen /> {build.isPending ? 'Packing…' : 'Pack the context'}</Button>
          </div>
          {known.length > 1 && (
            <fieldset className="mt-4 flex flex-wrap items-center gap-1.5 text-[13px]">
              <legend className="sr-only">Languages</legend>
              <span className="mr-1 font-medium">Languages</span>
              {known.map((id) => {
                const on = languages.includes(id);
                return <button key={id} type="button" aria-pressed={on} onClick={() => setLanguages(on ? languages.filter((l) => l !== id) : [...languages, id])} className={cn('rounded-full border px-3 py-1', on ? 'border-primary bg-primary text-white' : 'hover:bg-muted')}>{languageName(id)}</button>;
              })}
              {languages.length === 0 && <span className="text-muted-foreground">all</span>}
            </fieldset>
          )}
        </form>
        {build.error ? <ErrorNotice message={build.error.message} onRetry={() => run(task)} /> : build.isPending ? <Panel><Spinner label="Reading the code around your task…" /></Panel> : build.data && <Result key={build.data.text} pack={build.data} repo={repo} />}
      </div>
    </div>
  );
}

export function ContextPage() {
  const { repoId } = useParams();
  const { repos, reposLoaded } = useApp();
  const repo = repos.find((item) => item.id === Number(repoId));
  if (!reposLoaded) return <Spinner label="Loading…" />;
  if (!repo) return <EmptyState icon="repos" title="Repository not found"><p>It may have been removed. <Link to="/" className="underline">Go back to your repositories</Link></p></EmptyState>;
  if (!repo.revision) return <EmptyState icon="info" title="Not indexed yet"><p>Index this repository first.</p></EmptyState>;
  return <Explorer key={repo.id} repo={repo} />;
}
