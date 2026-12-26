import { api } from './client';

export interface PersonaFragment {
  id: string;
  section: string;
  title: string;
  content: string;
  version: number;
  status: 'draft' | 'published';
  updatedBy: string;
  updatedAt: string;
}

export interface PersonaVersion {
  version: number;
  note: string;
  publishedBy: string;
  publishedAt: string;
}

export interface LifePoolItem {
  id: string;
  category: string;
  text: string;
  enabled: boolean;
}

export const personaApi = {
  listFragments: () => api<{ items: PersonaFragment[] }>('/api/console/persona/fragments'),
  updateFragment: (id: string, payload: { title: string; content: string }) =>
    api<PersonaFragment>(`/api/console/persona/fragments/${encodeURIComponent(id)}`, { method: 'PUT', body: payload }),
  listVersions: () => api<{ items: PersonaVersion[] }>('/api/console/persona/versions'),
  publishVersion: (note: string) =>
    api<{ version: number }>('/api/console/persona/versions/publish', { method: 'POST', body: { note } }),
  rollbackVersion: (version: number) =>
    api<{ rolledBackTo: number }>(`/api/console/persona/versions/${version}/rollback`, { method: 'POST', body: {} }),
  listLifePool: () => api<{ items: LifePoolItem[] }>('/api/console/persona/lifepool'),
  createLifePool: (payload: { category: string; text: string }) =>
    api<LifePoolItem>('/api/console/persona/lifepool', { method: 'POST', body: payload }),
  updateLifePool: (id: string, payload: { text?: string; enabled?: boolean }) =>
    api<LifePoolItem>(`/api/console/persona/lifepool/${encodeURIComponent(id)}`, { method: 'PUT', body: payload }),
  consolidateMemory: () =>
    api<{ scanned: number; sunk: number; deduplicated: number }>('/api/console/memory/consolidate', {
      method: 'POST',
      body: {},
    }),
};
