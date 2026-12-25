import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import '@testing-library/jest-dom/vitest';
import { App as AntApp, ConfigProvider } from 'antd';
import { Link, MemoryRouter, Route, Routes } from 'react-router-dom';
import DirectorLive from './DirectorLive';
import { createComposition, newOutcome, type Command, type Composition, type CompositionResult } from '../director/composer/model';

const api = vi.hoisted(() => ({ loadConfig: vi.fn(), loadClock: vi.fn(), loadEvents: vi.fn(), patchClock: vi.fn(), correctEvent: vi.fn(), factTransition: vi.fn(), resolveConflict: vi.fn() }));
const compositionApi = vi.hoisted(() => ({ listCompositions: vi.fn(), listCompositionRevisions: vi.fn(), previewComposition: vi.fn(), publishComposition: vi.fn() }));
vi.mock('../director/api', () => api);
vi.mock('../director/composer/model', async (importOriginal) => ({ ...await importOriginal<typeof import('../director/composer/model')>(), ...compositionApi }));
vi.mock('../director/composer/VoiceInput', () => ({ default: () => null }));

const currentClock = { period: 'first_half', elapsedSeconds: 840, running: false, version: 7 };
function result(command: Command, score = { home: 1, away: 0 }): CompositionResult {
  return { composition: { ...command.composition, revision: command.expectedRevision + 1, status: command.mode === 'candidate' ? 'candidate' : command.mode === 'revoke' ? 'revoked' : 'published' }, snapshot: { score }, matchFactVersion: 13, warnings: [] };
}
function historyRecord(status = 'published'): Composition {
  const c = createComposition('test', 'first_half', '12:00');
  return { ...c, id: 'existing-composition', revision: 2, status, title: '已录补射进球', description: '射门被挡后补射得分', outcomes: [{ ...newOutcome('goal'), id: 'existing-goal', factId: 'goal-fact', factRevision: 2, ruling: 'valid' }] };
}
beforeEach(() => {
  localStorage.clear();
  for (const mock of [...Object.values(api), ...Object.values(compositionApi)]) mock.mockReset().mockResolvedValue({});
  api.loadConfig.mockResolvedValue({ config: { homeTeam: '西班牙', awayTeam: '德国', homePlayers: [{ name: '亚马尔', number: '19' }, { name: '莫拉塔', number: '7' }], awayPlayers: [{ name: '诺伊尔', number: '1' }] }, snapshot: { score: { home: 1, away: 0 } } });
  api.loadClock.mockResolvedValue({ clock: currentClock });
  api.loadEvents.mockResolvedValue({ events: [{ id: 'existing-note', factId: 'note-fact', eventType: 'operator_note', status: 'active', factStatus: 'confirmed', description: '旧版事实保留原内容' }], conflicts: [] });
  compositionApi.listCompositions.mockResolvedValue({ compositions: [], matchFactVersion: 12 });
  compositionApi.previewComposition.mockImplementation(async (_id: string, cmd: Command) => result(cmd));
  compositionApi.publishComposition.mockImplementation(async (_id: string, cmd: Command) => result(cmd));
  api.patchClock.mockResolvedValue({ clock: { ...currentClock, period: 'second_half', elapsedSeconds: 2700, version: 8 } });
  vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} });
  window.matchMedia = vi.fn().mockImplementation(() => ({ matches: false, addListener() {}, removeListener() {}, addEventListener() {}, removeEventListener() {} }));
});
afterEach(() => { cleanup(); vi.restoreAllMocks(); vi.unstubAllGlobals(); });
async function renderDirector() {
  const mounted = render(<ConfigProvider theme={{ token: { motion: false } }}><AntApp><MemoryRouter initialEntries={['/console/match/test/director']}><Link to="/console/match/next/director">切换下一场测试</Link><Routes><Route path="/console/match/:matchId/director" element={<DirectorLive />} /></Routes></MemoryRouter></AntApp></ConfigProvider>);
  await screen.findByRole('region', { name: '完整事件工作区' });
  return mounted;
}
const change = (label: string, value: string) => fireEvent.change(screen.getByLabelText(label), { target: { value } });
const latestCommand = () => compositionApi.publishComposition.mock.calls.at(-1)![1] as Command;
function deferred<T>() {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>(done => { resolve = done; });
  return { promise, resolve };
}

