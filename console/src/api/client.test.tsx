import { afterEach, describe, expect, it, vi } from 'vitest';
import { api, clearAccessToken, clearRefreshToken, getAccessToken, getRefreshToken, login, refreshSession, SessionRefreshUnavailableError, setRefreshToken } from './client';

describe('api GET cancellation', () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it('passes AbortSignal to the HTTP adapter', async () => {
    const fetchMock = vi.fn(async (_path: string, options: RequestInit) => {
      expect(options.signal).toBeInstanceOf(AbortSignal);
      return new Response(JSON.stringify({ ok: true }), { status: 200 });
    });
    vi.stubGlobal('fetch', fetchMock);
    const controller = new AbortController();

    await expect(api<{ ok: boolean }>('/api/test', { signal: controller.signal })).resolves.toEqual({
      ok: true,
      idempotencyReplayed: false,
    });
  });

  it('propagates an aborted GET without retrying or changing page state', async () => {
    const fetchMock = vi.fn(async (_path: string, options: RequestInit) => {
      await new Promise<void>((_, reject) => {
        options.signal?.addEventListener('abort', () => reject(new DOMException('aborted', 'AbortError')), { once: true });
      });
      return new Response('{}', { status: 200 });
    });
    vi.stubGlobal('fetch', fetchMock);
    const controller = new AbortController();
    const request = api('/api/slow', { signal: controller.signal });
    controller.abort();

    await expect(request).rejects.toMatchObject({ name: 'AbortError' });
    expect(fetchMock).toHaveBeenCalledTimes(1);
  });
});

describe('session refresh failure classification', () => {
  afterEach(() => {
    clearAccessToken();
    clearRefreshToken();
    vi.unstubAllGlobals();
  });

  it.each(['network', '503'])('preserves credentials on %s and refreshes after recovery', async (failure) => {
    const credentials = { accessToken: 'old-access', refreshToken: 'old-refresh' };
    const fetchMock = vi.fn().mockResolvedValueOnce(new Response(JSON.stringify(credentials), { status: 200 }));
    if (failure === 'network') fetchMock.mockRejectedValueOnce(new TypeError('offline'));
    else fetchMock.mockResolvedValueOnce(new Response('unavailable', { status: 503 }));
    fetchMock.mockResolvedValueOnce(new Response(JSON.stringify({ accessToken: 'fresh-access', refreshToken: 'fresh-refresh' }), { status: 200 }));
    vi.stubGlobal('fetch', fetchMock);
    await login('operator', 'password');

    await expect(refreshSession()).rejects.toBeInstanceOf(SessionRefreshUnavailableError);
    expect(getAccessToken()).toBe('old-access');
    expect(getRefreshToken()).toBe('old-refresh');
    await expect(refreshSession()).resolves.toBe(true);
    expect(getAccessToken()).toBe('fresh-access');
    expect(getRefreshToken()).toBe('fresh-refresh');
  });

  it('clears rejected credentials on unauthorized refresh', async () => {
    setRefreshToken('revoked');
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response('revoked', { status: 401 })));

    await expect(refreshSession()).resolves.toBe(false);
    expect(getAccessToken()).toBe('');
    expect(getRefreshToken()).toBe('');
  });
});
