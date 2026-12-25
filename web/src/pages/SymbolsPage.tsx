import { useEffect, useRef, useState } from 'react';
import { Link, useParams, useSearchParams } from 'react-router-dom';
import { api, type SearchResult, type Symbol, type SymbolDetail, type SymbolKind } from '../api/client';
import { useApp } from '../AppContext';
import { Icon } from '../components/Icon';
import {
  ConfidenceBadge,
  EmptyState,
  ErrorNotice,
  KindBadge,
  Spinner,
  formatLocation,
  formatNumber,
} from '../components/ui';

const kindFilters: Array<{ value: '' | SymbolKind; label: string }> = [
  { value: '', label: 'All kinds' },
  { value: 'function', label: 'Functions' },
  { value: 'method', label: 'Methods' },
  { value: 'class', label: 'Classes' },
  { value: 'type', label: 'Types' },
];

const reasonLabels: Record<string, string> = {
  exact_symbol_name: 'exact name',
  symbol_name_prefix: 'name prefix',
  symbol_name: 'name match',
  qualified_name: 'qualified name',
  full_text: 'full-text match',
  signature_or_doc_match: 'signature / doc',
};

function matchReasonLabel(reason: string): string {
  return reasonLabels[reason] ?? reason.replace(/_/g, ' ');
}

function normalizedImportLabel(rawPath: string, importedName?: string, alias?: string): string {
  let label = importedName ? `${rawPath}.${importedName}` : rawPath;
  if (alias && alias !== importedName && alias !== '*') {
    label += ` as ${alias}`;
  }
  return label;
}