it('publishes the typed description and both teams multiple actions as one complete event', async () => {
  await renderDirector();
  change('事件描述', '亚马尔与莫拉塔配合，诺伊尔扑救挡出');
  fireEvent.click(screen.getByRole('button', { name: '添加动作' }));
  let cards = screen.getAllByTestId('action-card');
  fireEvent.click(within(cards[0]).getByRole('button', { name: '选择参与者' }));
  fireEvent.click(screen.getByRole('button', { name: '19 亚马尔' }));
  fireEvent.click(screen.getByRole('button', { name: '7 莫拉塔' }));
  fireEvent.click(screen.getByRole('button', { name: '德国名单' }));
  fireEvent.click(screen.getByRole('button', { name: '添加动作' }));
  cards = screen.getAllByTestId('action-card');
  fireEvent.change(within(cards[1]).getByLabelText('足球动作'), { target: { value: 'save' } });
  fireEvent.click(within(cards[1]).getByRole('button', { name: '选择参与者' }));
  fireEvent.click(screen.getByRole('button', { name: '1 诺伊尔' }));
  fireEvent.click(screen.getByRole('button', { name: '西班牙名单' }));
  expect(cards[0]).toHaveTextContent('亚马尔'); expect(cards[0]).toHaveTextContent('莫拉塔'); expect(cards[1]).toHaveTextContent('诺伊尔');
  expect(screen.getByLabelText('事件描述')).toHaveValue('亚马尔与莫拉塔配合，诺伊尔扑救挡出');
  fireEvent.click(screen.getByRole('button', { name: '发布完整事件' }));
  await waitFor(() => expect(compositionApi.publishComposition).toHaveBeenCalledTimes(1));
  const cmd = latestCommand();
  expect(cmd).toMatchObject({ expectedRevision: 0, expectedMatchFactVersion: 12, mode: 'publish', composition: { description: '亚马尔与莫拉塔配合，诺伊尔扑救挡出' } });
  expect(cmd.composition.actions).toMatchObject([{ teamId: 'home', actors: [{ name: '亚马尔' }, { name: '莫拉塔' }] }, { teamId: 'away', kind: 'save', actors: [{ name: '诺伊尔' }] }]);
  expect(cmd.composition.outcomes).toEqual([]);
});

it('shows preview rejection and retains the draft without publishing partial child facts', async () => {
  compositionApi.previewComposition.mockRejectedValueOnce(new Error('请先补充来源'));
  await renderDirector(); change('事件描述', '结果已知，过程稍后补录');
  fireEvent.click(screen.getByRole('button', { name: '添加结果' }));
  fireEvent.click(screen.getByRole('button', { name: '发布完整事件' }));
  expect(await screen.findByText('请先补充来源')).toBeInTheDocument();
  expect(screen.getByLabelText('事件描述')).toHaveValue('结果已知，过程稍后补录');
  expect(screen.getAllByTestId('outcome-card')).toHaveLength(1);
  expect(compositionApi.publishComposition).not.toHaveBeenCalled();
});

it('keeps the same durable command after a lost response and page reopening', async () => {
  compositionApi.publishComposition.mockRejectedValueOnce(new Error('提交响应丢失'));
  const mounted = await renderDirector(); change('事件描述', '防线正在前压');
  fireEvent.click(screen.getByRole('button', { name: '添加动作' }));
  fireEvent.click(screen.getByRole('button', { name: '发布完整事件' }));
  expect(await screen.findByText('提交响应丢失')).toBeInTheDocument();
  const first = latestCommand(); mounted.unmount();
  await renderDirector();
  expect(screen.getByLabelText('事件描述')).toHaveValue('防线正在前压');
  fireEvent.click(screen.getByRole('button', { name: '发布完整事件' }));
  await waitFor(() => expect(compositionApi.publishComposition).toHaveBeenCalledTimes(2));
  expect(latestCommand()).toEqual(first);
});

