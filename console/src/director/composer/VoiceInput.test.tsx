import { useState } from 'react';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import '@testing-library/jest-dom/vitest';
import VoiceInput from './VoiceInput';
import { createComposition, type Composition } from './model';

const api = vi.hoisted(() => ({ submitVoiceDraft: vi.fn() }));
vi.mock('../api', () => api);
const media = { enumerateDevices: vi.fn(), getUserMedia: vi.fn() };
const originalMedia = Object.getOwnPropertyDescriptor(navigator, 'mediaDevices');
const onChanged = vi.fn();
function Harness({ clock = { period: 'second_half', elapsedSeconds: 3720, version: 8 } }) {
  const [draft, setDraft] = useState<Composition>(() => ({ ...createComposition('test', 'second_half', '62:00'), description: '导演原先手写的内容' }));
  return <><label>当前描述<input value={draft.description} onChange={e => setDraft({ ...draft, description: e.target.value })} /></label><label>动作手动补充<input value={draft.actions[0]?.note ?? ''} onChange={e => setDraft({ ...draft, actions: draft.actions.map((a, i) => i === 0 ? { ...a, note: e.target.value } : a) })} /></label><pre data-testid="draft-snapshot">{JSON.stringify(draft)}</pre><VoiceInput draft={draft} clock={clock} onChange={next => { onChanged(next); setDraft(next); }} /></>;
}
beforeEach(() => {
  onChanged.mockReset(); api.submitVoiceDraft.mockReset(); media.enumerateDevices.mockReset().mockResolvedValue([{ kind: 'audioinput', deviceId: 'mic-2', label: 'USB 麦克风' }]); media.getUserMedia.mockReset();
  Object.defineProperty(navigator, 'mediaDevices', { configurable: true, value: media });
  api.submitVoiceDraft.mockResolvedValue({ transcript: '亚马尔传球后莫拉塔射门', draft: { description: '亚马尔传球后莫拉塔射门' }, composition: { actions: [{ id: 'voice-action', kind: 'shoot', teamId: 'home', actors: [{ kind: 'player', state: 'known', teamId: 'home', name: '莫拉塔' }], result: { main: 'in_net' } }], outcomes: [{ id: 'voice-goal', kind: 'goal', teamId: 'home', ruling: 'valid', review: 'none', verification: 'partial', source: '语音', description: '观察到入网' }] } });
});
afterEach(() => { cleanup(); vi.restoreAllMocks(); vi.unstubAllGlobals(); if (originalMedia) Object.defineProperty(navigator, 'mediaDevices', originalMedia); else Reflect.deleteProperty(navigator, 'mediaDevices'); });
function snapshot() { return JSON.parse(screen.getByTestId('draft-snapshot').textContent!) as Composition; }
function suggestion(label: string) { return within(screen.getByText(label, { selector: 'strong' }).closest('div')!); }
async function parseText() {
  fireEvent.change(screen.getByRole('textbox', { name: '语音转写内容' }), { target: { value: '亚马尔传球后莫拉塔射门' } });
  fireEvent.click(screen.getByRole('button', { name: '解析并查看合并差异' }));
  await screen.findByText('事件描述', { selector: 'strong' });
}

it('shows editable transcription and separate merge choices before changing the unified draft', async () => {
  render(<Harness />); await parseText();
  expect(api.submitVoiceDraft).toHaveBeenCalledWith('test', { text: '亚马尔传球后莫拉塔射门', occurredPeriod: 'second_half', occurredSeconds: 3720, capturedClockVersion: 8 });
  expect(onChanged).not.toHaveBeenCalled();
  expect(screen.getByLabelText('当前描述')).toHaveValue('导演原先手写的内容');
  expect(screen.getByLabelText('语音转写内容')).toHaveValue('亚马尔传球后莫拉塔射门');
  fireEvent.click(suggestion('事件描述').getByRole('button', { name: '保留当前内容' }));
  fireEvent.click(suggestion('动作：shoot · 莫拉塔').getByRole('button', { name: '采用此项建议' }));
  fireEvent.click(suggestion('结果建议：goal（待判定）').getByRole('button', { name: '采用此项建议' }));
  expect(snapshot()).toMatchObject({ description: '导演原先手写的内容', actions: [{ id: 'voice-action', kind: 'shoot' }], outcomes: [{ id: 'voice-goal', ruling: 'pending' }] });
  expect(onChanged).toHaveBeenCalledTimes(2);
  expect(screen.queryByRole('button', { name: /发布语音|语音发布/ })).not.toBeInTheDocument();
});

