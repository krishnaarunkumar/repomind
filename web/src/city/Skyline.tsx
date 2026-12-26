import { useQuery } from '@tanstack/react-query';
import { useMemo } from 'react';
import { api, type Repo } from '@/api/client';
import { buildModel, demands } from './model';

export const foldersQuery = (repo?: Repo | null) => ({
  queryKey: ['folders', repo?.id, repo?.revision?.id],
  queryFn: () => api.getFolders(repo!.id),
  enabled: !!repo?.revision,
  staleTime: Infinity, // A revision never changes.
});

/** The largest folders of a repository as a row of houses. */
export function Skyline({ repo }: { repo: Repo }) {
  const { data } = useQuery(foldersQuery(repo));
  const houses = useMemo(() => {
    if (!data) return [];
    const model = buildModel(data.folders, data.links);
    const largest = [...data.folders].sort((a, b) => b.lines - a.lines).slice(0, 16);
    const tallest = Math.max(1, largest[0]?.lines ?? 1);
    return largest
      .sort((a, b) => a.path.localeCompare(b.path))
      .map((folder) => ({ path: folder.path, height: 18 + 74 * Math.sqrt(folder.lines / tallest), colour: demands[model.demand.get(folder.path)!].colour }));
  }, [data]);
  return (
    <div className="flex h-32 items-end justify-center gap-1 overflow-hidden bg-gradient-to-b from-sky via-[#d8efff] to-peach px-5" aria-hidden>
      {houses.map((house, i) => (
        <span
          key={house.path}
          className="skyline-house max-w-9 flex-1 rounded-t-[4px]"
          style={{ height: house.height, backgroundColor: house.colour, animationDelay: `${i * 40}ms` }}
        />
      ))}
    </div>
  );
}