it('opens and cancels score calibration with current values while preserving the main draft', async () => {
  await renderDirector(); change('事件描述', '待提交的攻防片段');
  fireEvent.click(screen.getByRole('button', { name: '修改比分' }));
  const dialog = within(await screen.findByRole('dialog'));
  expect(dialog.getByRole('spinbutton', { name: '主队比分' })).toHaveValue('1');
  expect(dialog.getByRole('spinbutton', { name: '客队比分' })).toHaveValue('0');
  fireEvent.change(dialog.getByRole('spinbutton', { name: '主队比分' }), { target: { value: '3' } });
  fireEvent.click(dialog.getByRole('button', { name: /取\s*消/ }));
  await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());
  expect(compositionApi.publishComposition).not.toHaveBeenCalled();
  expect(screen.getByLabelText('事件描述')).toHaveValue('待提交的攻防片段');
  fireEvent.click(screen.getByRole('button', { name: '修改比分' }));
  expect(within(await screen.findByRole('dialog')).getByRole('spinbutton', { name: '主队比分' })).toHaveValue('1');
});

it('publishes score calibration as its own facts-only composition without replacing the draft', async () => {
  compositionApi.publishComposition.mockImplementation(async (_id: string, cmd: Command) => result(cmd, { home: 2, away: 1 }));
  await renderDirector(); change('事件描述', '尚未提交的连续攻防');
  fireEvent.click(screen.getByRole('button', { name: '添加动作' }));
  fireEvent.click(screen.getByRole('button', { name: '修改比分' }));
  const dialog = within(await screen.findByRole('dialog'));
  fireEvent.change(dialog.getByRole('spinbutton', { name: '主队比分' }), { target: { value: '2' } });
  fireEvent.change(dialog.getByRole('spinbutton', { name: '客队比分' }), { target: { value: '1' } });
  fireEvent.change(dialog.getByRole('textbox', { name: '更正原因' }), { target: { value: ' 回放核对 ' } });
  fireEvent.click(dialog.getByRole('button', { name: /确认更正/ }));
  await waitFor(() => expect(compositionApi.publishComposition).toHaveBeenCalledTimes(1));
  expect(latestCommand()).toMatchObject({ expectedRevision: 0, expectedMatchFactVersion: 12, reason: '回放核对', composition: { period: 'first_half', clock: '14:00', response: { mode: 'facts_only' }, actions: [], outcomes: [{ kind: 'score_calibration', ruling: 'valid', calibration: { before: { home: 1, away: 0 }, after: { home: 2, away: 1 }, reason: '回放核对' } }] } });
  await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());
  expect(screen.getByLabelText('事件描述')).toHaveValue('尚未提交的连续攻防');
  expect(screen.getAllByTestId('action-card')).toHaveLength(1); expect(api.correctEvent).not.toHaveBeenCalled();
});

it('requires a calibration reason and retains inputs and command identity after failure', async () => {
  compositionApi.publishComposition.mockRejectedValueOnce(new Error('校准提交失败'));
  await renderDirector(); fireEvent.click(screen.getByRole('button', { name: '修改比分' }));
  const dialog = within(await screen.findByRole('dialog'));
  fireEvent.change(dialog.getByRole('spinbutton', { name: '主队比分' }), { target: { value: '2' } });
  fireEvent.click(dialog.getByRole('button', { name: /确认更正/ }));
  expect(await dialog.findByText('请填写更正原因')).toBeInTheDocument();
  expect(compositionApi.publishComposition).not.toHaveBeenCalled();
  fireEvent.change(dialog.getByRole('textbox', { name: '更正原因' }), { target: { value: '比分核对' } });
  fireEvent.click(dialog.getByRole('button', { name: /确认更正/ }));
  expect(await screen.findByText('校准提交失败')).toBeInTheDocument();
  const first = latestCommand();
  expect(dialog.getByRole('spinbutton', { name: '主队比分' })).toHaveValue('2');
  expect(dialog.getByRole('textbox', { name: '更正原因' })).toHaveValue('比分核对');
  fireEvent.click(dialog.getByRole('button', { name: /确认更正/ }));
  await waitFor(() => expect(compositionApi.publishComposition).toHaveBeenCalledTimes(2)); expect(latestCommand()).toEqual(first);
});

