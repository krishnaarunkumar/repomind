import { useEffect, useState, type ReactNode } from 'react';
import { Link, useParams, useSearchParams } from 'react-router-dom';
import {
  api,
  type ImpactItem,
  type ImpactPathNode,
  type ImpactReport,
  type SymbolDetail,
} from '../api/client';
import { CallSiteSection, ImpactOutcomeNotice } from '../components/impact/ImpactEvidence';
import { RelatedTests } from '../components/impact/RelatedTests';
import { useApp } from '../AppContext';
import { Icon } from '../components/Icon';
import { SymbolPicker } from '../components/SymbolPicker';
import {
  ConfidenceBadge,
  EmptyState,
  ErrorNotice,
  KindBadge,
  Metric,
  Spinner,
  formatLocation,
  formatNumber,
} from '../components/legacy';

function prettyReason(reason?: string): string {
  if (!reason) return 'static analysis';
  const labels: Record<string, string> = {
    same_package_call: 'same package call',
    same_module_call: 'same module call',
    same_class_call: 'same class call',
    same_type_call: 'same type call',
    imported_call: 'imported call',
    dot_import_call: 'dot-import call',
    star_import_call: 'star-import call',
    type_checked_call: 'type-checked call',
    class_method_call: 'class method call',
    unique_name_match: 'unique name match',
    unique_method_name: 'unique method name',
    declared_base: 'extends or implements this type',
    embedded_type: 'embeds this type',
    method_set_match: 'has all methods of this interface',
    interface_method_call: 'call through the interface',
    implementing_method: 'may run behind an interface',
  };
  return labels[reason] ?? reason.replace(/_/g, ' ');
}

function PathTrail({ path, repoId }: { path: ImpactPathNode[]; repoId: number }) {
  if (!path || path.length === 0) return null;
  return (
    <div className="path-trail" aria-label="Propagation path">
      {path.map((node, index) => (
        <span className="path-step" key={`${node.symbol_id}-${index}`}>
          {index > 0 && (
            <span className="path-arrow" aria-hidden="true">
              <Icon name="arrowRight" size={13} />
            </span>
          )}
          <Link
            to={`/repo/${repoId}/symbols?symbol=${node.symbol_id}`}
            className={`path-node ${index === 0 ? 'origin' : ''} ${index === path.length - 1 ? 'destination' : ''}`}
            title={`${node.qualified_name} · ${node.file}:${node.line}`}
          >
            <span className="path-node-name">{node.qualified_name.split('.').slice(-1)[0]}</span>
            <span className="path-node-file mono">{node.file}:{node.line}</span>
          </Link>
        </span>
      ))}
    </div>
  );
}

function ImpactItemCard({
  item,
  repoId,
  onTrace,
}: {
  item: ImpactItem;
  repoId: number;
  onTrace: (symbolId: string) => void;
}) {
  return (
    <article className="impact-item">
      <div className="impact-item-head">
        <div className="impact-item-title">
          <KindBadge kind={item.symbol.kind} />
          <Link to={`/repo/${repoId}/symbols?symbol=${item.symbol.id}`} className="impact-name">
            {item.symbol.name}
          </Link>
          <span className="hop-chip">{item.distance} {item.distance === 1 ? 'hop' : 'hops'}</span>
        </div>
        <span className="impact-item-loc mono">{formatLocation(item.file, item.line)}</span>
      </div>
      <PathTrail path={item.path} repoId={repoId} />
      <div className="impact-item-foot">
        <span className="impact-reason">via {prettyReason(item.reason)}</span>
        <button type="button" className="text-link" onClick={() => onTrace(item.symbol.id)}>
          Trace from here
          <Icon name="arrowRight" size={13} />
        </button>
      </div>
    </article>
  );
}

function SideCard({ children, tone = 'plain' }: { children: ReactNode; tone?: 'plain' | 'amber' }) {
  return <section className={`impact-side-card ${tone === 'amber' ? 'amber' : ''}`}>{children}</section>;
}

