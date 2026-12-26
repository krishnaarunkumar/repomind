import { useQuery } from '@tanstack/react-query';
import { cn } from 'cn';
import { ArrowRight, ChevronDown, FileCode2, FlaskConical, GitCommitHorizontal, PencilLine, Radar, SquareFunction } from 'lucide-react';
import { useState, type ReactNode } from 'react';
import { Link, useParams, useSearchParams } from 'react-router-dom';
import { api, type ChangedFile, type ChangeReport, type Commit, type ImpactItem, type Repo } from '@/api/client';
import { useApp } from '@/AppContext';
import { CallSiteSection } from '@/components/impact/ImpactEvidence';
import { RelatedTests } from '@/components/impact/RelatedTests';
import { ConfidenceBadge, EmptyState, ErrorNotice, KindBadge, Spinner, formatLocation, shortSha, timeAgo } from '@/components/legacy';
import { Button } from '@/components/ui/button';

const plural = (count: number, word: string) => `${count.toLocaleString()} ${word}${count === 1 ? '' : 's'}`;

const statusStyle: Record<ChangedFile['status'], string> = {
  added: 'bg-[#d8f5e7] text-success',
  modified: 'bg-[#fff0c9] text-warning',
  deleted: 'bg-[#ffe0e0] text-destructive',
  renamed: 'bg-[#dcedff] text-info',
};

function Panel({ title, children, className }: { title: ReactNode; children: ReactNode; className?: string }) {
  return (
    <section className={cn('rounded-3xl bg-card p-5 shadow-float', className)}>
      <h2 className="text-base font-bold">{title}</h2>
      {children}
    </section>
  );
}

/** The story from left to right: files, functions, affected code, tests. */
function Flow({ report }: { report: ChangeReport }) {
  const { impact } = report;
  const affected = impact.direct.length + impact.transitive.length;
  const steps = [
    { icon: FileCode2, colour: '#7cc4ff', value: report.files_total, label: report.files_total === 1 ? 'file changed' : 'files changed' },
    { icon: SquareFunction, colour: '#ffd35c', value: report.symbols_total, label: 'functions and types in them' },
    { icon: Radar, colour: '#ff9d80', value: affected, label: 'other places use them', more: impact.probable_paths.length > 0 ? `and ${impact.probable_paths.length} maybe` : undefined },
    { icon: FlaskConical, colour: '#6fd6ae', value: impact.related_tests_total, label: impact.related_tests_total === 1 ? 'test leads to them' : 'tests lead to them' },
  ];
  return (
    <ol className="grid gap-3 sm:grid-cols-2 xl:grid-cols-4" aria-label="Summary">
      {steps.map(({ icon: Icon, colour, value, label, more }, index) => (
        <li
          key={label}
          className="relative flex items-center gap-3.5 rounded-3xl bg-card p-4 shadow-float motion-safe:animate-rise"
          style={{ animationDelay: `${index * 90}ms` }}
        >
          <span className="grid size-12 shrink-0 place-items-center rounded-2xl" style={{ background: colour }}>
            <Icon className="size-6 text-foreground" aria-hidden />
          </span>
          <span className="min-w-0">
            <strong className="block text-2xl leading-none font-extrabold tabular-nums">{value.toLocaleString()}</strong>
            <span className="mt-1 block text-[13px] leading-tight text-muted-foreground">{label}{more && <>, <span className="text-warning">{more}</span></>}</span>
          </span>
          {index < steps.length - 1 && <ArrowRight className="absolute top-1/2 -right-[17px] z-10 hidden size-5 -translate-y-1/2 text-primary xl:block" aria-hidden />}
        </li>
      ))}
    </ol>
  );
}