it('applies a selected stage explicitly and keeps the independent event time and draft', async () => {
  await renderDirector(); change('事件描述', '上半场待补的机会'); change('事件发生时间', '13:32'); change('目标比赛阶段', 'second_half');
  expect(api.patchClock).not.toHaveBeenCalled();
  fireEvent.click(screen.getByRole('button', { name: /应用阶段|开始下半场/ }));
  await waitFor(() => expect(api.patchClock).toHaveBeenCalledWith('test', expect.objectContaining({ action: 'apply_stage', period: 'second_half', expectedVersion: 7, commandId: expect.any(String) })));
  expect(screen.getByLabelText('事件描述')).toHaveValue('上半场待补的机会');
  expect(screen.getByLabelText('事件发生阶段')).toHaveValue('first_half'); expect(screen.getByLabelText('事件发生时间')).toHaveValue('13:32');
});

it('pulls a complete event into revision and restores the separate unsent new draft', async () => {
  compositionApi.listCompositions.mockResolvedValue({ compositions: [historyRecord()], matchFactVersion: 12 });
  await renderDirector(); change('事件描述', '尚未发送的新进攻');
  const history = within(screen.getByRole('region', { name: '完整事件历史' }));
  fireEvent.click(history.getByText(/12:00.*已录补射进球/, { selector: 'summary' })); fireEvent.click(history.getByRole('button', { name: '拉回更正' }));
  expect(screen.getByLabelText('事件描述')).toHaveValue('射门被挡后补射得分'); expect(screen.getByLabelText('补充／更正原因')).toBeInTheDocument();
  fireEvent.click(screen.getByRole('button', { name: '返回新事件草稿' }));
  expect(screen.getByLabelText('事件描述')).toHaveValue('尚未发送的新进攻'); expect(compositionApi.publishComposition).not.toHaveBeenCalled();
});

it('requires a reason to confirm a candidate and sends the existing composition revision', async () => {
  compositionApi.listCompositions.mockResolvedValue({ compositions: [historyRecord('candidate')], matchFactVersion: 12 });
  await renderDirector(); const history = within(screen.getByRole('region', { name: '完整事件历史' }));
  fireEvent.click(history.getByText(/12:00.*已录补射进球/, { selector: 'summary' })); fireEvent.click(history.getByRole('button', { name: '确认完整事件' }));
  expect(await screen.findByText('请填写历史操作原因。')).toBeInTheDocument(); expect(compositionApi.publishComposition).not.toHaveBeenCalled();
  fireEvent.change(history.getByLabelText('确认／撤销原因'), { target: { value: '官方比赛中心核对' } });
  fireEvent.click(history.getByRole('button', { name: '确认完整事件' }));
  await waitFor(() => expect(compositionApi.publishComposition).toHaveBeenCalledTimes(1));
  expect(latestCommand()).toMatchObject({ expectedRevision: 2, expectedMatchFactVersion: 12, reason: '官方比赛中心核对', mode: 'publish', composition: { id: 'existing-composition' } });
});

it('keeps legacy fact correction available without inventing process or replacing the new draft', async () => {
  await renderDirector(); change('事件描述', '新草稿内容');
  fireEvent.click(within(screen.getByTestId('timeline-existing-note')).getByRole('button', { name: '拉回更正' }));
  const dialog = within(await screen.findByRole('dialog'));
  expect(dialog.getByLabelText('事件描述')).toHaveValue('旧版事实保留原内容');
  fireEvent.change(dialog.getByLabelText('事件描述'), { target: { value: '旧版事实更正后的内容' } });
  fireEvent.change(dialog.getByLabelText('更正或采用原因'), { target: { value: '核对原记录' } });
  fireEvent.click(dialog.getByRole('button', { name: '确认并发送给球球' }));
  await waitFor(() => expect(api.correctEvent).toHaveBeenCalledWith('test', 'existing-note', expect.objectContaining({ description: '旧版事实更正后的内容', eventType: 'operator_note' })));
  expect(compositionApi.publishComposition).not.toHaveBeenCalled(); expect(screen.getByLabelText('事件描述')).toHaveValue('新草稿内容');
});

