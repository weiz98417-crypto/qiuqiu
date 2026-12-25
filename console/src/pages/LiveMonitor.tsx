import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { App as AntApp, Badge, Button, Card, Col, Descriptions, Empty, Input, List, Row, Select, Space, Tag, Typography } from 'antd';
import { Link } from 'react-router-dom';
import { consoleApi } from '../api/client';
import type { TraceRow } from '../api/client';
import { OpsStreamConnection } from '../api/opsStream';
import type { OpsEventRow, OpsStreamStatus } from '../api/opsStream';
import { WhyDrawer } from '../api/traceEvidence';
import { INTERACTION_KINDS, kindMeta } from '../api/kinds';
import { fmtDateTime, fmtTime } from '../api/format';
import ConsolePageShell from '../components/ConsolePageShell';

const { Text } = Typography;

// 直播监听（operations-live-stream，ADR-0021）：/ws/ops 只读旁路流的运营面。
// 隐私纪律——wire 事件不含任何正文字段，本页也只呈现元数据（kind/路由/状态/
// 延迟），比赛事实请循「打开实战导演台」查看；回合侧写循「回合回放」直达
// WhyDrawer（快修 P2-8：值班场景先看到延迟尖峰 → 一键取证，不再人工跨三页）。

const STATUS_META: Record<OpsStreamStatus, { status: 'success' | 'warning' | 'error'; text: string }> = {
  connected: { status: 'success', text: '实时流已连接' },
  connecting: { status: 'warning', text: '连接中…' },
  disconnected: { status: 'error', text: '实时流未连接' },
};

// 事件流条数上限：只读观测流不吃内存涨（最新在上，超出即弃）。
const MAX_ROWS = 200;
const VIEW_KEY = 'qiuqiu.console.live.view';
function savedView(): { selectedId?: string; kind?: string; user?: string } {
  try { return JSON.parse(sessionStorage.getItem(VIEW_KEY) || '{}'); } catch { return {}; }
}
function eventKey(row: OpsEventRow): string {
  return row.id || [row.at, row.kind, row.matchId, row.userId, row.traceId, row.deliveryState, row.playbackState].join('|');
}
function mergeEvents(current: OpsEventRow[], incoming: OpsEventRow[]): OpsEventRow[] {
  const unique = new Map([...current, ...incoming].map((row) => [eventKey(row), row]));
  return [...unique.values()].sort((a, b) => Date.parse(b.at) - Date.parse(a.at)).slice(0, MAX_ROWS);
}
// 相对时间：列表行的 at 展示；超过一天回落绝对时间（fmtTime 口径）。
function fmtRelative(at: string, now: number): string {
  const time = new Date(at).getTime();
  if (Number.isNaN(time)) return at;
  const seconds = Math.max(0, Math.round((now - time) / 1000));
  if (seconds < 10) return '刚刚';
  if (seconds < 60) return `${seconds} 秒前`;
  if (seconds < 3600) return `${Math.floor(seconds / 60)} 分钟前`;
  if (seconds < 86400) return `${Math.floor(seconds / 3600)} 小时前`;
  return fmtTime(at);
}

const KIND_OPTIONS = [
  { value: '', label: '全部' },
  ...Object.entries(INTERACTION_KINDS).map(([value, meta]) => ({ value, label: meta.label })),
];

