import { api } from "../../api/client";

export type Team = "home" | "away";
export interface Actor {
  kind: "player" | "players" | "team" | "unknown";
  state: "known" | "unknown" | "none" | "not_applicable";
  name?: string;
  teamId?: string;
}
export interface FootballAction {
  id: string;
  kind: string;
  teamId: Team;
  actors: Actor[];
  targetActionId?: string;
  target?: Actor;
  relation?: string;
  result: { main: string; ballDestination?: string; possession?: string };
  area?: string;
  methods?: string[];
  clock?: string;
  note?: string;
  evaluationTags?: string[];
  evaluationReason?: string;
}
export interface Outcome {
  id: string;
  factId?: string;
  factRevision?: number;
  kind: string;
  actionIds: string[];
  linkedEventId?: string;
  teamId: Team;
  participants: { role: string; actor: Actor }[];
  ruling: string;
  review: string;
  verification: string;
  source: string;
  description: string;
  detail?: string;
  advantage?: boolean;
  goal?: {
    attribution: string;
    scorer: Actor;
    assist: { state: string; player?: Actor };
    calibrationFactId?: string;
  };
  calibration?: { before: Score; after: Score; reason: string };
}
export interface Score {
  home: number;
  away: number;
}
export interface Substitution {
  id: string;
  factId?: string;
  factRevision?: number;
  teamId: Team;
  off: Actor;
  on: Actor;
  clock?: string;
  reason?: string;
  source?: string;
}
export interface TacticalState {
  id: string;
  factId?: string;
  factRevision?: number;
  teamId: Team;
  kind: string;
  content: string;
  startClock: string;
  endClock?: string;
  endsStateId?: string;
  source?: string;
}
export interface ShootoutKick {
  id: string;
  factId?: string;
  factRevision?: number;
  opportunityId: string;
  teamId: Team;
  kickNumber: number;
  attemptNumber: number;
  kicker: Actor;
  goalkeeper: Actor;
  result: string;
  ruling: string;
  previousAttemptId?: string;
}
export interface Composition {
  id: string;
  matchId: string;
  revision: number;
  status: string;
  period: string;
  clock: string;
  clockUnknown?: boolean;
  endClock?: string;
  title: string;
  description: string;
  source: string;
  sourceDetail: string;
  linkedEventIds: string[];
  actions: FootballAction[];
  outcomes: Outcome[];
  substitutions: Substitution[];
  tacticalStates: TacticalState[];
  shootoutKicks: ShootoutKick[];
  response: {
    mode: string;
    intensity: number;
    recommendedAction: string;
    manualText: string;
    override?: boolean;
  };
  createdAt?: string;
  updatedAt?: string;
}
export interface Command {
  commandId: string;
  expectedRevision: number;
  expectedMatchFactVersion: number;
  mode: string;
  reason: string;
  composition: Composition;
}
export interface CompositionResult {
  composition: Composition;
  snapshot: { score: Score; shootoutScore?: Score };
  matchFactVersion: number;
  warnings: string[];
  replayed?: boolean;
}
export const uid = () =>
  globalThis.crypto?.randomUUID?.() ??
  `draft-${Date.now()}-${Math.random().toString(16).slice(2)}`;