it('round-trips a legacy goal with both teams, all role participants, original phase/time and score', async () => {
  api.loadEvents.mockResolvedValue({ events: [{ id: 'old-goal', factId: 'old-goal-fact', eventType: 'goal', period: 'first_half', clock: '09:12', teamId: 'home', teamName: '西班牙', playerName: '莫拉塔', score: { home: 1, away: 0 }, status: 'active', factStatus: 'confirmed', description: '亚马尔传中，莫拉塔破门', intensity: 5, recommendedAction: 'celebrate', proactiveText: '漂亮的团队进球', participants: [{ role: 'scorer', name: '莫拉塔', teamId: 'home', teamName: '西班牙' }, { role: 'assist', name: '亚马尔', teamId: 'home', teamName: '西班牙' }, { role: 'defender', name: '诺伊尔', teamId: 'away', teamName: '德国' }, { role: 'defender', name: '吕迪格', teamId: 'away', teamName: '德国' }] }], conflicts: [] });
  await renderDirector(); change('事件描述', '新草稿不丢失');
  fireEvent.click(within(screen.getByTestId('timeline-old-goal')).getByRole('button', { name: '拉回更正' }));
  const dialog = within(await screen.findByRole('dialog'));
  expect(dialog.getByLabelText('事件时间')).toHaveValue('09:12');
  expect(dialog.getByLabelText('既有事件发生阶段')).toHaveValue('first_half');
  expect(dialog.getByLabelText('球球主动话术')).toHaveValue('漂亮的团队进球');
  expect(dialog.getByRole('group', { name: '防守相关' })).toHaveTextContent('诺伊尔');
  expect(dialog.getByRole('group', { name: '防守相关' })).toHaveTextContent('吕迪格');
  fireEvent.change(dialog.getByLabelText('事件时间'), { target: { value: '09:13' } });
  fireEvent.change(dialog.getByLabelText('更正或采用原因'), { target: { value: '核实发生时间' } });
  fireEvent.click(dialog.getByRole('button', { name: '确认并发送给球球' }));
  await waitFor(() => expect(api.correctEvent).toHaveBeenCalledWith('test', 'old-goal', expect.objectContaining({ eventType: 'goal', period: 'first_half', clock: '09:13', score: { home: 1, away: 0 }, proactiveText: '漂亮的团队进球', recommendedAction: 'celebrate', intensity: 5, participants: [{ role: 'scorer', name: '莫拉塔', teamId: 'home', teamName: '西班牙' }, { role: 'assist', name: '亚马尔', teamId: 'home', teamName: '西班牙' }, { role: 'defender', name: '诺伊尔', teamId: 'away', teamName: '德国' }, { role: 'defender', name: '吕迪格', teamId: 'away', teamName: '德国' }] })));
  await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());
  expect(screen.getByLabelText('事件描述')).toHaveValue('新草稿不丢失');
});

it.each(['-1', '1.5'])('rejects non-negative-integer score violations (%s) without changing input or publishing', async value => {
  await renderDirector(); fireEvent.click(screen.getByRole('button', { name: '修改比分' }));
  const dialog = within(await screen.findByRole('dialog'));
  fireEvent.change(dialog.getByRole('spinbutton', { name: '主队比分' }), { target: { value } });
  fireEvent.change(dialog.getByRole('textbox', { name: '更正原因' }), { target: { value: '比分核对' } });
  fireEvent.click(dialog.getByRole('button', { name: '确认更正' }));
  expect(await dialog.findByText('比分须为非负整数')).toBeInTheDocument();
  expect(dialog.getByRole('spinbutton', { name: '主队比分' })).toHaveValue(value);
  expect(compositionApi.previewComposition).not.toHaveBeenCalled();
  expect(compositionApi.publishComposition).not.toHaveBeenCalled();
});

