// 运营台 API 客户端：统一携带个人令牌，401/403 集中处理。
// 令牌存放于 localStorage['qiuqiu.console.token']（与 operator.html 的
// 'qiuqiu.operator.token' 同一套惯用法，见 docs/adr/0008）。

export const TOKEN_STORAGE_KEY = 'qiuqiu.console.token';

export class ApiError extends Error {
  status: number;
  body: string;

  constructor(status: number, body: string, message?: string) {
    super(message || `API ${status}: ${body}`);
    this.status = status;
    this.body = body;
  }
}

export function getToken(): string {
  return localStorage.getItem(TOKEN_STORAGE_KEY) ?? '';
}

export function setToken(token: string): void {
  localStorage.setItem(TOKEN_STORAGE_KEY, token);
}

export function clearToken(): void {
  localStorage.removeItem(TOKEN_STORAGE_KEY);
}

// ---- ADR-0010 人类通道会话：访问令牌只存内存，刷新令牌存 localStorage ----

export const REFRESH_STORAGE_KEY = 'qiuqiu.console.refresh';

let accessToken = '';

// getAccessToken 读取内存访问令牌。导出给 WS 子协议鉴权复用
// （LiveMonitor 连 /ws/ops 时与 api() 同源取令牌：访问令牌优先，机令牌兜底）。
export function getAccessToken(): string {
  return accessToken;
}

export function clearAccessToken(): void {
  accessToken = '';
}

export function getRefreshToken(): string {
  return localStorage.getItem(REFRESH_STORAGE_KEY) ?? '';
}

export function setRefreshToken(token: string): void {
  localStorage.setItem(REFRESH_STORAGE_KEY, token);
}

export function clearRefreshToken(): void {
  localStorage.removeItem(REFRESH_STORAGE_KEY);
}

export interface LoginResponse {
  accessToken: string;
  refreshToken: string;
  passwordChangeRequired: boolean;
  operator: { name: string; role: string; scopes: string[] };
}

export interface SessionOperator {
  name: string;
  role: string;
  scopes: string[];
}

// sessionOperator 解码访问令牌载荷（仅用于头部展示与身份预热，不做授权判断）。
export function sessionOperator(): SessionOperator | null {
  const token = accessToken;
  if (!token) return null;
  const parts = token.split('.');
  if (parts.length !== 3) return null;
  try {
    // base64url → 字节 → UTF-8 文本：atob 给出的是 Latin-1 串，中文载荷
    // 必须经 TextDecoder 解码。
    const bytes = Uint8Array.from(atob(parts[1].replace(/-/g, '+').replace(/_/g, '/')), (c) => c.charCodeAt(0));
    const payload = JSON.parse(new TextDecoder().decode(bytes));
    if (typeof payload.sub === 'string' && payload.sub) {
      return {
        name: payload.sub,
        role: typeof payload.role === 'string' ? payload.role : '',
        scopes: Array.isArray(payload.scopes)
          ? payload.scopes.filter((s: unknown): s is string => typeof s === 'string')
          : [],
      };
    }
  } catch {
    // 非法载荷按未登录处理。
  }
  return null;
}

// login 用用户名+密码换取访问/刷新令牌对（ADR-0010 登录流）。
export async function login(username: string, password: string): Promise<LoginResponse> {
  const response = await fetch('/api/console/auth/login', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ username, password }),
  });
  if (!response.ok) {
    throw new ApiError(response.status, await response.text().catch(() => response.statusText));
  }
  const body = (await response.json()) as LoginResponse;
  accessToken = body.accessToken;
  setRefreshToken(body.refreshToken);
  return body;
}

let refreshInFlight: Promise<boolean> | null = null;

export class SessionRefreshUnavailableError extends Error {
  constructor() {
    super('会话续期暂时不可用，请稍后重试');
    this.name = 'SessionRefreshUnavailableError';
  }
}

