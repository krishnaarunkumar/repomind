import { FlaskConical } from 'lucide-react';
import { Link } from 'react-router-dom';
import type { ImpactReport } from '@/api/client';
import { ConfidenceBadge, formatLocation } from '@/components/legacy';

const shown = 40;

/** Tests from which calls lead to the change. What a test checks is not known, and the text says so. */
export function RelatedTests({ report, repoId }: { report: ImpactReport; repoId: number }) {
  const tests = report.related_tests.slice(0, shown);
  return (
    <section className="rounded-3xl bg-card p-5 shadow-sm" aria-labelledby="related-tests">
      <h2 id="related-tests" className="flex items-center gap-2 text-base font-semibold">
        <FlaskConical className="size-4 text-info" aria-hidden /> Related tests
        <span className="rounded-full bg-muted px-2 py-0.5 text-xs font-medium tabular-nums">{report.related_tests_total}</span>
      </h2>
      {tests.length === 0 ? (
        <p className="mt-2 text-sm text-muted-foreground">
          No test was found that leads here through calls. A test may still cover this code in another way.
        </p>
      ) : (
        <>
          <p className="mt-2 text-sm text-muted-foreground">Calls lead from these tests to the change. Run them first, the nearest is on top.</p>
          <ul className="mt-3 divide-y">
            {tests.map((test) => {
              const via = test.path.slice(1, test.symbol ? -1 : undefined);
              return (
                <li key={`${test.file}:${test.line}:${test.symbol?.id ?? ''}:${test.confidence}`} className="py-2.5 text-sm">
                  <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
                    {test.symbol ? (
                      <Link className="font-medium break-all hover:underline" to={`/repo/${repoId}/symbols?symbol=${test.symbol.id}`}>
                        {test.symbol.name}
                      </Link>
                    ) : (
                      <span className="font-medium">Test code in this file</span>
                    )}
                    <ConfidenceBadge confidence={test.confidence} compact />
                  </div>
                  <p className="mt-0.5 font-mono text-xs break-all text-muted-foreground">{formatLocation(test.file, test.line)}</p>
                  {via.length > 0 && (
                    <p className="mt-0.5 text-xs text-muted-foreground">through {via.map((node) => node.qualified_name.split(/[./:]/).pop()).reverse().join(' → ')}</p>
                  )}
                </li>
              );
            })}
          </ul>
          {report.related_tests_total > tests.length && (
            <p className="mt-2 text-xs text-muted-foreground">{report.related_tests_total - tests.length} more are not shown.</p>
          )}
        </>
      )}
    </section>
  );
}
