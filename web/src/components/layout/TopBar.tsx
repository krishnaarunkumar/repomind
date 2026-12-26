import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Check, ChevronsUpDown, Loader2, LogOut, RefreshCw, Search } from 'lucide-react';
import { cn } from 'cn';
import { useState } from 'react';
import { Link, NavLink, useLocation, useNavigate } from 'react-router-dom';
import { api } from '@/api/client';
import { isActive, useApp } from '@/AppContext';
import { BrandMark } from '@/components/Icon';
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
import { useSession } from '@/session';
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
          <DropdownMenuItem key={repo.id} onSelect={() => navigate(`/repo/${repo.id}/${section ?? 'city'}`)}>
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

function UserMenu() {
  const { user } = useSession();
  const queries = useQueryClient();
  if (!user) return null;
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <button type="button" className="grid size-9 place-items-center rounded-full bg-secondary text-sm font-bold uppercase hover:brightness-95" aria-label={`Account of ${user.login}`}>
          {user.login[0]}
        </button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" className="w-56">
        <div className="px-2 py-1.5 text-sm">
          <span className="block truncate font-semibold">{user.name}</span>
          {user.name !== user.login && <span className="block truncate text-muted-foreground">{user.login}</span>}
        </div>
        <DropdownMenuSeparator />
        <DropdownMenuItem
          onSelect={() => {
            // Nothing of this account may stay in memory for the next person.
            void api.signOut().finally(() => {
              queries.clear();
              window.location.assign('/');
            });
          }}
        >
          <LogOut /> Sign out
        </DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

function Tabs({ className }: { className?: string }) {
  const { selectedRepo } = useApp();
  if (!selectedRepo) return null;
  return (
    <nav className={cn('flex items-center gap-1 overflow-x-auto', className)} aria-label="Repository">
      {repositoryItems.map((item) => (
        <NavLink
          key={item.segment}
          to={item.to(selectedRepo.id)}
          className={({ isActive }) =>
            cn(
              'flex h-10 shrink-0 items-center gap-2 rounded-full px-3.5 text-[15px] sm:px-4 font-semibold text-muted-foreground transition-colors hover:bg-accent hover:text-foreground',
              isActive && 'bg-foreground text-white hover:bg-foreground hover:text-white',
            )
          }
        >
          <item.icon className="hidden size-4 sm:block" aria-hidden /> {item.label}
        </NavLink>
      ))}
    </nav>
  );
}

export function TopBar({ onOpenPalette }: { onOpenPalette: () => void }) {
  const { pathname } = useLocation();
  const section = pathname.match(/^\/repo\/\d+\/(\w+)/)?.[1];
  return (
    <header className="sticky top-0 z-30 border-b bg-white px-4 lg:px-6">
      <div className="flex h-18 items-center gap-2">
        <Link to="/" className="flex shrink-0 items-center gap-2.5 rounded-xl pr-2 text-lg font-extrabold tracking-[-0.03em]" aria-label="RepoMind, all repositories">
          <BrandMark size={34} />
          <span className="hidden sm:inline">RepoMind</span>
        </Link>
        <RepositorySelector section={section} />
        <Tabs className="ml-auto hidden lg:flex" />
        <div className="ml-auto flex shrink-0 items-center gap-1.5">
          <Button variant="outline" size="sm" onClick={onOpenPalette} aria-label="Search and commands" title="Ctrl K">
            <Search />
            <span className="hidden sm:inline">Search</span>
          </Button>
          <IndexButton />
          <SystemStatus />
          <UserMenu />
        </div>
      </div>
      <Tabs className="-mx-1 pb-3 lg:hidden" />
    </header>
  );
}
