import { keepPreviousData, useQuery } from '@tanstack/react-query';
import { FolderGit2 } from 'lucide-react';
import { useDeferredValue, useEffect, useState } from 'react';
import { useNavigate } from 'react-router-dom';
import { api } from '@/api/client';
import { useApp } from '@/AppContext';
import { KindBadge } from '@/components/legacy';
import { CommandDialog, CommandEmpty, CommandGroup, CommandInput, CommandItem, CommandList } from '@/components/ui/command';
import { repositoriesItem, repositoryItems } from './navigation';

export function CommandPalette({ open, onOpenChange }: { open: boolean; onOpenChange: (open: boolean) => void }) {
  const { repos, selectedRepo } = useApp();
  const navigate = useNavigate();
  const [text, setText] = useState('');
  const query = useDeferredValue(text.trim());

  useEffect(() => {
    const onKey = (event: KeyboardEvent) => {
      if ((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === 'k') {
        event.preventDefault();
        onOpenChange(!open);
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [open, onOpenChange]);

  const search = useQuery({
    queryKey: ['palette', selectedRepo?.id, selectedRepo?.revision?.id, query],
    queryFn: () => api.search(selectedRepo!.id, query, 8),
    enabled: open && query.length > 1 && !!selectedRepo?.revision,
    placeholderData: keepPreviousData,
  });
  const symbols = query.length > 1 ? (search.data?.results ?? []) : [];

  const go = (to: string) => {
    onOpenChange(false);
    setText('');
    navigate(to);
  };

  return (
    <CommandDialog open={open} onOpenChange={onOpenChange} title="Search and commands" description="Find a symbol, repository or page" className="sm:max-w-xl">
      <CommandInput
        value={text}
        onValueChange={setText}
        placeholder={selectedRepo ? `Find a symbol in ${selectedRepo.name}, or a page…` : 'Find a repository or page…'}
      />
      <CommandList>
        <CommandEmpty>{search.isFetching ? 'Searching…' : (search.error?.message ?? 'Nothing found.')}</CommandEmpty>
        {symbols.length > 0 && selectedRepo && (
          <CommandGroup heading="Symbols">
            {symbols.map(({ symbol }) => (
              // The query is part of the value so that the palette's own filter
              // keeps every result the server considered a match.
              <CommandItem key={symbol.id} value={`${query} ${symbol.id}`} onSelect={() => go(`/repo/${selectedRepo.id}/symbols?symbol=${symbol.id}`)}>
                <KindBadge kind={symbol.kind} />
                <span className="truncate">{symbol.name}</span>
                <span className="ml-auto truncate font-mono text-[11px] text-muted-foreground">
                  {symbol.file}:{symbol.start_line}
                </span>
              </CommandItem>
            ))}
          </CommandGroup>
        )}
        <CommandGroup heading="Pages">
          <CommandItem onSelect={() => go(repositoriesItem.to)}>
            <repositoriesItem.icon /> {repositoriesItem.label}
          </CommandItem>
          {selectedRepo &&
            repositoryItems.map((item) => (
              <CommandItem key={item.segment} onSelect={() => go(item.to(selectedRepo.id))}>
                <item.icon /> {item.label}
              </CommandItem>
            ))}
        </CommandGroup>
        {repos.length > 0 && (
          <CommandGroup heading="Repositories">
            {repos.map((repo) => (
              <CommandItem key={repo.id} value={`${repo.name} ${repo.path}`} onSelect={() => go(`/repo/${repo.id}/symbols`)}>
                <FolderGit2 /> {repo.name}
              </CommandItem>
            ))}
          </CommandGroup>
        )}
      </CommandList>
    </CommandDialog>
  );
}
