import { useMutation } from '@tanstack/react-query';
import { cn } from 'cn';
import { Brain } from 'lucide-react';
import { useState } from 'react';
import { api, type Repo } from '@/api/client';
import { useApp } from '@/AppContext';
import { ErrorNotice } from '@/components/legacy';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';

/** Search by meaning sends code to another company, so turning it on always asks first. */
export function MeaningSwitch({ repo, disabled }: { repo: Repo; disabled: boolean }) {
  const { refreshRepos, startIndex } = useApp();
  const [asking, setAsking] = useState(false);
  const change = useMutation({
    mutationFn: async (on: boolean) => {
      await api.setMeaning(repo.id, on);
      await refreshRepos();
      if (on) await startIndex(repo.id, 'incremental');
    },
    onSuccess: () => setAsking(false),
  });
  if (!repo.meaning_available && !repo.meaning) return null;
  return (
    <div className="text-sm">
      <button
        type="button"
        role="switch"
        aria-checked={repo.meaning}
        disabled={disabled || change.isPending}
        onClick={() => { change.reset(); if (repo.meaning) change.mutate(false); else setAsking(true); }}
        className="flex min-h-9 items-center gap-2 rounded-lg font-medium disabled:opacity-50"
      >
        <span className={cn('relative h-5 w-9 rounded-full transition-colors', repo.meaning ? 'bg-success' : 'bg-input')} aria-hidden>
          <span className={cn('absolute top-0.5 left-0.5 size-4 rounded-full bg-white transition-transform', repo.meaning && 'translate-x-4')} />
        </span>
        <Brain className="size-4" aria-hidden /> Search by meaning
      </button>
      {repo.meaning && repo.meaning_note && <p className="mt-1 text-[13px] text-warning">{repo.meaning_note}</p>}
      {change.error && !asking && <ErrorNotice message={change.error.message} />}
      <Dialog open={asking} onOpenChange={setAsking}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>Send code of {repo.name} to Voyage AI?</DialogTitle>
            <DialogDescription>Search by meaning finds code that uses other words than your task. It needs a service outside this computer.</DialogDescription>
          </DialogHeader>
          <ul className="list-disc space-y-1.5 pl-5 text-sm">
            <li>The code of this repository is sent to Voyage AI, a company in the USA, now and after every change.</li>
            <li>Tasks that you enter under Context are sent too.</li>
            <li>Voyage may keep code and train on it, unless the owner of the key opted out in the Voyage dashboard.</li>
            <li>It uses the key of this server, up to its monthly limit.</li>
          </ul>
          {repo.private && <p className="rounded-xl bg-[#fff0c9] p-3 text-sm font-medium">This repository is private. Make sure that you may share its code.</p>}
          {change.error && <ErrorNotice message={change.error.message} />}
          <DialogFooter>
            <Button variant="outline" onClick={() => setAsking(false)}>Keep it here</Button>
            <Button disabled={change.isPending} onClick={() => change.mutate(true)}>Send and turn on</Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  );
}