export function SymbolsPage() {
  const { repoId: repoParam } = useParams();
  const repoId = Number(repoParam);
  const { repos, reposLoaded, refreshTick } = useApp();
  const repo = repos.find((item) => item.id === repoId);
  const [searchParams, setSearchParams] = useSearchParams();

  const selectedId = Number(searchParams.get('symbol')) || null;
  const initialQuery = searchParams.get('q') ?? '';
  const initialKind = (searchParams.get('kind') as '' | SymbolKind) || '';

  const [query, setQuery] = useState(initialQuery);
  const [debouncedQuery, setDebouncedQuery] = useState(initialQuery.trim());
  const [kind, setKind] = useState<'' | SymbolKind>(initialKind);
  const [results, setResults] = useState<SearchResult[]>([]);
  const [total, setTotal] = useState(0);
  const [nextCursor, setNextCursor] = useState('');
  const [loading, setLoading] = useState(true);
  const [loadingMore, setLoadingMore] = useState(false);
  const [error, setError] = useState('');

  const [detail, setDetail] = useState<SymbolDetail | null>(null);
  const [detailLoading, setDetailLoading] = useState(false);
  const [detailError, setDetailError] = useState('');
  const detailRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    const timer = window.setTimeout(() => setDebouncedQuery(query.trim()), 300);
    return () => window.clearTimeout(timer);
  }, [query]);

  useEffect(() => {
    setSearchParams(
      (prev) => {
        const next = new URLSearchParams(prev);
        if (debouncedQuery) next.set('q', debouncedQuery);
        else next.delete('q');
        if (kind) next.set('kind', kind);
        else next.delete('kind');
        return next;
      },
      { replace: true },
    );
  }, [debouncedQuery, kind, setSearchParams]);

  const indexedAt = repo?.indexed_at;

  useEffect(() => {
    if (!Number.isFinite(repoId) || repoId <= 0) return;
    let cancelled = false;
    setLoading(true);
    setError('');
    (async () => {
      try {
        if (debouncedQuery) {
          const payload = await api.search(repoId, debouncedQuery, 50);
          if (cancelled) return;
          const filtered = kind ? payload.results.filter((item) => item.symbol.kind === kind) : payload.results;
          setResults(filtered);
          setNextCursor('');
          setTotal(filtered.length);
        } else {
          const payload = await api.getSymbols(repoId, { kind: kind || undefined, limit: 50 });
          if (cancelled) return;
          setResults(
            payload.symbols.map((symbol) => ({
              symbol,
              score: 0,
              match_reason: '',
              snippet: symbol.doc || symbol.signature,
            })),
          );
          setNextCursor(payload.next_cursor ?? '');
          setTotal(payload.total);
        }
      } catch (err) {
        if (!cancelled) setError(err instanceof Error ? err.message : 'Could not load symbols.');
      } finally {
        if (!cancelled) setLoading(false);
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [repoId, debouncedQuery, kind, refreshTick, indexedAt]);

  useEffect(() => {
    if (!selectedId) {
      setDetail(null);
      setDetailError('');
      setDetailLoading(false);
      return;
    }
    let cancelled = false;
    setDetailLoading(true);
    setDetailError('');
    api
      .getSymbol(selectedId)
      .then((payload) => {
        if (cancelled) return;
        if (payload.symbol.repo_id && payload.symbol.repo_id !== repoId) {
          setDetail(null);
          setDetailError('That symbol belongs to a different repository.');
          return;
        }
        setDetail(payload);
      })
      .catch((err) => {
        if (!cancelled) {
          setDetail(null);
          setDetailError(err instanceof Error ? err.message : 'Could not load symbol details.');
        }
      })
      .finally(() => {
        if (!cancelled) setDetailLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [selectedId, repoId, refreshTick]);

  const selectSymbol = (id: number | null) => {
    setSearchParams(
      (prev) => {
        const next = new URLSearchParams(prev);
        if (id) next.set('symbol', String(id));
        else next.delete('symbol');
        return next;
      },
      { replace: false },
    );
    if (id && window.innerWidth < 980) {
      window.setTimeout(() => detailRef.current?.scrollIntoView({ behavior: 'smooth', block: 'start' }), 80);
    }
  };

  const loadMore = async () => {
    if (!nextCursor || loadingMore) return;
    setLoadingMore(true);
    try {
      const payload = await api.getSymbols(repoId, { kind: kind || undefined, limit: 50, cursor: nextCursor });
      setResults((prev) => [
        ...prev,
        ...payload.symbols.map((symbol) => ({
          symbol,
          score: 0,
          match_reason: '',
          snippet: symbol.doc || symbol.signature,
        })),
      ]);
      setNextCursor(payload.next_cursor ?? '');
      setTotal(payload.total);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Could not load more symbols.');
    } finally {
      setLoadingMore(false);
    }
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

  const emptyRepo = repo && repo.files === 0 && !loading;

  return (
    <div className="page workspace-page">
      <header className="page-head">
        <div>
          <div className="eyebrow">
            Workspace <span className="eyebrow-sep">/</span> {repo?.name ?? 'loading…'}
          </div>
          <h1>Symbols &amp; search</h1>
          <p className="page-lede">
            Find functions, methods, classes and types. Open any symbol to see its signature, callers,
            callees and imports with confidence labels.
          </p>
        </div>
        <div className="page-head-actions">
          <Link to={`/repo/${repoId}/graph`} className="btn btn-outline btn-sm">
            <Icon name="graph" size={15} />
            Open graph
          </Link>
        </div>
      </header>

      <div className="symbols-layout">
        <section className="symbols-browser" aria-label="Symbol browser">
          <div className="search-panel">
            <div className="search-input-wrap">
              <Icon name="search" size={19} />
              <label htmlFor="symbol-search" className="sr-only">
                Search symbols
              </label>
              <input
                id="symbol-search"
                type="search"
                placeholder="Search functions, signatures, docs…"
                value={query}
                onChange={(event) => setQuery(event.target.value)}
                autoComplete="off"
                spellCheck={false}
              />
              {query && (
                <button
                  type="button"
                  className="search-clear"
                  onClick={() => setQuery('')}
                  aria-label="Clear search"
                >
                  <Icon name="close" size={15} />
                </button>
              )}
            </div>
            <div className="filter-row" role="group" aria-label="Filter by symbol kind">
              {kindFilters.map((filter) => (
                <button
                  key={filter.value || 'all'}
                  type="button"
                  className={`filter-chip ${kind === filter.value ? 'active' : ''}`}
                  onClick={() => setKind(filter.value)}
                  aria-pressed={kind === filter.value}
                >
                  {filter.label}
                </button>
              ))}
            </div>
            <div className="result-summary" aria-live="polite">
              {loading ? (
                <span>Looking through the index…</span>
              ) : debouncedQuery ? (
                <span>
                  <strong>{formatNumber(total)}</strong> {total === 1 ? 'match' : 'matches'} for “
                  {debouncedQuery}”{kind ? ` in ${kind}s` : ''}
                </span>
              ) : (
                <span>
                  <strong>{formatNumber(total)}</strong> indexed {total === 1 ? 'symbol' : 'symbols'}
                  {kind ? ` · ${kind}s only` : ''}
                </span>
              )}
            </div>
          </div>

          {error && <ErrorNotice message={error} />}

          {loading ? (
            <div className="loading-panel">
              <Spinner label="Loading symbols…" />
            </div>
          ) : emptyRepo ? (
            <EmptyState icon="repos" title="No symbols indexed yet">
              <p>
                This repository has not been indexed, or the last scan found no supported files. Run a
                re-index from the sidebar or repository page.
              </p>
            </EmptyState>
          ) : results.length === 0 ? (
            <EmptyState icon="search" title={debouncedQuery ? 'No matching symbols' : 'No symbols of this kind'}>
              <p>
                {debouncedQuery
                  ? 'Try a shorter identifier, a partial name, or clear the kind filter. Search covers names, qualified names, signatures and docstrings.'
                  : 'Choose a different kind filter or run a re-index if the code changed recently.'}
              </p>
            </EmptyState>
          ) : (
            <>
              <div className="symbol-list">
                {results.map((result) => {
                  const symbol = result.symbol;
                  const selected = selectedId === symbol.id;
                  return (
                    <button
                      key={symbol.id}
                      type="button"
                      className={`symbol-row ${selected ? 'selected' : ''}`}
                      onClick={() => selectSymbol(symbol.id)}
                      aria-pressed={selected}
                    >
                      <div className="symbol-row-top">
                        <KindBadge kind={symbol.kind} />
                        <span className="symbol-name">{symbol.name}</span>
                        {result.match_reason && (
                          <span className="match-reason">{matchReasonLabel(result.match_reason)}</span>
                        )}
                        <Icon name="arrowRight" size={15} className="row-chevron" />
                      </div>
                      <div className="symbol-qn mono">{symbol.qualified_name}</div>
                      {result.snippet && <p className="symbol-snippet">{result.snippet}</p>}
                      <div className="symbol-loc mono">
                        <Icon name="code" size={13} />
                        {formatLocation(symbol.file, symbol.start_line)}
                      </div>
                    </button>
                  );
                })}
              </div>
              {nextCursor && (
                <div className="load-more-row">
                  <button
                    type="button"
                    className="btn btn-outline btn-sm"
                    onClick={() => void loadMore()}
                    disabled={loadingMore}
                  >
                    {loadingMore ? <Spinner label="Loading…" /> : 'Load more symbols'}
                  </button>
                </div>
              )}
            </>
          )}
        </section>

        <aside className="detail-panel" ref={detailRef} aria-label="Symbol details">
          {!selectedId ? (
            <div className="detail-placeholder">
              <div className="placeholder-glyph">
                <Icon name="code" size={26} />
              </div>
              <h3>Pick a symbol to inspect</h3>
              <p>
                Its signature, source location, callers, callees and imports will appear here. Every
                relationship shows whether it was confirmed by static analysis or remains uncertain.
              </p>
              <div className="placeholder-legend">
                <ConfidenceBadge confidence="confirmed" />
                <span>resolved to a single local symbol</span>
                <ConfidenceBadge confidence="uncertain" />
                <span>plausible match — review manually</span>
              </div>
            </div>
          ) : detailLoading ? (
            <div className="loading-panel detail-loading">
              <Spinner label="Loading symbol…" />
            </div>
          ) : detailError ? (
            <ErrorNotice message={detailError} />
          ) : detail ? (
            <SymbolDetailPanel detail={detail} repoId={repoId} onSelect={selectSymbol} onClose={() => selectSymbol(null)} />
          ) : null}
        </aside>
      </div>
    </div>
  );
}

function SymbolDetailPanel({
  detail,
  repoId,
  onSelect,
  onClose,
}: {
  detail: SymbolDetail;
  repoId: number;
  onSelect: (id: number) => void;
  onClose: () => void;
}) {
  const { symbol } = detail;
  const [showAllCallers, setShowAllCallers] = useState(false);
  const [showAllCallees, setShowAllCallees] = useState(false);
  const callers = showAllCallers ? detail.callers : detail.callers.slice(0, 8);
  const callees = showAllCallees ? detail.callees : detail.callees.slice(0, 8);

  return (
    <div className="detail-card">
      <div className="detail-top">
        <div className="detail-badges">
          <KindBadge kind={symbol.kind} />
          {symbol.language && <span className="lang-chip subtle">{symbol.language === 'python' ? 'Python' : 'Go'}</span>}
        </div>
        <button type="button" className="icon-btn" onClick={onClose} aria-label="Close symbol details">
          <Icon name="close" size={17} />
        </button>
      </div>
      <h2 className="detail-name">{symbol.name}</h2>
      <div className="detail-qn mono">{symbol.qualified_name}</div>
      <div className="detail-loc mono">
        <Icon name="code" size={14} />
        {formatLocation(symbol.file, symbol.start_line)}
        {symbol.end_line && symbol.end_line !== symbol.start_line ? `–${symbol.end_line}` : ''}
      </div>

      <div className="detail-actions">
        <Link to={`/repo/${repoId}/graph?symbol=${symbol.id}`} className="btn btn-primary btn-sm">
          <Icon name="graph" size={15} />
          View in graph
        </Link>
        <Link to={`/repo/${repoId}/impact?symbol=${symbol.id}`} className="btn btn-outline btn-sm">
          <Icon name="impact" size={15} />
          Analyze impact
        </Link>
      </div>

      <div className="detail-section">
        <div className="detail-label">Signature</div>
        <pre className="signature-block">
          <code>{symbol.signature || symbol.name}</code>
        </pre>
        {symbol.doc && <p className="detail-doc">{symbol.doc}</p>}
      </div>

      <div className="detail-section">
        <div className="detail-section-head">
          <h3>
            Callers <span className="count-badge">{detail.callers.length}</span>
          </h3>
          <span className="detail-hint">who depends on this</span>
        </div>
        {detail.callers.length === 0 ? (
          <p className="detail-empty">No callers found in the indexed files.</p>
        ) : (
          <div className="related-list">
            {callers.map((related, index) => (
              <button
                key={`${related.symbol.id}-${related.call_line}-${index}`}
                type="button"
                className="related-row"
                onClick={() => onSelect(related.symbol.id)}
              >
                <span className="related-main">
                  <span className="related-name">{related.symbol.name}</span>
                  <span className="related-loc mono">{formatLocation(related.file, related.line)}</span>
                </span>
                <ConfidenceBadge confidence={related.confidence} compact />
              </button>
            ))}
            {detail.callers.length > 8 && (
              <button type="button" className="text-link" onClick={() => setShowAllCallers((v) => !v)}>
                {showAllCallers ? 'Show fewer callers' : `Show all ${detail.callers.length} callers`}
              </button>
            )}
          </div>
        )}
      </div>

      <div className="detail-section">
        <div className="detail-section-head">
          <h3>
            Callees <span className="count-badge">{detail.callees.length}</span>
          </h3>
          <span className="detail-hint">what this calls</span>
        </div>
        {detail.callees.length === 0 ? (
          <p className="detail-empty">No resolved callees. External or ambiguous calls are left unlinked.</p>
        ) : (
          <div className="related-list">
            {callees.map((related, index) => (
              <button
                key={`${related.symbol.id}-${related.call_line}-${index}`}
                type="button"
                className="related-row"
                onClick={() => onSelect(related.symbol.id)}
              >
                <span className="related-main">
                  <span className="related-name">{related.symbol.name}</span>
                  <span className="related-loc mono">{formatLocation(related.file, related.line)}</span>
                </span>
                <ConfidenceBadge confidence={related.confidence} compact />
              </button>
            ))}
            {detail.callees.length > 8 && (
              <button type="button" className="text-link" onClick={() => setShowAllCallees((v) => !v)}>
                {showAllCallees ? 'Show fewer callees' : `Show all ${detail.callees.length} callees`}
              </button>
            )}
          </div>
        )}
      </div>

      {detail.imports.length > 0 && (
        <div className="detail-section">
          <div className="detail-section-head">
            <h3>
              Imports <span className="count-badge">{detail.imports.length}</span>
            </h3>
            <span className="detail-hint">file dependencies</span>
          </div>
          <div className="import-list">
            {detail.imports.map((imp, index) => (
              <div className="import-row mono" key={`${imp.raw_path}-${imp.line}-${index}`}>
                <span>{normalizedImportLabel(imp.raw_path, imp.imported_name, imp.alias)}</span>
                <span className={`import-status ${imp.resolved_file_id ? 'resolved' : ''}`}>
                  {imp.resolved_file_id ? 'local' : 'external'}
                </span>
              </div>
            ))}
          </div>
        </div>
      )}
    </div>
  );
}