it('edits legacy primary player, defenders and phase without clearing other roles', async () => {
  api.loadEvents.mockResolvedValue({ events: [{ id: 'old-goal', eventType: 'goal', period: 'first_half', clock: '09:12', teamId: 'home', score: { home: 1, away: 0 }, description: '莫拉塔进球', status: 'active', factStatus: 'confirmed', participants: [{ role: 'scorer', name: '莫拉塔', teamId: 'home', teamName: '西班牙' }, { role: 'assist', name: '佩德里', teamId: 'home', teamName: '西班牙' }, { role: 'assist', name: '奥尔莫', teamId: 'home', teamName: '西班牙' }] }], conflicts: [] });
  await renderDirector();
  fireEvent.click(within(screen.getByTestId('timeline-old-goal')).getByRole('button', { name: '拉回更正' }));
  const dialog = within(await screen.findByRole('dialog'));
  fireEvent.change(dialog.getByLabelText('主参与人'), { target: { value: '亚马尔' } });
  fireEvent.change(dialog.getByLabelText('既有事件发生阶段'), { target: { value: 'second_half' } });
  fireEvent.mouseDown(dialog.getByRole('combobox', { name: '既有事件防守相关' }));
  fireEvent.click(await screen.findByText('诺伊尔', { selector: '.ant-select-item-option-content' }));
  fireEvent.change(dialog.getByLabelText('更正或采用原因'), { target: { value: '核实射手及阶段' } });
  fireEvent.click(dialog.getByRole('button', { name: '确认并发送给球球' }));
  await waitFor(() => expect(api.correctEvent).toHaveBeenCalledWith('test', 'old-goal', expect.objectContaining({ period: 'second_half', playerName: '亚马尔', participants: expect.arrayContaining([{ role: 'assist', name: '佩德里', teamId: 'home', teamName: '西班牙' }, { role: 'assist', name: '奥尔莫', teamId: 'home', teamName: '西班牙' }, { role: 'scorer', name: '亚马尔', teamId: 'home', teamName: '西班牙' }, { role: 'defender', name: '诺伊尔', teamId: 'away', teamName: '德国' }]) })));
});

it('retains an old score calibration target while correcting only its description', async () => {
  api.loadEvents.mockResolvedValue({ events: [{ id: 'old-calibration', eventType: 'score_correction', period: 'first_half', clock: '09:12', teamId: '', score: { home: 1, away: 0 }, description: '旧比分校准', status: 'active', factStatus: 'confirmed', proactiveText: '__quiet__' }], conflicts: [] });
  await renderDirector();
  fireEvent.click(within(screen.getByTestId('timeline-old-calibration')).getByRole('button', { name: '拉回更正' }));
  const dialog = within(await screen.findByRole('dialog'));
  expect(dialog.getByLabelText('更正后主队比分')).toHaveValue(1);
  fireEvent.change(dialog.getByLabelText('事件描述'), { target: { value: '补充校准依据' } });
  fireEvent.change(dialog.getByLabelText('更正或采用原因'), { target: { value: '核实依据' } });
  fireEvent.click(dialog.getByRole('button', { name: '确认并发送给球球' }));
  await waitFor(() => expect(api.correctEvent).toHaveBeenCalledWith('test', 'old-calibration', expect.objectContaining({ eventType: 'score_correction', score: { home: 1, away: 0 }, proactiveText: '__quiet__', clock: '09:12', description: '补充校准依据' })));
});

it('rejects a score calibration that does not change the public score', async () => {
  await renderDirector(); fireEvent.click(screen.getByRole('button', { name: '修改比分' }));
  const dialog = within(await screen.findByRole('dialog'));
  fireEvent.change(dialog.getByRole('textbox', { name: '更正原因' }), { target: { value: '比分核对' } });
  fireEvent.click(dialog.getByRole('button', { name: '确认更正' }));
  expect(await screen.findByText('目标比分必须与当前公开比分不同')).toBeInTheDocument();
  expect(compositionApi.publishComposition).not.toHaveBeenCalled();
  expect(screen.getByRole('dialog')).toBeInTheDocument();
});

it('reads and displays each persisted revision without replacing the unsent draft',async()=>{
  const current=historyRecord();
  compositionApi.listCompositions.mockResolvedValue({compositions:[current],matchFactVersion:12});
  compositionApi.listCompositionRevisions.mockResolvedValue({revisions:[{...current,revision:1,description:'最初只确认得分队'},{...current,revision:2,description:'随后确认射手及补射过程'}]});
  await renderDirector();change('事件描述','新草稿保持编辑中');
  const history=within(screen.getByRole('region',{name:'完整事件历史'}));
  fireEvent.click(history.getByText(/12:00.*已录补射进球/,{selector:'summary'}));
  fireEvent.click(history.getByRole('button',{name:'读取修订历史'}));
  await waitFor(()=>expect(compositionApi.listCompositionRevisions).toHaveBeenCalledWith('test','existing-composition'));
  fireEvent.click(await history.findByText(/修订版本 v1/,{selector:'summary'}));
  fireEvent.click(history.getByText(/修订版本 v2/,{selector:'summary'}));
  expect(history.getByText('最初只确认得分队',{selector:'p'})).toBeInTheDocument();
  expect(history.getByText('随后确认射手及补射过程',{selector:'p'})).toBeInTheDocument();
  expect(screen.getByLabelText('事件描述')).toHaveValue('新草稿保持编辑中');
  expect(compositionApi.publishComposition).not.toHaveBeenCalled();
});

