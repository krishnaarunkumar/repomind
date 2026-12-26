import { cn } from 'cn';
import { CircleCheck, CircleHelp, TriangleAlert } from 'lucide-react';
import { Link } from 'react-router-dom';
import type { ImpactCallSite, ImpactReport } from '@/api/client';
import { ConfidenceBadge, formatLocation } from '@/components/legacy';

const reasons: Record<string, string> = {
  unknown_receiver_type: 'receiver type unknown',
  interface_dispatch: 'interface call, target chosen at run time',
  function_value: 'calls a function held in a variable',
  not_declared_on_receiver: 'not declared on the receiver',
  target_not_found: 'no matching declaration indexed',
  multiple_declarations: 'declared more than once',
};

/** States what the result does and does not prove. It is never a green light. */
export function ImpactOutcomeNotice({ report }: { report: ImpactReport }) {
  const downstream = report.direction === 'downstream';
  const { icon: Icon, tone, title } = {
    found: {
      icon: CircleCheck,
      tone: 'text-info',
      title: downstream ? 'Confirmed callers found' : 'Confirmed dependencies found',
    },
    possible: { icon: TriangleAlert, tone: 'text-warning', title: 'No confirmed impact, but some calls may be affected' },
    none_found: {
      icon: CircleHelp,
      tone: 'text-warning',
      title: downstream ? 'No callers detected. This does not mean the change is safe' : 'No dependencies detected',
    },
  }[report.outcome];
  return (
    <section role="status" className="flex gap-3 rounded-lg border bg-card p-4">
      <Icon className={cn('mt-0.5 size-4 shrink-0', tone)} aria-hidden />
      <div className="min-w-0 text-sm">
        <p className="font-medium">{title}</p>
        <ul className="mt-1.5 space-y-1 text-[13px] text-muted-foreground">
          {report.limitations.map((text) => (
            <li key={text}>{text}</li>
          ))}
        </ul>
      </div>
    </section>
  );
}

export function CallSiteSection({
  title,
  description,
  calls,
  total,
  repoId,
}: {
  title: string;
  description: string;
  calls: ImpactCallSite[];
  total: number;
  repoId: number;
}) {
  return (
    <section className="impact-section">
      <h2 className="text-base font-semibold">
        {title}
        <span className="count-badge">{total}</span>
      </h2>
      <p className="mt-1 mb-3 text-[13px] text-muted-foreground">{description}</p>
      <ul className="divide-y rounded-lg border">
        {calls.map((call) => (
          <li key={`${call.file}:${call.line}:${call.col}`} className="flex flex-wrap items-center gap-x-3 gap-y-1 px-3 py-2 text-[13px]">
            <code className="font-mono font-medium">{call.callee}()</code>
            <span className="text-muted-foreground">
              {call.caller ? (
                <>
                  in{' '}
                  <Link className="text-foreground hover:underline" to={`/repo/${repoId}/symbols?symbol=${call.caller.symbol_id}`}>
                    {call.caller.qualified_name}
                  </Link>
                </>
              ) : (
                'at file level'
              )}
            </span>
            {call.confidence ? (
              <ConfidenceBadge confidence={call.confidence} compact />
            ) : (
              <span className="text-warning">{reasons[call.reason] ?? call.reason.replace(/_/g, ' ')}</span>
            )}
            <span className="ml-auto font-mono text-[12px] text-muted-foreground">{formatLocation(call.file, call.line)}</span>
          </li>
        ))}
      </ul>
    </section>
  );
}