// refreshSession 用刷新令牌换新令牌对（轮换：旧刷新令牌一次性作废）。
// 单飞并发：页面重载时多个请求同时 401，只发一次刷新——轮换令牌是一次性
// 的，第二个并发刷新会拿着已被轮换的旧令牌失败并把整个会话清掉。
export function refreshSession(): Promise<boolean> {
  if (!refreshInFlight) {
    refreshInFlight = doRefreshSession().finally(() => {
      refreshInFlight = null;
    });
  }
  return refreshInFlight;
}

async function doRefreshSession(): Promise<boolean> {
  const refreshToken = getRefreshToken();
  if (!refreshToken) return false;
  try {
    const response = await fetch('/api/console/auth/refresh', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ refreshToken }),
    });
    if (response.status === 401 || response.status === 403) {
      clearRefreshToken();
      clearAccessToken();
      return false;
    }
    if (!response.ok) throw new SessionRefreshUnavailableError();
    const body = (await response.json()) as LoginResponse;
    accessToken = body.accessToken;
    setRefreshToken(body.refreshToken);
    return true;
  } catch {
    throw new SessionRefreshUnavailableError();
  }
}

// changeSelfPassword 自助改密：旧密码必填，新密码最短 10 字符
//（PATCH /api/console/me/password，ADR-0010）。改密成功后立即用刷新令牌
// 换发新访问令牌——首登场景下旧令牌是不带 scope 的强制改密令牌，不换发
// 会被服务端 403。
export async function changeSelfPassword(oldPassword: string, newPassword: string): Promise<void> {
  await api('/api/console/me/password', {
    method: 'PATCH',
    body: { oldPassword, newPassword },
  });
  await refreshSession();
}

// logout 吊销当前设备的刷新令牌并清空本地会话。
export async function logout(): Promise<void> {
  const refreshToken = getRefreshToken();
  try {
    if (refreshToken) {
      await fetch('/api/console/auth/logout', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ refreshToken }),
      });
    }
  } finally {
    clearAccessToken();
    clearRefreshToken();
  }
}

// 401 时派发该事件，AppShell 监听后切回令牌页。
export const AUTH_INVALID_EVENT = 'qiuqiu:console-auth-invalid';

type AuthState = 'expired' | 'forbidden';

function notifyAuthInvalid(state: AuthState) {
  window.dispatchEvent(new CustomEvent<AuthState>(AUTH_INVALID_EVENT, { detail: state }));
}

export interface RequestOptions {
  method?: 'GET' | 'POST' | 'PATCH' | 'PUT' | 'DELETE';
  body?: unknown;
  // 401 不触发全局令牌页（用于令牌校验本身）。
  skipAuthRedirect?: boolean;
  // 内部标记：刷新重试后不再二次刷新。
  retriedAfterRefresh?: boolean;
  signal?: AbortSignal;
}

// ---- 写路径传输策略（与 operator.html 的 operatorRequestJSON 同语义）----
// 一次逻辑请求 = 一把幂等键：inflight 按 method:path:body 去重并发（双击只发
// 一次），5xx 单次重试与 401 续期重放复用同一把键，409 冲突不重试并给出
// 冲突文案，Idempotency-Replayed 回填到响应对象。parity harness 只锁
// payload 形状，这层语义由 scripts/check-console-transport.mjs 守护。

const WRITE_RETRY_DELAY_MS = 250;

const inflightWrites = new Map<string, Promise<unknown>>();

function newIdempotencyKey(): string {
  if (globalThis.crypto?.randomUUID) return globalThis.crypto.randomUUID();
  return `console-${Date.now()}-${Math.random().toString(16).slice(2)}`;
}

function delay(ms: number): Promise<void> {
  return new Promise((resolve) => setTimeout(resolve, ms));
}

function normalizeRequestError(error: unknown): Error {
  if (error instanceof Error) return error;
  const normalized = new Error(String(error));
  if (typeof error === 'object' && error !== null && 'name' in error && typeof error.name === 'string') {
    normalized.name = error.name;
  }
  return normalized;
}