export default function LiveMonitor() {
  const { message: messageApi } = AntApp.useApp();
  const [status, setStatus] = useState<OpsStreamStatus>('connecting');
  const [rows, setRows] = useState<OpsEventRow[]>([]);
  const [selectedId, setSelectedId] = useState(() => savedView().selectedId || '');
  const selected = rows.find((row) => eventKey(row) === selectedId) ?? null;
  const [kindFilter, setKindFilter] = useState<string>(() => savedView().kind || '');
  const [userIdFilter, setUserIdFilter] = useState(() => savedView().user || '');
  const [historyError, setHistoryError] = useState('');
  useEffect(() => {
    try { sessionStorage.setItem(VIEW_KEY, JSON.stringify({ selectedId, kind: kindFilter, user: userIdFilter })); } catch { /* storage may be unavailable */ }
  }, [selectedId, kindFilter, userIdFilter]);
  // 暂停（快修 P2-8）：冻结入列、WS 保持连接——值班先看清一条再放行新事件。
  // 暂停只冻结列表，继续时从台账补齐最近记录。
  const [paused, setPaused] = useState(false);
  const pausedRef = useRef(false);
  const streamConnection = useRef<OpsStreamConnection | null>(null);
  const restoreHistory = useRef<(() => void) | null>(null);
  // 回合回放（快修 P2-8）：按选中事件的 traceId 直取 trace 开 WhyDrawer。
  const [drawerTrace, setDrawerTrace] = useState<TraceRow | null>(null);
  const [replayLoading, setReplayLoading] = useState(false);
  const replayController = useRef<AbortController | null>(null);
  const replayVersion = useRef(0);
  // 相对时间的时钟：15s 一跳，列表行的「N 秒前」保持新鲜。
  const [now, setNow] = useState(() => Date.now());

  useEffect(() => {
    setNow(Date.now());
    const timer = window.setInterval(() => setNow(Date.now()), 15000);
    return () => window.clearInterval(timer);
  }, []);

  useEffect(() => {
    const controller = new AbortController();
    const restore = () => {
      void consoleApi.opsHistory(controller.signal).then(({ events }) => {
        if (!controller.signal.aborted && !pausedRef.current) {
          setRows((prev) => mergeEvents(prev, events));
          setHistoryError('');
        }
      }).catch(() => {
        if (!controller.signal.aborted) setHistoryError('最近记录加载失败；实时监听仍会继续，重连后重试。');
      });
    };
    restoreHistory.current = restore;
    restore();
    const connection = new OpsStreamConnection({
      onStatus: (next) => { setStatus(next); if (next === 'connected') restore(); },
      onEvent: (event) => {
        if (!pausedRef.current) setRows((prev) => mergeEvents([event, ...prev], []));
      },
    });
    streamConnection.current = connection;
    connection.start();
    return () => {
      controller.abort();
      restoreHistory.current = null;
      connection.dispose();
      if (streamConnection.current === connection) streamConnection.current = null;
    };
  }, []);

  useEffect(() => () => replayController.current?.abort(), []);

  const reconnect = useCallback(() => {
    streamConnection.current?.reconnect();
  }, []);

  const togglePaused = useCallback(() => {
    pausedRef.current = !pausedRef.current;
    setPaused(pausedRef.current);
    if (!pausedRef.current) restoreHistory.current?.();
  }, []);

  const selectRow = useCallback((row: OpsEventRow) => {
    replayVersion.current += 1;
    replayController.current?.abort();
    replayController.current = null;
    setReplayLoading(false);
    setDrawerTrace(null);
    setSelectedId(eventKey(row));
  }, []);

  // 回合回放：按 traceId 在该比赛最近 traces 里找行开 WhyDrawer。trace 有
  // 保留期，找不到时如实提示而不是静默失败。
  const openReplay = useCallback(async () => {
    const request = selected;
    if (!request?.traceId || !request.matchId) return;
    replayController.current?.abort();
    const controller = new AbortController();
    const version = replayVersion.current;
    replayController.current = controller;
    setReplayLoading(true);
    try {
      const { traces } = await consoleApi.traces(request.matchId, '', 200, controller.signal);
      if (controller.signal.aborted || replayVersion.current !== version) return;
      const found = traces.find((trace) => trace.id === request.traceId);
      if (!found) {
        messageApi.warning('该回合的 trace 不在最近 200 条内（可能已过保留期）');
        return;
      }
      setDrawerTrace(found);
    } catch (err) {
      if (!controller.signal.aborted) messageApi.error(err instanceof Error ? err.message : String(err));
    } finally {
      if (replayController.current === controller) setReplayLoading(false);
    }
  }, [selected, messageApi]);

  const visibleRows = useMemo(() => {
    const needle = userIdFilter.trim().toLowerCase();
    return rows.filter((row) => {
      if (kindFilter && row.kind !== kindFilter) return false;
      if (needle && !(row.userId ?? '').toLowerCase().includes(needle)) return false;
      return true;
    });
  }, [rows, kindFilter, userIdFilter]);

  const statusMeta = STATUS_META[status];

  return (
    <ConsolePageShell
      title="直播监听"
      subtitle={<Space direction="vertical" size={4}><Badge status={statusMeta.status} text={statusMeta.text} /><Text type="secondary">最近 200 条记录从互动台账恢复，切换页面或刷新后仍可查看。</Text>{historyError ? <Text type="warning">{historyError}</Text> : null}</Space>}
      extra={
        <Button size="small" onClick={reconnect} disabled={status === 'connected'}>
          重连
        </Button>
      }
    >
      <Row gutter={[16, 16]}>
        <Col span={14}>
          <Card
            title="实时事件流"
            extra={
              <Space wrap>
                <Button size="small" type={paused ? 'primary' : 'default'} onClick={togglePaused}>
                  {paused ? '继续' : '暂停'}
                </Button>
                <Select
                  aria-label="按类型过滤"
                  placeholder="全部"
                  style={{ width: 130 }}
                  options={KIND_OPTIONS}
                  value={kindFilter || undefined}
                  onChange={(value) => setKindFilter(value ?? '')}
                />
                <Input
                  aria-label="按用户过滤"
                  placeholder="按用户 ID 过滤"
                  style={{ width: 170 }}
                  allowClear
                  value={userIdFilter}
                  onChange={(event) => setUserIdFilter(event.target.value)}
                />
              </Space>
            }
          >
            {paused ? (
              <div style={{ marginBottom: 8 }}>
                <Tag color="warning">已暂停列表更新，点「继续」补齐最近记录并恢复实时</Tag>
              </div>
            ) : null}
            <div style={{ maxHeight: 560, overflowY: 'auto' }}>
              <List
                size="small"
                dataSource={visibleRows}
                locale={{
                  emptyText: (
                    <Empty
                      description={
                        status === 'disconnected'
                          ? '未连接实时流，连接后事件将在此滚动显示'
                          : '暂无实时事件'
                      }
                      imageStyle={{ height: 48 }}
                    />
                  ),
                }}
                renderItem={(row, index) => {
                  const meta = kindMeta(row.kind);
                  return (
                    <List.Item
                      key={`${row.at}-${row.kind}-${row.traceId ?? row.userId ?? ''}-${index}`}
                      onClick={() => selectRow(row)}
                      style={{
                        cursor: 'pointer',
                        padding: '8px 12px',
                        background: selected === row ? '#182234' : undefined,
                      }}
                    >
                      <List.Item.Meta
                        avatar={<Tag color={meta.color}>{meta.label}</Tag>}
                        title={
                          <Space size={6} wrap>
                            <Text strong style={{ fontSize: 13 }}>
                              {row.userId || '—'}
                            </Text>
                            <Text type="secondary" style={{ fontSize: 12 }}>
                              <code>{row.matchId}</code>
                            </Text>
                          </Space>
                        }
                        description={
                          <Space size={10} wrap style={{ fontSize: 12 }}>
                            {row.latencyMs !== undefined ? <span>延迟 {row.latencyMs} ms</span> : null}
                            {row.deliveryState ? <span>投递 {row.deliveryState}</span> : null}
                            {row.playbackState ? <span>播放 {row.playbackState}</span> : null}
                          </Space>
                        }
                      />
                      <Text type="secondary" style={{ fontSize: 12, whiteSpace: 'nowrap' }}>
                        {fmtRelative(row.at, now)}
                      </Text>
                    </List.Item>
                  );
                }}
              />
            </div>
          </Card>
        </Col>
        <Col span={10}>
          <Card
            title="事件详情"
            extra={
              selected ? (
                <Space wrap>
                  <Button
                    size="small"
                    onClick={() => void openReplay()}
                    disabled={!selected.traceId || !selected.matchId}
                    loading={replayLoading}
                  >
                    回合回放
                  </Button>
                  <Link to={`/console/match/${encodeURIComponent(selected.matchId)}/director`}>
                    <Button size="small" type="primary" disabled={!selected.matchId}>
                      打开实战导演台
                    </Button>
                  </Link>
                </Space>
              ) : null
            }
          >
            {selected ? (
              <Descriptions
                size="small"
                column={1}
                items={[
                  {
                    key: 'kind',
                    label: '类型',
                    children: <Tag color={kindMeta(selected.kind).color}>{kindMeta(selected.kind).label}</Tag>,
                  },
                  { key: 'type', label: 'Wire', children: <code style={{ fontSize: 12 }}>{selected.type || 'ops_event'}</code> },
                  { key: 'userId', label: '用户', children: selected.userId || '—' },
                  { key: 'matchId', label: '比赛', children: selected.matchId || '—' },
                  {
                    key: 'traceId',
                    label: 'Trace',
                    children: selected.traceId ? <code style={{ fontSize: 12 }}>{selected.traceId}</code> : '—',
                  },
                  { key: 'deliveryState', label: '投递', children: selected.deliveryState || '—' },
                  { key: 'playbackState', label: '播放', children: selected.playbackState || '—' },
                  {
                    key: 'latencyMs',
                    label: '延迟',
                    children: selected.latencyMs !== undefined ? `${selected.latencyMs} ms` : '—',
                  },
                  { key: 'at', label: '时间', children: fmtDateTime(selected.at) },
                ]}
              />
            ) : (
              <Empty description="从左侧选择一条事件查看详情" imageStyle={{ height: 48 }} />
            )}
          </Card>
        </Col>
      </Row>
      <WhyDrawer trace={drawerTrace} onClose={() => setDrawerTrace(null)} />
    </ConsolePageShell>
  );
}