it('undoes only the voice patch and preserves later manual edits to that description and action', async () => {
  render(<Harness />); await parseText();
  fireEvent.click(suggestion('事件描述').getByRole('button', { name: '采用此项建议' }));
  fireEvent.click(suggestion('动作：shoot · 莫拉塔').getByRole('button', { name: '采用此项建议' }));
  fireEvent.click(suggestion('结果建议：goal（待判定）').getByRole('button', { name: '采用此项建议' }));
  fireEvent.change(screen.getByLabelText('当前描述'), { target: { value: '导演后来核实并改写的描述' } });
  fireEvent.change(screen.getByLabelText('动作手动补充'), { target: { value: '右脚补射' } });
  fireEvent.click(screen.getByRole('button', { name: '撤回本次语音' }));
  expect(snapshot()).toMatchObject({ description: '导演后来核实并改写的描述', actions: [{ id: 'voice-action', note: '右脚补射' }], outcomes: [] });
  expect(screen.getByRole('status')).toHaveTextContent('保留后来修改的 2 项');
  expect(screen.getByRole('button', { name: '撤回本次语音' })).toBeDisabled();
});

it('restores an unchanged field after undo while retaining the draft existing before voice input', async () => {
  render(<Harness />); await parseText();
  fireEvent.click(suggestion('事件描述').getByRole('button', { name: '采用此项建议' }));
  expect(screen.getByLabelText('当前描述')).toHaveValue('亚马尔传球后莫拉塔射门');
  fireEvent.click(screen.getByRole('button', { name: '撤回本次语音' }));
  expect(screen.getByLabelText('当前描述')).toHaveValue('导演原先手写的内容');
  expect(snapshot().actions).toEqual([]);
});

it('undoes the latest voice merge without rolling back an earlier accepted recording', async () => {
  render(<Harness />); await parseText();
  fireEvent.click(suggestion('事件描述').getByRole('button', { name: '采用此项建议' }));
  await parseText();
  fireEvent.click(suggestion('动作：shoot · 莫拉塔').getByRole('button', { name: '采用此项建议' }));
  fireEvent.click(screen.getByRole('button', { name: '撤回本次语音' }));
  expect(snapshot().actions).toEqual([]);
  expect(screen.getByLabelText('当前描述')).toHaveValue('亚马尔传球后莫拉塔射门');
});

it('keeps the capture time when a delayed parse crosses a stage boundary', async () => {
  let complete!: (value: { transcript: string; draft: Record<string, unknown> }) => void;
  api.submitVoiceDraft.mockImplementationOnce(() => new Promise(resolve => { complete = resolve; }));
  const mounted = render(<Harness />);
  fireEvent.change(screen.getByLabelText('语音转写内容'), { target: { value: '上半场最后一次进攻' } });
  fireEvent.click(screen.getByRole('button', { name: '解析并查看合并差异' }));
  mounted.rerender(<Harness clock={{ period: 'fulltime', elapsedSeconds: 5710, version: 9 }} />);
  complete({ transcript: '上半场最后一次进攻', draft: {} });
  expect(await screen.findByRole('status')).toBeInTheDocument();
  await waitFor(() => expect(screen.getByRole('status')).toHaveTextContent('采集跨越比赛阶段'));
  fireEvent.click(suggestion('采集时的阶段').getByRole('button', { name: '采用此项建议' }));
  fireEvent.click(suggestion('事件发生时间').getByRole('button', { name: '采用此项建议' }));
  expect(snapshot()).toMatchObject({ period: 'second_half', clock: '62:00' });
});