// apiError 解析错误体：JSON 的 error 字段优先，409 组装冲突文案。
async function apiError(response: Response): Promise<ApiError> {
  const raw = await response.text().catch(() => '');
  let message = raw.trim();
  try {
    message = JSON.parse(raw).error || message;
  } catch {
    // 裸文本错误体原样使用。
  }
  if (response.status === 409) message = `提交内容冲突：${message || '请刷新后重试'}`;
  if (!message && response.status === 403) message = '权限不足';
  return new ApiError(response.status, raw, message || `请求失败 ${response.status}`);
}

export async function api<T>(path: string, options: RequestOptions = {}): Promise<T> {
  const method = options.method ?? 'GET';
  const bodyJson = options.body !== undefined ? JSON.stringify(options.body) : undefined;
  if (method === 'GET') return executeRequest<T>(path, method, bodyJson, options, '');
  // 写请求按 method:path:body 去重并发（双击只发一次，共享同一结果）；
  // 幂等键在这里生成一次——续期重放与 5xx 重试都复用它。
  const inflightKey = `${method}:${path}:${bodyJson ?? '{}'}`;
  const existing = inflightWrites.get(inflightKey);
  if (existing) return existing as Promise<T>;
  const request = executeRequest<T>(path, method, bodyJson, options, newIdempotencyKey());
  inflightWrites.set(inflightKey, request);
  try {
    return await request;
  } finally {
    inflightWrites.delete(inflightKey);
  }
}

async function executeRequest<T>(
  path: string,
  method: 'GET' | 'POST' | 'PATCH' | 'PUT' | 'DELETE',
  bodyJson: string | undefined,
  options: RequestOptions,
  idempotencyKey: string,
): Promise<T> {
  // 幂等键由 api() 按一次逻辑请求生成（idempotencyKey 参数传入）：5xx 重试
  // 与续期重放复用同一把键，服务端的幂等去重才能把同一次提交认成一条事件。
  let lastError: Error | null = null;
  // GET 不重试（与迁移前行为一致）；写请求 5xx 重试一次。
  const attempts = method === 'GET' ? 1 : 2;
  for (let attempt = 0; attempt < attempts; attempt += 1) {
    const headers: Record<string, string> = {};
    // ADR-0010：访问令牌（人类通道）优先，机令牌（evals/脚本通道）兜底。
    const token = getAccessToken() || getToken();
    if (token) headers.Authorization = `Bearer ${token}`;
    if (bodyJson !== undefined) headers['Content-Type'] = 'application/json';
    if (method !== 'GET') headers['Idempotency-Key'] = idempotencyKey;

    let response: Response;
    try {
      response = await fetch(path, {
        method,
        headers,
        body: bodyJson,
        ...(method === 'GET' && options.signal ? { signal: options.signal } : {}),
      });
    } catch (error) {
      lastError = normalizeRequestError(error);
      if (attempt > 0 || attempts === 1) throw lastError;
      await delay(WRITE_RETRY_DELAY_MS);
      continue;
    }

    if (response.status === 401 && !options.skipAuthRedirect) {
      // 有刷新令牌时先尝试无感续期，成功则原请求（同一幂等键）重放一次。
      if (!options.retriedAfterRefresh && (getRefreshToken() || getAccessToken())) {
        const refreshed = await refreshSession();
        if (refreshed) {
          return executeRequest<T>(path, method, bodyJson, { ...options, retriedAfterRefresh: true }, idempotencyKey);
        }
      }
      clearAccessToken();
      notifyAuthInvalid('expired');
      throw new ApiError(401, '令牌无效或已过期');
    }
    if (response.status === 403 && !options.skipAuthRedirect) {
      notifyAuthInvalid('forbidden');
      throw await apiError(response);
    }
    if (response.ok) {
      const text = await response.text();
      const data = (text ? JSON.parse(text) : {}) as T;
      if (data && typeof data === 'object') {
        (data as Record<string, unknown>).idempotencyReplayed =
          response.headers.get('Idempotency-Replayed') === 'true';
      }
      return data;
    }
    const error = await apiError(response);
    if (error.status < 500 || attempt > 0) throw error;
    lastError = error;
    await delay(WRITE_RETRY_DELAY_MS);
  }
  throw lastError ?? new ApiError(500, '提交失败');
}

