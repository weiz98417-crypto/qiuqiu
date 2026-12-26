import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import '@testing-library/jest-dom/vitest';
import { MemoryRouter } from 'react-router-dom';
import { message } from 'antd';
import Recovery from './Recovery';
import type { RecoverySnapshot } from '../api/client';

const { apiMocks, operatorState } = vi.hoisted(() => ({
  apiMocks: {
    recovery: vi.fn(),
    recoverMemoryBacklog: vi.fn(),
    recoverBacklogEntry: vi.fn(),
    recoverDeletion: vi.fn(),
    recoverReflection: vi.fn(),
    recoverReminder: vi.fn(),
    recoverFactOutbox: vi.fn(),
    recoverSource: vi.fn(),
    recoverAutoBroadcast: vi.fn(),
  },
  operatorState: { isDirector: true },
}));

vi.mock('../api/client', async (importOriginal) => ({
  ...(await importOriginal<typeof import('../api/client')>()),
  consoleApi: apiMocks,
}));
vi.mock('../api/operator', () => ({ useOperator: () => operatorState }));

function payload(overrides: RecoverySnapshot['domains'] = {}): RecoverySnapshot {
  return { domains: {
    memory_backlog: { available: true, backlogDepth: 1, due: 1, items: [{ id: 7, status: 'failed' }] },
    deletion: { status: 'active' },
    reflection: { status: 'retryable', retryable: true, taskId: 'task-a' },
    reminder: { items: [
      { id: 'due-a', status: 'pending', retryable: true },
      { id: 'expired-a', status: 'pending', reasonCode: 'expired', retryable: false },
    ] },
    fact_outbox: { available: true, pending: 0, failed: 1, retryable: 1 },
    ...overrides,
  } };
}

function renderRecovery() { return render(<MemoryRouter><Recovery /></MemoryRouter>); }

async function queryScope(userId = 'user-a', matchId = 'match-a') {
  fireEvent.change(screen.getByLabelText('恢复用户 ID'), { target: { value: userId } });
  fireEvent.change(screen.getByLabelText('恢复比赛 ID'), { target: { value: matchId } });
  fireEvent.click(screen.getByRole('button', { name: '查询范围' }));
  await waitFor(() => expect(apiMocks.recovery).toHaveBeenLastCalledWith({ userId, matchId }, expect.any(AbortSignal)));
}

beforeEach(() => {
  operatorState.isDirector = true;
  for (const mock of Object.values(apiMocks)) mock.mockReset().mockResolvedValue({});
  apiMocks.recovery.mockResolvedValue(payload());
  const closeMessage = Object.assign(() => {}, { then: Promise.resolve(true).then.bind(Promise.resolve(true)) });
  vi.spyOn(message, 'success').mockReturnValue(closeMessage);
  vi.spyOn(message, 'error').mockReturnValue(closeMessage);
  vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} });
  window.matchMedia = vi.fn().mockImplementation(() => ({
    matches: false, addListener() {}, removeListener() {}, addEventListener() {}, removeEventListener() {},
  }));
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

it('keeps every recovery write disabled for a reader', async () => {
  operatorState.isDirector = false;
  renderRecovery();
  await queryScope();
  for (const label of ['重试全局到期 backlog', '重试单条', '重试反思', '重试事实 outbox', '重启数据源', '恢复自动播报']) {
    expect(await screen.findByRole('button', { name: label })).toBeDisabled();
  }
  expect(screen.getAllByRole('button', { name: '重试提醒' }).every((button) => button.hasAttribute('disabled'))).toBe(true);
});

it('shows unresolved persisted work and disables batch retry when no pending job is due', async () => {
  apiMocks.recovery.mockResolvedValue(payload({ memory_backlog: { available: true, backlogDepth: 3, pending: 2, parked: 1, due: 0 } }));
  renderRecovery();
  expect(await screen.findByText('需处理')).toBeVisible();
  expect(screen.getByRole('button', { name: '重试全局到期 backlog' })).toBeDisabled();
  expect(screen.getByText(/以下计数为全局统计/)).toBeVisible();
});

