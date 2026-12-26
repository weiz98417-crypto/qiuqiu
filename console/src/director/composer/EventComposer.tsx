import { useEffect, useRef, useState, type ReactNode } from "react";
import { Drawer } from "antd";
import { directorTemplates } from "../templates";
import {
  actionKinds,
  assignActor,
  createComposition,
  newOutcome,
  outcomeKinds,
  periods,
  readDraft,
  removeDraft,
  saveDraft,
  uid,
  unknownActor,
  type Actor,
  type Command,
  type Composition,
  type CompositionResult,
  type Focus,
  type Team,
} from "./model";
import VoiceInput from "./VoiceInput";
import CompositionPreview from './CompositionPreview';
import { actionResultLabel, actionResultOptions } from './catalog';
import {elapsedClockSeconds} from '../draft-form';
import "./composer.css";
import "./prototype.css";

interface Props {
  initial: Composition;
  matchFactVersion: number;
  homeTeam: string;
  awayTeam: string;
  rosters: Record<Team, { name: string; number: string }[]>;
  operatorId?: string;
  score?: { home: number; away: number };
  clock?: { period: string; elapsedSeconds: number; version: number;running?:boolean;anchorAt?:string|null };
  onPreview: (cmd: Command) => Promise<CompositionResult | void>;
  onPublish: (cmd: Command) => Promise<CompositionResult | void>;
	 onReload?: (id:string) => Promise<{composition?:Composition;matchFactVersion:number}>;
}
export function Field({
  title,
  children,
}: {
  title: string;
  children: ReactNode;
}) {
  return (
    <label className="composer-field">
      <span>{title}</span>
      {children}
    </label>
  );
}
export function Options({ values }: { values: [string, string][] }) {
  return (
    <>
      {values.map(([v, l]) => (
        <option key={v} value={v}>
          {l}
        </option>
      ))}
    </>
  );
}
const names = (a: Actor) =>
  a.state === "known"
    ? a.name || "整队"
    : { unknown: "待核实", none: "确认无人", not_applicable: "不适用" }[
        a.state
      ];