// ---- 契约类型（SHARED API CONTRACT，backend/cmd/server/console_api.go） ----

export interface ConsoleMatch {
  matchId: string;
  state: string;
  onlineUsers: number;
}

export interface AuditRow {
  operatorName: string;
  action: string;
  object: string;
  createdAt: string;
}

export interface Overview {
  matches: ConsoleMatch[];
  onlineSessions: number;
  memory: {
    degraded: boolean;
    backlogDepth: number;
    recentAudit: AuditRow[];
  };
  threadAging: { today: number; d1to3: number; d3plus: number };
  recentProactive: { traceId: string; matchId: string; citation: string; createdAt: string }[];
  // intent-router C3 词汇漏斗：滚动没接明白率 + 最新 unroutable 样本。
  router?: {
    unknownTurns: number;
    totalTurns: number;
    unknownRate: number;
    topUnroutable: { userId: string; content: string; createdAt: string }[];
  };
  // 微反应通道观测（operations-turn-replay）：滚动窗口内的发出数 vs 白名单
  // 事件数。读失败后端降级为零值，不让 overview 变红。
  backchannel?: { emitted: number; whitelistEvents: number; windowHours: number };
}

export interface ConsoleUser {
  userId: string;
  online: boolean;
  talkativeness: string;
  openThreads: number;
  portraitUpdatedAt: string | null;
}

export interface ConsoleThread {
  id: string;
  userId: string;
  kind: string;
  content: string;
  state: string;
  ledgerSequence: number;
  createdAt: string;
}

export interface PortraitEntry {
  topic: string;
  subTopic: string;
  content: string;
  updatedAt: string;
}

export interface Portrait {
  entries: PortraitEntry[];
  updatedAt: string | null;
}

export interface DeliveryInterruption {
  traceId: string;
  matchId: string;
  at: string;
}

export interface RecoveryItem {
  id?: string | number;
  status?: string;
  reasonCode?: string;
  retryable?: boolean;
  attempts?: number;
  nextAttempt?: string;
  taskId?: string;
  reminderId?: string;
  matchId?: string;
}

export interface RecoveryDomain {
  available?: boolean;
  degraded?: boolean;
  status?: string;
  phase?: string;
  reasonCode?: string;
  attempts?: number;
  backlogDepth?: number;
  due?: number;
  eligible?: number;
  expired?: number;
  parked?: number;
  pending?: number;
  failed?: number;
  retryable?: boolean | number;
  guard?: string;
  actions?: Array<string | { action: string; retryable?: boolean; guard?: string }>;
  items?: RecoveryItem[];
  taskId?: string;
}

export interface RecoverySnapshot {
  domains: Record<string, RecoveryDomain>;
}

export interface OperatorRow {
  id: number;
  name: string;
  role: 'director' | 'auditor';
  createdAt: string;
}

// GET /api/console/whoami —— 头部姓名 + 写权限门控（director 才有
// operator:match:write）。
export interface WhoAmI {
  name: string;
  subject: string;
  scopes: string[];
}

// 后端 scope 常量（backend/internal/auth/session.go）。
export const SCOPE_MATCH_WRITE = 'operator:match:write';

// 轮次检测的最后一问结论（voice-turn-detection 落库面）：isComplete=null =
// sidecar 未决（降级/饱和/错误）；source=model=真结论、unavailable=回退。
export interface VoiceTurnDecisionLike {
  isComplete: boolean | null;
  source: string;
  queryLatencyMs?: number;
}

// 语音链路延迟分段（operations-turn-replay）：stage 出现顺序与中文标签的
// 运营台单源，与 backend/internal/companion/voice_stages.go 互指——两端的
// stage 名集合必须一致，改动任何一侧都要同步另一侧。
export const VOICE_LATENCY_STAGES = [
  'speech_received',
  'asr_final',
  'turn_decided',
  'tts_first_audio',
  'tts_synthesized',
  'audio_delivered',
] as const;

