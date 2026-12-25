import { StrictMode } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import '@testing-library/jest-dom/vitest';
import { App as AntApp } from 'antd';
import { MemoryRouter } from 'react-router-dom';
import LiveMonitor from './LiveMonitor';
import { AUTH_INVALID_EVENT, SessionRefreshUnavailableError } from '../api/client';

const auth = vi.hoisted(() => ({
  accessToken: 'access-token',
  refreshToken: 'refresh-token',
  refreshSession: vi.fn(),
  opsHistory: vi.fn(),
}));

vi.mock('../api/client', async (importOriginal) => {
  const original = await importOriginal<typeof import('../api/client')>();
  return {
    ...original,
    getAccessToken: () => auth.accessToken,
    getRefreshToken: () => auth.refreshToken,
    getToken: () => '',
    refreshSession: auth.refreshSession,
    consoleApi: { ...original.consoleApi, opsHistory: auth.opsHistory },
  };
});

class TestSocket {
  static readonly OPEN = 1;
  static readonly CONNECTING = 0;
  static instances: TestSocket[] = [];
  readyState = TestSocket.CONNECTING;
  onopen: (() => void) | null = null;
  onmessage: ((event: { data: string }) => void) | null = null;
  onclose: (() => void) | null = null;
  onerror: (() => void) | null = null;
  close = vi.fn(() => { this.readyState = 3; });

  constructor() {
    TestSocket.instances.push(this);
  }

  disconnected() {
    this.readyState = 3;
    this.onclose?.();
  }
}

function renderMonitor(strict = false) {
  const page = <MemoryRouter><AntApp><LiveMonitor /></AntApp></MemoryRouter>;
  return render(strict ? <StrictMode>{page}</StrictMode> : page);
}

beforeEach(() => {
  vi.useFakeTimers();
  TestSocket.instances = [];
  auth.accessToken = 'access-token';
  auth.refreshToken = 'refresh-token';
  auth.refreshSession.mockReset();
  auth.refreshSession.mockResolvedValue(true);
  auth.opsHistory.mockResolvedValue({ events: [] });
  sessionStorage.clear();
  vi.stubGlobal('WebSocket', TestSocket);
  vi.stubGlobal('ResizeObserver', class {
    observe() {}
    unobserve() {}
    disconnect() {}
  });
  window.matchMedia = vi.fn().mockImplementation(() => ({
    matches: false,
    addListener() {},
    removeListener() {},
    addEventListener() {},
    removeEventListener() {},
  }));
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

describe('LiveMonitor connection lifecycle', () => {
  it('freezes the list while paused and restores missed records when continuing', async () => {
    const event = { id: 'missed-event', type: 'ops_event', kind: 'turn_planned', matchId: 'test', userId: 'paused-viewer', at: new Date().toISOString() };
    renderMonitor();
    await act(async () => {});
    fireEvent.click(screen.getByRole('button', { name: /暂\s*停/ }));
    auth.opsHistory.mockResolvedValue({ events: [event] });
    await act(async () => { TestSocket.instances[0].onopen?.(); });
    expect(screen.queryByText('paused-viewer')).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: /继\s*续/ }));
    await act(async () => {});
    expect(screen.getByText('paused-viewer')).toBeInTheDocument();
  });
  it('restores recorded events and selected detail after leaving and returning, and opens the current director', async () => {
    const event = { id: 'saved-event', type: 'ops_event', kind: 'turn_planned', matchId: 'test', userId: 'demo-viewer', traceId: 'trace-demo', latencyMs: 72, at: new Date().toISOString() };
    auth.opsHistory.mockResolvedValue({ events: [event] });
    let view = renderMonitor();
    await act(async () => {});
    fireEvent.click(screen.getByText('回合规划'));
    expect(screen.getByRole('link', { name: '打开实战导演台' })).toHaveAttribute('href', '/console/match/test/director');
    view.unmount();
    view = renderMonitor();
    await act(async () => {});
    expect(screen.getByText('trace-demo')).toBeInTheDocument();
    expect(auth.opsHistory).toHaveBeenCalledTimes(2);
    view.unmount();
  });
  it('refreshes identity before creating the reconnect socket', async () => {
    renderMonitor();
    expect(TestSocket.instances).toHaveLength(1);

    await act(async () => {
      TestSocket.instances[0].disconnected();
      await vi.advanceTimersByTimeAsync(5000);
    });

    expect(auth.refreshSession).toHaveBeenCalledTimes(1);
    expect(TestSocket.instances).toHaveLength(2);
  });

  it('stops reconnecting after refresh fails', async () => {
    auth.refreshSession.mockResolvedValue(false);
    const invalid = vi.fn();
    window.addEventListener(AUTH_INVALID_EVENT, invalid);
    renderMonitor();

    await act(async () => {
      TestSocket.instances[0].disconnected();
      await vi.advanceTimersByTimeAsync(5000);
      await vi.advanceTimersByTimeAsync(60000);
    });

    expect(invalid).toHaveBeenCalledTimes(1);
    expect(auth.refreshSession).toHaveBeenCalledTimes(1);
    expect(TestSocket.instances).toHaveLength(1);
    window.removeEventListener(AUTH_INVALID_EVENT, invalid);
  });

  it('StrictMode and unmount clean old sockets without retrying', async () => {
    const view = renderMonitor(true);
    expect(TestSocket.instances).toHaveLength(2);
    expect(TestSocket.instances[0].close).toHaveBeenCalledTimes(1);

    view.unmount();
    expect(TestSocket.instances[1].close).toHaveBeenCalledTimes(1);
    await act(async () => { await vi.advanceTimersByTimeAsync(60000); });
    expect(TestSocket.instances).toHaveLength(2);
  });

  it('retries a temporary refresh failure without invalidating identity', async () => {
    auth.refreshSession.mockRejectedValueOnce(new SessionRefreshUnavailableError()).mockResolvedValue(true);
    const invalid = vi.fn();
    window.addEventListener(AUTH_INVALID_EVENT, invalid);
    renderMonitor();

    await act(async () => {
      TestSocket.instances[0].disconnected();
      await vi.advanceTimersByTimeAsync(5000);
    });
    expect(TestSocket.instances).toHaveLength(1);
    expect(invalid).not.toHaveBeenCalled();

    await act(async () => { await vi.advanceTimersByTimeAsync(10000); });
    expect(auth.refreshSession).toHaveBeenCalledTimes(2);
    expect(TestSocket.instances).toHaveLength(2);
    expect(invalid).not.toHaveBeenCalled();
    window.removeEventListener(AUTH_INVALID_EVENT, invalid);
  });

  it('renews a live connection before its access token expires', async () => {
    auth.accessToken = `header.${btoa(JSON.stringify({ exp: (Date.now() + 60000) / 1000 }))}.signature`;
    renderMonitor();
    await act(async () => {
      TestSocket.instances[0].onopen?.();
      await vi.advanceTimersByTimeAsync(30000);
    });

    expect(auth.refreshSession).toHaveBeenCalledTimes(1);
    expect(TestSocket.instances).toHaveLength(2);
  });

  it('does not create a socket after a disposed refresh completes', async () => {
    let resolveRefresh: (result: boolean) => void = () => {};
    auth.accessToken = '';
    auth.refreshSession.mockImplementation(() => new Promise<boolean>((resolve) => { resolveRefresh = resolve; }));
    const view = renderMonitor();
    expect(TestSocket.instances).toHaveLength(0);
    view.unmount();
    await act(async () => { resolveRefresh(true); });

    expect(TestSocket.instances).toHaveLength(0);
  });
});
