import { describe, expect, it, vi } from 'vitest';
import { act, renderHook, waitFor } from '@testing-library/react';
import { StrictMode } from 'react';
import { runAction, useAsync } from './useAsync';

// useAsync / runAction 单测：薄封装层的三态行为与写操作三连。

describe('useAsync', () => {
  it('加载完成后 loading→false、data 就位', async () => {
    const { result } = renderHook(() => useAsync(() => Promise.resolve({ value: 41 }), []));
    await waitFor(() => expect(result.current.loading).toBe(false));
    expect(result.current.data).toEqual({ value: 41 });
    expect(result.current.error).toBe('');
  });

  it('fetcher 失败时 error 就位，reload 换 fetcher 后恢复', async () => {
    // deps=[] 时只有 mount 与 reload 触发 load；fetcher 经 fetcherRef 在每次
    // 渲染时刷新——rerender 换入新 fetcher 后，reload 取到的就是最新者。
    const { result, rerender } = renderHook(
      (fetcher: () => Promise<{ value: number }>) => useAsync(fetcher, []),
      { initialProps: () => Promise.reject(new Error('后端炸了')) },
    );
    await waitFor(() => expect(result.current.error).toBe('后端炸了'));
    expect(result.current.data).toBeNull();

    rerender(() => Promise.resolve({ value: 42 }));
    await act(async () => {
      await result.current.reload();
    });
    expect(result.current.error).toBe('');
    expect(result.current.data).toEqual({ value: 42 });
  });

  it('新请求取代旧请求：取消旧信号，慢响应不能覆盖新数据或 loading', async () => {
    let firstSignal: AbortSignal | undefined;
    let resolveFirst: ((value: string) => void) | undefined;
    let resolveSecond: ((value: string) => void) | undefined;
    const fetcher = vi.fn((signal: AbortSignal) => {
      if (!firstSignal) {
        firstSignal = signal;
        return new Promise<string>((resolve) => {
          resolveFirst = resolve;
        });
      }
      return new Promise<string>((resolve) => {
        resolveSecond = resolve;
      });
    });
    const { result, rerender } = renderHook(
      ({ query }: { query: string }) => useAsync((signal) => fetcher(signal), [query]),
      { initialProps: { query: 'slow-a' } },
    );
    await waitFor(() => expect(fetcher).toHaveBeenCalledTimes(1));
    rerender({ query: 'fast-b' });
    await waitFor(() => expect(fetcher).toHaveBeenCalledTimes(2));
    expect(firstSignal?.aborted).toBe(true);
    await act(async () => {
      resolveSecond?.('B');
    });
    expect(result.current.data).toBe('B');
    expect(result.current.loading).toBe(false);
    await act(async () => {
      resolveFirst?.('A');
    });
    expect(result.current.data).toBe('B');
    expect(result.current.error).toBe('');
    expect(result.current.loading).toBe(false);
  });

  it('旧请求的错误不能覆盖新请求的成功状态', async () => {
    let rejectFirst: ((reason?: unknown) => void) | undefined;
    let resolveSecond: ((value: string) => void) | undefined;
    const fetcher = vi.fn((_signal: AbortSignal) => {
      if (fetcher.mock.calls.length === 1) {
        return new Promise<string>((_, reject) => {
          rejectFirst = reject;
        });
      }
      return new Promise<string>((resolve) => {
        resolveSecond = resolve;
      });
    });
    const { result, rerender } = renderHook(
      ({ query }: { query: string }) => useAsync((signal) => fetcher(signal), [query]),
      { initialProps: { query: 'slow-a' } },
    );
    await waitFor(() => expect(fetcher).toHaveBeenCalledTimes(1));
    rerender({ query: 'fast-b' });
    await waitFor(() => expect(fetcher).toHaveBeenCalledTimes(2));
    await act(async () => {
      resolveSecond?.('B');
      rejectFirst?.(new Error('旧请求失败'));
    });
    expect(result.current.data).toBe('B');
    expect(result.current.error).toBe('');
    expect(result.current.loading).toBe(false);
  });

  it('卸载时取消读取，取消异常不变成页面错误', async () => {
    let signal: AbortSignal | undefined;
    const { result, unmount } = renderHook(() =>
      useAsync((requestSignal) => {
        signal = requestSignal;
        return new Promise<string>((_, reject) => {
          requestSignal.addEventListener('abort', () => reject(new Error('AbortError')));
        });
      }, []),
    );
    await waitFor(() => expect(signal).toBeDefined());
    unmount();
    expect(signal?.aborted).toBe(true);
    expect(result.current.error).toBe('');
  });

  it('StrictMode 重挂载时旧请求被取消，只保留当前请求结果', async () => {
    const signals: AbortSignal[] = [];
    const fetcher = vi.fn((signal: AbortSignal) => {
      signals.push(signal);
      return Promise.resolve(`result-${signals.length}`);
    });
    const { result } = renderHook(() => useAsync(fetcher, []), {
      wrapper: StrictMode,
    });
    await waitFor(() => expect(result.current.loading).toBe(false));
    expect(fetcher).toHaveBeenCalledTimes(2);
    expect(signals[0].aborted).toBe(true);
    expect(result.current.data).toBe('result-2');
  });
});

describe('runAction', () => {
  const messageApi = () => ({ success: vi.fn(), error: vi.fn() });

  it('成功路径：action → success 提示 → reload，busy 槽位先置后清', async () => {
    const message = messageApi();
    const reload = vi.fn();
    const setBusy = vi.fn();
    await runAction(message, async () => 'ok', {
      success: '已标记为已答',
      reload,
      busy: { set: setBusy, key: 'thread-1' },
    });
    expect(message.success).toHaveBeenCalledWith('已标记为已答');
    expect(reload).toHaveBeenCalledTimes(1);
    expect(setBusy).toHaveBeenNthCalledWith(1, 'thread-1');
    expect(setBusy).toHaveBeenLastCalledWith(null);
    expect(message.error).not.toHaveBeenCalled();
  });

  it('失败路径：不提示成功、不刷新，错误经 message.error 透出', async () => {
    const message = messageApi();
    const reload = vi.fn();
    await runAction(message, () => Promise.reject(new Error('提交内容冲突')), { success: '已标记为过期', reload });
    expect(message.error).toHaveBeenCalledWith('提交内容冲突');
    expect(message.success).not.toHaveBeenCalled();
    expect(reload).not.toHaveBeenCalled();
  });
});
