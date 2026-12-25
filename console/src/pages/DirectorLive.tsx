import { useCallback, useEffect, useRef, useState } from "react";
import { Link, useParams } from "react-router-dom";
import { Drawer, Form, Input, InputNumber, Modal } from "antd";
import MatchSettings from '../components/MatchSettings';
import MatchUsers from '../components/MatchUsers';
import { sessionOperator } from "../api/client";
import {
  correctEvent,
  factTransition,
  loadClock,
  loadConfig,
  loadEvents,
  patchClock,
  resolveConflict,
  type DirectorConflict,
  type DirectorEventRow,
  type MatchClockState,
  type RosterPlayer,
} from "../director/api";
import FactTimeline from "../director/FactTimeline";
import LegacyEventEditor from "../director/LegacyEventEditor";
import { elapsedClockSeconds } from "../director/draft-form";
import EventComposer, { Field } from "../director/composer/EventComposer";
import MatchControlBar from "../director/composer/MatchControlBar";
import { actionLabel, historyLabel, outcomeLabel } from "../director/composer/history-labels";
import { actionResultLabel } from '../director/composer/catalog';
import {
  createComposition,
  listCompositions,
  listCompositionRevisions,
  newOutcome,
  normalizeComposition,
  previewComposition,
  publishComposition,
  uid,
  type Command,
  type Composition,
  type CompositionResult,
  type Score,
  type Team,
} from "../director/composer/model";
import "../director/composer/composer.css";

const timeText = (s: number) =>
  `${Math.floor(s / 60)
    .toString()
    .padStart(2, "0")}:${(s % 60).toString().padStart(2, "0")}`;
