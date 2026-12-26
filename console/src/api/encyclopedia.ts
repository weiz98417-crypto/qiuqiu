import { api } from './client';

export interface EncyclopediaStats {
  docs: number;
  chunks: number;
  embeddedChunks: number;
  entities: number;
  news: number;
  embedModel: string;
  rerankModel: string;
  webSearchEnabled: boolean;
}

export interface EncyclopediaDoc {
  id: number;
  slug: string;
  title: string;
  category: string;
  docType: string;
  league: string;
  tags: string[];
  source: string;
  body?: string;
  contentHash: string;
  status: string;
  chunkCount?: number;
  createdAt: string;
  updatedAt: string;
}

export interface RSSFeed {
  id: string;
  name: string;
  url: string;
  enabled: boolean;
  lastFetchedAt?: string;
  lastStatus: string;
  lastError: string;
}

export interface NewsItem {
  id: number;
  sourceFeed: string;
  url: string;
  title: string;
  summaryZh: string;
  leagueTags: string[];
  publishedAt: string;
}

export interface SearchHit {
  sourceKind: string;
  sourcePath: string;
  titlePath: string;
  contextPrefix?: string;
  body: string;
  rrfScore: number;
  rerankScore: number;
  finalScore: number;
}

export interface SearchResult {
  hits: SearchHit[];
  degraded: boolean;
  degradeReason?: string;
  noMatch: boolean;
  rerankUsed: boolean;
}

export interface EncyclopediaCitationEntry {
  sourceKind: string;
  sourcePath: string;
  titlePath: string;
  score: number;
}

export interface EncyclopediaCitationRow {
  traceId: string;
  matchId: string;
  userId: string;
  input: string;
  rerankUsed: boolean;
  degraded?: string;
  citations: EncyclopediaCitationEntry[];
  createdAt: string;
}

export interface EvalRun {
  id: string;
  suite: string;
  status: 'running' | 'passed' | 'failed';
  total: number;
  passed: number;
  hitAt4: number;
  mrr: number;
  details: {
    embedModel?: string;
    rerankUsed?: boolean;
    misses?: Array<{ id: string; question: string; expected?: string[]; got?: string[] }>;
    failures?: Array<{ id: string; question: string }>;
  };
  triggeredBy: string;
  createdAt: string;
  finishedAt?: string;
}

export const encyclopediaApi = {
  stats: (signal?: AbortSignal) => api<EncyclopediaStats>('/api/console/encyclopedia/stats', { signal }),
  listDocs: (params: { q?: string; category?: string; limit?: number; offset?: number } = {}, signal?: AbortSignal) => {
    const sp = new URLSearchParams();
    if (params.q) sp.set('q', params.q);
    if (params.category) sp.set('category', params.category);
    if (params.limit) sp.set('limit', String(params.limit));
    if (params.offset) sp.set('offset', String(params.offset));
    const qs = sp.toString();
    return api<{ items: EncyclopediaDoc[]; total: number }>(`/api/console/encyclopedia/docs${qs ? `?${qs}` : ''}`, { signal });
  },
  getDoc: (id: number) => api<EncyclopediaDoc>(`/api/console/encyclopedia/docs/${id}`),
  createDoc: (payload: { slug: string; body: string }) =>
    api<EncyclopediaDoc>('/api/console/encyclopedia/docs', { method: 'POST', body: payload }),
  updateDoc: (id: number, body: string) =>
    api<EncyclopediaDoc>(`/api/console/encyclopedia/docs/${id}`, { method: 'PUT', body: { body } }),
  deleteDoc: (id: number) =>
    api<{ deleted: boolean }>(`/api/console/encyclopedia/docs/${id}`, { method: 'DELETE' }),
  search: (q: string, topK = 4) =>
    api<SearchResult>(`/api/console/encyclopedia/search?q=${encodeURIComponent(q)}&topK=${topK}`),
  listCitations: (matchId = '', limit = 30, signal?: AbortSignal) => {
    const sp = new URLSearchParams();
    if (matchId.trim()) sp.set('matchId', matchId.trim());
    sp.set('limit', String(limit));
    return api<{ items: EncyclopediaCitationRow[] }>(`/api/console/encyclopedia/citations?${sp.toString()}`, { signal });
  },
  listFeeds: () => api<{ items: RSSFeed[] }>('/api/console/encyclopedia/feeds'),
  toggleFeed: (id: string, enabled: boolean) =>
    api<{ id: string; enabled: boolean }>(`/api/console/encyclopedia/feeds/${encodeURIComponent(id)}`, {
      method: 'PUT',
      body: { enabled },
    }),
  fetchFeeds: () =>
    api<{ fetchedFeeds: number; inserted: number; skipped: number; pruned: number; feedErrors?: Record<string, string> }>(
      '/api/console/encyclopedia/feeds/fetch',
      { method: 'POST', body: {} },
    ),
  listNews: (limit = 30) => api<{ items: NewsItem[] }>(`/api/console/encyclopedia/news?limit=${limit}`),
  updateSettings: (webSearchEnabled: boolean) =>
    api<{ webSearchEnabled: boolean }>('/api/console/encyclopedia/settings', {
      method: 'PUT',
      body: { webSearchEnabled },
    }),
  listEvals: () => api<{ items: EvalRun[] }>('/api/console/evals/runs'),
  triggerEval: (suite = 'encyclopedia-smoke') =>
    api<EvalRun>('/api/console/evals/runs', { method: 'POST', body: { suite } }),
};