export default function EventComposer({
  initial,
  matchFactVersion,
  homeTeam,
  awayTeam,
  rosters,
  operatorId = "operator",
  score = { home: 0, away: 0 },
  clock,
  onPreview,
  onPublish,
	 onReload,
}: Props) {
  const restored = useRef(
    readDraft(operatorId, initial.matchId),
  );
  const [draft, setDraft] = useState<Composition>(
    () => restored.current?.composition ?? initial,
  );
  const [reason, setReason] = useState(restored.current?.reason ?? "");
  const [pending, setPending] = useState<Command | undefined>(
    restored.current?.pending,
  );
  const [side, setSide] = useState<Team>("home");
  const [search, setSearch] = useState("");
  const [focus, setFocus] = useState<Focus>();
  const [activeCard, setActiveCard] = useState(draft.actions.at(-1)?.id ?? draft.outcomes.at(-1)?.id ?? '');
  const rosterRef = useRef<HTMLElement>(null);
  const eventPickerRef = useRef<HTMLElement>(null);
  const cardRefs = useRef(new Map<string, HTMLElement>());
  const [returnTarget, setReturnTarget] = useState<string>();
  const [compactRoster, setCompactRoster] = useState(false);
  const [rosterOpen, setRosterOpen] = useState(false);
  const [rosterNavigating, setRosterNavigating] = useState(false);
  const [rosterExpanded, setRosterExpanded] = useState(true);
  useEffect(() => {
    if (!returnTarget || rosterOpen || rosterNavigating) return;
    const target = returnTarget === 'events' ? eventPickerRef.current : cardRefs.current.get(returnTarget);
    target?.scrollIntoView?.({ block: 'nearest', behavior: 'smooth' });
    target?.focus({ preventScroll: true });
    setReturnTarget(undefined);
  }, [returnTarget, rosterOpen, rosterNavigating]);
  useEffect(() => {
    const media = window.matchMedia?.('(min-width: 641px) and (max-width: 1150px)');
    if (!media) return;
    const sync = () => setCompactRoster(media.matches);
    sync();
    media.addEventListener?.('change', sync);
    return () => media.removeEventListener?.('change', sync);
  }, []);
  const [browsedActor, setBrowsedActor] = useState<Actor>();
  const [eventActor, setEventActor] = useState<Actor>();
  const [selectionMessage, setSelectionMessage] = useState('');
  const [feedback, setFeedback] = useState("");
  const [busy, setBusy] = useState(false);
  const [preview, setPreview] = useState<CompositionResult>();
  const [templateSearch, setTemplateSearch] = useState("");
  const [templateTarget, setTemplateTarget] = useState("description");
  const [templatesOpen, setTemplatesOpen] = useState(false);
  const templateSummaryRef = useRef<HTMLElement>(null);
  const [storageError, setStorageError] = useState("");
	const [conflicted,setConflicted]=useState(false);
	const [remote,setRemote]=useState<Composition>();
	const [expectedVersion,setExpectedVersion]=useState<number>();
  const edit = (next: Composition) => {
    setDraft(next);
    setPending(undefined);
    setPreview(undefined);
    setFeedback("");
  };
  const change = (patch: Partial<Composition>) => {
    const added = patch.actions?.find(a => !draft.actions.some(old => old.id === a.id))
      ?? patch.outcomes?.find(o => !draft.outcomes.some(old => old.id === o.id));
    if (added) { setActiveCard(added.id); setFocus(undefined); }
    edit({ ...draft, ...patch });
  };
  const updateAction = (
    id: string,
    patch: Partial<Composition["actions"][number]>,
  ) =>
    change({
      actions: draft.actions.map((a) => (a.id === id ? { ...a, ...patch } : a)),
    });
  const updateOutcome = (
    id: string,
    patch: Partial<Composition["outcomes"][number]>,
  ) =>
    change({
      outcomes: draft.outcomes.map((o) =>
        o.id === id ? { ...o, ...patch } : o,
      ),
    });
  useEffect(() => {
    try {
      saveDraft(operatorId, draft, pending, reason);
      setStorageError("");
    } catch {
      setStorageError("本机保存失败，请勿关闭页面；可继续发布。");
    }
  }, [operatorId, draft, pending, reason]);
  const teamSelect = (
    value: Team,
    onChange: (v: Team) => void,
    label = "所属球队",
  ) => (
    <select
      aria-label={label}
      value={value}
      onChange={(e) => onChange(e.target.value as Team)}
    >
      <option value="home">{homeTeam || "主队"}</option>
      <option value="away">{awayTeam || "客队"}</option>
    </select>
  );
  const selectionFor = (slot?: Focus) => {
    if (!slot) return undefined;
    const opposite = (team: Team): Team => team === 'home' ? 'away' : 'home';
    const action = draft.actions.find(a => a.id === slot.id);
    if (action && (slot.group === 'action' || slot.group === 'target')) return {
      label: slot.group === 'action' ? '参与者' : '目标人员',
      context: `A${draft.actions.indexOf(action) + 1} ${actionKinds.find(([value]) => value === action.kind)?.[1] ?? action.kind} · ${slot.group === 'action' ? '参与者' : '目标人员'}`,
      side: slot.group === 'action' ? action.teamId : (action.target?.teamId as Team | undefined) ?? opposite(action.teamId),
      requiredTeam: slot.group === 'action' ? action.teamId : undefined,
      actors: slot.group === 'action' ? action.actors : action.target ? [action.target] : [],
      allowTeam: true,
    };
    const outcome = draft.outcomes.find(o => o.id === slot.id);
    if (outcome && ['scorer', 'assist', 'participant'].includes(slot.group)) {
      const requiredTeam = slot.group === 'scorer' ? (outcome.goal?.attribution === 'own_goal' ? opposite(outcome.teamId) : outcome.teamId) : slot.group === 'assist' ? outcome.teamId : undefined;
      const label = slot.group === 'scorer' ? (outcome.goal?.attribution === 'own_goal' ? '乌龙球员' : '射手') : slot.group === 'assist' ? '助攻球员' : '相关人员';
      const actor = slot.group === 'scorer' ? outcome.goal?.scorer : outcome.goal?.assist.player;
      return { label, context: `结果 ${draft.outcomes.indexOf(outcome) + 1} · ${label}`, side: requiredTeam ?? outcome.teamId, requiredTeam, actors: slot.group === 'participant' ? outcome.participants.map(p => p.actor) : actor ? [actor] : [], allowTeam: false };
    }
    const substitution = draft.substitutions.find(s => s.id === slot.id);
    if (substitution && (slot.group === 'off' || slot.group === 'on')) {
      const label = slot.group === 'off' ? '下场者' : '上场者';
      return { label, context: `换人组 ${draft.substitutions.indexOf(substitution) + 1} · ${label}`, side: substitution.teamId, requiredTeam: substitution.teamId, actors: [substitution[slot.group]], allowTeam: false };
    }
    const kick = draft.shootoutKicks.find(k => k.id === slot.id);
    if (kick && (slot.group === 'kicker' || slot.group === 'goalkeeper')) {
      const label = slot.group === 'kicker' ? '主罚者' : '对方门将';
      const team = slot.group === 'kicker' ? kick.teamId : opposite(kick.teamId);
      return { label, context: `点球主罚 ${draft.shootoutKicks.indexOf(kick) + 1} · ${label}`, side: team, requiredTeam: team, actors: [kick[slot.group]], allowTeam: false };
    }
    return undefined;
  };
  const selection = selectionFor(focus);
  const personLabel = (actor: Actor) => actor.kind === 'team' ? `${actor.teamId === 'away' ? awayTeam : homeTeam}整队` : names(actor);
  const selectedInRoster = (kind: Actor['kind'], state: Actor['state']) => (selection?.actors ?? (browsedActor ? [browsedActor] : [])).some(actor => actor.teamId === side && actor.kind === kind && actor.state === state);
  const openPicker = (slot: Focus) => {
    const target = selectionFor(slot);
    if (!target) return;
    setFocus(slot);
    setRosterExpanded(true);
    setEventActor(undefined);
    setBrowsedActor(undefined);
    setSide(target.side);
    setSearch('');
    setSelectionMessage(`请从人员库选择${target.label}${slot.group === 'action' || slot.group === 'participant' ? '，可连续添加多人' : ''}。`);
    if (compactRoster) setRosterOpen(true);
    rosterRef.current?.scrollIntoView?.({ block: 'nearest', behavior: 'smooth' });
    rosterRef.current?.focus({ preventScroll: true });
  };
  const pick = (actor: Actor) => {
    setBrowsedActor(actor);
    if (!focus) {
      setEventActor(undefined);
      setSelectionMessage(`已选中${personLabel(actor)}；点击“确认人员，选择事件”，或先选择人员槽位填入。`);
      return;
    }
    if (!selection) { setFocus(undefined); setSelectionMessage('原人员槽位已移除，请重新选择人员槽位。'); return; }
    if (selection.requiredTeam && actor.teamId !== selection.requiredTeam) { setSelectionMessage(`正在填写${selection.context}，请选择${selection.requiredTeam === 'home' ? homeTeam : awayTeam}球员。`); return; }
    if (!selection.allowTeam && actor.kind === 'team') { setSelectionMessage('此槽位需要具体球员；请选球员或标记待核实。'); return; }
    edit(assignActor(draft, focus, actor));
    setSelectionMessage(`已将${personLabel(actor)}填入${selection.context}，完成后点击“确认人员，返回草稿”。`);
  };
  const returnToCard = (id: string) => {
    setActiveCard(id);
    setFocus(undefined);
    if (compactRoster && rosterOpen) setRosterNavigating(true);
    setRosterOpen(false);
    setReturnTarget(id);
  };
  const confirmPeople = () => {
    if (focus && selection) {
      const id = focus.id;
      setSelectionMessage(`${selection.context}已确认，可在当前事件草稿中核对。`);
      setBrowsedActor(undefined);
      setRosterExpanded(false);
      returnToCard(id);
    } else if (browsedActor) {
      setEventActor(browsedActor);
      setFocus(undefined);
      if (compactRoster && rosterOpen) setRosterNavigating(true);
      setRosterOpen(false);
      setRosterExpanded(false);
      setSelectionMessage(`已确认${names(browsedActor)}，请在“选择事件”中选择动作或结果。`);
      setReturnTarget('events');
    }
  };
  const addEvent = (group: 'action' | 'outcome', kind: string) => {
    const team = eventActor?.teamId === 'away' ? 'away' : eventActor?.teamId === 'home' ? 'home' : side;
    const actor = eventActor ?? unknownActor(team);
    let id: string;
    if (group === 'action') {
      id = uid();
      change({ actions: [...draft.actions, { id, kind, teamId: team, actors: [actor], result: { main: 'pending' } }] });
    } else {
      const outcome = newOutcome(kind, team, score);
      id = outcome.id;
      if (kind === 'goal' && outcome.goal && actor.kind === 'player') outcome.goal.scorer = actor;
      else if (actor.kind === 'player') outcome.participants = [{ role: kind === 'foul' ? 'offender' : 'subject', actor }];
      change({ outcomes: [...draft.outcomes, outcome] });
    }
    setEventActor(undefined);
    setBrowsedActor(undefined);
    setSelectionMessage('已加入当前事件草稿；可继续添加双方动作、结果和人员。');
    returnToCard(id);
  };
  const cardRef = (id: string) => (node: HTMLElement | null) => {
    if (node) cardRefs.current.set(id, node);
    else cardRefs.current.delete(id);
  };
  const actorSlot = (actor: Actor, slot: Focus, label: string) => (
    <div className={`actor-slot ${focus?.id === slot.id && focus?.group === slot.group ? 'is-active' : ''}`}>
      <span>
        {label}：{names(actor)}
      </span>
      <button type="button" aria-pressed={focus?.id === slot.id && focus?.group === slot.group} onClick={() => openPicker(slot)}>
        选择{label}
      </button>
      <select
        aria-label={`${label}核实状态`}
        value={actor.state}
        onChange={(e) => {
          if (e.target.value === 'known' && !actor.name) { openPicker(slot); return; }
          const a = { ...actor, state: e.target.value as Actor["state"] };
          edit(assignActor(draft, slot, a));
        }}
      >
        <option value="known">已知</option>
        <option value="unknown">待核实</option>
        <option value="none">确认无人</option>
        <option value="not_applicable">不适用</option>
      </select>
    </div>
  );
  const command = (mode: string): Command =>
    pending && pending.mode === mode
      ? pending
      : {
          commandId: uid(),
          expectedRevision: draft.revision,
          expectedMatchFactVersion: Math.max(expectedVersion ?? 0, matchFactVersion),
          mode,
          reason: reason || (!draft.revision ? "首次发布" : ""),
          composition: structuredClone(draft),
        };
  const run = async (mode: string, commit: boolean) => {
    setBusy(true);
    setFeedback("");
    const cmd = command(mode);
    setPending(cmd);
    try {
      try {
        saveDraft(operatorId, draft, cmd, reason);
      } catch {
        setStorageError("本机保存失败，请勿关闭页面。");
      }
      const result = await onPreview(cmd);
      if (result) setPreview(result);
      if (commit) {
        const accepted = await onPublish(cmd);
        setExpectedVersion(accepted?.matchFactVersion);
        setConflicted(false);
        setRemote(undefined);
        try {
          removeDraft(operatorId, draft.matchId);
        } catch {
          /* Publication succeeded even when browser storage is unavailable. */
        }
        const next = createComposition(
          draft.matchId,
          clock?.period ?? draft.period,
          clock
            ? `${Math.floor(elapsedClockSeconds({...clock,running:!!clock.running},Date.now()) / 60)
                .toString()
                .padStart(
                  2,
                  "0",
                )}:${(elapsedClockSeconds({...clock,running:!!clock.running},Date.now()) % 60).toString().padStart(2, "0")}`
            : draft.clock,
        );
        setDraft(next);
        setReason("");
        setPending(undefined);
        setPreview(undefined);
        setFocus(undefined);
        setEventActor(undefined);
        setBrowsedActor(undefined);
        setFeedback(
          mode === "candidate"
            ? "已暂存候选，未影响比分。"
            : "完整事件已发布。",
        );
      }
    } catch (e) {
		if ((e as {status?:number})?.status === 409) setConflicted(true);
      setFeedback(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  };
  const focusLabel = selection
    ? selection.context
    : "尚未选择人员槽位";
  const pendingFields = [
    ...(draft.clockUnknown ? ['事件时间'] : []),
    ...draft.actions.flatMap((action, i) => [
      ...(action.actors.length === 0 || action.actors.some(p => p.state === 'unknown') ? [`A${i + 1} 参与者`] : []),
      ...(action.target?.state === 'unknown' ? [`A${i + 1} 目标人员`] : []),
      ...(!action.result.main.trim() || ['unknown', 'pending'].includes(action.result.main) ? [`A${i + 1} 动作结果`] : []),
    ]),
    ...draft.outcomes.flatMap((outcome, i) => [
      ...(outcome.kind === 'goal' && outcome.goal?.scorer.state === 'unknown' ? [`G${i + 1} 射手`] : []),
      ...(outcome.kind === 'goal' && (outcome.goal?.assist.state === 'unknown' || (outcome.goal?.assist.state === 'known' && outcome.goal.assist.player?.state !== 'known')) ? [`G${i + 1} 助攻身份`] : []),
      ...(outcome.participants.some(p => p.actor.state === 'unknown') ? [`G${i + 1} 相关人员`] : []),
      ...(outcome.ruling === 'pending' ? [`G${i + 1} 判定`] : []),
      ...(outcome.review === 'checking' ? [`G${i + 1} VAR 复核`] : []),
      ...(outcome.verification !== 'confirmed' ? [`G${i + 1} 结果细节`] : []),
    ]),
    ...draft.substitutions.flatMap((group, i) => [
      ...(group.off.state === 'unknown' ? [`换人 ${i + 1} 下场者`] : []),
      ...(group.on.state === 'unknown' ? [`换人 ${i + 1} 上场者`] : []),
    ]),
    ...draft.shootoutKicks.flatMap((kick, i) => [
      ...(kick.kicker.state === 'unknown' ? [`点球 ${i + 1} 主罚者`] : []),
      ...(kick.goalkeeper.state === 'unknown' ? [`点球 ${i + 1} 门将`] : []),
      ...(kick.ruling === 'pending' ? [`点球 ${i + 1} 判定`] : []),
    ]),
  ];
  const rosterPanel = <aside ref={rosterRef} tabIndex={-1} className={`composer-panel composer-roster ${selection ? 'is-selecting' : ''}`} aria-label="人员库">
          <div className="composer-section-head"><h2>人员库</h2><button type="button" aria-expanded={rosterExpanded} onClick={() => setRosterExpanded(!rosterExpanded)}>{rosterExpanded ? '收起人员名单' : '展开人员名单'}</button></div>
          <div className="composer-selection"><small>正在填写</small><strong>{focusLabel}</strong></div>
          <p className="composer-selection-hint" role="status" aria-label="人员选择提示">{selectionMessage || '先选球员并确认，再选事件；也可从卡片中的人员槽位进入。'}</p>
          {rosterExpanded && <>
          <div className="composer-buttons">
            <button
              aria-label={`${homeTeam}名单`}
              aria-pressed={side === "home"}
              onClick={() => setSide("home")}
            >
              {homeTeam || "主队"}
            </button>
            <button
              aria-label={`${awayTeam}名单`}
              aria-pressed={side === "away"}
              onClick={() => setSide("away")}
            >
              {awayTeam || "客队"}
            </button>
          </div>
          <Field title="搜索球员">
            <input
              value={search}
              onChange={(e) => setSearch(e.target.value)}
              placeholder="号码或姓名"
            />
          </Field>
          <div className="composer-player-list">
            {!rosters[side].length && <p className="composer-muted">当前球队暂无名单，请到比赛设置补充阵容。</p>}
            {!!rosters[side].length && !rosters[side].some(p => !search || p.name.includes(search) || p.number.includes(search)) && <p className="composer-muted">没有找到匹配球员，请调整姓名或号码。</p>}
            {rosters[side]
              .filter(
                (p) =>
                  !search || p.name.includes(search) || p.number.includes(search),
              )
              .map((p) => (
                <button
                  key={`${p.number}:${p.name}`}
                  type="button"
                  aria-pressed={selection ? selection.actors.some(actor => actor.state === 'known' && actor.teamId === side && actor.name === p.name) : browsedActor?.teamId === side && browsedActor.name === p.name}
                  onClick={() =>
                    pick({
                      kind: "player",
                      state: "known",
                      name: p.name,
                      teamId: side,
                    })
                  }
                >
                  <span className="composer-shirt">{p.number}</span>{' '}<span>{p.name}</span>
                </button>
              ))}
          </div>
          <p className="composer-roster-note">同队多人可连续添加。切换名单时，双方已编排内容与关联始终保留。</p>
          <div className="composer-buttons">
            <button
              aria-pressed={selectedInRoster('team', 'known')}
              disabled={!!selection && !selection.allowTeam}
              title={selection && !selection.allowTeam ? '此槽位需要具体球员，可选择人员待核实' : '以当前球队整体参与此动作'}
              onClick={() =>
                pick({ kind: "team", state: "known", teamId: side })
              }
            >
              整队
            </button>
            <button aria-pressed={selectedInRoster('unknown', 'unknown')} onClick={() => pick(unknownActor(side))}>人员待核实</button>
          </div>
          {selection && !selection.allowTeam && <small>射手、助攻和换人等个人槽位需具体球员，可标记待核实。</small>}
          </>}
          <div className="composer-roster-confirm">
            <small>{selection ? '本槽位已选' : '本次选中'}</small>
            <strong>{selection ? selection.actors.map(personLabel).join('、') || '尚未选人' : browsedActor ? personLabel(browsedActor) : '尚未选人'}</strong>
            <button type="button" className="composer-primary" disabled={selection ? !selection.actors.length : !browsedActor} onClick={confirmPeople}>{selection ? '确认人员，返回草稿' : '确认人员，选择事件'}</button>
            <small>确认只完成本次选人，发布需在右侧核对后操作。</small>
          </div>
        </aside>;
  return (
    <section className="event-composer" aria-label="完整事件工作区">
      <VoiceInput key={draft.id} draft={draft} clock={clock} onChange={edit} />
		{conflicted&&onReload&&<button disabled={busy} onClick={async()=>{setBusy(true);try{const result=await onReload(draft.id);setRemote(result.composition);setExpectedVersion(result.matchFactVersion);setPending(undefined);if(result.composition)setDraft(d=>({...d,revision:result.composition!.revision}));setConflicted(false);setFeedback('已重读服务器版本，本地内容已保留。请对照差异后再发布。');}catch(e){setFeedback(String(e));}finally{setBusy(false);}}}>重读版本并核对</button>}
		{remote&&<details open><summary>服务器当前版本 v{remote.revision}（本地草稿保留）</summary><p>{remote.description}</p><pre>{JSON.stringify(remote,null,2)}</pre></details>}
      {compactRoster && <button className="composer-open-roster" onClick={() => { setRosterExpanded(true); setRosterOpen(true); }}>打开人员库 · {focusLabel}</button>}
      <div className="composer-grid">
        {compactRoster ? <Drawer title="选择人员" placement="left" className="event-composer composer-roster-drawer" open={rosterOpen} focusable={{focusTriggerAfterClose: !rosterNavigating}} afterOpenChange={open => { if (!open) setRosterNavigating(false); }} onClose={() => setRosterOpen(false)} size={300}>{rosterPanel}</Drawer> : rosterPanel}
        <main className="composer-main">
          <section ref={eventPickerRef} tabIndex={-1} className="composer-panel composer-event-picker" aria-label="选择事件">
            <div className="composer-section-head"><h2>选择事件</h2><span className="composer-badge">加入同一份草稿</span></div>
            <p className="composer-muted">① 选人并确认 → ② 选择动作或结果 → ③ 核对右侧草稿</p>
            <p className="composer-event-person">{eventActor ? `本次人员：${eventActor.teamId === 'away' ? awayTeam : homeTeam} · ${names(eventActor)}` : '可直接选择事件，再到卡片中补充人员。'}</p>
            <div className="composer-event-choices" role="group" aria-label="常用动作">{['pass', 'carry', 'shoot', 'save', 'tackle', 'block'].map(kind => <button type="button" key={kind} onClick={() => addEvent('action', kind)}>{actionKinds.find(([value]) => value === kind)?.[1] ?? kind}</button>)}</div>
            <div className="composer-event-choices" role="group" aria-label="常用正式结果">{['goal', 'foul', 'discipline', 'restart', 'review'].map(kind => <button type="button" key={kind} onClick={() => addEvent('outcome', kind)}>{outcomeKinds.find(([value]) => value === kind)?.[1] ?? kind}</button>)}</div>
            <Field title="全部事件／动作"><select value="" onChange={e => { const [group, kind] = e.target.value.split(':'); if (kind) addEvent(group as 'action' | 'outcome', kind); }}><option value="">选择后加入当前草稿…</option><optgroup label="动作过程">{actionKinds.map(([value, label]) => <option key={value} value={`action:${value}`}>{label}</option>)}</optgroup><optgroup label="正式结果">{outcomeKinds.map(([value, label]) => <option key={value} value={`outcome:${value}`}>{label}</option>)}</optgroup></select></Field>
            <small>同一事件可继续加入进攻、防守、助攻等内容；进球判定和助攻身份需要分别核实。换人、战术及点球主罚在下方“特殊模板”。</small>
          </section>
          <section className="composer-panel composer-event-meta">
            <div className="composer-section-head">
              <h2>
                {draft.revision
                  ? `修订完整事件 · v${draft.revision}`
                  : `当前事件${draft.title ? `：${draft.title}` : ' · 完整事件编排'}`}
              </h2>
              <span className="composer-badge">{draft.revision ? '修订中' : '未发布'}</span>
              <button
                disabled={busy}
                onClick={() => {
                  if (
                    draft.actions.length ||
                    draft.outcomes.length ||
                    draft.description
                  ) {
                    setFeedback(
                      "清空会删除当前草稿，请使用下方“确认清空草稿”。",
                    );
                  } else
                    change(
                      createComposition(
                        draft.matchId,
                        draft.period,
                        draft.clock,
                      ),
                    );
                }}
              >
                清空草稿
              </button>
            </div>
            {feedback.startsWith("清空会") && (
              <button
                onClick={() => {
                  change(
                    createComposition(
                      draft.matchId,
                      clock?.period ?? draft.period,
                      draft.clock,
                    ),
                  );
                  setReason("");
                  setFocus(undefined);
                  setEventActor(undefined);
                  setBrowsedActor(undefined);
                }}
              >
                确认清空草稿
              </button>
            )}
            <div className="composer-fields composer-event-time">
              <Field title="事件发生阶段">
                <select
                  value={draft.period}
                  onChange={(e) => change({ period: e.target.value })}
                >
                  <Options values={periods} />
                </select>
              </Field>
              <Field title="事件发生时间">
                <input
                  value={draft.clock}
                  disabled={!!draft.clockUnknown}
                  onChange={(e) => change({ clock: e.target.value })}
                  placeholder="62:00"
                />
              </Field>
              <label className="composer-time-unknown"><input type="checkbox" aria-label="事件发生时间待核实" checked={!!draft.clockUnknown} onChange={e => change({ clockUnknown: e.target.checked, clock: e.target.checked ? '' : draft.clock })} />时间待核实</label>
              <Field title="信息来源">
                <input
                  value={draft.sourceDetail}
                  onChange={(e) => change({ sourceDetail: e.target.value })}
                  placeholder="现场画面／数据源"
                />
              </Field>
            </div>
            <Field title="事件标题">
              <input
                value={draft.title}
                onChange={(e) => change({ title: e.target.value })}
              />
            </Field>
            <details className="composer-event-extra"><summary>更多公共信息：结束时间、关联事件</summary>
              <Field title="结束时间（可选）"><input value={draft.endClock ?? ''} onChange={e => change({endClock: e.target.value})} /></Field>
              <Field title="关联的既有事件 ID"><input value={draft.linkedEventIds.join(',')} onChange={e => change({linkedEventIds: e.target.value.split(',').filter(Boolean)})} /></Field>
            </details>
            <Field title="事件描述">
              <textarea
                rows={2}
                value={draft.description}
                onChange={(e) => change({ description: e.target.value })}
              />
            </Field>
            {draft.revision > 0 && (
              <Field title="补充／更正原因">
                <input
                  value={reason}
                  onChange={(e) => {
                    setReason(e.target.value);
                    setPending(undefined);
                  }}
                />
              </Field>
            )}
          </section>
          <section className="composer-panel composer-outcomes">
            <div className="composer-section-head">
              <h2>
                正式结果 <small>{draft.outcomes.length}</small>
              </h2>
              <button
                onClick={() =>
                  change({
                    outcomes: [
                      ...draft.outcomes,
                      newOutcome("goal", "home", score),
                    ],
                  })
                }
              >
                添加结果
              </button>
            </div>
            <p className="composer-muted">
              可先记录已知结果，人员和过程待核实。裁判判定、VAR
              复核与细节核实分别保存。
            </p>
            {draft.outcomes.map((o, index) => (
              <article
                key={o.id}
                ref={cardRef(o.id)} tabIndex={-1}
                className={`composer-card composer-outcome ${activeCard === o.id ? 'is-active' : ''}`}
                data-testid="outcome-card"
              >
                <details open={activeCard === o.id}>
                  <summary className="composer-card-summary" onClick={e => { e.preventDefault(); setActiveCard(activeCard === o.id ? '' : o.id); }}>
                    <span className="composer-badge composer-badge-green">G{index + 1} {outcomeKinds.find(([value]) => value === o.kind)?.[1] ?? o.kind}</span>
                    <strong>{o.teamId === 'home' ? homeTeam : awayTeam}{o.goal ? ` · ${names(o.goal.scorer)}` : ''}</strong>
                    <span className="composer-card-subtitle">{o.ruling === 'valid' ? '有效／成立' : o.ruling === 'invalid' ? '无效／推翻' : '尚未判定'}{o.goal?.assist.state === 'unknown' ? ' · 助攻待核实' : ''}</span>
                    <span aria-hidden="true" className="composer-chevron">⌄</span>
                  </summary>
                <div className="composer-card-editor">
                <div className="composer-section-head">
                  <strong>
                    G{index + 1} · 结果编辑
                  </strong>
                  <button
                    onClick={() =>
                      change({
                        outcomes: draft.outcomes.filter((x) => x.id !== o.id),
                      })
                    }
                  >
                    移除此结果
                  </button>
                </div>
                <div className="composer-fields">
                  <Field title="结果类型">
                    <select
                      value={o.kind}
                      onChange={(e) =>
                        updateOutcome(o.id, {
                          ...o,
                          kind: e.target.value,
                          ...(e.target.value === "goal" && !o.goal
                            ? { goal: newOutcome("goal", o.teamId, score).goal }
                            : {}),
                          ...(e.target.value === "score_calibration" &&
                          !o.calibration
                            ? {
                                calibration: newOutcome(
                                  "score_calibration",
                                  o.teamId,
                                  score,
                                ).calibration,
                              }
                            : {}),
                        })
                      }
                    >
                      <Options values={outcomeKinds} />
                    </select>
                  </Field>
                  <Field title="相关球队">
                    {teamSelect(o.teamId, (v) =>
                      updateOutcome(o.id, { teamId: v }),
                    )}
                  </Field>
                  <Field title="当前判定">
                    <select
                      value={o.ruling}
                      onChange={(e) =>
                        updateOutcome(o.id, { ruling: e.target.value })
                      }
                    >
                      <option value="pending">尚未判定</option>
                      <option value="valid">有效／成立</option>
                      <option value="invalid">无效／推翻</option>
                    </select>
                  </Field>
                  <Field title="复核进度">
                    <select
                      value={o.review}
                      onChange={(e) =>
                        updateOutcome(o.id, { review: e.target.value })
                      }
                    >
                      <option value="none">无复核</option>
                      <option value="checking">VAR 核查中</option>
                      <option value="complete">核查完成</option>
                    </select>
                  </Field>
                  <Field title="细节核实">
                    <select
                      value={o.verification}
                      onChange={(e) =>
                        updateOutcome(o.id, { verification: e.target.value })
                      }
                    >
                      <option value="partial">部分待核实</option>
                      <option value="unknown">待核实</option>
                      <option value="confirmed">细节已核实</option>
                    </select>
                  </Field>
                  <Field title="结果来源">
                    <input
                      value={o.source}
                      onChange={(e) =>
                        updateOutcome(o.id, { source: e.target.value })
                      }
                    />
                  </Field>
                </div>
                {o.kind==='goal' && o.goal && (
                  <>
                    <Field title="进球归属">
                      <select
                        value={o.goal.attribution}
                        onChange={(e) =>
                          updateOutcome(o.id, {
                            goal: { ...o.goal!, attribution: e.target.value },
                          })
                        }
                      >
                        <option value="normal">正常进球</option>
                        <option value="own_goal">乌龙球</option>
                        <option value="unknown">待定</option>
                      </select>
                    </Field>
                    {actorSlot(
                      o.goal.scorer,
                      { group: "scorer", id: o.id },
                      o.goal.attribution === "own_goal" ? "乌龙球员" : "射手",
                    )}
                    <Field title="正式助攻">
                      <select
                        value={o.goal.assist.state}
                        onChange={(e) =>
                          updateOutcome(o.id, {
                            goal: {
                              ...o.goal!,
                              assist: {
                                state: e.target.value,
                                ...(e.target.value === "known"
                                  ? {
                                      player:
                                        o.goal?.assist.player ??
                                        unknownActor(o.teamId),
                                    }
                                  : {}),
                              },
                            },
                          })
                        }
                      >
                        <option value="unknown">助攻待核实</option>
                        <option value="none">确认没有助攻</option>
                        <option value="known">确认一名助攻</option>
                      </select>
                    </Field>
                    {o.goal.assist.state === "known" &&
                      actorSlot(
                        o.goal.assist.player ?? unknownActor(o.teamId),
                        { group: "assist", id: o.id },
                        "助攻球员",
                      )}
                    <Field title="已计入的比分校准 FactID（补录对账）">
                      <input
                        value={o.goal.calibrationFactId ?? ""}
                        onChange={(e) =>
                          updateOutcome(o.id, {
                            goal: {
                              ...o.goal!,
                              calibrationFactId: e.target.value,
                            },
                          })
                        }
                      />
                    </Field>
                  </>
                )}
                {o.kind==='score_calibration' && o.calibration && (
                  <div className="composer-fields">
                    <Field title="校准后主队比分">
                      <input
                        type="number"
                        min="0"
                        value={o.calibration.after.home}
                        onChange={(e) =>
                          updateOutcome(o.id, {
                            calibration: {
                              ...o.calibration!,
                              after: {
                                ...o.calibration!.after,
                                home: Number(e.target.value),
                              },
                            },
                          })
                        }
                      />
                    </Field>
                    <Field title="校准后客队比分">
                      <input
                        type="number"
                        min="0"
                        value={o.calibration.after.away}
                        onChange={(e) =>
                          updateOutcome(o.id, {
                            calibration: {
                              ...o.calibration!,
                              after: {
                                ...o.calibration!.after,
                                away: Number(e.target.value),
                              },
                            },
                          })
                        }
                      />
                    </Field>
                    <Field title="校准原因">
                      <input
                        value={o.calibration.reason}
                        onChange={(e) =>
                          updateOutcome(o.id, {
                            calibration: {
                              ...o.calibration!,
                              reason: e.target.value,
                            },
                          })
                        }
                      />
                    </Field>
                  </div>
                )}
                {o.kind === "discipline" ? (
                  <Field title="纪律判罚类型">
                    <select
                      value={o.detail ?? ""}
                      onChange={(e) =>
                        updateOutcome(o.id, { detail: e.target.value })
                      }
                    >
                      <option value="">请选择</option>
                      <option value="yellow_card">黄牌</option>
                      <option value="second_yellow">第二张黄牌罚下</option>
                      <option value="red_card">直接红牌</option>
                    </select>
                  </Field>
                ) : o.kind === "restart" ? (
                  <Field title="重启方式">
                    <select
                      value={o.detail ?? ""}
                      onChange={(e) =>
                        updateOutcome(o.id, { detail: e.target.value })
                      }
                    >
                      <Options
                        values={Object.entries({
                          penalty: "点球",
                          direct_free_kick: "直接任意球",
                          indirect_free_kick: "间接任意球",
                          corner: "角球",
                          throw_in: "界外球",
                          goal_kick: "球门球",
                          kickoff: "开球",
                          dropped_ball: "坠球",
                        })}
                      />
                    </select>
                  </Field>
                ) : (
                  o.kind !== "goal" &&
                  o.kind !== "score_calibration" && (
                    <Field title="类型细节／位置／已知影响">
                      <input
                        value={o.detail ?? ""}
                        onChange={(e) =>
                          updateOutcome(o.id, { detail: e.target.value })
                        }
                      />
                    </Field>
                  )
                )}
                {o.kind === "foul" && (
                  <label>
                    <input
                      type="checkbox"
                      checked={!!o.advantage}
                      onChange={(e) =>
                        updateOutcome(o.id, { advantage: e.target.checked })
                      }
                    />
                    裁判示意有利
                  </label>
                )}
                <div className="composer-buttons">
                  <button
                    onClick={() => openPicker({ group: "participant", id: o.id })}
                  >
                    添加相关人员
                  </button>
                  {o.participants.map((p, i) => (
                    <span className="composer-chip" key={i}>
                      <input
                        aria-label="人员职责"
                        value={p.role}
                        onChange={(e) =>
                          updateOutcome(o.id, {
                            participants: o.participants.map((v, j) =>
                              j === i ? { ...v, role: e.target.value } : v,
                            ),
                          })
                        }
                      />
                      {names(p.actor)}
                      <button
                        aria-label="移除相关人员"
                        onClick={() =>
                          updateOutcome(o.id, {
                            participants: o.participants.filter(
                              (_, j) => i !== j,
                            ),
                          })
                        }
                      >
                        ×
                      </button>
                    </span>
                  ))}
                </div>
                <Field title="关联动作（可多选）">
                  <select
                    multiple
                    value={o.actionIds}
                    onChange={(e) =>
                      updateOutcome(o.id, {
                        actionIds: Array.from(
                          e.target.selectedOptions,
                          (o) => o.value,
                        ),
                      })
                    }
                  >
                    {draft.actions.map((a, i) => (
                      <option key={a.id} value={a.id}>
                        A{i + 1} {actionKinds.find(([v]) => v === a.kind)?.[1]}
                      </option>
                    ))}
                  </select>
                </Field>
                <Field title="关联原结果／事件 ID">
                  <input
                    value={o.linkedEventId ?? ""}
                    onChange={(e) =>
                      updateOutcome(o.id, { linkedEventId: e.target.value })
                    }
                  />
                </Field>
                <Field title="结果说明">
                  <input
                    value={o.description}
                    onChange={(e) =>
                      updateOutcome(o.id, { description: e.target.value })
                    }
                  />
                </Field>
                </div></details>
              </article>
            ))}
          </section>
          <section className="composer-actions">
            <div className="composer-section-head">
              <h2>
                动作过程 <small>{draft.actions.length}</small>
              </h2>
              <button
                onClick={() =>
                  change({
                    actions: [
                      ...draft.actions,
                      {
                        id: uid(),
                        kind: "pass",
                        teamId: side,
                        actors: [unknownActor(side)],
                        result: { main: "pending" },
                      },
                    ],
                  })
                }
              >
                添加动作
              </button>
            </div>
            {draft.actions.map((a, index) => (
              <article
                key={a.id}
                ref={cardRef(a.id)} tabIndex={-1}
                data-testid="action-card"
                className={`composer-card composer-action ${activeCard === a.id ? 'is-active' : ''}`}
                data-team={a.teamId}
              >
                <details open={activeCard === a.id}>
                  <summary className="composer-card-summary" onClick={e => { e.preventDefault(); setActiveCard(activeCard === a.id ? '' : a.id); }}>
                    <span className="composer-action-number">A{index + 1}</span>
                    <span className="composer-team-name">{a.teamId === 'home' ? homeTeam : awayTeam}</span>
                    <strong>{a.actors.map(names).join('、') || '选择参与者'}</strong>
                    <b>{actionKinds.find(([value]) => value === a.kind)?.[1] ?? a.kind}</b>
                    <small className="composer-action-description">{a.targetActionId ? `关联 A${draft.actions.findIndex(x => x.id === a.targetActionId) + 1} · ` : ''}{a.target ? `对象：${names(a.target)} · ` : ''}{actionResultLabel(a.kind, a.result.main) || '结果待填写'}</small>
                    <span aria-hidden="true" className="composer-chevron">⌄</span>
                  </summary>
                <div className="composer-card-editor">
                <div className="composer-section-head">
                  <strong>
                    A{index + 1} · 动作编辑
                  </strong>
                  <div>
                    <button
                      aria-label="动作上移"
                      disabled={index === 0}
                      onClick={() => {
                        const all = [...draft.actions];
                        [all[index - 1], all[index]] = [
                          all[index],
                          all[index - 1],
                        ];
                        change({ actions: all });
                      }}
                    >
                      ↑
                    </button>
                    <button
                      aria-label="动作下移"
                      disabled={index === draft.actions.length - 1}
                      onClick={() => {
                        const all = [...draft.actions];
                        [all[index + 1], all[index]] = [
                          all[index],
                          all[index + 1],
                        ];
                        change({ actions: all });
                      }}
                    >
                      ↓
                    </button>
                    <button
                      onClick={() => {
                        if (
                          draft.actions.some(
                            (x) => x.targetActionId === a.id,
                          ) ||
                          draft.outcomes.some((o) => o.actionIds.includes(a.id))
                        ) {
                          setFeedback("该动作仍被引用，请先调整关联。");
                          return;
                        }
                        change({
                          actions: draft.actions.filter((x) => x.id !== a.id),
                        });
                      }}
                    >
                      移除动作
                    </button>
                  </div>
                </div>
                <div className="composer-fields">
                  <Field title="动作球队">
                    {teamSelect(
                      a.teamId,
                      (v) => updateAction(a.id, { teamId: v }),
                      "动作球队",
                    )}
                  </Field>
                  <Field title="足球动作">
                    <select
                      value={a.kind}
                      onChange={(e) =>
                        updateAction(a.id, { kind: e.target.value })
                      }
                    >
                      <Options values={actionKinds} />
                    </select>
                  </Field>
                </div>
                <div className="composer-buttons">
                  {a.actors.map((p, i) => (
                    <span className="composer-chip" key={i}>
                      {names(p)}
                      <button
                        aria-label={`移除参与者${i + 1}`}
                        onClick={() =>
                          updateAction(a.id, {
                            actors: a.actors.filter((_, j) => i !== j),
                          })
                        }
                      >
                        ×
                      </button>
                    </span>
                  ))}
                  <button
                    onClick={() => openPicker({ group: "action", id: a.id })}
                  >
                    选择参与者
                  </button>
                  <button
                    onClick={() => openPicker({ group: "target", id: a.id })}
                  >
                    选择目标人员
                  </button>
                  {a.target && <span>对象：{names(a.target)}</span>}
                </div>
                <div className="composer-fields">
                  <Field title="关联动作">
                    <select
                      value={a.targetActionId ?? ""}
                      onChange={(e) =>
                        updateAction(a.id, {
                          targetActionId: e.target.value,
                          relation: a.relation || "follows",
                        })
                      }
                    >
                      <option value="">无关联</option>
                      {draft.actions
                        .filter((x) => x.id !== a.id)
                        .map((x) => (
                          <option value={x.id} key={x.id}>
                            A{draft.actions.findIndex(a => a.id === x.id) + 1} {actionKinds.find(([v]) => v === x.kind)?.[1]} · {x.actors.map(names).join('、') || '人员待核实'}
                          </option>
                        ))}
                    </select>
                  </Field>
                  <Field title="动作关系">
                    <select
                      value={a.relation ?? "follows"}
                      onChange={(e) =>
                        updateAction(a.id, { relation: e.target.value })
                      }
                    >
                      <Options
                        values={[
                          ["follows", "接续该动作"],
                          ["precedes", "先于该动作"],
                          ["simultaneous", "同期发生"],
                          ["targets", "针对该动作"],
                        ]}
                      />
                    </select>
                  </Field>
                  <Field title="主要结果">
                    <select
                      value={a.result.main}
                      onChange={(e) =>
                        updateAction(a.id, {
                          result: { ...a.result, main: e.target.value },
                        })
                      }
                    >
                      {!actionResultOptions(a.kind).some(([value]) => value === a.result.main) && <option value={a.result.main}>{actionResultLabel(a.kind, a.result.main) || '尚未填写'}</option>}
                      <Options values={actionResultOptions(a.kind)} />
                    </select>
                  </Field>
                  <Field title="球的去向">
                    <select
                      value={a.result.ballDestination ?? "unknown"}
                      onChange={(e) =>
                        updateAction(a.id, {
                          result: {
                            ...a.result,
                            ballDestination: e.target.value,
                          },
                        })
                      }
                    >
                      <Options
                        values={[
                          ["unknown", "未知"],
                          ["in_play", "仍在场内"],
                          ["touchline", "出边线"],
                          ["goal_line", "出底线"],
                          ["net", "入网"],
                          ["not_applicable", "不适用"],
                        ]}
                      />
                    </select>
                  </Field>
                  <Field title="后续球权">
                    <select
                      value={a.result.possession ?? "unknown"}
                      onChange={(e) =>
                        updateAction(a.id, {
                          result: { ...a.result, possession: e.target.value },
                        })
                      }
                    >
                      <Options
                        values={[
                          ["unknown", "未知"],
                          ["home", homeTeam],
                          ["away", awayTeam],
                          ["contested", "仍在争夺"],
                          ["not_applicable", "不适用"],
                        ]}
                      />
                    </select>
                  </Field>
                </div>
                <details>
                  <summary>更多细节：区域、方式、时间、备注、评价</summary>
                  <div className="composer-fields">
                    {(
                      [
                        ["area", "区域"],
                        ["clock", "精确发生时间"],
                        ["note", "动作备注"],
                        ["evaluationReason", "评价理由"],
                      ] as const
                    ).map(([key, title]) => (
                      <Field key={key} title={title}>
                        <input
                          value={a[key] ?? ""}
                          onChange={(e) =>
                            updateAction(a.id, { [key]: e.target.value })
                          }
                        />
                      </Field>
                    ))}
                    <Field title="方式／身体部位（逗号分隔）">
                      <input
                        value={a.methods?.join(",") ?? ""}
                        onChange={(e) =>
                          updateAction(a.id, {
                            methods: e.target.value.split(",").filter(Boolean),
                          })
                        }
                      />
                    </Field>
                    <Field title="导演评价标签（逗号分隔）">
                      <input
                        value={a.evaluationTags?.join(",") ?? ""}
                        onChange={(e) =>
                          updateAction(a.id, {
                            evaluationTags: e.target.value
                              .split(",")
                              .filter(Boolean),
                          })
                        }
                      />
                    </Field>
                  </div>
                </details>
                </div></details>
              </article>
            ))}
            {!draft.actions.length && <div className="composer-empty">从“添加动作”开始编排双方过程，也可先填写正式结果或使用语音录入。</div>}
          </section>
          <section className="composer-panel">
            <h2>特殊模板</h2>
            <div className="composer-buttons">
              <button
                onClick={() =>
                  change({
                    substitutions: [
                      ...draft.substitutions,
                      {
                        id: uid(),
                        teamId: side,
                        off: unknownActor(side),
                        on: unknownActor(side),
                        clock: draft.clock,
                      },
                    ],
                  })
                }
              >
                添加换人组
              </button>
              <button
                onClick={() =>
                  change({
                    tacticalStates: [
                      ...draft.tacticalStates,
                      {
                        id: uid(),
                        teamId: side,
                        kind: "press",
                        content: "",
                        startClock: draft.clock,
                      },
                    ],
                  })
                }
              >
                添加持续战术状态
              </button>
              <button
                onClick={() =>
                  change({
                    shootoutKicks: [
                      ...draft.shootoutKicks,
                      {
                        id: uid(),
                        teamId: side,
                        opportunityId: uid(),
                        kickNumber: Math.max(0,...draft.shootoutKicks.filter(k=>k.teamId===side).map(k=>k.kickNumber))+1,
                        attemptNumber: 1,
                        kicker: unknownActor(side),
                        goalkeeper: unknownActor(
                          side === "home" ? "away" : "home",
                        ),
                        result: "pending",
                        ruling: "pending",
                      },
                    ],
                  })
                }
              >
                添加点球主罚
              </button>
            </div>
            {draft.substitutions.map((s) => (
              <article ref={cardRef(s.id)} tabIndex={-1} className="composer-card composer-special-card" key={s.id}>
                <h3>换人组</h3>
                {teamSelect(s.teamId, (v) =>
                  change({
                    substitutions: draft.substitutions.map((x) =>
                      x.id === s.id ? { ...x, teamId: v } : x,
                    ),
                  }),
                )}
                {actorSlot(s.off, { group: "off", id: s.id }, "下场者")}
                {actorSlot(s.on, { group: "on", id: s.id }, "上场者")}
                {(["clock", "reason", "source"] as const).map((key, i) => (
                  <Field
                    title={["换人时间", "换人原因", "换人来源"][i]}
                    key={key}
                  >
                    <input
                      value={s[key] ?? ""}
                      onChange={(e) =>
                        change({
                          substitutions: draft.substitutions.map((x) =>
                            x.id === s.id ? { ...x, [key]: e.target.value } : x,
                          ),
                        })
                      }
                    />
                  </Field>
                ))}
                <button
                  onClick={() =>
                    change({
                      substitutions: draft.substitutions.filter(
                        (x) => x.id !== s.id,
                      ),
                    })
                  }
                >
                  移除换人组
                </button>
              </article>
            ))}
            {draft.tacticalStates.map((s) => (
              <article ref={cardRef(s.id)} tabIndex={-1} className="composer-card composer-special-card" key={s.id}>
                <h3>持续战术状态</h3>
                {teamSelect(s.teamId, (v) =>
                  change({
                    tacticalStates: draft.tacticalStates.map((x) =>
                      x.id === s.id ? { ...x, teamId: v } : x,
                    ),
                  }),
                )}
                {(
                  [
                    "kind",
                    "content",
                    "startClock",
                    "endClock",
                    "endsStateId",
                    "source",
                  ] as const
                ).map((key, i) => (
                  <Field
                    title={
                      [
                        "战术类型",
                        "战术内容",
                        "开始时间",
                        "结束时间（可后补）",
                        "关联既有状态 ID",
                        "战术来源",
                      ][i]
                    }
                    key={key}
                  >
                    <input
                      value={s[key] ?? ""}
                      onChange={(e) =>
                        change({
                          tacticalStates: draft.tacticalStates.map((x) =>
                            x.id === s.id ? { ...x, [key]: e.target.value } : x,
                          ),
                        })
                      }
                    />
                  </Field>
                ))}
                <button
                  onClick={() =>
                    change({
                      tacticalStates: draft.tacticalStates.filter(
                        (x) => x.id !== s.id,
                      ),
                    })
                  }
                >
                  移除战术状态
                </button>
              </article>
            ))}
            {draft.shootoutKicks.map((s) => (
              <article ref={cardRef(s.id)} tabIndex={-1} className="composer-card composer-special-card" key={s.id}>
                <h3>点球主罚／重罚</h3>
                {teamSelect(s.teamId, (v) =>
                  change({
                    shootoutKicks: draft.shootoutKicks.map((x) =>
                      x.id === s.id ? { ...x, teamId: v } : x,
                    ),
                  }),
                )}
                {actorSlot(s.kicker, { group: "kicker", id: s.id }, "主罚者")}
                {actorSlot(
                  s.goalkeeper,
                  { group: "goalkeeper", id: s.id },
                  "门将",
                )}
                {(
                  [
                    "opportunityId",
                    "kickNumber",
                    "attemptNumber",
                    "previousAttemptId",
                  ] as const
                ).map((key, i) => (
                  <Field
                    title={
                      [
                        "主罚机会 ID",
                        "本队第几次机会",
                        "本机会第几次尝试",
                        "关联原尝试 ID",
                      ][i]
                    }
                    key={key}
                  >
                    <input
                      type={
                        key === "kickNumber" || key === "attemptNumber"
                          ? "number"
                          : "text"
                      }
                      min="1"
                      value={s[key] ?? ""}
                      onChange={(e) =>
                        change({
                          shootoutKicks: draft.shootoutKicks.map((x) =>
                            x.id === s.id
                              ? {
                                  ...x,
                                  [key]:
                                    key === "kickNumber" ||
                                    key === "attemptNumber"
                                      ? Number(e.target.value)
                                      : e.target.value,
                                }
                              : x,
                          ),
                        })
                      }
                    />
                  </Field>
                ))}
                <Field title="主罚结果">
                  <select
                    value={s.result}
                    onChange={(e) =>
                      change({
                        shootoutKicks: draft.shootoutKicks.map((x) =>
                          x.id === s.id ? { ...x, result: e.target.value } : x,
                        ),
                      })
                    }
                  >
                    <Options
                      values={[
                        ["pending", "待核实"],
                        ["scored", "罚进"],
                        ["missed", "罚失"],
                        ["saved", "被扑出"],
                      ]}
                    />
                  </select>
                </Field>
                <Field title="主罚有效性">
                  <select
                    value={s.ruling}
                    onChange={(e) =>
                      change({
                        shootoutKicks: draft.shootoutKicks.map((x) =>
                          x.id === s.id ? { ...x, ruling: e.target.value } : x,
                        ),
                      })
                    }
                  >
                    <Options
                      values={[
                        ["pending", "待判定"],
                        ["valid", "有效"],
                        ["invalid", "作废"],
                      ]}
                    />
                  </select>
                </Field>
                <button
                  onClick={() =>
                    change({
                      shootoutKicks: draft.shootoutKicks.filter(
                        (x) => x.id !== s.id,
                      ),
                    })
                  }
                >
                  移除主罚尝试
                </button>
              </article>
            ))}
          </section>
        </main>
        <aside className="composer-panel composer-publish">
          <h2>整件核对</h2>
          <CompositionPreview composition={draft} baseline={draft.revision ? remote ?? initial : undefined} homeTeam={homeTeam} awayTeam={awayTeam} />
          <div className="composer-score-review"><small>{preview ? '确认发布后的比分' : '当前已生效比分'}</small><strong>{score.home} : {score.away}<span>→</span>{preview ? `${preview.snapshot.score.home} : ${preview.snapshot.score.away}` : '待预览'}</strong><small>{preview ? '服务端预览结果 · 正式发布后生效' : '点击发送预览，核对本事件对比分的影响'}</small></div>
          <div className="composer-pending-review" aria-label="待核实内容"><h3>待核实内容</h3>{pendingFields.length ? pendingFields.map(field => <span className="composer-badge" key={field}>{field}</span>) : <small>当前没有待核实字段</small>}<small>待核实与正式判定分别记录，服务端预览会检查能否发布。</small></div>
          <fieldset className="composer-response-mode"><legend>球伴响应</legend><div className="composer-segments">{[['auto', '自动'], ['facts_only', '只记事实'], ['manual', '人工话术']].map(([value, label]) => <button key={value} aria-pressed={draft.response.mode === value} onClick={() => change({response: {...draft.response, mode: value}})}>{label}</button>)}</div></fieldset>
          <div className="composer-fields composer-response-fields">
          <Field title="强度 1–5">
            <input
              type="range"
              min="1"
              max="5"
              value={draft.response.intensity}
              onChange={(e) =>
                change({
                  response: {
                    ...draft.response,
                    intensity: Number(e.target.value),
                  },
                })
              }
            />
            <output>{draft.response.intensity}</output>
          </Field>
          <Field title="球伴动作">
            <select
              value={draft.response.recommendedAction}
              onChange={(e) =>
                change({
                  response: {
                    ...draft.response,
                    recommendedAction: e.target.value,
                  },
                })
              }
            >
              <Options
                values={[
                  ["", "自动"],
                  ["celebrate", "庆祝"],
                  ["cheer", "加油"],
                  ["sad", "难过"],
                  ["surprised", "惊讶"],
                  ["nod", "点头"],
                ]}
              />
            </select>
          </Field>
          </div>
          {draft.response.mode === "manual" && (
            <Field title="人工话术">
              <textarea
                value={draft.response.manualText}
                onChange={(e) =>
                  change({
                    response: { ...draft.response, manualText: e.target.value },
                  })
                }
              />
            </Field>
          )}
          {draft.revision > 0 && (
            <label>
              <input
                type="checkbox"
                checked={!!draft.response.override}
                onChange={(e) =>
                  change({
                    response: { ...draft.response, override: e.target.checked },
                  })
                }
              />
              明确允许本次补充响应
            </label>
          )}
          <details open={templatesOpen} className="composer-phrase-templates">
            <summary ref={templateSummaryRef} onClick={e => { e.preventDefault(); setTemplatesOpen(!templatesOpen); }}>描述／话术模板</summary>
            <button type="button" className="composer-close-templates" onClick={() => { setTemplatesOpen(false); templateSummaryRef.current?.focus(); }}>收起话术模板</button>
            <Field title="模板搜索">
              <input
                value={templateSearch}
                onChange={(e) => setTemplateSearch(e.target.value)}
              />
            </Field>
            <Field title="模板填入位置">
              <select
                value={templateTarget}
                onChange={(e) => setTemplateTarget(e.target.value)}
              >
                <option value="description">事件描述</option>
                <option value="manualText">人工话术</option>
              </select>
            </Field>
            <div className="composer-template-list">
              {directorTemplates
                .filter(
                  (t) => !templateSearch || t.text.includes(templateSearch),
                )
                .map((t, i) => (
                  <button
                    key={i}
                    onClick={() => {
                      templateTarget === "description"
                        ? change({ description: t.text })
                        : change({
                            response: { ...draft.response, manualText: t.text },
                          });
                      setTemplatesOpen(false);
                      templateSummaryRef.current?.focus();
                      setFeedback(`已将模板填入${templateTarget === 'description' ? '事件描述' : '人工话术'}。`);
                    }}
                  >
                    {t.text}
                  </button>
                ))}
            </div>
            <button type="button" onClick={() => { setTemplatesOpen(false); templateSummaryRef.current?.focus(); }}>完成并收起话术模板</button>
          </details>
          <button disabled={busy} onClick={() => void run("publish", false)}>
            发送预览
          </button>
          {preview && (
            <div className="composer-preview">
              <strong>
                预计比分 {score.home}–{score.away} →{" "}
                {preview.snapshot.score.home}–{preview.snapshot.score.away}
              </strong>
              {preview.warnings.map((w, i) => (
                <p key={i}>{w}</p>
              ))}
              <p>动作与结果作为一个事件发布；允许响应仍由球伴决策。</p>
              {draft.response.mode === "manual" && (
                <p>{draft.response.manualText}</p>
              )}
            </div>
          )}
          {feedback && (
            <p role="status" className="composer-feedback">
              {feedback}
            </p>
          )}
          <button
            className="composer-primary"
            disabled={busy}
            onClick={() => void run("publish", true)}
          >
            {busy
              ? "正在核对…"
              : draft.revision
                ? "发布补充／更正"
                : "发布完整事件"}
          </button>
          <button disabled={busy} onClick={() => void run("candidate", true)}>
            暂存候选
          </button>
          <button disabled={busy} onClick={() => { try { saveDraft(operatorId, draft, pending, reason); setStorageError(''); setFeedback('草稿已保存到本机。'); } catch { setStorageError('本机保存失败，请勿关闭页面；可继续发布。'); } }}>保存草稿</button>
          <small className="composer-storage" role={storageError ? 'alert' : undefined}>{storageError || '已自动保存到本机 · 所有动作与结果统一核对、统一提交'}</small>
        </aside>
      </div>
    </section>
  );
}
