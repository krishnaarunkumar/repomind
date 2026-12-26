import createClient from 'openapi-fetch';
import type { components, paths } from './schema';

type Schemas = components['schemas'];

export type Session = Schemas['Session'];
export type NewRepository = NonNullable<paths['/api/v1/repositories']['post']['requestBody']>['content']['application/json'];
export type Repo = Schemas['Repository'];
export type Revision = Schemas['Revision'];
export type IndexJob = Schemas['IndexJob'];
export type IndexMode = Schemas['IndexMode'];
export type SymbolKind = Schemas['SymbolKind'];
export type Confidence = Schemas['Confidence'];
export type Symbol = Schemas['Symbol'];
export type SymbolDetail = Schemas['SymbolDetail'];
export type SearchResult = Schemas['SearchResult'];
export type ContextPack = Schemas['ContextPack'];
export type ContextItem = Schemas['ContextItem'];
export type ChangeReport = Schemas['ChangeReport'];
export type ChangedFile = Schemas['ChangedFile'];
export type Commit = Schemas['Commit'];
export type ImpactPathNode = Schemas['ImpactPathNode'];
export type ImpactItem = Schemas['ImpactItem'];
export type ImpactCallSite = Schemas['ImpactCallSite'];
export type ImpactReport = Schemas['ImpactReport'];
export type ImpactDirection = ImpactReport['direction'];
export type GraphNode = Schemas['GraphNode'];
export type GraphEdge = Schemas['GraphEdge'];
export type Folder = Schemas['Folder'];
export type FolderLink = Schemas['FolderLink'];
export type FolderMap = Schemas['FolderMap'];
export type FolderEvidence = Schemas['FolderEvidence'];
export type SourceFile = Schemas['SourceFile'];
export type FileSymbol = Schemas['FileSymbol'];
export type GraphData = Schemas['GraphData'];

export class ApiError extends Error {
  constructor(
    readonly status: number,
    readonly code: string,
    message: string,
  ) {
    super(message.charAt(0).toUpperCase() + message.slice(1));
    this.name = 'ApiError';
  }
}

const client = createClient<paths>({ baseUrl: '' });

interface Reply<T> {
  data?: T;
  error?: Schemas['Error'];
  response: Response;
}

async function unwrap<T>(pending: Promise<Reply<T>>): Promise<T> {
  let reply: Reply<T>;
  try {
    reply = await pending;
  } catch {
    throw new ApiError(0, 'network_error', 'Cannot reach the RepoMind server.');
  }
  if (!reply.response.ok) {
    // A proxy in front of the server can answer without the usual envelope.
    const known = reply.error?.error;
    throw new ApiError(
      reply.response.status,
      known?.code ?? 'http_error',
      known?.message ?? `The request failed with status ${reply.response.status}.`,
    );
  }
  return reply.data as T;
}

const repository = (id: number) => ({ path: { id } });

export const api = {
  ready: () => unwrap(client.GET('/readyz')),
  languages: () => unwrap(client.GET('/api/v1/languages')),
  listRepositories: () => unwrap(client.GET('/api/v1/repositories')),
  session: () => unwrap(client.GET('/api/v1/session')),
  signOut: () => unwrap(client.POST('/api/v1/auth/logout')),
  githubRepositories: () => unwrap(client.GET('/api/v1/github/repositories')),
  branches: (repository: string) => unwrap(client.GET('/api/v1/github/branches', { params: { query: { repository } } })),
  addRepository: (body: NewRepository) => unwrap(client.POST('/api/v1/repositories', { body })),
  setMeaning: (id: number, meaning: boolean) => unwrap(client.PATCH('/api/v1/repositories/{id}', { params: repository(id), body: { meaning } })),
  deleteRepository: (id: number) =>
    unwrap(client.DELETE('/api/v1/repositories/{id}', { params: repository(id) })),
  startIndex: (id: number, mode: IndexMode, ref?: string) =>
    unwrap(client.POST('/api/v1/repositories/{id}/index', { params: repository(id), body: { mode, ref } })),
  indexStatus: (id: number) =>
    unwrap(client.GET('/api/v1/repositories/{id}/index-status', { params: repository(id) })),
  getSymbols: (id: number, query: { kind?: SymbolKind; q?: string; limit?: number; cursor?: string }) =>
    unwrap(client.GET('/api/v1/repositories/{id}/symbols', { params: { ...repository(id), query } })),
  getSymbol: (id: number, symbol: string) =>
    unwrap(client.GET('/api/v1/repositories/{id}/symbols/{symbol}', { params: { path: { id, symbol } } })),
  getGraph: (
    id: number,
    query: { symbol?: string; depth?: number; confidence?: 'all' | Confidence; limit?: number },
  ) => unwrap(client.GET('/api/v1/repositories/{id}/graph', { params: { ...repository(id), query } })),
  getFolders: (id: number) => unwrap(client.GET('/api/v1/repositories/{id}/folders', { params: repository(id) })),
  getFiles: (id: number, folder: string) => unwrap(client.GET('/api/v1/repositories/{id}/files', { params: { ...repository(id), query: { folder } } })),
  getFileEvidence: (id: number, source: string, target: string) =>
    unwrap(client.GET('/api/v1/repositories/{id}/files/evidence', { params: { ...repository(id), query: { source, target } } })),
  getFileSymbols: (id: number, path: string) => unwrap(client.GET('/api/v1/repositories/{id}/files/symbols', { params: { ...repository(id), query: { path } } })),
  getFolderEvidence: (id: number, source: string, target: string) =>
    unwrap(client.GET('/api/v1/repositories/{id}/folders/evidence', { params: { ...repository(id), query: { source, target } } })),
  getImpact: (id: number, symbol: string, direction: ImpactDirection, depth: number) =>
    unwrap(
      client.POST('/api/v1/repositories/{id}/impact', { params: repository(id), body: { symbol, direction, depth } }),
    ),
  getChanges: (id: number, base: string) => unwrap(client.POST('/api/v1/repositories/{id}/changes', { params: repository(id), body: base ? { base } : {} })),
  buildContext: (id: number, body: { task: string; token_budget: number; symbol?: string; languages: string[] }) =>
    unwrap(client.POST('/api/v1/repositories/{id}/context', { params: repository(id), body })),
  getHistory: (id: number, path: string, limit: number) =>
    unwrap(client.GET('/api/v1/repositories/{id}/history', { params: { ...repository(id), query: { path, limit } } })),
  search: (id: number, q: string, limit = 20) =>
    unwrap(client.GET('/api/v1/repositories/{id}/search', { params: { ...repository(id), query: { q, limit } } })),
};
