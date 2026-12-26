import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import '@testing-library/jest-dom/vitest';
import EventComposer from './EventComposer';
import { createComposition } from './model';

const voiceApi = vi.hoisted(() => ({ submitVoiceDraft: vi.fn() }));
vi.mock('../api', () => voiceApi);
beforeEach(() => { localStorage.clear(); voiceApi.submitVoiceDraft.mockReset().mockResolvedValue({ transcript: '西班牙一次射门', draft: { description: '西班牙一次射门' }, composition: { actions: [{ id: 'voice-shot', kind: 'shoot', teamId: 'home', actors: [{ kind: 'unknown', state: 'unknown', teamId: 'home' }], result: { main: 'in_net' } }], outcomes: [] } }); });
afterEach(cleanup);
function renderComposer() {
  const publish = vi.fn().mockResolvedValue(undefined);
  render(<EventComposer initial={createComposition('test', 'second_half', '62:00')} matchFactVersion={12} homeTeam="西班牙" awayTeam="德国" rosters={{ home: [], away: [] }} clock={{ period: 'second_half', elapsedSeconds: 3720, version: 8 }} onPreview={vi.fn().mockResolvedValue(undefined)} onPublish={publish} />);
  return publish;
}
async function parse() {
  fireEvent.change(screen.getByLabelText('语音转写内容'), { target: { value: '西班牙一次射门' } });
  fireEvent.click(screen.getByRole('button', { name: '解析并查看合并差异' }));
  await screen.findByText('事件描述', { selector: 'strong' });
}
function adopt(label: string) { fireEvent.click(within(screen.getByText(label, { selector: 'strong' }).closest('div')!).getByRole('button', { name: '采用此项建议' })); }

it('starts the next event with a fresh voice buffer after publishing the unified draft', async () => {
  const publish = renderComposer(); await parse(); adopt('事件描述');
  expect(screen.getByLabelText('事件描述')).toHaveValue('西班牙一次射门');
  fireEvent.click(screen.getByRole('button', { name: '发布完整事件' }));
  await waitFor(() => expect(publish).toHaveBeenCalledTimes(1));
  expect(await screen.findByText('完整事件已发布。')).toBeInTheDocument();
  expect(screen.getByLabelText('事件描述')).toHaveValue('');
  expect(screen.getByLabelText('语音转写内容')).toHaveValue('');
  expect(screen.getByRole('button', { name: '撤回本次语音' })).toBeDisabled();
  expect(screen.queryByText('动作：shoot · 待核实', { selector: 'strong' })).not.toBeInTheDocument();
});

it('discards a late old transcription after its event was published', async () => {
  let complete!: (value: { transcript: string; draft: { description: string } }) => void;
  voiceApi.submitVoiceDraft.mockImplementationOnce(() => new Promise(resolve => { complete = resolve; }));
  const publish = renderComposer();
  fireEvent.change(screen.getByLabelText('事件描述'), { target: { value: '导演已确认的片段' } });
  fireEvent.change(screen.getByLabelText('语音转写内容'), { target: { value: '尚未解析完的旧片段' } });
  fireEvent.click(screen.getByRole('button', { name: '解析并查看合并差异' }));
  fireEvent.click(screen.getByRole('button', { name: '发布完整事件' }));
  await waitFor(() => expect(publish).toHaveBeenCalledTimes(1));
  await screen.findByText('完整事件已发布。');
  await act(async () => { complete({ transcript: '迟到的旧转写', draft: { description: '迟到的旧转写' } }); });
  expect(screen.getByLabelText('事件描述')).toHaveValue('');
  expect(screen.getByLabelText('语音转写内容')).toHaveValue('');
  expect(screen.queryByText('迟到的旧转写')).not.toBeInTheDocument();
});

it('retains a voice action that a later manually added outcome now references', async () => {
  const publish = renderComposer(); await parse(); adopt('动作：shoot · 待核实');
  fireEvent.click(screen.getByRole('button', { name: '添加结果' }));
  const result = within(screen.getByTestId('outcome-card'));
  const linkedActions = result.getByLabelText('关联动作（可多选）') as HTMLSelectElement;
  linkedActions.options[0].selected = true; fireEvent.change(linkedActions);
  fireEvent.click(screen.getByRole('button', { name: '撤回本次语音' }));
  expect(screen.getByTestId('action-card')).toBeInTheDocument();
  expect(result.getByLabelText('关联动作（可多选）')).toHaveValue(['voice-shot']);
  expect(screen.getByText(/保留后来修改的 1 项/)).toBeInTheDocument();
  expect(publish).not.toHaveBeenCalled();
});
