import { useEffect, useMemo, useRef, useState } from 'react';
import { Link, useParams, useSearchParams } from 'react-router-dom';
import cytoscape, {
  type Core,
  type ElementDefinition,
  type LayoutOptions,
  type NodeSingular,
} from 'cytoscape';
import { api, type GraphData, type SymbolDetail } from '../api/client';
import { prefersStill } from '../city/useSprings';
import { useApp } from '../AppContext';
import { Icon } from '../components/Icon';
import { SymbolPicker } from '../components/SymbolPicker';
import {
  ConfidenceBadge,
  EmptyState,
  ErrorNotice,
  KindBadge,
  Spinner,
  formatLocation,
  formatNumber,
} from '../components/legacy';

type LayoutName = 'cose' | 'breadthfirst' | 'concentric';
type ConfidenceFilter = 'all' | 'confirmed' | 'probable';

const graphStyles: cytoscape.StylesheetStyle[] = [
  {
    selector: 'node',
    style: {
      'background-color': '#3f93ff',
      'border-color': '#ffffff',
      'border-width': 2,
      shape: 'round-rectangle',
      width: 44,
      height: 30,
      label: 'data(label)',
      color: '#2a2347',
      'font-family': 'Inter Variable, sans-serif',
      'font-size': 13,
      'font-weight': 600,
      'text-valign': 'bottom',
      'text-halign': 'center',
      'text-margin-y': 7,
      'text-max-width': '130px',
      'text-wrap': 'ellipsis',
      'text-background-color': '#ffffff',
      'text-background-opacity': 0.75,
      'text-background-padding': '2px',
      'text-background-shape': 'roundrectangle',
      'overlay-opacity': 0,
    },
  },
  {
    selector: 'node[kind = "function"]',
    style: { 'background-color': '#3f93ff' },
  },
  {
    selector: 'node[kind = "method"]',
    style: { 'background-color': '#6fd6ae', shape: 'round-rectangle' },
  },
  {
    selector: 'node[kind = "class"]',
    style: { 'background-color': '#ff8a3d', shape: 'ellipse', width: 40, height: 34 },
  },
  {
    selector: 'node[kind = "interface"], node[kind = "struct"], node[kind = "enum"], node[kind = "type"]',
    style: { 'background-color': '#ffc93c', shape: 'diamond', width: 38, height: 38 },
  },
  {
    selector: 'node.root',
    style: {
      'border-color': '#2a2347',
      'border-width': 4,
      'underlay-color': '#ff3d6e',
      'underlay-opacity': 0.13,
      'underlay-padding': 8,
    },
  },
  {
    selector: 'node.selected',
    style: {
      'border-color': '#d92058',
      'border-width': 3.5,
      'underlay-color': '#d92058',
      'underlay-opacity': 0.35,
      'underlay-padding': 7,
    },
  },
  {
    selector: 'edge',
    style: {
      width: 1.35,
      'line-color': '#b9aec4',
      'target-arrow-color': '#b9aec4',
      'target-arrow-shape': 'triangle',
      'arrow-scale': 0.75,
      'curve-style': 'bezier',
      'control-point-step-size': 12,
      opacity: 0.78,
    },
  },
  {
    selector: 'edge[confidence = "confirmed"]',
    style: {
      'line-color': '#6f93c8',
      'target-arrow-color': '#6f93c8',
    },
  },
  {
    // As in class diagrams: an open arrow points at the type that is extended.
    selector: 'edge[kind = "inherits"], edge[kind = "implements"]',
    style: {
      'line-color': '#14804f',
      'target-arrow-color': '#14804f',
      'target-arrow-fill': 'hollow',
      'arrow-scale': 1.2,
      width: 1.8,
    },
  },
  {
    selector: 'edge[confidence = "probable"][kind = "calls"]',
    style: {
      'line-style': 'dashed',
      'line-dash-pattern': [5, 4],
      'line-color': '#c06a10',
      'target-arrow-color': '#c06a10',
      width: 1.6,
      opacity: 0.9,
    },
  },
  {
    selector: 'edge[confidence = "probable"][kind != "calls"]',
    style: { 'line-style': 'dashed', 'line-dash-pattern': [5, 4] },
  },
  {
    selector: 'node:active',
    style: { 'overlay-opacity': 0, 'underlay-opacity': 0.2, 'underlay-color': '#ffffff', 'underlay-padding': 6 },
  },
];