export default function DirectorLive() {
  const { matchId = "" } = useParams<{ matchId: string }>();
  return <DirectorLiveForMatch key={matchId} matchId={matchId} />;
}
function DirectorLiveForMatch({ matchId }: { matchId: string }) {
  const operator = sessionOperator()?.name ?? "operator";
  const [teams, setTeams] = useState({ home: "", away: "" }),
    [rosters, setRosters] = useState<Record<Team, RosterPlayer[]>>({
      home: [],
      away: [],
    });
  const [clock, setClock] = useState<MatchClockState>({
    period: "pre_match",
    elapsedSeconds: 0,
    running: false,
    version: 0,
  });
  const [score, setScore] = useState<Score>({ home: 0, away: 0 }),
    [shootoutScore, setShootoutScore] = useState<Score>();
  const [records, setRecords] = useState<Composition[]>([]),
    [version, setVersion] = useState(0),
    [events, setEvents] = useState<DirectorEventRow[]>([]),
    [conflicts, setConflicts] = useState<DirectorConflict[]>([]),
    [error, setError] = useState(""),
    [loaded, setLoaded] = useState(false),
    [busy, setBusy] = useState(false);
  const [editing, setEditing] = useState<Composition>(),
    [editorKey, setEditorKey] = useState(0),
    [historyReason, setHistoryReason] = useState("");
 const [revisions,setRevisions]=useState<Record<string,Composition[]>>({});
  const [scoreOpen, setScoreOpen] = useState(false),
    [scoreForm] = Form.useForm<{
      home: number;
      away: number;
      reason: string;
    }>();
  const scorePending = useRef<Command | undefined>(undefined);
 const scorePendingKey=useRef('');
  const [legacy, setLegacy] = useState<DirectorEventRow>();
  const [panel, setPanel] = useState<'settings' | 'users' | null>(null);
  const active = useRef(true);
  const readSequence = useRef(0);
  const factWatermark = useRef(0);
  const clockWatermark = useRef(0);
  const refresh = useCallback(
    async (signal?: AbortSignal) => {
      const request = ++readSequence.current;
      const [configData, clockData, eventData, compositions] =
        await Promise.all([
          loadConfig(matchId, signal),
          loadClock(matchId, signal),
          loadEvents(matchId, signal),
          listCompositions(matchId, signal),
        ]);
      if (signal?.aborted || !active.current || request !== readSequence.current) return;
      const config = (configData.config ?? configData) as Record<
        string,
        unknown
      >;
      const snapshot = configData.snapshot as
        { score?: Score; shootoutScore?: Score } | undefined;
      setTeams({
        home: String(config.homeTeam ?? "主队"),
        away: String(config.awayTeam ?? "客队"),
      });
      setRosters({
        home: (config.homePlayers as RosterPlayer[]) ?? [],
        away: (config.awayPlayers as RosterPlayer[]) ?? [],
      });
      if (clockData.clock.version >= clockWatermark.current) {
        clockWatermark.current = clockData.clock.version;
        setClock(clockData.clock);
      }
      if (compositions.matchFactVersion >= factWatermark.current) {
        factWatermark.current = compositions.matchFactVersion;
        if (snapshot?.score) setScore(snapshot.score);
        setShootoutScore(snapshot?.shootoutScore);
        setEvents(eventData.events ?? []);
        setConflicts(eventData.conflicts ?? []);
        setRecords((compositions.compositions ?? []).map(normalizeComposition));
        setVersion(compositions.matchFactVersion);
      }
      setLoaded(true);
    },
    [matchId],
  );
  useEffect(() => {
    const controller = new AbortController();
    active.current = true;
    setLoaded(false);
    void refresh(controller.signal).catch((e) => {
      if (!controller.signal.aborted) setError(String(e));
    });
    return () => { active.current = false; controller.abort(); };
  }, [refresh]);
  const reload = async (afterWrite = false) => {
    const request = readSequence.current + 1;
    try {
      setError("");
      await refresh();
    } catch (e) {
      if (active.current && request === readSequence.current) setError(`${afterWrite ? '操作已保存；' : ''}状态刷新失败，请刷新比赛状态：${String(e)}`);
    }
  };
  const acceptResult = (r: CompositionResult) => {
    if (!active.current || r.matchFactVersion < factWatermark.current) return;
    ++readSequence.current;
    factWatermark.current = r.matchFactVersion;
    setScore(r.snapshot.score);
    setShootoutScore(r.snapshot.shootoutScore);
    setVersion(r.matchFactVersion);
    setRecords((all) => [
      normalizeComposition(r.composition),
      ...all.filter((c) => c.id !== r.composition.id),
    ]);
  };
  const publish = async (cmd: Command) => {
    const r = await publishComposition(matchId, cmd);
    acceptResult(r);
    if (active.current) void reload(true);
    return r;
  };
  const mutate = async (work: () => Promise<unknown>) => {
    setBusy(true);
    setError("");
    ++readSequence.current;
    try {
      await work();
    } catch (e) {
      if (active.current) setError(e instanceof Error ? e.message : String(e));
      return false;
    } finally {
      if (active.current) setBusy(false);
    }
    if (active.current) void reload(true);
    return true;
  };
  const transition = async (c: Composition, mode: string) => {
    if (!historyReason.trim()) {
      setError("请填写历史操作原因。");
      return;
    }
    await mutate(async () => {
      const cmd: Command = {
        commandId: uid(),
        expectedRevision: c.revision,
        expectedMatchFactVersion: version,
        reason: historyReason.trim(),
        mode,
        composition: c,
      };
      await previewComposition(matchId, cmd);
      await publish(cmd);
    });
  };
  const openScore = () => {
    scoreForm.resetFields();
    scoreForm.setFieldsValue({ ...score, reason: "" });
    scorePending.current = undefined;
    setScoreOpen(true);
  };
  const changeScore = async (v: {
    home: number;
    away: number;
    reason: string;
  }) => {
    setBusy(true);
    try {
      if (!Number.isInteger(v.home) || !Number.isInteger(v.away) || v.home < 0 || v.away < 0) throw new Error('比分须为非负整数');
      const key = JSON.stringify(v);
      if (v.home === score.home && v.away === score.away && (!scorePending.current || scorePendingKey.current !== key)) throw new Error('目标比分必须与当前公开比分不同');
      let cmd = scorePending.current;
      if (!cmd || scorePendingKey.current !== key) {
        const c = createComposition(
          matchId,
          clock.period,
          timeText(elapsedClockSeconds(clock, Date.now())),
        );
        c.title = "比分校准";
        c.description = `比分更正：${score.home}–${score.away} → ${v.home}–${v.away}`;
        c.sourceDetail = '人工比分校准';
        c.response.mode = "facts_only";
        const o = newOutcome("score_calibration", "home", score);
        o.ruling = "valid";
        o.verification = "confirmed";
        o.source = "人工核对";
        o.calibration = {
          before: score,
          after: { home: v.home, away: v.away },
          reason: v.reason.trim(),
        };
        c.outcomes = [o];
        cmd = {
          commandId: uid(),
          expectedRevision: 0,
          expectedMatchFactVersion: version,
          mode: "publish",
          reason: v.reason.trim(),
          composition: c,
        };
        scorePending.current = cmd;
        scorePendingKey.current=key;
      }
      await previewComposition(matchId, cmd);
      await publish(cmd);
      scorePending.current = undefined;
      setScoreOpen(false);
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  };
  const typedIds = new Set(
    records.flatMap((c) =>
      [
        ...c.outcomes,
        ...c.substitutions,
        ...c.tacticalStates,
        ...c.shootoutKicks,
      ].map((o) => o.factId),
    ),
  );
  return (
    <div className="director-page">
      <nav className="director-page-nav">
        <div className="director-brand"><strong>球球 · 导演台</strong><span>完整事件编排</span></div>
        <div className="director-nav-links">
          <button onClick={() => setPanel('settings')}>
            比赛设置／阵容／数据源
          </button>{" "}
          <button onClick={() => setPanel('users')}>本场用户</button>
          <Link to={`/console/citations?matchId=${encodeURIComponent(matchId)}`}>本场问答回放</Link>
          <button onClick={() => void reload()}>刷新比赛状态</button>
          <Link className="director-return-console" to="/console">← 返回运营台</Link>
        </div>
      </nav>
      <Drawer title={panel === 'settings' ? '比赛设置／阵容／数据源' : '本场用户'} open={panel !== null} onClose={() => setPanel(null)} size="large" destroyOnHidden>
        {panel === 'settings' ? <MatchSettings matchId={matchId} /> : panel === 'users' ? <MatchUsers matchId={matchId} /> : null}
      </Drawer>
      {error && (
        <p role="alert" className="director-error">
          {error}
        </p>
      )}
      <MatchControlBar
		matchId={matchId}
        clock={clock}
        score={score}
        shootoutScore={shootoutScore}
        homeTeam={teams.home}
        awayTeam={teams.away}
        onScore={openScore}
        onCommand={async (cmd) => {
          ++readSequence.current;
          try {
            const r = await patchClock(matchId, cmd);
            if (active.current && r.clock.version >= clockWatermark.current) {
              ++readSequence.current;
              clockWatermark.current = r.clock.version;
              setClock(r.clock);
              void reload(true);
            }
          } catch (e) {
            void reload();
            throw e;
          }
        }}
      />
      {editing && (
        <p>
          正在更正历史完整事件；新事件草稿保存在本机。
          <button
            onClick={() => {
              setEditing(undefined);
              setEditorKey((x) => x + 1);
            }}
          >
            返回新事件草稿
          </button>
        </p>
      )}
      {loaded && (
        <EventComposer
          key={`${matchId}:${editing?.id ?? "new"}:${editorKey}`}
          initial={
            editing ??
            createComposition(
              matchId,
              clock.period,
              timeText(elapsedClockSeconds(clock, Date.now())),
            )
          }
          matchFactVersion={version}
          homeTeam={teams.home}
          awayTeam={teams.away}
          rosters={rosters}
          operatorId={editing ? `${operator}:revision:${editing.id}` : operator}
          score={score}
          clock={clock}
          onPreview={(cmd) => previewComposition(matchId, cmd)}
          onPublish={async cmd=>{const r=await publish(cmd);if(editing){setEditing(undefined);setEditorKey(x=>x+1);}return r;}}
          onReload={async id=>{const result=await listCompositions(matchId);if(!active.current || result.matchFactVersion<factWatermark.current)throw new Error('读取结果已过期，请重新读取服务器版本。');++readSequence.current;factWatermark.current=result.matchFactVersion;setVersion(result.matchFactVersion);setRecords(result.compositions.map(normalizeComposition));return {composition:result.compositions.find(c=>c.id===id),matchFactVersion:result.matchFactVersion};}}
        />
      )}
      <section className="composition-history" aria-label="完整事件历史">
        <div className="composer-section-head"><h2>实时时间线</h2><span className="composer-muted">完整事件历史 · 候选确认 · 冲突裁决 · 更正记录</span></div>
        <Field title="确认／撤销原因">
          <input
            value={historyReason}
            onChange={(e) => setHistoryReason(e.target.value)}
          />
        </Field>
        {!records.length && (
          <p>新编排发布后显示在这里；既有事实保留在下方时间线。</p>
        )}
        {records.map((c) => (
          <details key={c.id}>
            <summary>
              {c.clock} · {c.title || c.description || "完整事件"} ·{" "}
              {c.status === "candidate"
                ? "候选"
                : c.status === "revoked"
                  ? "已撤销"
                  : "已发布"}{" "}
              · v{c.revision}
            </summary>
            <p>{c.description}</p>
            <p>
              {c.actions.length} 个动作 · {c.outcomes.length} 项结果 · 强度{" "}
              {c.response.intensity} · {historyLabel(c.response.mode)}
            </p>
            {c.actions.map((a) => (
              <p key={a.id}>
                {a.teamId === "home" ? teams.home : teams.away}：
                {a.actors.map((p) => p.name || ({ unknown: '球员待定', known: '已确认球员', none: '无人', not_applicable: '不适用' }[p.state])).join("、")} · {actionLabel(a.kind)} ·{" "}
                {actionResultLabel(a.kind, a.result.main)}
                {a.targetActionId ? ` → 动作 ${c.actions.findIndex(other => other.id === a.targetActionId) + 1}` : ""}
              </p>
            ))}
            {c.outcomes.map((o) => (
              <p key={o.id}>
                结果 {outcomeLabel(o.kind)} · 判定 {historyLabel(o.ruling)} · 复核 {historyLabel(o.review)} ·{" "}
                {historyLabel(o.verification)} · 事实编号 {o.factId || '待生成'}
              </p>
            ))}
            <div className="composer-buttons">
              <button
                disabled={busy}
                onClick={() => {
                  setEditing(c);
                  setEditorKey((x) => x + 1);
                }}
              >
                拉回更正
              </button>
              {c.status === "candidate" && (
                <button
                  disabled={busy}
                  onClick={() => void transition(c, "publish")}
                >
                  确认完整事件
                </button>
              )}
              {c.status !== "revoked" && (
                <button
                  disabled={busy}
                  onClick={() => void transition(c, "revoke")}
                >
                  撤销完整事件
                </button>
              )}
            </div>
            <details>
              <summary>完整内容与当前版本</summary>
              <pre>{JSON.stringify(c, null, 2)}</pre>
            </details>
            <button onClick={()=>void listCompositionRevisions(matchId,c.id).then(r=>{if(active.current)setRevisions(all=>({...all,[c.id]:r.revisions}));}).catch(e=>{if(active.current)setError(String(e));})}>读取修订历史</button>
            {revisions[c.id]?.map(v=><details key={v.revision}><summary>修订版本 v{v.revision} · {v.updatedAt}</summary><p>{v.description}</p><pre>{JSON.stringify(v,null,2)}</pre></details>)}
          </details>
        ))}
      </section>
      <FactTimeline
        events={events.filter((e) => !typedIds.has(e.factId))}
        conflicts={conflicts}
        busy={busy}
        onCorrect={setLegacy}
        onFactTransition={(e, a) =>
          void mutate(() => factTransition(matchId, e.factId!, a))
        }
        onResolveConflict={(c, id) =>
          void mutate(() =>
            resolveConflict(matchId, c.id, {
              selectedFactIds: [
                ...(c.members ?? [])
                  .filter((m) => m.role === "accepted" && m.factId !== id)
                  .map((m) => m.factId),
                id,
              ],
              reason: historyReason || "导演裁决采用该事实",
            }),
          )
        }
      />
      <Modal
        title="修改比分"
        open={scoreOpen}
        onCancel={() => setScoreOpen(false)}
        onOk={() => scoreForm.submit()}
        confirmLoading={busy}
        okText="确认更正"
        cancelText="取消"
        destroyOnHidden
      >
        <p>
          当前 {score.home}–{score.away}。保存校准记录，保留正在编排的草稿。
        </p>
        <Form
          form={scoreForm}
          layout="vertical"
          onFinish={(v) => void changeScore(v)}
        >
          <Form.Item name="home" label="主队比分" rules={[{ required: true, message: '请填写主队比分' }, { type: 'integer', min: 0, message: '比分须为非负整数' }]}>
            <InputNumber changeOnBlur={false} />
          </Form.Item>
          <Form.Item name="away" label="客队比分" rules={[{ required: true, message: '请填写客队比分' }, { type: 'integer', min: 0, message: '比分须为非负整数' }]}>
            <InputNumber changeOnBlur={false} />
          </Form.Item>
          <Form.Item
            name="reason"
            label="更正原因"
            rules={[
              { required: true, whitespace: true, message: "请填写更正原因" },
            ]}
          >
            <Input.TextArea />
          </Form.Item>
        </Form>
      </Modal>
      {legacy && <LegacyEventEditor key={legacy.id} event={legacy} matchId={matchId} clock={clock} score={score} teams={teams} rosters={rosters} busy={busy} onCancel={() => setLegacy(undefined)} onSave={async payload => {
        if (await mutate(() => correctEvent(matchId, legacy.id, payload))) setLegacy(undefined);
      }} />}
    </div>
  );
}
