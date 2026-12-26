import { useQuery } from '@tanstack/react-query';
import { Check, ChevronRight, ChevronsUpDown, Loader2, RefreshCw, Search } from 'lucide-react';
import { cn } from 'cn';
import { useState } from 'react';
import { Link, useLocation, useNavigate } from 'react-router-dom';
import { api } from '@/api/client';
import { isActive, useApp } from '@/AppContext';
import { phaseLabel } from '@/components/legacy';
import { Button } from '@/components/ui/button';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu';
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip';
import { repositoryItems } from './navigation';

function RepositorySelector({ section }: { section?: string }) {
  const { repos, selectedRepo } = useApp();
  const navigate = useNavigate();
  if (repos.length === 0) return null;
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Button variant="ghost" size="sm" className="max-w-52 min-w-0 shrink" aria-label="Choose repository">
          <span className="truncate">{selectedRepo?.name ?? 'Choose repository'}</span>
          <ChevronsUpDown className="size-3.5 text-muted-foreground" />
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="start" className="max-h-80 w-72">
        {repos.map((repo) => (
          <DropdownMenuItem key={repo.id} onSelect={() => navigate(`/repo/${repo.id}/${section ?? 'symbols'}`)}>
            <Check className={cn('size-4', repo.id !== selectedRepo?.id && 'invisible')} />
            <span className="min-w-0">
              <span className="block truncate">{repo.name}</span>
              <span className="block truncate font-mono text-[11px] text-muted-foreground">{repo.path}</span>
            </span>
          </DropdownMenuItem>
        ))}
        <DropdownMenuSeparator />
        <DropdownMenuItem onSelect={() => navigate('/')}>All repositories</DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

function IndexButton() {
  const { selectedRepo, jobs, startIndex } = useApp();
  const [error, setError] = useState('');
  if (!selectedRepo) return null;
  const job = jobs[selectedRepo.id];
  const active = isActive(job);
  const failed = job?.status === 'failed';
  const label = active
    ? `${phaseLabel(job.phase)}${job.files_total ? ` ${job.files_done}/${job.files_total}` : ''}`
    : 'Re-index';
  const hint = error || (failed && !active ? `Last run failed: ${job.error}` : 'Analyse files that changed since the last run');
  return (
    <Tooltip>
      <TooltipTrigger asChild>
        <Button
          variant="outline"
          size="sm"
          aria-disabled={active}
          className={cn((failed || error) && !active && 'border-destructive/60 text-destructive')}
          onClick={() => {
            if (active) return;
            setError('');
            startIndex(selectedRepo.id).catch((err: Error) => setError(err.message));
          }}
        >
          {active ? <Loader2 className="animate-spin" /> : <RefreshCw />}
          <span className="hidden sm:inline" aria-live="polite">{label}</span>
        </Button>
      </TooltipTrigger>
      <TooltipContent className="max-w-80">{hint}</TooltipContent>
    </Tooltip>
  );
}

function SystemStatus() {
  const { data, error, isPending } = useQuery({ queryKey: ['ready'], queryFn: api.ready, refetchInterval: 20_000, retry: false });
  const [text, colour] = isPending
    ? ['Checking the server', 'bg-muted-foreground']
    : error
      ? [error.message, 'bg-destructive']
      : [`Server ready, version ${data.version}`, 'bg-success'];
  return (
    <Tooltip>
      <TooltipTrigger asChild>
        <button type="button" className="grid size-8 place-items-center rounded-md hover:bg-accent" aria-label={text}>
          <span className={cn('size-2 rounded-full', colour)} />
        </button>
      </TooltipTrigger>
      <TooltipContent>{text}</TooltipContent>
    </Tooltip>
  );
}

export function TopBar({ onOpenPalette }: { onOpenPalette: () => void }) {
  const { pathname } = useLocation();
  const section = pathname.match(/^\/repo\/\d+\/(\w+)/)?.[1];
  const page = repositoryItems.find((item) => item.segment === section);
  return (
    <header className="sticky top-0 z-30 flex h-13 items-center gap-1 border-b bg-background/95 px-4">
      <nav className="flex min-w-0 flex-1 items-center gap-1 text-[13px]" aria-label="Breadcrumb">
        <Link to="/" className="hidden px-1 text-muted-foreground hover:text-foreground md:inline">
          Repositories
        </Link>
        <ChevronRight className="hidden size-3.5 text-muted-foreground md:inline" aria-hidden />
        <RepositorySelector section={section} />
        {page && (
          <>
            <ChevronRight className="hidden size-3.5 shrink-0 text-muted-foreground lg:inline" aria-hidden />
            <span className="hidden truncate px-1 font-medium lg:inline" aria-current="page">{page.label}</span>
          </>
        )}
      </nav>
      <Button variant="outline" size="sm" onClick={onOpenPalette} className="text-muted-foreground" aria-label="Search and commands">
        <Search />
        <span className="hidden sm:inline">Search</span>
        <kbd className="hidden rounded border px-1.5 font-mono text-[10px] md:inline">Ctrl K</kbd>
      </Button>
      <IndexButton />
      <SystemStatus />
    </header>
  );
}
