import { actionLabel, historyLabel, outcomeLabel } from './history-labels';
import { periods, type Actor, type Composition } from './model';
import { actionResultLabel } from './catalog';

export interface Props {
  composition: Composition;
  baseline?: Composition;
  homeTeam: string;
  awayTeam: string;
}
const phases = new Map(periods);
const details: Record<string, string> = { normal: '正常进球', own_goal: '乌龙球', scored: '罚进', saved: '扑出', missed: '未进', pending: '待判定', injury: '伤情', formation: '阵型', pressure: '压迫', press: '压迫', tactic: '战术', lineup: '阵容', yellow_card: '黄牌', second_yellow: '第二张黄牌罚下', red_card: '直接红牌', penalty: '点球', direct_free_kick: '直接任意球', indirect_free_kick: '间接任意球', corner: '角球', throw_in: '界外球', goal_kick: '球门球', kickoff: '开球', dropped_ball: '坠球', scorer: '射手', assist: '助攻', offender: '犯规者', fouled: '被犯规者', injured: '受伤者', subject: '当事人', affected: '受影响者', player: '相关球员', goalkeeper: '门将' };
const animation: Record<string, string> = { '': '自动', celebrate: '庆祝', cheer: '加油', sad: '难过', surprised: '惊讶', nod: '点头', tense: '紧张', miss: '遗憾', complain: '抱怨', angry: '生气', analysis: '分析', focus: '专注', surprise: '惊讶', comfort: '安慰' };
const label = (value = '') => details[value] ?? historyLabel(value);
const actorName = (actor?: Actor) => !actor ? '未填写' : actor.state === 'known' ? actor.name || '整队' : { unknown: '球员待核实', none: '确认无人', not_applicable: '不适用' }[actor.state];