export function normalizeComposition(c: Composition): Composition {
  return {
    ...c,
    linkedEventIds: c.linkedEventIds ?? [],
    actions: (c.actions ?? []).map((a) => ({
      ...a,
      actors: a.actors ?? [],
      result: a.result ?? { main: "" },
    })),
    outcomes: (c.outcomes ?? []).map((o) => ({
      ...o,
      actionIds: o.actionIds ?? [],
      participants: o.participants ?? [],
    })),
    substitutions: c.substitutions ?? [],
    tacticalStates: c.tacticalStates ?? [],
    shootoutKicks: c.shootoutKicks ?? [],
  };
}
export const unknownActor = (teamId?: string): Actor => ({
  kind: "unknown",
  state: "unknown",
  teamId,
});
export function createComposition(
  matchId: string,
  period: string,
  clock: string,
): Composition {
  return {
    id: uid(),
    matchId,
    revision: 0,
    status: "draft",
    period,
    clock,
    title: "",
    description: "",
    source: "operator",
    sourceDetail: "",
    linkedEventIds: [],
    actions: [],
    outcomes: [],
    substitutions: [],
    tacticalStates: [],
    shootoutKicks: [],
    response: {
      mode: "auto",
      intensity: 3,
      recommendedAction: "",
      manualText: "",
    },
  };
}
export const actionKinds = Object.entries({
  receive: "接球",
  pass: "传球",
  carry: "带球",
  dribble: "突破",
  shoot: "射门",
  run: "跑位",
  screen: "掩护",
  feint: "佯动",
  dummy: "漏球／让球",
  press: "施压",
  mark: "盯防",
  double_team: "夹抢",
  recover: "回追",
  tackle: "抢断",
  intercept: "拦截",
  block: "封堵",
  clear: "解围",
  save: "扑救",
  come_out: "出击",
  claim: "接球／摘球",
  punch: "击球",
  distribute: "出球",
  duel: "身体对抗",
  aerial_duel: "争顶",
  slide_tackle: "铲抢",
  hold: "拉拽",
  push: "推搡",
  hand_contact: "手／臂触球",
  other: "其他动作",
});
export const outcomeKinds = Object.entries({
  goal: "进球",
  foul: "犯规／违例",
  restart: "重启方式判定",
  discipline: "纪律判罚",
  injury: "伤情／处理",
  review: "复核／判定变更",
  phase: "比赛阶段／中断",
  score_calibration: "比分校准",
  other: "其他正式结果",
});
export const periods = Object.entries({
  pre_match: "赛前",
  first_half: "上半场",
  halftime: "中场休息",
  second_half: "下半场",
  fulltime: "赛后",
  pre_extra_time: "加时前休息",
  extra_time_first_half: "加时上半场",
  extra_time_halftime: "加时中场",
  extra_time_second_half: "加时下半场",
  pre_shootout: "点球准备",
  shootout: "点球大战",
  extra_time: "加时（历史）",
});
export function newOutcome(
  kind = "goal",
  teamId: Team = "home",
  score: Score = { home: 0, away: 0 },
): Outcome {
  return {
    id: uid(),
    kind,
    teamId,
    actionIds: [],
    participants: [],
    ruling: "pending",
    review: "none",
    verification: "partial",
    source: "现场画面",
    description: "",
    ...(kind === "goal"
      ? {
          goal: {
            attribution: "normal",
            scorer: unknownActor(teamId),
            assist: { state: "unknown" },
          },
        }
      : {}),
    ...(kind === "score_calibration"
      ? {
          calibration: {
            before: { ...score },
            after: { ...score },
            reason: "",
          },
        }
      : {}),
  };
}
export type Focus = {
  group:
    | "action"
    | "scorer"
    | "assist"
    | "participant"
    | "off"
    | "on"
    | "kicker"
    | "goalkeeper"
    | "target";
  id: string;
};
export function assignActor(
  c: Composition,
  focus: Focus,
  actor: Actor,
): Composition {
  const next = structuredClone(c);
  if (focus.group === "action") {
    const a = next.actions.find((a) => a.id === focus.id);
    if (a) {
      a.actors = a.actors.filter((p) => p.state === "known");
      if (
        !a.actors.some(
          (p) =>
            p.name === actor.name &&
            p.kind === actor.kind &&
            p.teamId === actor.teamId,
        )
      )
        a.actors.push(actor);
    }
  }
  if (focus.group === "target") {
    const a = next.actions.find((a) => a.id === focus.id);
    if (a) a.target = actor;
  }
  if (focus.group === "scorer" || focus.group === "assist") {
    const o = next.outcomes.find((o) => o.id === focus.id);
    if (o?.goal) {
      if (focus.group === "scorer") o.goal.scorer = actor;
      else
        o.goal.assist = {
          state: actor.state === "known" ? "known" : "unknown",
          player: actor,
        };
    }
  }
  if (focus.group === "participant") {
    const o = next.outcomes.find((o) => o.id === focus.id);
    if (o) o.participants.push({ role: "相关人员", actor });
  }
  if (focus.group === "off" || focus.group === "on") {
    const s = next.substitutions.find((s) => s.id === focus.id);
    if (s) s[focus.group] = actor;
  }
  if (focus.group === "kicker" || focus.group === "goalkeeper") {
    const k = next.shootoutKicks.find((k) => k.id === focus.id);
    if (k) k[focus.group] = actor;
  }
  return next;
}
const base = (matchId: string) =>
  `/api/matches/${encodeURIComponent(matchId)}/compositions`;
