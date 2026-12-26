// 语音供给开关（tts-supply-switch）：契约与
// backend/cmd/server/console_api.go 的 handleGetTTSSupply wire 形状互指——
// 改动任何一侧都要同步另一侧。供给是部署级事实：全局单值、写走幂等+
// 审计、运行中即时生效。
import { api } from './client';

export interface LocalProbeSnapshot {
  configured: boolean;
  available: boolean;
  reason?: string;
  lastCheckAt?: string;
  probes: number;
  failures: number;
}

export interface TtsSupplyState {
  mode: string;
  cloudProvider?: string;
  availableCloudProviders?: string[];
  breezeUsageUnits?: number;
  local: LocalProbeSnapshot;
  localSelectable: boolean;
  localFailures: number;
  cloudFallbacks: number;
}

// 供给模式文案；mode 原值与服务端词汇一致（cloud/local/local_first）。
export const ttsSupplyModeLabels: Record<string, string> = {
  cloud: '云 API（现役）',
  local: '本地引擎',
  local_first: '本地优先 · 失败回云',
};

export const cloudProviderLabels: Record<string, string> = {
  breeze: 'BreezeBlue 小知（主力）',
  mimo: 'MiMo TTS（备选）',
};

export const ttsSupplyApi = {
  get: (signal?: AbortSignal) => api<TtsSupplyState>('/api/console/tts-supply', { signal }),
  update: (mode: string, cloudProvider?: string) =>
    api<TtsSupplyState>('/api/console/tts-supply', {
      method: 'PATCH',
      body: cloudProvider ? { mode, cloudProvider } : { mode },
    }),
};
