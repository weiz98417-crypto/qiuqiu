import {
  AUTH_INVALID_EVENT,
  getAccessToken,
  getRefreshToken,
  getToken,
  refreshSession,
} from './client';

export interface OpsEventRow {
  id?: string;
  type?: string;
  kind: string;
  matchId: string;
  userId?: string;
  traceId?: string;
  deliveryState?: string;
  playbackState?: string;
  latencyMs?: number;
  at: string;
}

export type OpsStreamStatus = 'connecting' | 'connected' | 'disconnected';

interface OpsStreamOptions {
  onStatus: (status: OpsStreamStatus) => void;
  onEvent: (event: OpsEventRow) => void;
}

function tokenProtocol(token: string): string {
  let binary = '';
  new TextEncoder().encode(token).forEach((byte) => { binary += String.fromCharCode(byte); });
  return `qiuqiu-auth.${btoa(binary).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '')}`;
}

function expiryAt(token: string): number | null {
  const payload = token.split('.')[1];
  if (!payload) return null;
  try {
    const parsed = JSON.parse(atob(payload.replace(/-/g, '+').replace(/_/g, '/')));
    return typeof parsed.exp === 'number' && Number.isFinite(parsed.exp) ? parsed.exp * 1000 : null;
  } catch {
    return null;
  }
}

export class OpsStreamConnection {
  private socket: WebSocket | null = null;
  private timer: number | null = null;
  private renewalTimer: number | null = null;
  private generation = 0;
  private attempts = 0;
  private disposed = false;
  private authenticationStopped = false;

  constructor(private readonly options: OpsStreamOptions) {
    window.addEventListener(AUTH_INVALID_EVENT, this.stopAuthentication);
  }

  start(): void {
    void this.open(false);
  }

  reconnect(): void {
    if (this.disposed) return;
    if (this.authenticationStopped && !getAccessToken() && !getRefreshToken() && !getToken()) return;
    this.authenticationStopped = false;
    this.attempts = 0;
    void this.open(true);
  }

  private readonly stopAuthentication = (): void => {
    if (this.disposed) return;
    this.authenticationStopped = true;
    this.generation += 1;
    this.cleanupConnection();
    this.options.onStatus('disconnected');
  };

  private async open(renew: boolean): Promise<void> {
    if (this.disposed || this.authenticationStopped) return;
    const generation = ++this.generation;
    this.cleanupConnection();
    this.options.onStatus('connecting');
    const access = getAccessToken();
    const expires = expiryAt(access);
    if (getRefreshToken() && (renew || !access || (expires !== null && expires <= Date.now()))) {
      let refreshed = false;
      try {
        refreshed = await refreshSession();
      } catch {
        this.scheduleReconnect(generation);
        return;
      }
      if (!this.current(generation)) return;
      if (!refreshed) {
        this.stopAuthentication();
        window.dispatchEvent(new CustomEvent(AUTH_INVALID_EVENT, { detail: 'expired' }));
        return;
      }
    }
    if (!this.current(generation)) return;
    const token = getAccessToken() || getToken();
    try {
      const socket = new WebSocket(
        `${location.protocol === 'https:' ? 'wss:' : 'ws:'}//${location.host}/ws/ops`,
        token ? [tokenProtocol(token)] : [],
      );
      this.socket = socket;
      socket.onopen = () => {
        if (!this.current(generation)) return;
        this.attempts = 0;
        this.options.onStatus('connected');
        const expires = expiryAt(token);
        if (expires !== null && getRefreshToken()) {
          const delay = Math.max(1000, expires - Date.now() - 30000);
          this.renewalTimer = window.setTimeout(() => {
            if (this.current(generation)) void this.open(true);
          }, delay);
        }
      };
      socket.onmessage = (event) => {
        if (!this.current(generation) || typeof event.data !== 'string') return;
        try {
          const data = JSON.parse(event.data) as OpsEventRow;
          if (data?.type === 'ops_event' && data.kind) this.options.onEvent(data);
        } catch {}
      };
      socket.onclose = () => this.scheduleReconnect(generation);
      socket.onerror = () => {
        if (this.current(generation)) this.options.onStatus('disconnected');
      };
    } catch {
      this.scheduleReconnect(generation);
    }
  }

  private current(generation: number): boolean {
    return !this.disposed && !this.authenticationStopped && generation === this.generation;
  }

  private scheduleReconnect(generation: number): void {
    if (!this.current(generation) || this.timer !== null) return;
    this.options.onStatus('disconnected');
    const delay = Math.min(30000, 5000 * 2 ** this.attempts);
    this.attempts += 1;
    this.timer = window.setTimeout(() => {
      this.timer = null;
      if (this.current(generation)) void this.open(true);
    }, delay);
  }

  private cleanupConnection(): void {
    if (this.timer !== null) window.clearTimeout(this.timer);
    if (this.renewalTimer !== null) window.clearTimeout(this.renewalTimer);
    this.timer = null;
    this.renewalTimer = null;
    const socket = this.socket;
    this.socket = null;
    if (!socket) return;
    socket.onopen = null;
    socket.onmessage = null;
    socket.onerror = null;
    socket.onclose = null;
    if (socket.readyState === WebSocket.OPEN || socket.readyState === WebSocket.CONNECTING) socket.close();
  }

  dispose(): void {
    if (this.disposed) return;
    this.disposed = true;
    this.generation += 1;
    window.removeEventListener(AUTH_INVALID_EVENT, this.stopAuthentication);
    this.cleanupConnection();
  }
}
