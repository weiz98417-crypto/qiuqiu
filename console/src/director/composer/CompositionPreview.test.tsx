import { afterEach, expect, it } from 'vitest';
import { cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import '@testing-library/jest-dom/vitest';
import CompositionPreview from './CompositionPreview';
import { createComposition, newOutcome } from './model';

afterEach(cleanup);

it('shows three action result dimensions, targets and discipline participants in both preview and revision diff', () => {
  const before = createComposition('test', 'second_half', '65:00');
  before.revision = 2;
  before.actions = [{ id: 'block', teamId: 'away', kind: 'block', actors: [{ kind: 'player', state: 'known', name: '吕迪格', teamId: 'away' }], target: { kind: 'player', state: 'known', name: '莫拉塔', teamId: 'home' }, result: { main: 'blocked', ballDestination: 'in_play', possession: 'contested' }, methods: ['右脚'], area: '禁区', evaluationTags: ['关键'], evaluationReason: '阻止近距离射门' }];
  before.outcomes = [{ ...newOutcome('discipline', 'away'), id: 'card', detail: 'yellow_card', description: '阻挡进攻者', participants: [{ role: 'offender', actor: { kind: 'player', state: 'known', name: '吕迪格', teamId: 'away' } }], actionIds: ['block'], linkedEventId: 'original-foul', advantage: false }];
  const current = structuredClone(before);
  current.actions[0].result = { main: 'blocked', ballDestination: 'goal_line', possession: 'home' };
  current.actions[0].target = { kind: 'player', state: 'known', name: '亚马尔', teamId: 'home' };
  current.outcomes[0].detail = 'red_card';
  current.outcomes[0].participants = [{ role: 'offender', actor: { kind: 'player', state: 'known', name: '诺伊尔', teamId: 'away' } }];
  render(<CompositionPreview composition={current} baseline={before} homeTeam="西班牙" awayTeam="德国" />);
  const preview = within(screen.getByRole('region', { name: '完整事件发布预览' }));
  fireEvent.click(preview.getByText('展开完整事件核对清单', {selector: 'summary'}));
  expect(preview.getByText(/球的去向：出底线；后续球权：西班牙；作用对象：西班牙 亚马尔/, { selector: 'li' })).toBeInTheDocument();
  expect(preview.getByText(/犯规者 德国 诺伊尔.*直接红牌.*阻挡进攻者/, { selector: 'li' })).toBeInTheDocument();
  expect(preview.getByText(/关联动作：动作 1；关联原结果／事件：original-foul/, { selector: 'li' })).toBeInTheDocument();
  const diff = within(preview.getByRole('region', { name: '修订前后差异' }));
  expect(diff.getByRole('cell', { name: /球的去向：仍在场内；后续球权：仍在争夺；作用对象：西班牙 莫拉塔/ })).toBeInTheDocument();
  expect(diff.getByRole('cell', { name: /球的去向：出底线；后续球权：西班牙；作用对象：西班牙 亚马尔/ })).toBeInTheDocument();
  expect(diff.getByRole('cell', { name: /犯规者 德国 吕迪格.*黄牌/ })).toBeInTheDocument();
  expect(diff.getByRole('cell', { name: /犯规者 德国 诺伊尔.*直接红牌/ })).toBeInTheDocument();
});

it('previews only details belonging to the current outcome type and identifies the own-goal player team', () => {
  const c = createComposition('test', 'second_half', '65:00');
  c.outcomes = [{ ...newOutcome('goal'), id: 'own-goal', goal: { attribution: 'own_goal', scorer: { kind: 'player', state: 'known', name: '吕迪格', teamId: 'away' }, assist: { state: 'none' } } }, { ...newOutcome('goal'), id: 'changed-card', kind: 'discipline', detail: 'red_card', description: '严重犯规', calibration: { before: { home: 1, away: 0 }, after: { home: 3, away: 0 }, reason: '旧校准内容' } }];
  render(<CompositionPreview composition={c} homeTeam="西班牙" awayTeam="德国" />);
  expect(screen.getByText(/乌龙球，射手 德国 吕迪格/, { selector: 'li' })).toBeInTheDocument();
  expect(screen.getByText(/纪律判罚.*直接红牌.*严重犯规/, { selector: 'li' })).toBeInTheDocument();
  expect(screen.queryByText(/旧校准内容/)).not.toBeInTheDocument();
  expect(screen.getAllByText(/射手/, { selector: 'li' })).toHaveLength(1);
});

it('keeps own-goal attribution and inapplicable assist visible in the current draft', () => {
 const c=createComposition('test','second_half','65:00');
 c.outcomes=[{...newOutcome('goal'),goal:{attribution:'own_goal',scorer:{kind:'player',state:'known',name:'吕迪格',teamId:'away'},assist:{state:'not_applicable'}}}];
 render(<CompositionPreview composition={c} homeTeam="西班牙" awayTeam="德国"/>);
 const draft=within(screen.getByRole('region',{name:'当前事件草稿'}));
 expect(draft.getByText(/乌龙球.*射手 德国 吕迪格.*助攻 不适用.*待判定/)).toBeVisible();
 expect(draft.queryByText(/助攻待核实/)).not.toBeInTheDocument();
});