function Together({ repo, path }: { repo: Repo; path: string }) {
  const { data, error } = useQuery({ queryKey: ['history', repo.id, repo.revision!.id, path], queryFn: () => api.getHistory(repo.id, path, 5), staleTime: Infinity });
  if (error) return <p className="text-sm text-muted-foreground">{error.message}</p>;
  if (!data) return <Spinner label="Reading the history…" />;
  return (
    <div className="text-sm">
      <p className="text-muted-foreground">Changed in {plural(data.total, 'commit')} of the {data.scanned.toLocaleString()} that were read.</p>
      {data.changed_together.length > 0 && (
        <>
          <p className="mt-2 font-medium">Often changed in the same commits</p>
          <ul className="mt-1 space-y-1">
            {data.changed_together.slice(0, 5).map((file) => (
              <li key={file.path} className="flex justify-between gap-3">
                <span className="font-mono text-xs break-all">{file.path}</span>
                <span className="shrink-0 text-xs text-muted-foreground">{file.together} of {data.total}</span>
              </li>
            ))}
          </ul>
          <p className="mt-1.5 text-xs text-muted-foreground">A habit seen in Git, not proof that they depend on each other.</p>
        </>
      )}
    </div>
  );
}

function FileRow({ file, report, repo }: { file: ChangedFile; report: ChangeReport; repo: Repo }) {
  const [open, setOpen] = useState(false);
  const symbols = report.symbols.filter(({ symbol }) => file.symbols.includes(symbol.id));
  return (
    <li className="py-3">
      <div className="flex flex-wrap items-center gap-x-2.5 gap-y-1">
        <span className={cn('rounded-full px-2 py-0.5 text-xs font-semibold', statusStyle[file.status])}>{file.status}</span>
        <span className="min-w-0 font-mono text-[13px] break-all">{file.path}</span>
        <span className="ml-auto text-xs font-medium tabular-nums"><span className="text-success">+{file.added_lines}</span> <span className="text-destructive">−{file.removed_lines}</span></span>
        {file.status !== 'deleted' && (
          <Button variant="ghost" size="icon-sm" aria-expanded={open} aria-label={`History of ${file.path}`} onClick={() => setOpen(!open)}>
            <ChevronDown className={cn('transition-transform', open && 'rotate-180')} />
          </Button>
        )}
      </div>
      {file.old_path && <p className="mt-1 text-xs text-muted-foreground">was <span className="font-mono">{file.old_path}</span></p>}
      {file.unmapped && <p className="mt-1 text-[13px] text-warning">{file.unmapped}</p>}
      {symbols.length > 0 && (
        <ul className="mt-2 flex flex-wrap gap-1.5">
          {symbols.map(({ symbol, change }) => (
            <li key={symbol.id}>
              <Link
                to={`/repo/${repo.id}/impact?symbol=${symbol.id}`}
                title={`${symbol.qualified_name}: see its own impact`}
                className="inline-flex min-h-7 max-w-full items-center gap-1.5 rounded-2xl bg-muted break-all px-2.5 text-[13px] font-medium hover:bg-secondary"
              >
                {symbol.name}{change === 'added' && <span className="text-xs text-success">new</span>}
              </Link>
            </li>
          ))}
        </ul>
      )}
      {file.outside_symbols && <p className="mt-1.5 text-xs text-muted-foreground">Lines outside functions changed too. What depends on them is not traced.</p>}
      {open && <div className="mt-3 rounded-2xl bg-muted p-3.5"><Together repo={repo} path={file.path} /></div>}
    </li>
  );
}

function Affected({ report, repo }: { report: ChangeReport; repo: Repo }) {
  const [all, setAll] = useState(false);
  const { impact } = report;
  const items: ImpactItem[] = [...impact.direct, ...impact.transitive, ...impact.probable_paths].filter((item) => !item.test);
  const shown = all ? items : items.slice(0, 12);
  return (
    <Panel title="What this can affect">
      {items.length === 0 ? (
        <p className="mt-2 text-sm text-muted-foreground">No code outside the tests was found that uses these functions. That does not mean the change is safe.</p>
      ) : (
        <ul className="mt-2 divide-y">
          {shown.map((item) => (
            <li key={`${item.symbol.id}${item.confidence}`} className="py-2.5">
              <div className="flex flex-wrap items-center gap-2 text-sm">
                <KindBadge kind={item.symbol.kind} />
                <Link to={`/repo/${repo.id}/symbols?symbol=${item.symbol.id}`} className="font-semibold break-all hover:underline">{item.symbol.name}</Link>
                <ConfidenceBadge confidence={item.confidence} compact />
                <span className="ml-auto font-mono text-xs break-all text-muted-foreground">{formatLocation(item.file, item.line)}</span>
              </div>
              <p className="mt-1 text-xs text-muted-foreground">{item.path.map((node) => node.qualified_name.split(/[./:]/).pop()).join(' ← ')}</p>
            </li>
          ))}
        </ul>
      )}
      {items.length > shown.length && <Button variant="outline" size="sm" className="mt-3" onClick={() => setAll(true)}>Show all {items.length}</Button>}
    </Panel>
  );
}