export const VOICE_STAGE_LABELS: Record<string, string> = {
  speech_received: '收到语音',
  asr_final: 'ASR 定稿',
  turn_decided: '轮次判定',
  tts_first_audio: 'TTS 首响',
  tts_synthesized: 'TTS 合成',
  audio_delivered: '音频送达',
};

// 语音链路观测元数据（backend companion.VoiceTraceMetadata）：状态与延迟
// 分段；缺字段 = 该段未测得（锚点缺失/非语音轮），UI 需容错。asrText 仅随
// wire 存在——运营台组件（TurnReplay 等）按隐私纪律不渲染正文。
export interface TraceVoiceMeta {
  asrStatus?: string;
  asrText?: string;
  asrError?: string;
  ttsStatus?: string;
  ttsError?: string;
  ttsMime?: string;
  ttsByteCount?: number;
  // 延迟分段：stage → 相对 speech_received 锚点的累计毫秒（非相邻差）；
  // stage ∈ speech_received/asr_final/turn_decided/tts_first_audio/
  // tts_synthesized/audio_delivered（六段；整段合成路径无 tts_first_audio）。
  latencyStages?: Record<string, number>;
  turnDecision?: VoiceTurnDecisionLike;
  // 用户语音情绪结论（user-voice-affect 波1）：话轮级 sidecar 分类，事后经
  // AttachVoiceStages 原子合并；可选字段，缺 = 本回合未测得，UI 不占位。
  // 三层隐私纪律：只显 label+confidence，无任何正文。
  userAffect?: { label: string; confidence: number };
}

export interface TraceRow {
  id: string;
  matchId?: string;
  userId?: string;
  input?: string;
  output?: string;
  reason?: string;
  reasonCodes?: string[];
  relationshipDecision?: { reasonCodes?: string[] } | null;
  // 本回合的工具调用（knowledge/search 类 = RAG 检索）。
  toolCalls?: { name: string; args?: Record<string, string> }[];
  // intent-router 4.2：被路由回合携带的路由判定（意图/置信度/槽位）。
  router?: {
    intent: string;
    confidence: number;
    player?: string;
    team?: string;
    score?: string;
    replyUsed?: boolean;
  } | null;
  voice?: TraceVoiceMeta;
  latencyMs?: number;
  createdAt?: string;
}

// 比赛事件行（导演页与 Match 页共用；导演页视角的字段全集，
// backend handleMatchAPI 的事件列表输出）。
export interface DirectorEventRow {
  id: string;
  factId?: string;
  eventType: string;
  clock?: string;
  period?: string;
  teamId?: string;
  teamName?: string;
  playerName?: string;
  participants?: Array<{ role: string; name: string; teamId?: string; teamName?: string }>;
  score?: ScoreLike;
  reportedScore?: ScoreLike;
  effectiveScoreAfter?: ScoreLike;
  intensity?: number;
  confirmed?: boolean;
  factStatus?: string;
  status?: string;
  description?: string;
  recommendedAction?: string;
  proactiveText?: string;
  evidence?: { correctionReason?: string } & Record<string, unknown>;
  revisionOf?: string;
}

export interface DirectorConflict {
  id: string;
  status?: string;
  members?: Array<{ role: string; factId: string }>;
  edges?: Array<{ leftFactId: string; rightFactId: string }>;
}

export interface ScoreLike {
  home: number;
  away: number;
}

export interface MatchClockState {
  period: string;
  elapsedSeconds: number;
  running: boolean;
  anchorAt?: string | null;
  version: number;
  minimumStoppageSeconds?: number;
  lastOperation?: { action:string;reason?:string;source?:string;operatorId?:string };
}

export interface VoiceDraftResponse {
  transcript?: string;
  draft?: Record<string, unknown>;
  warnings?: string[];
  composition?: { actions: import('../director/composer/model').FootballAction[]; outcomes: import('../director/composer/model').Outcome[] };
}

