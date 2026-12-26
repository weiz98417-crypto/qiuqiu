import { useState } from 'react';
import { Modal, Select } from 'antd';
import type { DirectorEventRow, MatchClockState, RosterPlayer } from './api';
import DraftCard from './DraftCard';
import { draftFromEvent, formFromDraft, mergedDraftForSubmit, type DraftFormState } from './draft-form';
import { createDraft, eventDefinitions, roleTeamId, toEventPayload, updateDraft, type Draft, type EventPayload, type Score } from './event-model';
import { periods } from './composer/model';

interface Props {
  event: DirectorEventRow;
  matchId: string;
  clock: MatchClockState;
  score: Score;
  teams: { home: string; away: string };
  rosters: { home: RosterPlayer[]; away: RosterPlayer[] };
  busy: boolean;
  onCancel: () => void;
  onSave: (payload: EventPayload) => Promise<void>;
}

function loadDraft({ event, matchId, clock, score }: Props): Draft {
  const draft = draftFromEvent({ event, matchId, clock });
  const time = /^(\d{1,3}):([0-5]\d)$/.exec(event.clock ?? '');
  if (time) draft.occurredSeconds = Number(time[1]) * 60 + Number(time[2]);
  const firstRole = eventDefinitions[event.eventType]?.roles[0]?.role;
  draft.primaryParticipant = draft.participants.find(p => p.role === firstRole) ?? null;
  if (!draft.primaryParticipant && event.playerName && firstRole) {
    draft.primaryParticipant = { role: firstRole, name: event.playerName, teamId: event.teamId ?? '', teamName: event.teamName ?? '', resolved: true };
    draft.participants.push(draft.primaryParticipant);
  }
  if (event.eventType === 'score_correction') {
    draft.scoreOverride = event.reportedScore ?? event.score ?? score;
  }
  return draft;
}

