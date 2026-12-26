import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import '@testing-library/jest-dom/vitest';
import { MemoryRouter } from 'react-router-dom';
import CitationAudit from './CitationAudit';

const api = vi.hoisted(() => ({ overview: vi.fn(), traces: vi.fn() }));
vi.mock('../api/client', async (original) => ({
  ...(await original<typeof import('../api/client')>()), consoleApi: api,
}));

beforeEach(() => {
  api.overview.mockReset().mockResolvedValue({ recentProactive: [] });
  api.traces.mockReset().mockResolvedValue({ traces: [] });
  vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} });
  window.matchMedia = vi.fn().mockImplementation(() => ({
    matches: false, addListener() {}, removeListener() {}, addEventListener() {}, removeEventListener() {},
  }));
});
afterEach(() => { cleanup(); vi.unstubAllGlobals(); });

it('queries again with unchanged filters so newly published traces can appear', async () => {
  render(<MemoryRouter><CitationAudit /></MemoryRouter>);
  fireEvent.change(screen.getByLabelText('比赛 ID'), { target: { value: 'test' } });
  fireEvent.click(screen.getByRole('button', { name: /^审\s*计$/ }));
  await waitFor(() => expect(api.traces).toHaveBeenCalledTimes(1));
  await waitFor(() => expect(screen.getByRole('button', { name: /刷\s*新/ })).toBeEnabled());
  fireEvent.click(screen.getByRole('button', { name: /^审\s*计$/ }));
  await waitFor(() => expect(api.traces).toHaveBeenCalledTimes(2));
  expect(api.traces).toHaveBeenLastCalledWith('test', 'proactive_citation:', 100, expect.any(AbortSignal));
});

it('refreshes both the cross-match citations and the applied trace query', async () => {
  render(<MemoryRouter initialEntries={['/console/citations?matchId=test']}><CitationAudit /></MemoryRouter>);
  await waitFor(() => expect(api.traces).toHaveBeenCalledTimes(1));
  await waitFor(() => expect(screen.getByRole('button', { name: /刷\s*新/ })).toBeEnabled());
  fireEvent.click(screen.getByRole('button', { name: /刷\s*新/ }));
  await waitFor(() => expect(api.traces).toHaveBeenCalledTimes(2));
  expect(api.overview).toHaveBeenCalledTimes(2);
});
