import { useQuery } from '@tanstack/react-query';
import { api } from '@/api/client';

/** A branch or commit. Branches are suggested; anything else can be typed. */
export function BranchField({ repository, value, onChange }: { repository: string; value: string; onChange: (ref: string) => void }) {
  const { data, error, isPending } = useQuery({ queryKey: ['branches', repository], queryFn: () => api.branches(repository), staleTime: 60_000 });
  return (
    <div>
      <label htmlFor="branch" className="text-[15px] font-semibold">Branch or commit</label>
      <input
        id="branch"
        list="branch-names"
        autoComplete="off"
        spellCheck={false}
        className="mt-1.5 h-12 w-full rounded-xl bg-muted px-4 text-base outline-none focus-visible:ring-2 focus-visible:ring-ring"
        placeholder={data ? `${data.default_branch} (default)` : isPending ? 'Loading branches…' : 'Default branch'}
        value={value}
        onChange={(event) => onChange(event.target.value)}
      />
      <datalist id="branch-names">{data?.branches.map((branch) => <option key={branch} value={branch} />)}</datalist>
      <p className="mt-1.5 text-sm text-muted-foreground">
        {error ? error.message : data ? `${data.truncated ? 'More than ' : ''}${data.branches.length} ${data.branches.length === 1 ? 'branch' : 'branches'}. You can also paste a commit ID.` : '\u00a0'}
      </p>
    </div>
  );
}