// Legacy facts retain their original wire shape; they are never guessed into a new action chain.
export default function LegacyEventEditor(props: Props) {
  const { event, score, teams, rosters, busy, onCancel, onSave } = props;
  const [draft, setDraft] = useState(() => loadDraft(props));
  const [form, setForm] = useState(() => formFromDraft(loadDraft(props)));
  const [error, setError] = useState('');
  const definition = eventDefinitions[draft.eventType ?? ''];
  const displayedDraft = mergedDraftForSubmit({ draft, form, factStatus: form.factStatus === 'pending' ? 'pending' : 'confirmed', fallbackSide: draft.teamId === 'away' ? 'away' : 'home', homeTeam: teams.home, awayTeam: teams.away });
  const roles = [...(definition?.roles ?? []), ...draft.participants
    .filter(p => !definition?.roles.some(r => r.role === p.role))
    .filter((p, i, all) => all.findIndex(q => q.role === p.role) === i)
    .map(p => ({ role: p.role, label: p.role }))];
  const changeForm = (patch: Partial<DraftFormState>) => {
    setForm(previous => ({ ...previous, ...patch }));
    if (patch.mode !== undefined) setDraft(previous => ({ ...previous, deliveryMode: patch.mode! }));
    if (patch.mainPlayer !== undefined && definition?.roles[0]) {
      setDraft(previous => updateDraft(previous, { type: 'set_participant', role: definition.roles[0].role, name: patch.mainPlayer, teamId: previous.teamId ?? '', teamName: previous.teamId === 'away' ? teams.away : teams.home }));
    }
  };
  const submit = async (factStatus: 'confirmed' | 'pending') => {
    setError('');
    try {
      const time = /^(\d{1,3}):([0-5]\d)$/.exec(form.occurredClock.trim());
      if (!time) throw new Error('事件时间须为分:秒，秒数须在 00–59 之间');
      const working = mergedDraftForSubmit({ draft, form, factStatus, fallbackSide: draft.teamId === 'away' ? 'away' : 'home', homeTeam: teams.home, awayTeam: teams.away });
      working.occurredSeconds = Number(time[1]) * 60 + Number(time[2]);
      const payload = toEventPayload(working, { score, homeTeam: teams.home, awayTeam: teams.away });
      // Editing a past goal does not apply its score delta to today's score again.
      if (working.eventType !== 'score_correction') payload.score = event.reportedScore ?? event.score ?? score;
      payload.evidence = { ...event.evidence, ...payload.evidence } as EventPayload['evidence'];
      await onSave(payload);
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    }
  };
  return <Modal title="更正既有事实" open onCancel={onCancel} footer={null} width={960} destroyOnHidden>
    {error && <p role="alert">{error}</p>}
    <p>修改既有事实；双方参与人、原发生时间与球球响应一起保存。</p>
    <div className="composer-grid">
      <label>既有事件比赛行为<select aria-label="既有事件比赛行为" value={draft.eventType ?? ''} onChange={e => {
        const eventType = e.target.value;
        setDraft(previous => ({ ...previous, eventType, ...(eventType === 'score_correction' ? { scoreOverride: score, scoreBefore: score } : {}) }));
        if (eventType === 'score_correction') setForm(previous => ({ ...previous, scoreHome: String(score.home), scoreAway: String(score.away) }));
      }}>
        <option value="">请选择比赛行为</option>{Object.entries(eventDefinitions).map(([value, item]) => <option key={value} value={value}>{item.label}</option>)}
      </select></label>
      <label>既有事件发生阶段<select aria-label="既有事件发生阶段" value={draft.occurredPeriod} onChange={e => setDraft(previous => ({ ...previous, occurredPeriod: e.target.value }))}>
        {periods.map(([value, label]) => <option key={value} value={value}>{label}</option>)}
      </select></label>
      <label>既有事件所属球队<select aria-label="既有事件所属球队" value={draft.teamId ?? ''} onChange={e => setDraft(previous => ({ ...previous, teamId: e.target.value || null }))}>
        <option value="">无所属球队</option><option value="home">{teams.home}</option><option value="away">{teams.away}</option>
      </select></label>
    </div>
    <div className="composer-grid">
      {roles.map(({ role, label }) => {
        const side = roleTeamId(draft.eventType, role, draft.teamId) === 'away' ? 'away' : 'home';
        const selected = draft.participants.filter(p => p.role === role);
        const names = [...new Set([...rosters[side].map(p => p.name), ...selected.map(p => p.name)])];
        return <fieldset key={role} aria-label={label}><legend>{label} · {teams[side]}</legend>
          <Select aria-label={`既有事件${label}`} mode="tags" style={{ width: '100%' }} disabled={busy} value={selected.map(p => p.name)} options={names.map(name => ({ value: name, label: name }))} onChange={values => {
            const items = values.map(name => selected.find(p => p.name === name) ?? { name, teamId: side, teamName: teams[side], resolved: true });
            setDraft(previous => updateDraft(previous, { type: 'set_participants', role, items }));
            if (definition?.roles[0]?.role === role) setForm(previous => ({ ...previous, mainPlayer: values[0] ?? '' }));
          }} />
        </fieldset>;
      })}
    </div>
    <button disabled={busy} onClick={() => { const original = loadDraft(props); setDraft(original); setForm(formFromDraft(original)); setError(''); }}>恢复原记录</button>
    <DraftCard draft={displayedDraft} form={form} onFormChange={changeForm} homeTeam={teams.home} awayTeam={teams.away} confirmedScore={score} correctingId={event.id} busy={busy} onSubmit={status => void submit(status)} onClear={() => {
      const empty = createDraft({ matchId: props.matchId, revisionOf: event.id, occurredPeriod: draft.occurredPeriod, occurredSeconds: draft.occurredSeconds, capturedClockVersion: draft.capturedClockVersion }); setDraft(empty); setForm(formFromDraft(empty)); setError('');
    }} />
  </Modal>;
}