it('makes the global batch scope explicit even when a user is selected', async () => {
  renderRecovery();
  await queryScope();
  const retry = screen.getByRole('button', { name: '重试全局到期 backlog' });
  await waitFor(() => expect(retry).toBeEnabled());
  fireEvent.click(retry);
  expect(await screen.findByText(/将重试全局所有用户的到期任务/)).toBeInTheDocument();
  expect(apiMocks.recoverMemoryBacklog).not.toHaveBeenCalled();
});

it('confirms a recovery before calling its domain adapter with the selected user and task', async () => {
  renderRecovery();
  await queryScope();
  const retry = await screen.findByRole('button', { name: '重试反思' });
  await waitFor(() => expect(retry).toBeEnabled());
  fireEvent.click(retry);
  expect(apiMocks.recoverReflection).not.toHaveBeenCalled();
  fireEvent.click(await screen.findByRole('button', { name: /确\s*认/ }));
  await waitFor(() => expect(apiMocks.recoverReflection).toHaveBeenCalledWith('user-a', 'task-a'));
  expect(message.success).toHaveBeenCalledWith('反思恢复已提交');
});

it('reloads domain state after a failed retry so its updated attempt remains visible', async () => {
  apiMocks.recoverReflection.mockRejectedValue(new Error('downstream timeout'));
  renderRecovery();
  await queryScope();
  const retry = await screen.findByRole('button', { name: '重试反思' });
  await waitFor(() => expect(retry).toBeEnabled());
  const reads = apiMocks.recovery.mock.calls.length;
  fireEvent.click(retry);
  fireEvent.click(await screen.findByRole('button', { name: /确\s*认/ }));
  await waitFor(() => expect(message.error).toHaveBeenCalledWith('downstream timeout'));
  await waitFor(() => expect(apiMocks.recovery.mock.calls.length).toBeGreaterThan(reads));
});

it('rejects completed deletion, review rejection and expired reminders while allowing valid fact retries', async () => {
  apiMocks.recovery.mockResolvedValue(payload({
    deletion: { status: 'completed' },
    reflection: { status: 'review_rejected', retryable: false, taskId: 'task-a' },
  }));
  renderRecovery();
  await queryScope();
  await waitFor(() => expect(screen.getByRole('button', { name: '重试事实 outbox' })).toBeEnabled());
  expect(screen.getByRole('button', { name: '重试删除' })).toBeDisabled();
  expect(screen.getByRole('button', { name: '重试反思' })).toBeDisabled();
  const reminders = screen.getAllByRole('button', { name: '重试提醒' });
  expect(reminders[0]).toBeEnabled();
  expect(reminders[1]).toBeDisabled();
});

it('does not reuse the previous user task while a new scope is pending or failed', async () => {
  renderRecovery();
  await queryScope();
  await waitFor(() => expect(screen.getByRole('button', { name: '重试反思' })).toBeEnabled());
  let rejectQuery!: (error: Error) => void;
  apiMocks.recovery.mockImplementation(() => new Promise((_resolve, reject) => { rejectQuery = reject; }));
  await queryScope('user-b', 'match-b');
  expect(screen.getByRole('button', { name: '重试反思' })).toBeDisabled();
  await act(async () => { rejectQuery(new Error('domain recovery unavailable')); });
  expect(screen.getByRole('button', { name: '重试反思' })).toBeDisabled();
  expect(apiMocks.recoverReflection).not.toHaveBeenCalled();
});

it('requires API-Sports configuration and preserves the fixture in the domain request', async () => {
  renderRecovery();
  await queryScope();
  fireEvent.mouseDown(screen.getByLabelText('恢复数据源类型'));
  fireEvent.click(await screen.findByText('API-Sports'));
  const retry = screen.getByRole('button', { name: '重启数据源' });
  expect(retry).toBeDisabled();
  fireEvent.change(screen.getByLabelText('恢复数据源 Fixture ID'), { target: { value: '123' } });
  await waitFor(() => expect(retry).toBeEnabled());
  fireEvent.click(retry);
  fireEvent.click(await screen.findByRole('button', { name: /确\s*认/ }));
  await waitFor(() => expect(apiMocks.recoverSource).toHaveBeenCalledWith('match-a', { type: 'api-sports', fixtureId: 123 }));
});