export const listCompositions = (id: string, signal?: AbortSignal) =>
  api<{ compositions: Composition[]; matchFactVersion: number }>(base(id), {
    signal,
  });
export const previewComposition = (id: string, body: Command) =>
  api<CompositionResult>(`${base(id)}/preview`, { method: "POST", body });
export const listCompositionRevisions=(matchId:string,id:string)=>api<{revisions:Composition[]}>(`${base(matchId)}/${encodeURIComponent(id)}/revisions`);
export const publishComposition = (id: string, body: Command) =>
  api<CompositionResult>(
    `${base(id)}${body.expectedRevision ? `/${encodeURIComponent(body.composition.id)}/revisions` : ""}`,
    { method: "POST", body },
  );
export interface LocalDraft {
  version: 1;
  composition: Composition;
  pending?: Command;
  reason: string;
}
const storageKey = (operator: string, matchId: string) =>
  `qiuqiu.director.composition.v1:${encodeURIComponent(operator)}:${encodeURIComponent(matchId)}`;
export function readDraft(
  operator: string,
  matchId: string,
): LocalDraft | null {
  try {
    const raw = JSON.parse(
      localStorage.getItem(storageKey(operator, matchId)) ?? "null",
    );
		if(raw?.version!==1||raw.composition?.matchId!==matchId||!raw.composition.id||!raw.composition.response||!Array.isArray(raw.composition.actions)||!Array.isArray(raw.composition.outcomes)) return null;
		return {...raw,composition:normalizeComposition(raw.composition)};
  } catch {
    return null;
  }
}
export function saveDraft(
  operator: string,
  c: Composition,
  pending: Command | undefined,
  reason: string,
) {
  const value: LocalDraft = { version: 1, composition: c, pending, reason };
  localStorage.setItem(storageKey(operator, c.matchId), JSON.stringify(value));
}
export function removeDraft(operator: string, matchId: string) {
  localStorage.removeItem(storageKey(operator, matchId));
}

// Each voice patch retains its own before/after values. Undo is conditional so
// later manual changes survive, including edits to an added action.
export interface VoicePatch {
  field: keyof Composition;
  itemId?: string;
  before: unknown;
  after: unknown;
}
export function undoVoicePatch(
  current: Composition,
  patch: VoicePatch[],
): { draft: Composition; retained: string[] } {
  const draft = structuredClone(current);
  const retained: string[] = [];
  for (const p of [...patch].reverse()) {
    if (p.itemId) {
      const items = draft[p.field] as { id: string }[];
      const index = items.findIndex((x) => x.id === p.itemId);
      if (index < 0) continue;
      if (JSON.stringify(items[index]) === JSON.stringify(p.after)) {
        if (p.before === undefined) {
					if(p.field==='actions'&&(draft.actions.some(a=>a.id!==p.itemId&&a.targetActionId===p.itemId)||draft.outcomes.some(o=>o.actionIds.includes(p.itemId!)))){retained.push(`actions:${p.itemId}`);continue;}
					items.splice(index, 1);
				}
        else items[index] = p.before as { id: string };
      } else retained.push(`${p.field}:${p.itemId}`);
    } else if (JSON.stringify(draft[p.field]) === JSON.stringify(p.after))
      Object.assign(draft, { [p.field]: p.before });
    else retained.push(p.field);
  }
  return { draft, retained };
}