it('retains microphone selection and displays denied permission without losing the draft', async () => {
  media.getUserMedia.mockRejectedValueOnce(new Error('权限被拒绝'));
  render(<Harness />); fireEvent.click(screen.getByRole('button', { name: '刷新麦克风' }));
  expect(await screen.findByRole('option', { name: 'USB 麦克风' })).toBeInTheDocument();
  fireEvent.change(screen.getByRole('combobox', { name: '语音录入麦克风' }), { target: { value: 'mic-2' } });
  fireEvent.click(screen.getByRole('button', { name: '开始录音' }));
  await waitFor(() => expect(screen.getByRole('status')).toHaveTextContent('权限被拒绝'));
  expect(media.getUserMedia).toHaveBeenCalledWith(expect.objectContaining({ audio: expect.objectContaining({ deviceId: { exact: 'mic-2' } }) }));
  expect(screen.getByLabelText('当前描述')).toHaveValue('导演原先手写的内容');
  expect(api.submitVoiceDraft).not.toHaveBeenCalled();
});

it('stops the captured microphone and submits WAV for the same draft only after recording stops', async () => {
  const stopTrack = vi.fn(), closeContext = vi.fn().mockResolvedValue(undefined);
  const processor = { onaudioprocess: null as null | ((event: { inputBuffer: { getChannelData: () => Float32Array } }) => void), connect: vi.fn() };
  class RecordingContext {
    sampleRate = 48000; destination = {};
    createMediaStreamSource() { return { connect: vi.fn() }; }
    createScriptProcessor() { return processor; }
    close = closeContext;
  }
  vi.stubGlobal('AudioContext', RecordingContext);
  media.getUserMedia.mockResolvedValue({ getTracks: () => [{ stop: stopTrack }], getAudioTracks: () => [{ label: 'USB 麦克风' }] });
  render(<Harness />); fireEvent.click(screen.getByRole('button', { name: '开始录音' }));
  await screen.findByRole('button', { name: '停止录音' });
  expect(api.submitVoiceDraft).not.toHaveBeenCalled();
  processor.onaudioprocess!({ inputBuffer: { getChannelData: () => new Float32Array(24000).fill(0.05) } });
  fireEvent.click(screen.getByRole('button', { name: '停止录音' }));
  await waitFor(() => expect(api.submitVoiceDraft).toHaveBeenCalledTimes(1));
  expect(stopTrack).toHaveBeenCalledTimes(1); expect(closeContext).toHaveBeenCalledTimes(1);
  expect(api.submitVoiceDraft).toHaveBeenCalledWith('test', expect.objectContaining({ audioBase64: expect.stringMatching(/^data:audio\/wav;base64,/), audioMime: 'audio/wav', occurredPeriod: 'second_half', occurredSeconds: 3720, capturedClockVersion: 8 }));
  expect(onChanged).not.toHaveBeenCalled();
});

it('releases an active recording when leaving the director page without submitting unfinished speech', async () => {
  const stopTrack = vi.fn(), closeContext = vi.fn().mockResolvedValue(undefined);
  vi.stubGlobal('AudioContext', class { sampleRate = 16000; destination = {}; createMediaStreamSource() { return { connect() {} }; } createScriptProcessor() { return { onaudioprocess: null, connect() {} }; } close = closeContext; });
  media.getUserMedia.mockResolvedValue({ getTracks: () => [{ stop: stopTrack }], getAudioTracks: () => [{ label: '默认麦克风' }] });
  const mounted = render(<Harness />); fireEvent.click(screen.getByRole('button', { name: '开始录音' }));
  await screen.findByRole('button', { name: '停止录音' }); mounted.unmount();
  expect(stopTrack).toHaveBeenCalledTimes(1); expect(closeContext).toHaveBeenCalledTimes(1); expect(api.submitVoiceDraft).not.toHaveBeenCalled();
});