function Uncertain({ report, repo }: { report: ChangeReport; repo: Repo }) {
  const [all, setAll] = useState(false);
  const { unresolved_calls: calls, unresolved_total: total } = report.impact;
  // A variable that holds a function rarely is the changed one, so those come last.
  const sorted = [...calls].sort((a, b) => Number(a.reason === 'function_value') - Number(b.reason === 'function_value'));
  return (
    <div className="rounded-3xl bg-card p-5 shadow-float">
      <CallSiteSection
        title="Calls that may reach the change"
        description="These have the name of a changed function, but RepoMind could not tell what they lead to. Check them by hand."
        calls={all ? sorted : sorted.slice(0, 8)}
        total={total}
        repoId={repo.id}
      />
      {!all && calls.length > 8 && <Button variant="outline" size="sm" className="mt-3" onClick={() => setAll(true)}>Show {calls.length}</Button>}
    </div>
  );
}

function Timeline({ commits, base, onPick, local }: { commits: Commit[]; base: string; onPick: (base: string) => void; local: boolean }) {
  const at = commits.findIndex((commit) => commit.commit === base);
  const button = 'flex w-full gap-3 rounded-2xl px-2.5 py-2 text-left transition-colors hover:bg-muted';
  return (
    <ol className="mt-3 max-h-64 overflow-y-auto pr-1 lg:max-h-[60vh]">
      <li>
        <button type="button" className={cn(button, base === '' && 'bg-secondary hover:bg-secondary')} aria-pressed={base === ''} onClick={() => onPick('')}>
          <span className="mt-0.5 grid size-7 shrink-0 place-items-center rounded-full bg-primary text-white"><PencilLine className="size-3.5" /></span>
          <span className="text-sm"><strong className="block font-semibold">{local ? 'My edits' : 'The newest commit'}</strong><span className="text-xs text-muted-foreground">{local ? 'not committed yet' : 'compared with the one before'}</span></span>
        </button>
      </li>
      {commits.map((commit, index) => (
        <li key={commit.commit}>
          <button type="button" className={cn(button, commit.commit === base && 'bg-secondary hover:bg-secondary')} aria-pressed={commit.commit === base} onClick={() => onPick(commit.commit)}>
            {/* Everything above the chosen commit is part of the comparison. */}
            <span className={cn('mt-0.5 grid size-7 shrink-0 place-items-center rounded-full', index < at ? 'bg-peach text-primary' : 'bg-muted text-muted-foreground')}><GitCommitHorizontal className="size-4" /></span>
            <span className="min-w-0 text-sm">
              <span className="block truncate font-medium" title={commit.subject}>{commit.subject}</span>
              <span className="block truncate text-xs text-muted-foreground">{commit.author}, {timeAgo(commit.time)}, {plural(commit.files_total, 'file')}</span>
            </span>
          </button>
        </li>
      ))}
    </ol>
  );
}

