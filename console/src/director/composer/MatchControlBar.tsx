import { useEffect, useRef, useState, type ReactNode } from 'react';
import { api, type MatchClockState } from '../../api/client';
import { elapsedClockSeconds } from '../draft-form';
import { periods, uid, type Score } from './model';

interface ClockOperation {
  version?: number; commandId?: string; action: string; beforePeriod?: string;
  afterPeriod?: string; beforeSeconds?: number; afterSeconds?: number;
  operatorId?: string; source?: string; reference?: string; reason?: string; at?: string;
}
interface Props {
  matchId?: string;
  clock: Omit<MatchClockState, 'lastOperation'> & { lastOperation?: ClockOperation };
  score: Score; shootoutScore?: Score; homeTeam: string; awayTeam: string;
  onCommand: (command: Record<string, unknown>) => Promise<void>;
  onScore: () => void;
}
const phaseLabels = new Map(periods);
const runningPhases = new Set(['first_half', 'second_half', 'extra_time', 'extra_time_first_half', 'extra_time_second_half']);
const phaseEnds: Record<string, number> = { first_half: 2700, second_half: 5400, extra_time: 6300, extra_time_first_half: 6300, extra_time_second_half: 7200 };
const stageActions: Record<string, string> = { pre_match: '进入赛前', first_half: '开始上半场', halftime: '进入中场休息', second_half: '开始下半场', fulltime: '结束比赛', pre_extra_time: '进入加时前休息', extra_time: '开始加时', extra_time_first_half: '开始加时上半场', extra_time_halftime: '进入加时中场', extra_time_second_half: '开始加时下半场', pre_shootout: '进入点球准备', shootout: '开始点球大战' };
const operationLabels: Record<string, string> = { start: '开始计时', continue: '继续计时', pause: '暂停计时', apply_stage: '切换阶段', set: '校准时间', adjust: '微调时间', announce_stoppage: '宣布最低补时' };
const plainTime = (seconds: number) => `${Math.floor(seconds / 60).toString().padStart(2, '0')}:${(seconds % 60).toString().padStart(2, '0')}`;
function Field({ title, children }: { title: string; children: ReactNode }) {
  return <div className="composer-field"><span>{title}</span>{children}</div>;
}
export default function MatchControlBar({ matchId, clock, score, shootoutScore, homeTeam, awayTeam, onCommand, onScore }: Props) {
  const [stage, setStage] = useState(clock.period);
  const [time, setTime] = useState('');
  const [reason, setReason] = useState('');
  const [reference, setReference] = useState('现场比赛画面');
  const [stoppage, setStoppage] = useState('');
  const [feedback, setFeedback] = useState('');
  const [busy, setBusy] = useState(false);
  const [history, setHistory] = useState<ClockOperation[]>([]);
  const [historyError, setHistoryError] = useState('');
  const [refresh, setRefresh] = useState(0);
  const [calibrationOpen, setCalibrationOpen] = useState(false);
  const [stoppageOpen, setStoppageOpen] = useState(false);
  const pending = useRef<Record<string, unknown> | undefined>(undefined);
  const [, tick] = useState(0);
  useEffect(() => {
    if (!clock.running) return;
    const timer = setInterval(() => tick(value => value + 1), 1000);
    return () => clearInterval(timer);
  }, [clock.running]);
  useEffect(() => setStage(clock.period), [clock.period]);
  useEffect(() => {
    if (!matchId) return;
    const controller = new AbortController();
    void api<{ operations: ClockOperation[] }>(`/api/matches/${encodeURIComponent(matchId)}/clock/history`, { signal: controller.signal })
      .then(result => { if (!controller.signal.aborted) { setHistory(result.operations); setHistoryError(''); } })
      .catch(error => { if (!controller.signal.aborted) setHistoryError(error instanceof Error ? error.message : String(error)); });
    return () => controller.abort();
  }, [matchId, clock.version, refresh]);
  const seconds = elapsedClockSeconds(clock, Date.now());
  const extra = Math.max(0, seconds - (phaseEnds[clock.period] ?? seconds));
  const display = extra > 0 ? `${phaseEnds[clock.period] / 60}+${plainTime(extra)}` : plainTime(seconds);
  const clockAllowed = runningPhases.has(clock.period);
  const status = clock.running ? '运行中' : clock.period === 'pre_match' ? '未开始' : clockAllowed ? '已暂停' : '已停止';
  const send = async (action: string, extraFields: Record<string, unknown> = {}) => {
    setBusy(true);
    try {
      const body = { action, ...extraFields, expectedVersion: clock.version, source: 'operator', reference: reference.trim(), reason: reason.trim() || '导演台比赛控制' };
      const old = pending.current;
      const command = old && JSON.stringify({ ...old, commandId: undefined }) === JSON.stringify(body) ? old : { ...body, commandId: uid() };
      pending.current = command;
      await onCommand(command);
      pending.current = undefined;
      setFeedback('比赛状态已更新，当前事件草稿已保留。');
      setRefresh(value => value + 1);
    } catch (error) {
      setFeedback(error instanceof Error ? error.message : String(error));
    } finally { setBusy(false); }
  };
  const operations = history.length ? history : clock.lastOperation ? [clock.lastOperation] : [];
  return <section className="match-control" aria-label="比赛控制">
    <div className="match-control-header">
      <strong className="match-score">{homeTeam} {score.home} – {score.away} {awayTeam}</strong>
      <span className="composer-score-label">已生效比分</span>
      <div className="match-clock"><small>比赛主时钟</small><strong>{display}</strong><span className={clock.running ? 'is-running' : ''}>● {status}</span></div>
      <div className="composer-buttons match-clock-buttons">
        <button disabled={busy || clock.running || clock.period !== 'pre_match'} onClick={() => void send('start')}>开始</button>
        <button className={clock.running ? 'composer-primary' : ''} disabled={busy || !clock.running} onClick={() => void send('pause')}>暂停计时</button>
        <button className={!clock.running && clockAllowed ? 'composer-primary' : ''} disabled={busy || clock.running || !clockAllowed} onClick={() => void send('continue')}>继续计时</button>
        <button disabled={busy} onClick={() => void send('adjust', { deltaSeconds: -10 })}>−10 秒</button>
        <button disabled={busy} onClick={() => void send('adjust', { deltaSeconds: 10 })}>+10 秒</button>
        <button aria-expanded={calibrationOpen} onClick={() => setCalibrationOpen(!calibrationOpen)}>校准时间</button>
        <button onClick={onScore}>修改比分</button>
      </div>
    </div>
    {shootoutScore && (shootoutScore.home > 0 || shootoutScore.away > 0 || clock.period === 'shootout') && <p>点球大战 {shootoutScore.home} – {shootoutScore.away}（独立计分，按主罚推进）</p>}
    <div className="match-stage-row">
      <strong>比赛阶段</strong>
      <div className="composer-segments" aria-label="常规比赛阶段">{periods.slice(0, 5).map(([value, label]) => <button key={value} aria-pressed={stage === value} onClick={() => setStage(value)}>{label}</button>)}</div>
      <select aria-label="目标比赛阶段" value={stage} onChange={event => setStage(event.target.value)}>
        <optgroup label="常规比赛">{periods.slice(0, 5).map(([value, label]) => <option key={value} value={value}>{label}</option>)}</optgroup>
        <optgroup label="更多阶段">{periods.slice(5).map(([value, label]) => <option key={value} value={value}>{label}</option>)}</optgroup>
      </select>
        <button disabled={busy || stage === clock.period} onClick={() => void send('apply_stage', { period: stage })}>{stageActions[stage] ?? '应用阶段'}</button>
        <small className="match-current-stage">当前：{phaseLabels.get(clock.period) ?? clock.period} · 已生效</small>
        <button aria-expanded={stoppageOpen} onClick={() => setStoppageOpen(!stoppageOpen)}>设置本阶段最低补时</button>
    </div>
    <div className="match-control-notes"><small>阶段选择后应用才会同步；主时钟独立于事件发生时间。进球、死球和 VAR 不自动暂停。</small><small>实际补时 {plainTime(extra)}；{clock.minimumStoppageSeconds == null ? '最低补时尚未宣布' : `已宣布最低补时 ${clock.minimumStoppageSeconds / 60} 分钟`}。到时不会自动结束。</small></div>
    {calibrationOpen && <div className="composer-fields match-calibration">
      <Field title="校准主时钟（分:秒）">
        <input aria-label="校准主时钟" value={time} onChange={event => setTime(event.target.value)} placeholder={plainTime(seconds)} />
        <small>校准前 {plainTime(seconds)} → 校准后 {time || '待填写'}；保留运行状态。</small>
        <button disabled={busy || !/^\d{1,3}:[0-5]\d$/.test(time) || !reason.trim() || !reference.trim()} onClick={() => void send('set', { elapsedSeconds: Number(time.split(':')[0]) * 60 + Number(time.split(':')[1]) })}>应用校时</button>
      </Field>
      <Field title="控制／校准原因"><input aria-label="控制或校准原因" value={reason} onChange={event => setReason(event.target.value)} placeholder="校时需填写原因" /></Field>
      <Field title="依据来源"><input aria-label="校时依据来源" value={reference} onChange={event => setReference(event.target.value)} placeholder="比赛画面／官方比赛钟等" /></Field>
    </div>}
    {stoppageOpen && <div className="match-stoppage">
      <Field title="裁判已宣布的最低补时（分钟）">
        <input aria-label="最低补时分钟" type="number" min="0" max="60" value={stoppage} onChange={event => setStoppage(event.target.value)} />
        <button disabled={busy || stoppage === '' || Number(stoppage) < 0 || Number(stoppage) > 60 || !clockAllowed} onClick={() => void send('announce_stoppage', { minimumStoppageSeconds: Number(stoppage) * 60 })}>宣布最低补时</button>
      </Field>
    </div>}
    {feedback && <p role="status">{feedback}</p>}
    <details><summary>最近控制记录</summary>
      {historyError && <p role="alert">控制记录加载失败：{historyError} <button onClick={() => setRefresh(value => value + 1)}>重试</button></p>}
      {operations.length ? <ol>{operations.map((operation, index) => <li key={operation.version ?? index}>
        {operation.at ? new Date(operation.at).toLocaleString('zh-CN') : ''} · {operationLabels[operation.action] ?? operation.action} · {phaseLabels.get(operation.beforePeriod ?? '') ?? ''} {plainTime(operation.beforeSeconds ?? 0)} → {phaseLabels.get(operation.afterPeriod ?? '') ?? ''} {plainTime(operation.afterSeconds ?? 0)}；操作者 {operation.operatorId || '未记录'}；依据 {operation.reference || operation.source || '未记录'}；{operation.reason || '未填写原因'}
      </li>)}</ol> : <p>暂无控制记录</p>}
    </details>
  </section>;
}