it('keeps the accepted publication score and version when an older refresh resolves afterwards', async () => {
  await renderDirector();
  const stale = deferred<{ compositions: Composition[]; matchFactVersion: number }>();
  const followup = deferred<{ compositions: Composition[]; matchFactVersion: number }>();
  compositionApi.listCompositions.mockReturnValueOnce(stale.promise).mockReturnValueOnce(followup.promise);
  fireEvent.click(screen.getByRole('button', { name: '刷新比赛状态' }));
  change('事件描述', '新发布的进攻'); fireEvent.click(screen.getByRole('button', { name: '添加动作' }));
  compositionApi.publishComposition.mockImplementation(async (_id: string, cmd: Command) => result(cmd, { home: 2, away: 0 }));
  fireEvent.click(screen.getByRole('button', { name: '发布完整事件' }));
  await screen.findByText('完整事件已发布。');
  stale.resolve({ compositions: [], matchFactVersion: 12 });
  await waitFor(() => expect(screen.getByRole('region', { name: '完整事件历史' })).toHaveTextContent('新发布的进攻'));
  fireEvent.click(screen.getByRole('button', { name: '修改比分' }));
  const dialog = within(await screen.findByRole('dialog'));
  expect(dialog.getByRole('spinbutton', { name: '主队比分' })).toHaveValue('2');
  fireEvent.click(dialog.getByRole('button', { name: /取\s*消/ }));
  await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());
  change('事件描述', '下一个片段'); fireEvent.click(screen.getByRole('button', { name: '添加动作' }));
  fireEvent.click(screen.getByRole('button', { name: '发布完整事件' }));
  await waitFor(() => expect(compositionApi.publishComposition).toHaveBeenCalledTimes(2));
  expect(latestCommand().expectedMatchFactVersion).toBe(13);
  followup.resolve({ compositions: [], matchFactVersion: 12 });
});

it('accepts only the most recently requested refresh when reads complete out of order', async () => {
  await renderDirector();
  const first = deferred<{ compositions: Composition[]; matchFactVersion: number }>();
  compositionApi.listCompositions.mockReturnValueOnce(first.promise).mockResolvedValueOnce({ compositions: [{ ...historyRecord(), title: '较新的刷新结果' }], matchFactVersion: 14 });
  fireEvent.click(screen.getByRole('button', { name: '刷新比赛状态' }));
  fireEvent.click(screen.getByRole('button', { name: '刷新比赛状态' }));
  await screen.findByText(/较新的刷新结果/, { selector: 'summary' });
  first.resolve({ compositions: [{ ...historyRecord(), title: '过期读取不该覆盖' }], matchFactVersion: 12 });
  await waitFor(() => expect(screen.queryByText(/过期读取不该覆盖/, { selector: 'summary' })).not.toBeInTheDocument());
  change('事件描述', '最新水位后发布'); fireEvent.click(screen.getByRole('button', { name: '添加动作' })); fireEvent.click(screen.getByRole('button', { name: '发布完整事件' }));
  await waitFor(() => expect(compositionApi.publishComposition).toHaveBeenCalledTimes(1));
  expect(latestCommand().expectedMatchFactVersion).toBe(14);
});