function Changes({ repo }: { repo: Repo }) {
  const [params, setParams] = useSearchParams();
  const base = params.get('base') ?? '';
  const revision = repo.revision!.id;
  const local = repo.provider === 'local';
  const history = useQuery({ queryKey: ['history', repo.id, revision, ''], queryFn: () => api.getHistory(repo.id, '', 60), staleTime: Infinity });
  // Files on disk can change at any time, so a local answer is not kept.
  const changes = useQuery({ queryKey: ['changes', repo.id, revision, base], queryFn: () => api.getChanges(repo.id, base), staleTime: local ? 0 : Infinity });
  const report = changes.data;
  const pick = (next: string) => setParams(next ? { base: next } : {}, { replace: true });
  return (
    <div className="-mx-4 -my-8 min-h-[calc(100dvh-72px)] bg-linear-to-b from-sky via-[#eaf5fc] via-45% to-peach px-4 py-8 sm:-mx-7 sm:px-7">
      <div className="mx-auto max-w-[1320px]">
        <h1 className="text-[34px] leading-none font-extrabold tracking-[-0.03em]">What did this change touch?</h1>
        <p className="mt-2.5 max-w-2xl text-[15px] text-foreground/75">
          {local ? 'Your files compared with a commit, saved edits included.' : 'The indexed commit compared with an earlier one.'} Pick a starting point, then follow it from files to the code and tests around them.
        </p>
        <div className="mt-6 grid grid-cols-[minmax(0,1fr)] items-start gap-5 lg:grid-cols-[300px_minmax(0,1fr)]">
          <Panel title="Compare since" className="lg:sticky lg:top-24">
            {history.error ? <ErrorNotice message={history.error.message} /> : !history.data ? <div className="mt-3"><Spinner label="Reading commits…" /></div> : (
              <>
                <Timeline commits={history.data.commits} base={base} onPick={pick} local={local} />
                {history.data.note && <p className="mt-3 text-xs text-muted-foreground">{history.data.note}</p>}
              </>
            )}
          </Panel>
          <div className="min-w-0 space-y-5">
            {changes.error ? <ErrorNotice message={changes.error.message} onRetry={() => void changes.refetch()} /> : !report ? (
              <Panel title="Comparing"><div className="mt-3"><Spinner label="Reading files and following calls…" /></div></Panel>
            ) : report.files_total === 0 ? (
              <Panel title="No source file changed">
                <p className="mt-2 text-sm text-muted-foreground">
                  Nothing differs from {report.base.subject ? <>“{report.base.subject}”</> : 'the start'}. {local && base === '' && 'Edit a file and index the repository again, or pick an earlier commit.'}
                </p>
              </Panel>
            ) : (
              <>
                <Flow report={report} />
                {report.limitations.length > 0 && (
                  <section className="rounded-3xl bg-[#fff6dc] p-4 text-sm" aria-label="Limits of this answer">
                    <ul className="list-disc space-y-1 pl-5">{report.limitations.map((text) => <li key={text}>{text}</li>)}</ul>
                  </section>
                )}
                <div className="grid grid-cols-[minmax(0,1fr)] items-start gap-5 xl:grid-cols-2">
                  <Panel title={<>Changed since <span className="font-mono text-sm font-medium">{report.base.commit ? shortSha(report.base.commit) : report.base.name}</span></>}>
                    <ul className="mt-1 divide-y">{report.files.map((file) => <FileRow key={file.path} file={file} report={report} repo={repo} />)}</ul>
                    {report.removed.length > 0 && (
                      <div className="mt-3 border-t pt-3 text-sm">
                        <p className="font-semibold">No longer there</p>
                        <ul className="mt-1.5 flex flex-wrap gap-1.5">
                          {report.removed.map((gone) => <li key={gone.symbol_id} title={formatLocation(gone.file, gone.line)} className="rounded-full bg-[#ffe0e0] px-2.5 py-1 text-[13px] line-through">{gone.qualified_name.split(/[./:]/).pop()}</li>)}
                        </ul>
                      </div>
                    )}
                  </Panel>
                  <div className="space-y-5">
                    <Affected report={report} repo={repo} />
                    <RelatedTests report={report.impact} repoId={repo.id} />
                  </div>
                </div>
                {report.impact.unresolved_total > 0 && <Uncertain report={report} repo={repo} />}
              </>
            )}
          </div>
        </div>
      </div>
    </div>
  );
}

export function ChangesPage() {
  const { repoId } = useParams();
  const { repos, reposLoaded } = useApp();
  const repo = repos.find((item) => item.id === Number(repoId));
  if (!reposLoaded) return <Spinner label="Loading…" />;
  if (!repo) return <EmptyState icon="repos" title="Repository not found"><p>It may have been removed. <Link to="/" className="underline">Go back to your repositories</Link></p></EmptyState>;
  if (!repo.revision) return <EmptyState icon="info" title="Not indexed yet"><p>Index this repository first.</p></EmptyState>;
  return <Changes key={repo.id} repo={repo} />;
}