export interface InteractionEventRow {
  id: string;
  kind: string;
  userId: string;
  inputText?: string;
  outputText?: string;
  // 微反应账本行的命中短语（interaction.Event.Phrase，kind=backchannel）。
  phrase?: string;
  deliveryState?: string;
  createdAt: string;
}

// 自动化播报策略（matchstate.AutomationPolicy；mode: active|paused，
// cooldownSeconds 合法域 0-300，eventTypes 见 AUTOMATION_EVENT_OPTIONS）。
export interface AutomationPolicy {
  mode: 'active' | 'paused';
  eventTypes: string[];
  cooldownSeconds: number;
}

// 数据源状态（datasource.MatchSourceStatus；type: manual|replay|api-sports，
// state: ready|standby|running|stopped|error|unconfigured，
// freshness: fresh|degraded|unknown|offline）。
export interface SourceStatus {
  type: string;
  state: string;
  freshness: string;
  latencyMs?: number;
  latencyP95Ms?: number;
  userMayLead?: boolean;
  expectedDelay?: string;
  error?: string;
}

export interface MatchSourceStatus {
  matchId: string;
  activeSource: string;
  sources: Record<string, SourceStatus>;
}

export const consoleApi = {
  overview: (signal?: AbortSignal) => api<Overview>('/api/console/overview', { signal }),
  // 运营台配置（观测页 Grafana 面板地址；未配置项为空串。TraceRead 即可读）。
  config: (signal?: AbortSignal) => api<{ grafanaUrl: string }>('/api/console/config', { signal }),
  matchUsers: (matchId: string, signal?: AbortSignal) =>
    api<{ users: ConsoleUser[] }>(`/api/console/matches/${encodeURIComponent(matchId)}/users`, { signal }),
  matchEvents: (matchId: string, signal?: AbortSignal) =>
    api<{ events: DirectorEventRow[]; conflicts?: DirectorConflict[] }>(
      `/api/matches/${encodeURIComponent(matchId)}/events`,
      { signal },
    ),
  // ---- 实战导演页（ADR-0011）：请求形状与 operator-control evals 断言一致 ----
  matchConfig: (matchId: string, signal?: AbortSignal) =>
    api<Record<string, unknown>>(`/api/matches/${encodeURIComponent(matchId)}/config`, { signal }),
  matchClock: (matchId: string, signal?: AbortSignal) =>
    api<{ clock: MatchClockState; snapshot?: { score?: ScoreLike } }>(
      `/api/matches/${encodeURIComponent(matchId)}/clock`,
      { signal },
    ),
  patchClock: (matchId: string, command: Record<string, unknown>) =>
    api<{ clock: MatchClockState; snapshot?: { score?: ScoreLike } }>(
      `/api/matches/${encodeURIComponent(matchId)}/clock`,
      { method: 'PATCH', body: command },
    ),
  publishEvent: (matchId: string, payload: unknown) =>
    api<{ event?: DirectorEventRow; snapshot?: { score?: ScoreLike }; idempotencyReplayed?: boolean }>(
      `/api/matches/${encodeURIComponent(matchId)}/events`,
      { method: 'POST', body: payload },
    ),
  correctEvent: (matchId: string, eventId: string, payload: unknown) =>
    api<{ event?: DirectorEventRow; snapshot?: { score?: ScoreLike }; idempotencyReplayed?: boolean }>(
      `/api/matches/${encodeURIComponent(matchId)}/events/${encodeURIComponent(eventId)}/correct`,
      { method: 'POST', body: payload },
    ),
  factTransition: (matchId: string, factId: string, action: string) =>
    api<unknown>(`/api/matches/${encodeURIComponent(matchId)}/facts/${encodeURIComponent(factId)}/${action}`, {
      method: 'POST',
    }),
  resolveConflict: (matchId: string, conflictId: string, body: Record<string, unknown>) =>
    api<unknown>(`/api/matches/${encodeURIComponent(matchId)}/conflicts/${encodeURIComponent(conflictId)}/resolve`, {
      method: 'POST',
      body,
    }),
  submitVoiceDraft: (matchId: string, body: Record<string, unknown>) =>
    api<VoiceDraftResponse>(`/api/matches/${encodeURIComponent(matchId)}/drafts/voice`, { method: 'POST', body }),
  publishVoiceDraft: (matchId: string, body: Record<string, unknown>) =>
    api<{ event?: DirectorEventRow; snapshot?: { score?: ScoreLike }; idempotencyReplayed?: boolean }>(
      `/api/matches/${encodeURIComponent(matchId)}/drafts/voice/publish`,
      { method: 'POST', body },
    ),
  interaction: (matchId: string, userId: string, signal?: AbortSignal) => {
    const params = new URLSearchParams({ userId, limit: '50' });
    return api<{ events: InteractionEventRow[] }>(
      `/api/matches/${encodeURIComponent(matchId)}/interaction?${params.toString()}`,
      { signal },
    );
  },
  threads: (query: { userId?: string; state?: string } = {}, signal?: AbortSignal) => {
    const params = new URLSearchParams();
    if (query.userId) params.set('userId', query.userId);
    if (query.state) params.set('state', query.state);
    const qs = params.toString();
    return api<{ threads: ConsoleThread[] }>(`/api/console/threads${qs ? `?${qs}` : ''}`, { signal });
  },
  patchThread: (threadId: string, action: 'address' | 'expire') =>
    api<{ thread: ConsoleThread }>(`/api/console/threads/${encodeURIComponent(threadId)}`, {
      method: 'PATCH',
      body: { action },
    }),
  portrait: (userId: string, signal?: AbortSignal) =>
    api<Portrait>(`/api/console/users/${encodeURIComponent(userId)}/portrait`, { signal }),
  deletePortraitSlot: (userId: string, topic: string, subTopic: string) => {
    const params = new URLSearchParams({ topic, subTopic });
    return api<Record<string, never>>(
      `/api/console/users/${encodeURIComponent(userId)}/portrait?${params.toString()}`,
      { method: 'DELETE' },
    );
  },
  deliveryInterruptions: (signal?: AbortSignal) =>
    api<{ recent: DeliveryInterruption[] }>('/api/console/delivery-interruptions', { signal }),
  recovery: (query: { userId?: string; matchId?: string } = {}, signal?: AbortSignal) => {
    const params = new URLSearchParams();
    if (query.userId) params.set('userId', query.userId);
    if (query.matchId) params.set('matchId', query.matchId);
    const suffix = params.toString() ? `?${params.toString()}` : '';
    return api<RecoverySnapshot>(`/api/console/recovery${suffix}`, { signal });
  },
  opsHistory: (signal?: AbortSignal) =>
    api<{ events: import('./opsStream').OpsEventRow[] }>('/api/console/ops-events?limit=200', { signal }),
  recoverMemoryBacklog: (limit = 20) =>
    api<{ domain: string; action: string; result: { requested: number; replayed: number; retryable: number; blocked: number } }>(
      '/api/console/recovery/memory-backlog',
      { method: 'POST', body: { limit } },
    ),
  recoverBacklogEntry: (userId: string, entryId: string | number) =>
    api<unknown>(`/api/console/recovery/users/${encodeURIComponent(userId)}/memory-backlog/${encodeURIComponent(String(entryId))}`, {
      method: 'POST', body: {},
    }),
  recoverDeletion: (userId: string) =>
    api<{ status: string; phase?: string }>(`/api/console/recovery/users/${encodeURIComponent(userId)}/deletion`, {
      method: 'POST', body: {},
    }),
  recoverReflection: (userId: string, taskId: string) =>
    api<unknown>(`/api/console/recovery/users/${encodeURIComponent(userId)}/reflection`, {
      method: 'POST', body: { taskId },
    }),
  recoverReminder: (userId: string, reminderId: string) =>
    api<unknown>(`/api/console/recovery/users/${encodeURIComponent(userId)}/reminders/${encodeURIComponent(reminderId)}`, {
      method: 'POST', body: {},
    }),
  recoverFactOutbox: (matchId: string, limit = 20) =>
    api<unknown>(`/api/console/recovery/matches/${encodeURIComponent(matchId)}/fact-outbox`, {
      method: 'POST', body: { limit },
    }),
  recoverSource: (matchId: string, config: { type: string; fixtureId?: number; expectedDelay?: string }) =>
    api<unknown>(`/api/console/recovery/matches/${encodeURIComponent(matchId)}/source`, {
      method: 'POST', body: config,
    }),
  recoverAutoBroadcast: (matchId: string) =>
    api<unknown>(`/api/console/recovery/matches/${encodeURIComponent(matchId)}/auto-broadcast`, {
      method: 'POST', body: {},
    }),
  // 既有路由：引用过滤参数由 backend 侧新增。
  traces: (matchId: string, citationPrefix: string, limit = 50, signal?: AbortSignal) => {
    const params = new URLSearchParams({ limit: String(limit) });
    if (citationPrefix) params.set('citation', citationPrefix);
    return api<{ traces: TraceRow[] }>(
      `/api/matches/${encodeURIComponent(matchId)}/traces?${params.toString()}`,
      { signal },
    );
  },
  // Operators 页（director-only）+ 当前运营员身份。
  whoami: (signal?: AbortSignal) => api<WhoAmI>('/api/console/whoami', { signal }),
  operators: (signal?: AbortSignal) => api<{ operators: OperatorRow[] }>('/api/console/operators', { signal }),
  createOperator: (name: string, role: 'director' | 'auditor') =>
    api<{ operator: OperatorRow; token: string }>('/api/console/operators', {
      method: 'POST',
      body: { name, role },
    }),
  revokeOperator: (name: string) =>
    api<Record<string, never>>(`/api/console/operators/${encodeURIComponent(name)}`, {
      method: 'DELETE',
    }),
  // 比赛层设置（operator.html #automation/#sources 的迁移动能，Task 2.7）。
  getAutomation: (matchId: string, signal?: AbortSignal) =>
    api<{ policy: AutomationPolicy }>(`/api/matches/${encodeURIComponent(matchId)}/automation`, { signal }),
  setAutomation: (matchId: string, policy: AutomationPolicy) =>
    api<{ policy: AutomationPolicy }>(`/api/matches/${encodeURIComponent(matchId)}/automation`, {
      method: 'POST',
      body: policy,
    }),
  getSources: (matchId: string, signal?: AbortSignal) =>
    api<{ status: MatchSourceStatus }>(`/api/matches/${encodeURIComponent(matchId)}/sources`, { signal }),
  startSource: (
    matchId: string,
    config: { type: string; fixtureId?: number; expectedDelay?: string },
  ) =>
    api<{ status: MatchSourceStatus }>(
      `/api/matches/${encodeURIComponent(matchId)}/sources/start`,
      { method: 'POST', body: config },
    ),
  stopSources: (matchId: string) =>
    api<{ status: MatchSourceStatus }>(`/api/matches/${encodeURIComponent(matchId)}/sources/stop`, {
      method: 'POST',
      body: {},
    }),
  // 人工接管：停用外部数据源 + 自动化策略置 paused。
  takeover: (matchId: string) =>
    api<{ policy: AutomationPolicy; status: MatchSourceStatus }>(
      `/api/matches/${encodeURIComponent(matchId)}/takeover`,
      { method: 'POST', body: {} },
    ),
  // ---- 赛前配置（旧页 #setup 迁移，parity-checklist 29）----
  saveMatchConfig: (matchId: string, config: Record<string, unknown>) =>
    api<Record<string, unknown>>(`/api/matches/${encodeURIComponent(matchId)}/config`, {
      method: 'POST',
      body: config,
    }),
  // lifecycle start 的冻结形状 = 整份配置随请求体重置并存盘再开赛。
  startMatch: (matchId: string, config: Record<string, unknown>) =>
    api<unknown>(`/api/matches/${encodeURIComponent(matchId)}/start`, { method: 'POST', body: config }),
  resetMatch: (matchId: string) =>
    api<unknown>(`/api/matches/${encodeURIComponent(matchId)}/reset`, { method: 'POST', body: {} }),
};