it('isolates late reads and publications from a different match route', async () => {
  await renderDirector();
  const oldRead = deferred<{ compositions: Composition[]; matchFactVersion: number }>();
  const oldWrite = deferred<CompositionResult>();
  compositionApi.listCompositions.mockReturnValueOnce(oldRead.promise).mockResolvedValue({ compositions: [], matchFactVersion: 2 });
  compositionApi.publishComposition.mockReturnValueOnce(oldWrite.promise);
  fireEvent.click(screen.getByRole('button', { name: '刷新比赛状态' }));
  change('事件描述', '上一场的提交'); fireEvent.click(screen.getByRole('button', { name: '添加动作' })); fireEvent.click(screen.getByRole('button', { name: '发布完整事件' }));
  await waitFor(() => expect(compositionApi.publishComposition).toHaveBeenCalledTimes(1));
  const oldCommand = latestCommand();
  fireEvent.click(screen.getByRole('link', { name: '切换下一场测试' }));
  await waitFor(() => expect(screen.getByLabelText('事件描述')).toHaveValue(''));
  oldRead.resolve({ compositions: [{ ...historyRecord(), title: '上一场旧读取' }], matchFactVersion: 16 });
  oldWrite.resolve(result(oldCommand, { home: 8, away: 7 }));
  await waitFor(() => expect(screen.queryByText(/上一场旧读取/, { selector: 'summary' })).not.toBeInTheDocument());
  expect(screen.getByLabelText('事件描述')).toHaveValue('');
  change('事件描述', '下一场事件'); fireEvent.click(screen.getByRole('button', { name: '添加动作' })); fireEvent.click(screen.getByRole('button', { name: '发布完整事件' }));
  await waitFor(() => expect(compositionApi.publishComposition).toHaveBeenCalledTimes(2));
  expect(compositionApi.publishComposition.mock.calls[1][0]).toBe('next');
  expect(latestCommand().expectedMatchFactVersion).toBe(2);
});

it('reports a successful publish separately from a follow-up refresh failure', async () => {
  compositionApi.listCompositions.mockResolvedValue({ compositions: [historyRecord('candidate')], matchFactVersion: 12 });
  await renderDirector();
  const history = within(screen.getByRole('region', { name: '完整事件历史' }));
  fireEvent.click(history.getByText(/12:00.*已录补射进球/, { selector: 'summary' }));
  fireEvent.change(history.getByLabelText('确认／撤销原因'), { target: { value: '官方确认' } });
  compositionApi.listCompositions.mockRejectedValue(new Error('读取暂不可用'));
  fireEvent.click(history.getByRole('button', { name: '确认完整事件' }));
  expect(await screen.findByText(/操作已保存；状态刷新失败/)).toBeInTheDocument();
  expect(history.queryByRole('button', { name: '确认完整事件' })).not.toBeInTheDocument();
  expect(history.getByText(/已发布/, { selector: 'summary' })).toBeInTheDocument();
  expect(compositionApi.publishComposition).toHaveBeenCalledTimes(1);
});

it('keeps an accepted clock operation successful when its follow-up read fails', async () => {
  await renderDirector();
  compositionApi.listCompositions.mockRejectedValue(new Error('读取暂不可用'));
  change('目标比赛阶段', 'second_half'); fireEvent.click(screen.getByRole('button', { name: /应用阶段|开始下半场/ }));
  await waitFor(() => expect(api.patchClock).toHaveBeenCalledTimes(1));
  expect(await screen.findByText(/操作已保存；状态刷新失败/)).toBeInTheDocument();
  const control = within(screen.getByRole('region', { name: '比赛控制' }));
  expect(control.getByText('当前：下半场 · 已生效')).toBeInTheDocument();
  expect(control.queryByText(/读取暂不可用/)).not.toBeInTheDocument();
});

it('shows readable Chinese labels for historic actions, results, verification and response', async () => {
  const current = historyRecord();
  current.actions = [{ id: 'history-shot', teamId: 'home', kind: 'shoot', result: { main: 'saved' }, actors: [{ kind: 'unknown', state: 'unknown', name: '', teamId: 'home' }] }];
  current.response.mode = 'facts_only';
  current.outcomes[0].review = 'complete'; current.outcomes[0].verification = 'confirmed';
  compositionApi.listCompositions.mockResolvedValue({ compositions: [current], matchFactVersion: 12 });
  await renderDirector();
  const history = within(screen.getByRole('region', { name: '完整事件历史' }));
  fireEvent.click(history.getByText(/12:00.*已录补射进球/, { selector: 'summary' }));
  expect(history.getByText(/强度 3 · 只记事实/, { selector: 'p' })).toBeInTheDocument();
  expect(history.getByText(/射门 · 被门将挡出/, { selector: 'p' })).toBeInTheDocument();
  expect(history.getByText(/结果 进球 · 判定 有效／成立 · 复核 核查完成 · 细节已核实/, { selector: 'p' })).toBeInTheDocument();
});
