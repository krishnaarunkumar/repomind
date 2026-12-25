export type SymbolKind = 'function' | 'method' | 'class' | 'type';
export type Confidence = 'confirmed' | 'uncertain';

export interface Repo {
  id: number;
  path: string;
  name: string;
  indexed_commit: string;
  indexed_at?: string;
  status: string;
  created_at: string;
  files: number;
  symbols: number;
  edges: number;
  languages?: string[];
}

export interface IndexJob {
  id: number;
  repo_id: number;
  mode: 'incremental' | 'full';
  status: 'queued' | 'running' | 'succeeded' | 'failed';
  phase: string;
  files_total: number;
  files_done: number;
  changed_files: number;
  error?: string;
  started_at?: string;
  finished_at?: string;
  created_at: string;
}

export interface Symbol {
  id: number;
  repo_id?: number;
  file_id?: number;
  kind: SymbolKind;
  name: string;
  qualified_name: string;
  parent_qualified_name?: string;
  parent_symbol_id?: number;
  start_line: number;
  end_line: number;
  signature: string;
  doc?: string;
  file?: string;
  language?: string;
}

export interface ImportRecord {
  id?: number;
  repo_id?: number;
  file_id?: number;
  raw_path: string;
  imported_name?: string;
  alias?: string;
  resolved_file_id?: number;
  line: number;
}

export interface RelatedSymbol {
  symbol: Symbol;
  confidence: Confidence;
  reason: string;
  file: string;
  line: number;
  call_file?: string;
  call_line?: number;
}

export interface SymbolDetail {
  symbol: Symbol;
  callers: RelatedSymbol[];
  callees: RelatedSymbol[];
  imports: ImportRecord[];
}

export interface SymbolPage {
  symbols: Symbol[];
  next_cursor?: string;
  total: number;
}

export interface SearchResult {
  symbol: Symbol;
  score: number;
  match_reason: string;
  snippet: string;
}

export interface ImpactPathNode {
  symbol_id: number;
  qualified_name: string;
  file: string;
  line: number;
}

export interface ImpactItem {
  symbol: Symbol;
  file: string;
  line: number;
  distance: number;
  path: ImpactPathNode[];
  confidence: Confidence;
  reason?: string;
}

export interface ImpactReport {
  target: ImpactPathNode;
  direction: string;
  max_depth: number;
  direct: ImpactItem[];
  transitive: ImpactItem[];
  uncertain_paths: ImpactItem[];
  truncated: boolean;
  scanned_nodes: number;
}

export interface GraphNode {
  id: string;
  label: string;
  kind: SymbolKind;
  qualified_name: string;
  file: string;
  line: number;
  language: string;
  in_degree: number;
  out_degree: number;
}

export interface GraphEdge {
  id: string;
  source: string;
  target: string;
  kind: string;
  confidence: Confidence;
  reason: string;
  file: string;
  line: number;
}

export interface GraphData {
  nodes: GraphNode[];
  edges: GraphEdge[];
  root?: string;
  truncated: boolean;
}

export class ApiError extends Error {
  status: number;
  code: string;
  details?: unknown;

  constructor(status: number, code: string, message: string, details?: unknown) {
    super(message);
    this.name = 'ApiError';
    this.status = status;
    this.code = code;
    this.details = details;
  }
}

const API_ROOT = '/api/v1';

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  let response: Response;
  try {
    response = await fetch(`${API_ROOT}${path}`, {
      ...init,
      headers: {
        Accept: 'application/json',
        ...(init?.body ? { 'Content-Type': 'application/json' } : {}),
        ...(init?.headers ?? {}),
      },
    });
  } catch {
    throw new ApiError(0, 'network_error', 'Cannot reach the RepoMind service. Is the Go server running?');
  }
  if (response.status === 204) {
    return undefined as T;
  }
  const text = await response.text();
  let payload: unknown = null;
  if (text) {
    try {
      payload = JSON.parse(text);
    } catch {
      payload = null;
    }
  }
  if (!response.ok) {
    const envelope = payload as { error?: { code?: string; message?: string; details?: unknown } } | null;
    throw new ApiError(
      response.status,
      envelope?.error?.code ?? 'http_error',
      envelope?.error?.message ?? `Request failed with status ${response.status}`,
      envelope?.error?.details,
    );
  }
  return payload as T;
}

export const api = {
  health: async () => {
    const res = await fetch('/healthz');
    if (!res.ok) throw new ApiError(res.status, 'health_check_failed', 'Health check failed.');
    return (await res.json()) as { status: string; version: string };
  },
  listRepos: () => request<{ repos: Repo[] }>('/repos'),
  createRepo: (path: string) =>
    request<Repo>('/repos', { method: 'POST', body: JSON.stringify({ path }) }),
  getRepo: (id: number) => request<Repo>(`/repos/${id}`),
  deleteRepo: (id: number) => request<void>(`/repos/${id}`, { method: 'DELETE' }),
  startIndex: (id: number, mode: 'incremental' | 'full' = 'incremental') =>
    request<{ job_id: number }>(`/repos/${id}/index`, {
      method: 'POST',
      body: JSON.stringify({ mode }),
    }),
  getJob: (id: number) => request<IndexJob>(`/jobs/${id}`),
  getLatestJob: (repoId: number) => request<IndexJob>(`/repos/${repoId}/jobs/latest`),
  getSymbols: (repoId: number, params: { kind?: string; q?: string; limit?: number; cursor?: string } = {}) => {
    const search = new URLSearchParams();
    if (params.kind) search.set('kind', params.kind);
    if (params.q) search.set('q', params.q);
    if (params.limit) search.set('limit', String(params.limit));
    if (params.cursor) search.set('cursor', params.cursor);
    const suffix = search.toString();
    return request<SymbolPage>(`/repos/${repoId}/symbols${suffix ? `?${suffix}` : ''}`);
  },
  getSymbol: (id: number) => request<SymbolDetail>(`/symbols/${id}`),
  getGraph: (
    repoId: number,
    params: { symbol_id?: number; depth?: number; confidence?: string; limit?: number } = {},
  ) => {
    const search = new URLSearchParams();
    if (params.symbol_id) search.set('symbol_id', String(params.symbol_id));
    if (params.depth) search.set('depth', String(params.depth));
    if (params.confidence) search.set('confidence', params.confidence);
    if (params.limit) search.set('limit', String(params.limit));
    const suffix = search.toString();
    return request<GraphData>(`/repos/${repoId}/graph${suffix ? `?${suffix}` : ''}`);
  },
  getImpact: (repoId: number, symbolId: number, direction: string, depth: number) => {
    const search = new URLSearchParams({
      symbol_id: String(symbolId),
      direction,
      depth: String(depth),
    });
    return request<ImpactReport>(`/repos/${repoId}/impact?${search.toString()}`);
  },
  search: (repoId: number, q: string, limit = 20) => {
    const search = new URLSearchParams({ q, limit: String(limit) });
    return request<{ query: string; count: number; results: SearchResult[] }>(
      `/repos/${repoId}/search?${search.toString()}`,
    );
  },
};