export default function CompositionPreview({ composition: c, baseline, homeTeam, awayTeam }: Props) {
  const team = (side?: string) => side === 'away' ? awayTeam : side === 'home' ? homeTeam : '球队待定';
  const actor = (a?: Actor) => `${a?.teamId ? `${team(a.teamId)} ` : ''}${actorName(a)}`;
  const goalText = (goal: NonNullable<Composition['outcomes'][number]['goal']>) => `${label(goal.attribution)}，射手 ${actor(goal.scorer)}，正式助攻 ${goal.assist.state === 'known' ? actor(goal.assist.player) : goal.assist.state === 'none' ? '确认无助攻' : goal.assist.state === 'not_applicable' ? '不适用' : '待核实'}`;
  const actionRef = (id: string, source: Composition) => { const index = source.actions.findIndex(a => a.id === id); return index >= 0 ? `动作 ${index + 1}` : `外部动作 ${id}`; };
  const actionText = (a: Composition['actions'][number], source = c) => [
    `${team(a.teamId)} ${a.actors.map(actorName).join('、') || '球员待核实'}：${actionLabel(a.kind)} → ${actionResultLabel(a.kind, a.result.main) || '结果待填写'}`,
    a.result.ballDestination ? `球的去向：${({ unknown: '未知', in_play: '仍在场内', touchline: '出边线', goal_line: '出底线', net: '入网', not_applicable: '不适用' } as Record<string, string>)[a.result.ballDestination] ?? a.result.ballDestination}` : '',
    a.result.possession ? `后续球权：${({ unknown: '未知', contested: '仍在争夺', not_applicable: '不适用', home: homeTeam, away: awayTeam } as Record<string, string>)[a.result.possession] ?? a.result.possession}` : '',
    a.target ? `作用对象：${actor(a.target)}` : '',
    a.targetActionId ? `${({ follows: '接续', precedes: '先于', simultaneous: '同期发生', targets: '针对' } as Record<string, string>)[a.relation ?? 'targets'] ?? '关联'}${actionRef(a.targetActionId, source)}` : '',
    a.area ? `区域：${a.area}` : '', a.clock ? `动作时间：${a.clock}` : '', a.methods?.length ? `方式／部位：${a.methods.join('、')}` : '',
    a.note ? `备注：${a.note}` : '', a.evaluationTags?.length ? `评价：${a.evaluationTags.join('、')}` : '', a.evaluationReason ? `评价依据：${a.evaluationReason}` : '',
  ].filter(Boolean).join('；');
  const outcomeText = (o: Composition['outcomes'][number], source = c) => [
    `${team(o.teamId)} ${outcomeLabel(o.kind)}：${historyLabel(o.ruling)}／${historyLabel(o.review)}／${historyLabel(o.verification)}`,
    o.kind === 'goal' && o.goal ? goalText(o.goal) : '',
    o.kind === 'goal' && o.goal?.calibrationFactId ? `关联比分校准：${o.goal.calibrationFactId}` : '',
    o.participants.length ? `相关人员：${o.participants.map(p => `${label(p.role)} ${actor(p.actor)}`).join('、')}` : '',
    o.detail ? `类型／已知影响：${label(o.detail)}` : '', o.advantage !== undefined ? `裁判示意有利：${o.advantage ? '是' : '否'}` : '',
    o.actionIds.length ? `关联动作：${o.actionIds.map(id => actionRef(id, source)).join('、')}` : '', o.linkedEventId ? `关联原结果／事件：${o.linkedEventId}` : '',
    o.kind === 'score_calibration' && o.calibration ? `比分 ${o.calibration.before.home}–${o.calibration.before.away} → ${o.calibration.after.home}–${o.calibration.after.away}，${o.calibration.reason}` : '',
    o.description ? `结果说明：${o.description}` : '', `来源 ${o.source || '待填写'}`,
  ].filter(Boolean).join('；');
  const substitutionText = (s: Composition['substitutions'][number]) => `${team(s.teamId)} ${actorName(s.off)}下场 → ${actorName(s.on)}上场${s.clock ? `（${s.clock}）` : ''}${s.reason ? `；${s.reason}` : ''}${s.source ? `；来源 ${s.source}` : ''}`;
  const stateText = (s: Composition['tacticalStates'][number]) => `${team(s.teamId)} ${label(s.kind)}：${s.content || '待填写'}；${s.startClock || '开始时间待核实'} → ${s.endClock || '持续中'}${s.endsStateId ? `；结束关联状态 ${s.endsStateId}` : ''}${s.source ? `；来源 ${s.source}` : ''}`;
  const kickText = (k: Composition['shootoutKicks'][number]) => `${team(k.teamId)} 第${k.kickNumber}次机会／第${k.attemptNumber}次尝试：${actor(k.kicker)}主罚，${actor(k.goalkeeper)}守门；${label(k.result)}／${historyLabel(k.ruling)}；机会 ${k.opportunityId}${k.previousAttemptId ? `；重罚关联原尝试 ${k.previousAttemptId}` : ''}`;
  const occurrenceText = (source: Composition) => `${phases.get(source.period) ?? source.period} ${source.clockUnknown ? '时间待核实' : source.clock || '时间未填写'}${source.endClock ? `–${source.endClock}` : ''}`;
  const responseText = (source: Composition) => `${historyLabel(source.response.mode)}，强度 ${source.response.intensity}，动作 ${animation[source.response.recommendedAction] ?? source.response.recommendedAction}${source.response.manualText ? `；${source.response.manualText}` : ''}${source.response.override ? '；覆盖自动建议' : ''}`;
  const rows = (source: Composition) => ({
    '标题': source.title || '未填写', '事件描述': source.description || '未填写', '发生时间': occurrenceText(source), '来源': source.sourceDetail || source.source,
    '动作过程': source.actions.map(a => actionText(a, source)).join('；') || '无动作过程',
    '正式结果': source.outcomes.map(o => outcomeText(o, source)).join('；') || '无正式结果',
    '换人与阵容': source.substitutions.map(substitutionText).join('；') || '无换人',
    '持续状态': source.tacticalStates.map(stateText).join('；') || '无持续状态',
    '点球大战': source.shootoutKicks.map(kickText).join('；') || '无主罚', '球伴响应': responseText(source), '关联事件': source.linkedEventIds.join('、') || '无',
  });
  const before = baseline ? rows(baseline) : undefined, after = rows(c);
  const changes = before ? Object.entries(after).filter(([key, value]) => before[key as keyof typeof before] !== value) : [];
  const draftRows = [
    ...c.actions.map((a, i) => ({ id: a.id, text: `A${i + 1} · ${actionText(a)}` })),
    ...c.outcomes.map((o, i) => ({ id: o.id, text: `G${i + 1} · ${team(o.teamId)} ${outcomeLabel(o.kind)}${o.kind === 'goal' && o.goal ? ` · ${goalText(o.goal)}` : o.participants.length ? ` · ${o.participants.map(p => `${label(p.role)} ${actor(p.actor)}`).join('、')}` : ''} · ${historyLabel(o.ruling)}${o.detail ? ` · ${label(o.detail)}` : ''}${o.review === 'checking' ? ' · VAR 核查中' : ''}` })),
    ...c.substitutions.map(s => ({ id: s.id, text: `换人 · ${substitutionText(s)}` })),
    ...c.tacticalStates.map(s => ({ id: s.id, text: `持续状态 · ${stateText(s)}` })),
    ...c.shootoutKicks.map(k => ({ id: k.id, text: `点球大战 · ${kickText(k)}` })),
  ];
  return <section className="composition-review" aria-label="完整事件发布预览">
    <section className="composer-live-draft" aria-label="当前事件草稿">
      <div className="composer-section-head"><h3>当前事件草稿</h3><span className="composer-badge">{c.revision ? '本次修改未发布' : '未发布'}</span></div>
      <small>{occurrenceText(c)}{c.title ? ` · ${c.title}` : ''}</small>
      {draftRows.length ? <div className="composer-draft-rows">{draftRows.map(row => <p key={row.id}>{row.text}</p>)}</div> : <p className="composer-muted">尚无事件内容。选人并确认后选择事件，或直接选择事件补充人员，草稿会实时显示在这里。</p>}
      <small>草稿随编辑实时更新；发布前请核对人员、过程和判定。</small>
    </section>
    {c.description && <div className="composer-narrative"><small>补充描述</small><p>{c.description}</p></div>}
    <details>
      <summary>展开完整事件核对清单</summary>
      <p>来源：{c.sourceDetail || c.source || '待填写'}</p>
      <h3>人员与动作</h3>{c.actions.length ? <ol>{c.actions.map(a => <li key={a.id}>{actionText(a)}</li>)}</ol> : <p>未记录动作过程</p>}
      <h3>正式结果</h3>{c.outcomes.length ? <ul>{c.outcomes.map(o => <li key={o.id}>{outcomeText(o)}</li>)}</ul> : <p>无正式结果</p>}
      <h3>换人与阵容影响</h3>{c.substitutions.length ? <ul>{c.substitutions.map(s => <li key={s.id}>{substitutionText(s)}</li>)}</ul> : <p>无换人</p>}
      <h3>持续状态影响</h3>{c.tacticalStates.length ? <ul>{c.tacticalStates.map(s => <li key={s.id}>{stateText(s)}</li>)}</ul> : <p>无持续状态变更</p>}
      {!!c.shootoutKicks.length && <><h3>点球大战</h3><ul>{c.shootoutKicks.map(k => <li key={k.id}>{kickText(k)}</li>)}</ul></>}
      <p>球伴响应：{responseText(c)}</p>
      {before && <section aria-label="修订前后差异"><h3>相对修订版本 v{baseline!.revision} 的变化</h3>{changes.length ? <table><thead><tr><th>内容</th><th>更正前</th><th>更正后</th></tr></thead><tbody>{changes.map(([key, value]) => <tr key={key}><th>{key}</th><td>{before[key as keyof typeof before]}</td><td>{value}</td></tr>)}</tbody></table> : <p>当前可读内容与原版本相同</p>}</section>}
    </details>
  </section>;
}
