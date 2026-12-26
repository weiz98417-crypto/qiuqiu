import { useState } from 'react';
import { Alert, Badge, Button, Card, Radio, Select, Space, Typography } from 'antd';
import { cloudProviderLabels, ttsSupplyApi, ttsSupplyModeLabels } from '../api/ttsSupply';
import type { TtsSupplyState } from '../api/ttsSupply';
import { fmtDateTime } from '../api/format';
import { useAsync } from '../api/useAsync';

const { Text } = Typography;

export default function TtsSupplyCard() {
  const { data, loading, error, reload } = useAsync<TtsSupplyState>((signal) => ttsSupplyApi.get(signal), []);
  const [draftMode, setDraftMode] = useState<string | null>(null);
  const [draftCloud, setDraftCloud] = useState<string | null>(null);
  const [saving, setSaving] = useState(false);
  const [saveError, setSaveError] = useState<string | null>(null);

  const mode = draftMode ?? data?.mode ?? 'cloud';
  const cloudProvider = draftCloud ?? data?.cloudProvider ?? '';
  const availableClouds = data?.availableCloudProviders ?? [];
  const selectable = data?.localSelectable ?? false;
  const dirty =
    data != null &&
    ((draftMode != null && draftMode !== data.mode) ||
      (draftCloud != null && draftCloud !== (data.cloudProvider ?? '')));

  const save = async () => {
    if (!dirty) return;
    setSaving(true);
    setSaveError(null);
    try {
      await ttsSupplyApi.update(mode, cloudProvider || undefined);
      setDraftMode(null);
      setDraftCloud(null);
      await reload();
    } catch (err) {
      setSaveError(err instanceof Error ? err.message : String(err));
    } finally {
      setSaving(false);
    }
  };

  const local = data?.local;

  return (
    <Card data-cell="tts-supply" title="语音供给" style={{ border: '1px solid #253142', height: '100%' }}>
      {error ? <Alert type="error" showIcon message="语音供给状态加载失败" description={error} /> : null}
      <Space direction="vertical" size="small" style={{ width: '100%' }}>
        <Radio.Group
          value={mode}
          onChange={(event) => setDraftMode(event.target.value)}
          disabled={loading || !data}
          options={[
            { value: 'cloud', label: ttsSupplyModeLabels.cloud },
            { value: 'local_first', label: ttsSupplyModeLabels.local_first, disabled: !selectable },
            { value: 'local', label: ttsSupplyModeLabels.local, disabled: !selectable },
          ]}
        />
        {availableClouds.length > 0 ? (
          <Space size="small" wrap>
            <Text type="secondary" style={{ fontSize: 12 }}>云端音色源</Text>
            <Select
              size="small"
              aria-label="云端音色源"
              style={{ minWidth: 190 }}
              value={cloudProvider || availableClouds[0]}
              onChange={(val) => setDraftCloud(val)}
              disabled={loading || !data}
              options={availableClouds.map((id) => ({
                value: id,
                label: cloudProviderLabels[id] ?? id,
              }))}
            />
            <Text type="secondary" style={{ fontSize: 12 }}>
              Breeze 计费单位 {data?.breezeUsageUnits ?? 0}
            </Text>
          </Space>
        ) : null}
        <div>
          <Badge
            status={local?.available ? 'success' : 'error'}
            text={
              local?.configured
                ? local.available
                  ? '本地引擎健康'
                  : `本地引擎不可用：${local.reason ?? '未知原因'}`
                : '本地引擎未配置（QIUQIU_TTS_LOCAL_URL 留空）'
            }
          />
        </div>
        <Text type="secondary" style={{ fontSize: 12 }}>
          探测 {local?.probes ?? 0} 次（失败 {local?.failures ?? 0}）
          {local?.lastCheckAt ? ` · 上次 ${fmtDateTime(local.lastCheckAt)}` : ''}
          {` · 本地失败累计 ${data?.localFailures ?? 0} · 回云兜底 ${data?.cloudFallbacks ?? 0}`}
        </Text>
        {saveError ? <Alert type="error" showIcon message={saveError} closable onClose={() => setSaveError(null)} /> : null}
        <Space>
          <Button type="primary" size="small" disabled={!dirty || saving} loading={saving} onClick={save}>
            应用切换
          </Button>
          {dirty ? (
            <Button size="small" disabled={saving} onClick={() => { setDraftMode(null); setDraftCloud(null); setSaveError(null); }}>
              撤销
            </Button>
          ) : null}
        </Space>
      </Space>
    </Card>
  );
}