export function ImpactPage() {
  const { repoId: repoParam } = useParams();
  const repoId = Number(repoParam);
  const { repos, reposLoaded } = useApp();
  const repo = repos.find((item) => item.id === repoId);
  const [searchParams, setSearchParams] = useSearchParams();

  const symbolId = searchParams.get('symbol') ?? '';
  const directionParam = searchParams.get('direction');
  const direction = directionParam === 'upstream' ? 'upstream' : 'downstream';
  const rawDepth = Number(searchParams.get('depth') || 5);
  const depth = Number.isFinite(rawDepth) ? Math.min(12, Math.max(1, rawDepth)) : 5;

  const [selectedLabel, setSelectedLabel] = useState('');
  const [report, setReport] = useState<ImpactReport | null>(null);
  const [targetDetail, setTargetDetail] = useState<SymbolDetail | null>(null);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState('');

  const revisionId = repo?.revision?.id;

  useEffect(() => {
    if (!symbolId) {
      setSelectedLabel('');
      setReport(null);
      setTargetDetail(null);
      setError('');
      setLoading(false);
    }
  }, [symbolId]);

  useEffect(() => {
    if (!symbolId || !Number.isFinite(repoId)) return;
    let cancelled = false;
    setLoading(true);
    setError('');
    Promise.all([api.getImpact(repoId, symbolId, direction, depth), api.getSymbol(repoId, symbolId)])
      .then(([impact, detail]) => {
        if (cancelled) return;
        setReport(impact);
        setTargetDetail(detail);
        setSelectedLabel(detail.symbol.qualified_name);
      })
      .catch((err) => {
        if (cancelled) return;
        setReport(null);
        setTargetDetail(null);
        setError(err instanceof Error ? err.message : 'Could not analyze impact.');
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [repoId, symbolId, direction, depth, revisionId]);

  const updateParams = (patch: Record<string, string | null>) => {
    setSearchParams(
      (prev) => {
        const next = new URLSearchParams(prev);
        for (const [key, value] of Object.entries(patch)) {
          if (value === null || value === '') next.delete(key);
          else next.set(key, value);
        }
        return next;
      },
      { replace: false },
    );
  };

  const traceFrom = (id: string) => {
    updateParams({ symbol: id });
    window.scrollTo({ top: 0, behavior: 'smooth' });
  };

  if (reposLoaded && !repo) {
    return (
      <div className="page narrow-page">
        <EmptyState icon="repos" title="Repository not found">
          <p>It may have been removed from RepoMind. Return to the repository library to pick another.</p>
          <Link to="/" className="btn btn-primary btn-sm">
            Back to repositories
          </Link>
        </EmptyState>
      </div>
    );
  }

  const targetSymbol = targetDetail?.symbol;
  const currentLabel = selectedLabel || report?.target?.qualified_name;

  return (
    <div className="page workspace-page">
      <header className="page-head">
        <div>
          <h1>Impact analysis</h1>
          <p className="page-lede">
            Pick a symbol and ask what changes around it. Confirmed callers and transitive dependents
            are listed separately from paths that rely on a probable edge.
          </p>
        </div>
        <div className="page-head-actions">
          {symbolId && (
            <Link to={`/repo/${repoId}/graph?symbol=${symbolId}`} className="btn btn-outline btn-sm">
              <Icon name="graph" size={15} />
              View in graph
            </Link>
          )}
        </div>
      </header>

      <section className="impact-controls" aria-label="Impact analysis controls">
        <div className="control-field grow">
          <span className="control-label">Target symbol</span>
          <SymbolPicker
            repoId={repoId}
            currentLabel={currentLabel}
            onSelect={(symbol) => {
              setSelectedLabel(symbol.qualified_name);
              updateParams({ symbol: symbol.id });
            }}
            onClear={() => updateParams({ symbol: null })}
            placeholder="Choose the symbol you plan to change…"
          />
        </div>
        <div className="control-field direction-field">
          <span className="control-label">Direction</span>
          <div className="direction-toggle" role="group" aria-label="Impact direction">
            <button
              type="button"
              className={direction === 'downstream' ? 'active' : ''}
              onClick={() => updateParams({ direction: null })}
              aria-pressed={direction === 'downstream'}
            >
              <span className="direction-title">
                <Icon name="arrowRight" size={14} />
                Callers affected
              </span>
              <span className="direction-sub">If I change this, who breaks?</span>
            </button>
            <button
              type="button"
              className={direction === 'upstream' ? 'active' : ''}
              onClick={() => updateParams({ direction: 'upstream' })}
              aria-pressed={direction === 'upstream'}
            >
              <span className="direction-title">
                <Icon name="layers" size={14} />
                Dependencies
              </span>
              <span className="direction-sub">What does this symbol rely on?</span>
            </button>
          </div>
        </div>
        <div className="control-group depth-group">
          <label className="control-label" htmlFor="impact-depth">
            Max depth
          </label>
          <select
            id="impact-depth"
            className="select-control"
            value={depth}
            onChange={(event) => updateParams({ depth: event.target.value === '5' ? null : event.target.value })}
          >
            {[1, 2, 3, 5, 8].map((value) => (
              <option key={value} value={value}>
                {value} {value === 1 ? 'hop' : 'hops'}
              </option>
            ))}
          </select>
        </div>
      </section>

      {error && <ErrorNotice message={error} />}

      {!symbolId ? (
        <EmptyState icon="impact" title="Choose a symbol to analyze">
          <p>
            Ask what happens if you change a function, method, class or type. RepoMind walks the call
            graph in deterministic shortest-path order and labels every step.
          </p>
          <div className="impact-empty-examples">
            <span>
              <strong>Callers affected</strong> reverse-traverses incoming calls to find dependents.
            </span>
            <span>
              <strong>Dependencies</strong> follows outgoing calls to show what the target relies on.
            </span>
          </div>
        </EmptyState>
      ) : loading ? (
        <div className="loading-panel">
          <Spinner label="Tracing relationships…" />
        </div>
      ) : report ? (
        <>
          <section className="impact-target-card">
            <div className="impact-target-main">
              <div className="eyebrow">Change target</div>
              <div className="impact-target-title">
                {targetSymbol && <KindBadge kind={targetSymbol.kind} />}
                <h2>{targetSymbol?.name ?? report.target?.qualified_name.split('.').slice(-1)[0]}</h2>
              </div>
              <div className="detail-qn mono">{report.target?.qualified_name}</div>
              <div className="detail-loc mono">
                <Icon name="code" size={14} />
                {report.target && formatLocation(report.target.file, report.target.line)}
              </div>
              {targetSymbol?.signature && (
                <pre className="signature-block compact">
                  <code>{targetSymbol.signature}</code>
                </pre>
              )}
            </div>
            <div className="impact-target-actions">
              <Link to={`/repo/${repoId}/symbols?symbol=${symbolId}`} className="btn btn-outline btn-sm">
                Open symbol
                <Icon name="arrowUpRight" size={14} />
              </Link>
              <Link to={`/repo/${repoId}/graph?symbol=${symbolId}`} className="btn btn-primary btn-sm">
                <Icon name="graph" size={15} />
                Explore graph
              </Link>
            </div>
          </section>

          <section className="impact-summary" aria-label="Impact summary">
            <Metric
              value={formatNumber(report.direct.length)}
              label="Direct impact"
              hint={direction === 'downstream' ? 'callers one hop away' : 'callees one hop away'}
              tone="accent"
            />
            <Metric
              value={formatNumber(report.transitive.length)}
              label="Transitive impact"
              hint="confirmed paths beyond one hop"
              tone="teal"
            />
            <Metric
              value={formatNumber(report.probable_paths.length)}
              label="Probable paths"
              hint="need manual review"
            />
            <Metric
              value={formatNumber(report.scanned_nodes)}
              label="Symbols reached"
              hint={`within ${report.max_depth} ${report.max_depth === 1 ? 'hop' : 'hops'}`}
            />
          </section>

          <ImpactOutcomeNotice report={report} />

          <div className="impact-grid">
            <div className="impact-main">
              <section className="impact-section">
                <div className="impact-section-head">
                  <div>
                    
                    <h2>
                      Direct {direction === 'downstream' ? 'callers' : 'dependencies'}
                      <span className="count-badge">{report.direct.length}</span>
                    </h2>
                  </div>
                  <ConfidenceBadge confidence="confirmed" />
                </div>
                {report.direct.length === 0 ? (
                  <div className="impact-empty-row">
                    <Icon name="info" size={16} />
                    <span>
                      {direction === 'downstream'
                        ? 'No confirmed direct callers were found for this symbol.'
                        : 'No confirmed outgoing calls were found for this symbol.'}
                    </span>
                  </div>
                ) : (
                  <div className="impact-list">
                    {report.direct.map((item) => (
                      <ImpactItemCard key={`direct-${item.symbol.id}`} item={item} repoId={repoId} onTrace={traceFrom} />
                    ))}
                  </div>
                )}
              </section>

              <section className="impact-section">
                <div className="impact-section-head">
                  <div>
                    
                    <h2>
                      Transitive impact
                      <span className="count-badge">{report.transitive.length}</span>
                    </h2>
                  </div>
                  <ConfidenceBadge confidence="confirmed" />
                </div>
                {report.transitive.length === 0 ? (
                  <div className="impact-empty-row">
                    <Icon name="info" size={16} />
                    <span>
                      No further confirmed symbols were reached within {report.max_depth}{' '}
                      {report.max_depth === 1 ? 'hop' : 'hops'}.
                    </span>
                  </div>
                ) : (
                  <div className="impact-list">
                    {report.transitive.map((item) => (
                      <ImpactItemCard
                        key={`transitive-${item.symbol.id}`}
                        item={item}
                        repoId={repoId}
                        onTrace={traceFrom}
                      />
                    ))}
                  </div>
                )}
              </section>

              {report.file_scope_callers.length > 0 && (
                <CallSiteSection
                  title="Runs when a file loads"
                  description="Calls outside any function, such as module start-up code and package initialisers."
                  calls={report.file_scope_callers}
                  total={report.file_scope_callers.length}
                  repoId={repoId}
                />
              )}
              {report.unresolved_total > 0 && (
                <CallSiteSection
                  title={direction === 'downstream' ? 'Calls that may reach this' : 'Calls that could not be resolved'}
                  description={
                    direction === 'downstream'
                      ? 'These share a name with the target or a confirmed result, but their receiver is unknown. Check them before you change anything.'
                      : 'RepoMind could not tell what these calls lead to.'
                  }
                  calls={report.unresolved_calls}
                  total={report.unresolved_total}
                  repoId={repoId}
                />
              )}
            </div>

            <aside className="impact-aside">
              {direction === 'downstream' && <RelatedTests report={report} repoId={repoId} />}
              <SideCard tone="amber">
                <div className="impact-side-head">
                  <div className="side-card-icon amber">
                    <Icon name="alert" size={18} />
                  </div>
                  <div>
                    
                    <h2>
                      Probable paths
                      <span className="count-badge">{report.probable_paths.length}</span>
                    </h2>
                  </div>
                </div>
                <p className="side-card-copy">
                  These symbols are only reachable through at least one probable edge: typically a
                  plausible unique-name match. They are excluded from the confirmed counts above.
                </p>
                {report.probable_paths.length === 0 ? (
                  <div className="impact-empty-row calm">
                    <Icon name="check" size={16} />
                    <span>No extra symbols were reached through probable edges.</span>
                  </div>
                ) : (
                  <div className="impact-list probable-list">
                    {report.probable_paths.map((item) => (
                      <ImpactItemCard
                        key={`probable-${item.symbol.id}`}
                        item={item}
                        repoId={repoId}
                        onTrace={traceFrom}
                      />
                    ))}
                  </div>
                )}
                <div className="probable-legend">
                  <ConfidenceBadge confidence="probable" />
                  <span>Verify the source line before acting on these paths.</span>
                </div>
              </SideCard>

              <SideCard>
                <div className="impact-side-head">
                  <div className="side-card-icon">
                    <Icon name="layers" size={18} />
                  </div>
                  <div>
                    
                    <h2>How this was computed</h2>
                  </div>
                </div>
                <ul className="method-list">
                  <li>
                    <strong>Deterministic shortest paths.</strong> Breadth-first traversal; ties break by
                    file, line and symbol ID.
                  </li>
                  <li>
                    <strong>Direction-aware.</strong>{' '}
                    {direction === 'downstream'
                      ? 'Incoming call edges are followed backwards to find dependents.'
                      : 'Outgoing call edges are followed forwards to find dependencies.'}
                  </li>
                  <li>
                    <strong>Unconfirmed stays separate.</strong> A probable edge never promotes a
                    symbol into the confirmed impact counts.
                  </li>
                  <li>
                    <strong>Gaps are shown.</strong> Calls that cannot be linked are listed as unresolved
                    instead of being attached to a guess.
                  </li>
                </ul>
              </SideCard>
            </aside>
          </div>

        </>
      ) : null}
    </div>
  );
}
