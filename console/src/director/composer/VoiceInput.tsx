import { useEffect, useRef, useState } from "react";
import { submitVoiceDraft } from "../api";
import {elapsedClockSeconds} from '../draft-form';
import { audioMetrics, blobToDataURL, pcmToWAV, resamplePCM } from "./audio";
import {
  uid,
  undoVoicePatch,
  type Composition,
  type VoicePatch,
} from "./model";

interface Props {
  draft: Composition;
  clock?: { period: string; elapsedSeconds: number; version: number;running?:boolean;anchorAt?:string|null };
  onChange: (draft: Composition) => void;
}
interface Capture {
  period: string;
  elapsedSeconds: number;
  version: number;
}
interface Recording {
  context: AudioContext;
  stream: MediaStream;
  chunks: Float32Array[];
  capture: Capture;
}
interface Suggestion {
  id: string;
  label: string;
  field: keyof Composition;
  itemId?: string;
  value: unknown;
}
const clockText = (seconds: number) =>
  `${Math.floor(seconds / 60)
    .toString()
    .padStart(2, "0")}:${(seconds % 60).toString().padStart(2, "0")}`;
export default function VoiceInput({ draft, clock, onChange }: Props) {
  const [devices, setDevices] = useState<MediaDeviceInfo[]>([]);
  const [device, setDevice] = useState("");
  const [recording, setRecording] = useState(false);
  const [busy, setBusy] = useState(false);
  const [status, setStatus] = useState("准备录音");
  const [text, setText] = useState("");
  const [suggestions, setSuggestions] = useState<Suggestion[]>([]);
  const [patch, setPatch] = useState<VoicePatch[]>([]);
  const active = useRef<Recording | null>(null);
  const captured = useRef<Capture | undefined>(undefined);
  const current = useRef(draft);
  current.current = draft;
  const clockRef = useRef(clock);
  clockRef.current = clock;
  const live=useRef(true);
  const captureClock=():Capture=>{const c=clockRef.current;return c?{period:c.period,elapsedSeconds:elapsedClockSeconds({...c,running:!!c.running},Date.now()),version:c.version}:{period:current.current.period,elapsedSeconds:0,version:0};};
  useEffect(
    () => {live.current=true;return () => {
      live.current=false;
      const r = active.current;
      if (r) {
        r.stream.getTracks().forEach((t) => t.stop());
        void r.context.close();
      }
    };},
    [],
  );
  const refresh = async () => {
    try {
      setDevices(
        (await navigator.mediaDevices.enumerateDevices()).filter(
          (d) => d.kind === "audioinput",
        ),
      );
    } catch (e) {
      setStatus(`设备读取失败：${String(e)}`);
    }
  };
  const parse = async (body: Record<string, unknown>) => {
    setBusy(true);
    try {
      const cap = captured.current ?? captureClock();
      const draftId=current.current.id;
      const result = await submitVoiceDraft(draft.matchId, {
        ...body,
        occurredPeriod: cap.period,
        occurredSeconds: cap.elapsedSeconds,
        capturedClockVersion: cap.version,
      });
      if(!live.current||current.current.id!==draftId)return;
      setText(result.transcript ?? String(body.text ?? ""));
      const d = result.draft ?? {};
      const proposal = result.composition;
      const next: Suggestion[] = [
        {
          id: uid(),
          label: "事件描述",
          field: "description",
          value: d.description || result.transcript || body.text || "",
        },
        {
          id: uid(),
          label: "采集时的阶段",
          field: "period",
          value: d.occurredPeriod ?? cap.period,
        },
        {
          id: uid(),
          label: "事件发生时间",
          field: "clock",
          value: clockText(Number(d.occurredSeconds ?? cap.elapsedSeconds)),
        },
      ];
      for (const a of proposal?.actions ?? []) {
        const id = a.id || uid();
        next.push({
          id,
          label: `动作：${a.kind} · ${a.actors.map((p) => p.name ?? "待核实").join("、")}`,
          field: "actions",
          itemId: id,
          value: { ...a, id },
        });
      }
      for (const o of proposal?.outcomes ?? []) {
        const id = o.id || uid();
        next.push({
          id,
          label: `结果建议：${o.kind}（待判定）`,
          field: "outcomes",
          itemId: id,
          value: {
            ...o,
            id,
            actionIds: o.actionIds ?? [],
            participants: o.participants ?? [],
            factId: undefined,
            factRevision: undefined,
            ruling: "pending",
          },
        });
      }
      setPatch([]);
      setSuggestions(next);
      const crossed =
        clockRef.current && clockRef.current.period !== cap.period;
      setStatus(
        [
          crossed
            ? "采集跨越比赛阶段，请核对发生阶段和时间。"
            : "解析完成，请逐项核对后合入草稿。",
          ...(result.warnings ?? []),
        ].join(" "),
      );
    } catch (e) {
      setStatus(
        `转写／解析失败：${e instanceof Error ? e.message : String(e)}`,
      );
    } finally {
      setBusy(false);
    }
  };
  const start = async () => {
    try {
      if (!navigator.mediaDevices?.getUserMedia)
        throw new Error("当前浏览器不支持麦克风采集");
      const capture = captureClock();
      const stream = await navigator.mediaDevices.getUserMedia({
        audio: {
          channelCount: 1,
          echoCancellation: true,
          noiseSuppression: true,
          ...(device ? { deviceId: { exact: device } } : {}),
        },
      });
      if(!live.current){stream.getTracks().forEach(t=>t.stop());return;}
      let context: AudioContext;
      try {
        context = new AudioContext();
      } catch (e) {
        stream.getTracks().forEach((t) => t.stop());
        throw e;
      }
      const source = context.createMediaStreamSource(stream),
        processor = context.createScriptProcessor(4096, 1, 1),
        chunks: Float32Array[] = [];
      processor.onaudioprocess = (e) =>
        chunks.push(new Float32Array(e.inputBuffer.getChannelData(0)));
      source.connect(processor);
      processor.connect(context.destination);
      active.current = { stream, context, chunks, capture };
      captured.current = capture;
      setRecording(true);
      setStatus(
        `录音中 · ${stream.getAudioTracks()[0]?.label || "默认麦克风"} · 采集起点 ${clockText(capture.elapsedSeconds)}`,
      );
      void refresh();
    } catch (e) {
      setStatus(
        `麦克风打开失败：${e instanceof Error ? e.message : String(e)}`,
      );
    }
  };
  const stop = async () => {
    const r = active.current;
    if (!r) return;
    active.current = null;
    setRecording(false);
    setBusy(true);
    try {
      r.stream.getTracks().forEach((t) => t.stop());
      await r.context.close();
      const metrics = audioMetrics(r.chunks, r.context.sampleRate);
      if (metrics.durationSeconds < 0.4 || metrics.rms < 0.002)
        throw new Error("没有采集到清晰人声，请检查或切换麦克风");
      const audioBase64 = await blobToDataURL(
        pcmToWAV([resamplePCM(r.chunks, r.context.sampleRate)], 16000),
      );
      await parse({ audioBase64, audioMime: "audio/wav" });
    } catch (e) {
      setStatus(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  };
  const accept = (s: Suggestion) => {
    const next = structuredClone(current.current);
    let before: unknown;
    if (s.itemId) {
      const items = next[s.field] as { id: string }[];
      before = items.find((x) => x.id === s.itemId);
      if (before) {setStatus("已有同 ID 内容，请先核对。");return;}
      else items.push(structuredClone(s.value) as { id: string });
    } else {
      before = next[s.field];
      Object.assign(next, { [s.field]: s.value });
    }
    setPatch((p) => [
      ...p,
      {
        field: s.field,
        itemId: s.itemId,
        before,
        after: structuredClone(s.value),
      },
    ]);
    onChange(next);
		if(next.actions.some(a=>a.targetActionId&&!next.actions.some(x=>x.id===a.targetActionId))||next.outcomes.some(o=>o.actionIds.some(id=>!next.actions.some(a=>a.id===id))))setStatus('此建议引用了尚未采用的动作，请采用对应动作或调整关联后统一发布。');
    setSuggestions((all) => all.filter((x) => x.id !== s.id));
  };
  return (
    <section className="composer-panel composer-voice" aria-label="语音录入">
      <div className="composer-section-head">
        <h2><svg aria-hidden="true" width="22" height="26" viewBox="0 0 24 28" fill="none"><rect x="8" y="1" width="8" height="16" rx="4" fill="currentColor"/><path d="M4 12v2a8 8 0 0 0 16 0v-2M12 22v5m-5 0h10" stroke="currentColor" strokeWidth="2"/></svg>语音录入</h2>
        <div className="composer-buttons">
          <select
            aria-label="语音录入麦克风"
            value={device}
            onFocus={() => void refresh()}
            onChange={(e) => setDevice(e.target.value)}
            disabled={recording}
          >
            <option value="">默认麦克风</option>
            {devices.map((d, i) => (
              <option key={d.deviceId || i} value={d.deviceId}>
                {d.label || `麦克风 ${i + 1}`}
              </option>
            ))}
          </select>
          <button onClick={() => void refresh()}>刷新麦克风</button>
          <button
            className="composer-primary"
            disabled={busy}
            onClick={() => void (recording ? stop() : start())}
          >
            {recording ? "停止录音" : "开始录音"}
          </button>
          <button
            disabled={!patch.length}
            onClick={() => {
              const r = undoVoicePatch(current.current, patch);
              onChange(r.draft);
              setPatch([]);
              setStatus(
                r.retained.length
                  ? `已撤回未被手改的语音内容；保留后来修改的 ${r.retained.length} 项。`
                  : "已撤回本次语音合并",
              );
            }}
          >
            撤回本次语音
          </button>
        </div>
      </div>
      <p role="status" className="composer-voice-status">{status} · 录音与转写不会自动发布</p>
      <div className="composer-voice-body">
      <textarea
        aria-label="语音转写内容"
        value={text}
        rows={2}
        onChange={(e) => setText(e.target.value)}
        placeholder="转写可编辑，也可直接输入口述文本解析"
      />
      <button
        className="composer-primary"
        disabled={busy || recording || !text.trim()}
        onClick={() => void parse({ text })}
      >
        {busy ? "正在识别…" : "解析并查看合并差异"}
      </button>
      </div>
      <small className="composer-muted">识别内容逐项核对后合入当前事件；撤回只移除本次语音变更，保留手工内容。</small>
      {suggestions.map((s) => (
        <div className="composer-voice-diff" key={s.id}>
          <strong>{s.label}</strong>
          <p>
            当前：
            {s.itemId
              ? "保留已有条目，新增建议"
              : String(draft[s.field] ?? "空")}
          </p>
          <pre>
            {typeof s.value === "string"
              ? s.value
              : JSON.stringify(s.value, null, 2)}
          </pre>
          <button onClick={() => accept(s)}>采用此项建议</button>
          <button
            onClick={() =>
              setSuggestions((all) => all.filter((x) => x.id !== s.id))
            }
          >
            保留当前内容
          </button>
        </div>
      ))}
    </section>
  );
}