function layoutOptions(name: LayoutName, rootId: string): LayoutOptions {
  if (name === 'breadthfirst') {
    return {
      name: 'breadthfirst',
      directed: true,
      spacingFactor: 1.15,
      padding: 52,
      animate: false,
      fit: true,
      ...(rootId ? { roots: `#${rootId}` } : {}),
    } as LayoutOptions;
  }
  if (name === 'concentric') {
    return {
      name: 'concentric',
      concentric: (node: NodeSingular) => node.degree(),
      levelWidth: () => 2,
      minNodeSpacing: 54,
      padding: 52,
      animate: false,
      fit: true,
    } as LayoutOptions;
  }
  return {
    name: 'cose',
    idealEdgeLength: () => 130,
    nodeRepulsion: () => 60000,
    gravity: 0.62,
    nestingFactor: 1.2,
    numIter: 500,
    randomize: false,
    componentSpacing: 60,
    padding: 52,
    // Show the finished layout unfolding, unless the visitor prefers stillness.
    animate: prefersStill() ? false : 'end',
    animationDuration: 700,
    animationEasing: 'ease-out-cubic',
    fit: true,
  } as LayoutOptions;
}

function GraphCanvas({
  data,
  rootId,
  layoutName,
  selectedNodeId,
  onNodeSelect,
  onReady,
}: {
  data: GraphData | null;
  rootId: string;
  layoutName: LayoutName;
  selectedNodeId: string;
  onNodeSelect: (id: string | null) => void;
  onReady: (cy: Core | null) => void;
}) {
  const containerRef = useRef<HTMLDivElement>(null);
  const cyRef = useRef<Core | null>(null);
  const onNodeSelectRef = useRef(onNodeSelect);
  onNodeSelectRef.current = onNodeSelect;
  const onReadyRef = useRef(onReady);
  onReadyRef.current = onReady;

  useEffect(() => {
    if (!containerRef.current) return;
    const cy = cytoscape({
      container: containerRef.current,
      elements: [],
      style: graphStyles,
      minZoom: 0.15,
      maxZoom: 2.4,
      boxSelectionEnabled: false,
    });
    cyRef.current = cy;
    onReadyRef.current(cy);
    cy.on('tap', 'node', (event) => {
      onNodeSelectRef.current(event.target.id());
    });
    cy.on('tap', (event) => {
      if (event.target === cy) onNodeSelectRef.current(null);
    });
    const observer = new ResizeObserver(() => {
      cy.resize();
    });
    observer.observe(containerRef.current);
    return () => {
      observer.disconnect();
      onReadyRef.current(null);
      cy.destroy();
      cyRef.current = null;
    };
  }, []);

  useEffect(() => {
    const cy = cyRef.current;
    if (!cy) return;
    const elements: ElementDefinition[] = [];
    if (data) {
      for (const node of data.nodes) {
        elements.push({
          group: 'nodes',
          data: {
            id: node.id,
            label: node.label,
            kind: node.kind,
            qualified_name: node.qualified_name,
            file: node.file,
            line: node.line,
          },
        });
      }
      for (const edge of data.edges) {
        elements.push({
          group: 'edges',
          data: {
            id: edge.id,
            source: edge.source,
            target: edge.target,
            confidence: edge.confidence,
            kind: edge.kind,
            reason: edge.reason,
            file: edge.file,
            line: edge.line,
          },
        });
      }
    }
    cy.batch(() => {
      cy.elements().remove();
      cy.add(elements);
    });
    if (elements.length > 0) {
      cy.layout(layoutOptions(layoutName, rootId)).run();
      cy.ready(() => cy.fit(undefined, 42));
    }
  }, [data, layoutName, rootId]);

  useEffect(() => {
    const cy = cyRef.current;
    if (!cy) return;
    cy.nodes().removeClass('root selected');
    if (rootId) cy.getElementById(rootId).addClass('root');
    if (selectedNodeId && selectedNodeId !== rootId) cy.getElementById(selectedNodeId).addClass('selected');
  }, [data, rootId, selectedNodeId]);

  return <div className="graph-canvas" ref={containerRef} aria-label="Interactive dependency graph" />;
}

export function GraphPage() {
  const { repoId: repoParam } = useParams();
  const repoId = Number(repoParam);
  const { repos, reposLoaded } = useApp();
  const repo = repos.find((item) => item.id === repoId);
  const [searchParams, setSearchParams] = useSearchParams();

  const rootId = searchParams.get('symbol') ?? '';
  const rawDepth = Number(searchParams.get('depth') || 1);
  const depth = Number.isFinite(rawDepth) ? Math.min(6, Math.max(1, rawDepth)) : 1;
  const rawConfidence = searchParams.get('confidence');
  const confidence: ConfidenceFilter =
    rawConfidence === 'confirmed' || rawConfidence === 'probable' ? rawConfidence : 'all';

  const [layoutName, setLayoutName] = useState<LayoutName>('cose');
  const [data, setData] = useState<GraphData | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [selectedNodeId, setSelectedNodeId] = useState(rootId);
  const [nodeDetail, setNodeDetail] = useState<SymbolDetail | null>(null);
  const [nodeLoading, setNodeLoading] = useState(false);
  const cyRef = useRef<Core | null>(null);

  const revisionId = repo?.revision?.id;

  useEffect(() => {
    if (rootId) setSelectedNodeId(rootId);
  }, [rootId]);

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

  useEffect(() => {
    if (!Number.isFinite(repoId) || repoId <= 0) return;
    let cancelled = false;
    setLoading(true);
    setError('');
    api
      .getGraph(repoId, {
        symbol: rootId || undefined,
        depth: rootId ? depth : undefined,
        confidence,
        // An overview is only readable with few symbols; a chosen one may bring more.
        limit: rootId ? 160 : 45,
      })
      .then((payload) => {
        if (cancelled) return;
        setData(payload);
      })
      .catch((err) => {
        if (cancelled) return;
        setData(null);
        setError(err instanceof Error ? err.message : 'Could not load the graph.');
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [repoId, rootId, depth, confidence, revisionId]);

  useEffect(() => {
    if (!selectedNodeId) {
      setNodeDetail(null);
      setNodeLoading(false);
      return;
    }
    let cancelled = false;
    setNodeLoading(true);
    api
      .getSymbol(repoId, selectedNodeId)
      .then((payload) => {
        if (cancelled) return;
        setNodeDetail(payload);
      })
      .catch(() => {
        if (!cancelled) setNodeDetail(null);
      })
      .finally(() => {
        if (!cancelled) setNodeLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [selectedNodeId, repoId, revisionId]);

  const selectedNode = useMemo(
    () => data?.nodes.find((node) => node.id === selectedNodeId) ?? null,
    [data, selectedNodeId],
  );
  const rootNode = useMemo(
    () => data?.nodes.find((node) => node.id === rootId) ?? null,
    [data, rootId],
  );

  const zoomBy = (factor: number) => {
    const cy = cyRef.current;
    if (!cy || cy.elements().length === 0) return;
    cy.animate({ zoom: cy.zoom() * factor, center: { eles: cy.elements() } }, { duration: 140 });
  };

  const fitGraph = () => {
    const cy = cyRef.current;
    if (!cy || cy.elements().length === 0) return;
    cy.animate({ fit: { eles: cy.elements(), padding: 42 } }, { duration: 160 });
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

  const emptyRepo = repo && !repo.revision?.counts.files && !loading;

  return (
    <div className="page workspace-page">
      <header className="page-head">
        <div>
          <h1>Dependency graph</h1>
          <p className="page-lede">
            Explore call relationships around a symbol or across the repository. Solid blue edges are
            confirmed; dashed amber edges point to likely matches that need checking.
          </p>
        </div>
        <div className="page-head-actions">
          <Link to={`/repo/${repoId}/impact${rootId ? `?symbol=${rootId}` : ''}`} className="btn btn-outline btn-sm">
            <Icon name="impact" size={15} />
            Impact analysis
          </Link>
        </div>
      </header>

      <section className="graph-controls" aria-label="Graph controls">
        <div className="control-field grow">
          <label className="control-label" htmlFor="graph-symbol-picker">
            Focus symbol
          </label>
          <SymbolPicker
            repoId={repoId}
            currentLabel={rootNode?.label}
            onSelect={(symbol) => updateParams({ symbol: String(symbol.id) })}
            onClear={() => updateParams({ symbol: null })}
            placeholder="Search a symbol to center the graph…"
          />
        </div>
        <div className="control-group">
          <span className="control-label">Depth</span>
          <div className="segmented" role="group" aria-label="Traversal depth">
            {[1, 2, 3].map((value) => (
              <button
                key={value}
                type="button"
                className={depth === value && rootId ? 'active' : ''}
                onClick={() => updateParams({ depth: String(value) })}
                disabled={!rootId}
                title={!rootId ? 'Choose a focus symbol to set depth' : `Show ${value} hop${value > 1 ? 's' : ''}`}
              >
                {value}
              </button>
            ))}
          </div>
        </div>
        <div className="control-group">
          <span className="control-label">Confidence</span>
          <div className="segmented" role="group" aria-label="Confidence filter">
            {(['all', 'confirmed', 'probable'] as ConfidenceFilter[]).map((value) => (
              <button
                key={value}
                type="button"
                className={confidence === value ? 'active' : ''}
                onClick={() => updateParams({ confidence: value === 'all' ? null : value })}
              >
                {value === 'all' ? 'All' : value === 'confirmed' ? 'Confirmed' : 'Probable'}
              </button>
            ))}
          </div>
        </div>
        <div className="control-group">
          <label className="control-label" htmlFor="graph-layout">
            Layout
          </label>
          <select
            id="graph-layout"
            className="select-control"
            value={layoutName}
            onChange={(event) => setLayoutName(event.target.value as LayoutName)}
          >
            <option value="cose">Force directed</option>
            <option value="breadthfirst">Hierarchy</option>
            <option value="concentric">Concentric</option>
          </select>
        </div>
      </section>

      {error && <ErrorNotice message={error} />}

      <div className="graph-layout">
        <section className="graph-card" aria-label="Graph canvas">
          <div className="graph-card-head">
            <div className="graph-heading">
              <span className="graph-kicker">
                {rootId ? 'Neighborhood view' : 'Repository overview'}
              </span>
              <span className="graph-count mono">
                {data ? `${formatNumber(data.nodes.length)} nodes · ${formatNumber(data.edges.length)} edges` : '—'}
              </span>
            </div>
            <div className="graph-zoom" role="group" aria-label="Graph zoom">
              <button type="button" onClick={() => zoomBy(1.22)} aria-label="Zoom in" title="Zoom in">
                +
              </button>
              <button type="button" onClick={() => zoomBy(0.82)} aria-label="Zoom out" title="Zoom out">
                −
              </button>
              <button type="button" onClick={fitGraph} aria-label="Fit graph to view" title="Fit graph">
                <Icon name="focus" size={15} />
              </button>
            </div>
          </div>

          <div className="graph-stage">
            {loading && (
              <div className="graph-loading">
                <Spinner label="Building graph…" />
              </div>
            )}
            {!loading && emptyRepo ? (
              <div className="graph-empty">
                <EmptyState icon="graph" title="Nothing to map yet">
                  <p>Index this repository to populate its call graph.</p>
                </EmptyState>
              </div>
            ) : !loading && data && data.nodes.length === 0 ? (
              <div className="graph-empty">
                <EmptyState icon="graph" title={rootId ? 'No relationships in this view' : 'No symbols to graph'}>
                  <p>
                    {rootId
                      ? 'Try a different confidence filter, or pick another symbol. Unresolved calls are intentionally left unconnected.'
                      : 'Run a re-index, or check that the repository contains source files in a supported language.'}
                  </p>
                </EmptyState>
              </div>
            ) : (
              <GraphCanvas
                data={loading ? null : data}
                rootId={rootId}
                layoutName={layoutName}
                selectedNodeId={selectedNodeId}
                onNodeSelect={(id) => setSelectedNodeId(id ?? '')}
                onReady={(cy) => {
                  cyRef.current = cy;
                }}
              />
            )}
          </div>

          <div className="graph-legend">
            <span className="legend-item">
              <i className="legend-node n-function" /> Function
            </span>
            <span className="legend-item">
              <i className="legend-node n-method" /> Method
            </span>
            <span className="legend-item">
              <i className="legend-node n-class" /> Class
            </span>
            <span className="legend-item">
              <i className="legend-node n-type" /> Type
            </span>
            <span className="legend-sep" />
            <span className="legend-item">
              <i className="legend-line confirmed" /> Confirmed call
            </span>
            <span className="legend-item">
              <i className="legend-line probable" /> Probable call
            </span>
            <span className="legend-item">
              <i className="inline-block h-0.5 w-5 rounded bg-success" /> Extends or implements
            </span>
          </div>

          {data?.truncated && (
            <div className="graph-note">
              <Icon name="info" size={14} />
              The graph is larger than this view. Focus a symbol to see its neighborhood, or narrow by
              confidence.
            </div>
          )}
        </section>

        <aside className="graph-side" aria-label="Selected node and tips">
          {selectedNodeId && nodeLoading && !nodeDetail ? (
            <div className="loading-panel small-panel">
              <Spinner label="Loading symbol…" />
            </div>
          ) : nodeDetail ? (
            <div className="node-detail">
              <div className="node-detail-head">
                <KindBadge kind={nodeDetail.symbol.kind} />
                <button
                  type="button"
                  className="icon-btn"
                  onClick={() => setSelectedNodeId(rootId)}
                  aria-label="Clear node selection"
                  title="Clear selection"
                >
                  <Icon name="close" size={15} />
                </button>
              </div>
              <h3>{nodeDetail.symbol.name}</h3>
              <div className="detail-qn mono">{nodeDetail.symbol.qualified_name}</div>
              <div className="detail-loc mono">
                <Icon name="code" size={13} />
                {formatLocation(nodeDetail.symbol.file, nodeDetail.symbol.start_line)}
              </div>
              <pre className="signature-block compact">
                <code>{nodeDetail.symbol.signature || nodeDetail.symbol.name}</code>
              </pre>
              <div className="node-degree-row">
                <div>
                  <span className="node-degree-value">{nodeDetail.callers.length}</span>
                  <span className="node-degree-label">callers</span>
                </div>
                <div>
                  <span className="node-degree-value">{nodeDetail.callees.length}</span>
                  <span className="node-degree-label">callees</span>
                </div>
                <div>
                  <span className="node-degree-value">
                    {selectedNode ? selectedNode.in_degree + selectedNode.out_degree : '—'}
                  </span>
                  <span className="node-degree-label">edges in view</span>
                </div>
              </div>
              <div className="node-detail-actions">
                {rootId !== selectedNodeId && (
                  <button
                    type="button"
                    className="btn btn-primary btn-sm"
                    onClick={() => updateParams({ symbol: String(selectedNodeId) })}
                  >
                    <Icon name="focus" size={14} />
                    Focus this symbol
                  </button>
                )}
                <Link
                  to={`/repo/${repoId}/symbols?symbol=${selectedNodeId}`}
                  className="btn btn-outline btn-sm"
                >
                  Open symbol
                  <Icon name="arrowUpRight" size={14} />
                </Link>
                <Link
                  to={`/repo/${repoId}/impact?symbol=${selectedNodeId}`}
                  className="btn btn-outline btn-sm"
                >
                  <Icon name="impact" size={14} />
                  Analyze impact
                </Link>
              </div>
              {(nodeDetail.callers.length > 0 || nodeDetail.callees.length > 0) && (
                <div className="node-related">
                  <div className="detail-label">Direct connections</div>
                  {nodeDetail.callers.slice(0, 4).map((related, index) => (
                    <button
                      key={`caller-${related.symbol.id}-${index}`}
                      type="button"
                      className="mini-related-row"
                      onClick={() => setSelectedNodeId(related.symbol.id)}
                    >
                      <span className="mini-dir">←</span>
                      <span>{related.symbol.name}</span>
                      <ConfidenceBadge confidence={related.confidence} compact />
                    </button>
                  ))}
                  {nodeDetail.callees.slice(0, 4).map((related, index) => (
                    <button
                      key={`callee-${related.symbol.id}-${index}`}
                      type="button"
                      className="mini-related-row"
                      onClick={() => setSelectedNodeId(related.symbol.id)}
                    >
                      <span className="mini-dir">→</span>
                      <span>{related.symbol.name}</span>
                      <ConfidenceBadge confidence={related.confidence} compact />
                    </button>
                  ))}
                </div>
              )}
            </div>
          ) : (
            <div className="graph-guide">
              <div className="placeholder-glyph">
                <Icon name="graph" size={25} />
              </div>
              <h3>How to read the map</h3>
              <p>
                Each node is a symbol. An arrow points from caller to callee. Select any node to inspect
                its direct connections and jump into its symbol page or impact report.
              </p>
              <ul className="guide-list">
                <li>
                  <span className="guide-swatch teal" />
                  <span>
                    <strong>Confirmed</strong>: resolved to exactly one local symbol by scope, import or
                    type information.
                  </span>
                </li>
                <li>
                  <span className="guide-swatch amber" />
                  <span>
                    <strong>Probable</strong>: only one plausible name match exists. Verify before
                    relying on it.
                  </span>
                </li>
                <li>
                  <span className="guide-swatch grey" />
                  <span>
                    <strong>Unresolved</strong>: ambiguous or external calls stay unlinked rather than
                    guessed.
                  </span>
                </li>
              </ul>
              <div className="guide-tip">
                <Icon name="spark" size={15} />
                <span>
                  With no focus symbol, the graph shows the most connected symbols in this repository.
                </span>
              </div>
            </div>
          )}
        </aside>
      </div>
    </div>
  );
}
