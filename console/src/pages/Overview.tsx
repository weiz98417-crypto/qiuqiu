import { useMemo } from 'react';
import { Badge, Card, Col, Empty, List, Row, Statistic, Table, Tag } from 'antd';
import type { ColumnsType } from 'antd/es/table';
import { Link } from 'react-router-dom';
import { consoleApi } from '../api/client';
import type { AuditRow, ConsoleMatch, Overview as OverviewData } from '../api/client';
import { clientHealthApi, clientHealthKindLabels } from '../api/clientHealth';
import type { ClientHealthEvent } from '../api/clientHealth';
import { fmtDateTime, fmtTime } from '../api/format';
import { useAsync } from '../api/useAsync';
import ConsolePageShell from '../components/ConsolePageShell';
import TtsSupplyCard from '../components/TtsSupplyCard';

const MATCH_STATE_LABELS: Record<string, { label: string; color: string }> = {
  scheduled: { label: '未开始', color: 'default' },
  live: { label: '直播中', color: 'processing' },
  pre_match: { label: '赛前', color: 'default' },
  halftime: { label: '中场', color: 'default' },
  finished: { label: '已结束', color: 'default' },
};

const matchColumns: ColumnsType<ConsoleMatch> = [
  {
    title: '比赛',
    dataIndex: 'matchId',
    key: 'matchId',
    render: (matchId: string) => (
      <Link to={`/console/match/${encodeURIComponent(matchId)}/director`}>
        <code>{matchId}</code>
      </Link>
    ),
  },
  {
    title: '状态',
    dataIndex: 'state',
    key: 'state',
    width: 96,
    render: (state: string) => {
      const meta = MATCH_STATE_LABELS[state] ?? { label: state, color: 'default' };
      return <Tag color={meta.color}>{meta.label}</Tag>;
    },
  },
  { title: '在线用户', dataIndex: 'onlineUsers', key: 'onlineUsers', width: 96, align: 'right' },
];

const auditColumns: ColumnsType<AuditRow> = [
  { title: '运营员', dataIndex: 'operatorName', key: 'operatorName', width: 90 },
  { title: '动作', dataIndex: 'action', key: 'action', width: 120 },
  { title: '对象', dataIndex: 'object', key: 'object', ellipsis: true },
  { title: '时间', dataIndex: 'createdAt', key: 'createdAt', width: 110, render: fmtTime },
];

function cellBorder(style: React.CSSProperties): React.CSSProperties {
  return { border: '1px solid #253142', ...style };
}

export default function Overview() {
  const { data, loading, error, reload } = useAsync<OverviewData>((signal) => consoleApi.overview(signal), []);
  const health = useAsync(
    (signal) => clientHealthApi.snapshot(signal),
    [],
  );

  const aging = data?.threadAging ?? { today: 0, d1to3: 0, d3plus: 0 };
  const memory = data?.memory;
  const matchRows = useMemo(() => data?.matches ?? [], [data]);
  const healthCounters = useMemo(
    () => Object.entries(health.data?.counters ?? {}).sort((a, b) => b[1] - a[1]),
    [health.data],
  );
  const healthColumns: ColumnsType<ClientHealthEvent> = [
    {
      title: '事件',
      dataIndex: 'kind',
      key: 'kind',
      render: (kind: string) => clientHealthKindLabels[kind] ?? <code style={{ fontSize: 12 }}>{kind}</code>,
    },
    { title: '比赛', dataIndex: 'matchId', key: 'matchId', width: 110, render: (id?: string) => id ?? '—' },
    { title: '时间', dataIndex: 'at', key: 'at', width: 110, render: fmtTime },
  ];

  return (
    <ConsolePageShell
      title="运营概览"
      error={error || health.error}
      errorTitle="概览加载失败"
      loading={loading || health.loading}
      onReload={() => { void reload(); void health.reload(); }}
    >
      <Row gutter={[16, 16]}>
        {/* 一格 · 活跃比赛 */}
        <Col xs={24} xxl={12}>
          <Card data-cell="matches" title="比赛列表" style={cellBorder({ height: '100%' })}>
            <Table<ConsoleMatch>
              size="small"
              rowKey="matchId"
              columns={matchColumns}
              dataSource={matchRows}
              pagination={false}
              locale={{ emptyText: <Empty description="暂无比赛" imageStyle={{ height: 48 }} /> }}
            />
          </Card>
        </Col>

        {/* 二格 · 在线会话 + 三格 · 话题老化 */}
        <Col xs={24} xxl={12}>
          <Row gutter={[16, 16]}>
            <Col xs={24} sm={12}>
              <Card data-cell="sessions" title="在线会话" style={cellBorder({ height: '100%' })}>
                <Statistic value={data?.onlineSessions ?? 0} suffix="个会话在线" loading={loading} />
                <div style={{ marginTop: 8 }}>
                  <Link to="/console/threads">查看话题台账 →</Link>
                </div>
              </Card>
            </Col>
            <Col xs={24} sm={12}>
              <Card data-cell="aging" title="话题老化" style={cellBorder({ height: '100%' })}>
                <Row gutter={8}>
                  <Col span={8}>
                    <Statistic title="今日" value={aging.today} valueStyle={{ color: '#5FCB8B' }} />
                  </Col>
                  <Col span={8}>
                    <Statistic title="1-3 天" value={aging.d1to3} valueStyle={{ color: '#F2C94C' }} />
                  </Col>
                  <Col span={8}>
                    <Statistic title="3 天以上" value={aging.d3plus} valueStyle={{ color: '#F05D5E' }} />
                  </Col>
                </Row>
              </Card>
            </Col>
            <Col span={24}>
              {/* 四格 · 记忆健康 */}
              <Card
                data-cell="memory"
                title="记忆健康"
                style={cellBorder({})}
                extra={
                  memory ? (
                    <Badge
                      status={memory.degraded ? 'error' : 'success'}
                      text={memory.degraded ? '降级' : '健康'}
                    />
                  ) : null
                }
              >
                <Row gutter={[16, 16]} align="middle">
                  <Col span={24}>
                    <Statistic title="积压总量（含停放）" value={memory?.backlogDepth ?? 0} loading={loading} />
                  </Col>
                  <Col span={24}>
                    <div style={{ marginBottom: 4, color: '#AAB4C0', fontSize: 12 }}>最近审计</div>
                    <Table<AuditRow>
                      size="small"
                      rowKey={(row) => `${row.createdAt}-${row.operatorName}-${row.action}`}
                      columns={auditColumns}
                      dataSource={memory?.recentAudit ?? []}
                      pagination={false}
                      tableLayout="fixed"
                      scroll={{ x: 640, y: 160 }}
                      locale={{ emptyText: <Empty description="暂无审计记录" imageStyle={{ height: 40 }} /> }}
                    />
                  </Col>
                </Row>
              </Card>
            </Col>
          </Row>
        </Col>

        {/* 五格 · 最近主动引用 + 六格 · 词汇漏斗 */}
        <Col xs={24} xxl={12}>
          <Card
            data-cell="proactive"
            title="最近主动引用"
            extra={<Link to="/console/citations">进入引用审计 →</Link>}
            style={cellBorder({ height: '100%' })}
          >
            <List
              className="overview-citations"
              size="small"
              dataSource={data?.recentProactive ?? []}
              locale={{ emptyText: <Empty description="暂无主动引用记录" imageStyle={{ height: 48 }} /> }}
              renderItem={(item) => (
                <List.Item
                  actions={[
                    <Link key="match" to={`/console/match/${encodeURIComponent(item.matchId)}/director`}>
                      比赛 {item.matchId}
                    </Link>,
                  ]}
                >
                  <List.Item.Meta
                    title={<code style={{ fontSize: 12 }}>{item.traceId}</code>}
                    description={
                      <span>
                        <Tag color="blue">{item.citation}</Tag>
                        <span style={{ color: '#AAB4C0' }}>{fmtDateTime(item.createdAt)}</span>
                      </span>
                    }
                  />
                </List.Item>
              )}
            />
          </Card>
        </Col>
        <Col xs={24} xxl={12}>
          {/* intent-router C3 词汇漏斗：没接明白率 + top unroutable 样本 */}
          <Card data-cell="router-funnel" title="词汇漏斗（没接明白）" style={cellBorder({ height: '100%' })}>
            <Row gutter={[16, 16]}>
              <Col span={24}>
                <Statistic
                  title="没接明白率（24h）"
                  value={((data?.router?.unknownRate ?? 0) * 100).toFixed(1)}
                  suffix="%"
                  loading={loading}
                />
                <div style={{ color: '#AAB4C0', fontSize: 12 }}>
                  {data?.router?.unknownTurns ?? 0} / {data?.router?.totalTurns ?? 0} 回合
                </div>
              </Col>
              <Col span={24}>
                <div style={{ marginBottom: 4, color: '#AAB4C0', fontSize: 12 }}>最新没接明白样本</div>
                <Table
                  size="small"
                  rowKey={(row) => `${row.userId}-${row.createdAt}-${row.content}`}
                  columns={[
                    { title: '用户', dataIndex: 'userId', width: 120, ellipsis: true },
                    { title: '原话', dataIndex: 'content', ellipsis: true },
                    { title: '时间', dataIndex: 'createdAt', width: 110, render: fmtDateTime },
                  ]}
                  dataSource={data?.router?.topUnroutable ?? []}
                  pagination={false}
                  tableLayout="fixed"
                  scroll={{ x: 480, y: 160 }}
                  locale={{ emptyText: <Empty description="暂无未识别表达" imageStyle={{ height: 40 }} /> }}
                />
              </Col>
            </Row>
          </Card>
        </Col>

        {/* 七格 · 微反应通道观测（operations-turn-replay）：滚动 24h 发出数 vs 白名单事件数 */}
        <Col xs={24} xxl={12}>
          <Card data-cell="backchannel" title="微反应 24h" style={cellBorder({ height: '100%' })}>
            <Statistic value={data?.backchannel?.emitted ?? 0} suffix="次微反应" loading={loading} />
            <div style={{ color: '#AAB4C0', fontSize: 12 }}>
              白名单事件 {data?.backchannel?.whitelistEvents ?? 0}
            </div>
          </Card>
        </Col>

        {/* 八格 · 客户端语音健康（快修 P1 观测面）：抢话误打断/降级/恢复 +
            嘴型退化。进程内遥测，重启清零；只见种类与计数,不见用户身份。 */}
        <Col xs={24} xxl={12}>
          <Card
            data-cell="client-health"
            title="客户端语音健康"
            style={cellBorder({ height: '100%' })}
            extra={<Link to="/console/observation">观测页 →</Link>}
          >
            <Row gutter={[16, 16]}>
              <Col xs={24} md={8}>
                {healthCounters.length === 0 ? (
                  <Empty description="暂无健康事件" imageStyle={{ height: 40 }} />
                ) : (
                  healthCounters.slice(0, 4).map(([kind, count]) => (
                    <Statistic
                      key={kind}
                      title={clientHealthKindLabels[kind] ?? kind}
                      value={count}
                      style={{ marginBottom: 8 }}
                      loading={health.loading}
                    />
                  ))
                )}
              </Col>
              <Col xs={24} md={16}>
                <div style={{ marginBottom: 4, color: '#AAB4C0', fontSize: 12 }}>最近事件</div>
                <Table<ClientHealthEvent>
                  size="small"
                  rowKey={(row) => `${row.kind}-${row.at}-${row.matchId ?? ''}`}
                  columns={healthColumns}
                  dataSource={health.data?.recent ?? []}
                  pagination={false}
                  tableLayout="fixed"
                  scroll={{ x: 440, y: 200 }}
                  loading={health.loading}
                  locale={{ emptyText: <Empty description="暂无事件" imageStyle={{ height: 40 }} /> }}
                />
              </Col>
            </Row>
          </Card>
        </Col>
        {/* 九格 · 语音供给（tts-supply-switch）：三态切换+本地腿健康门控（卡自带标题） */}
        <Col xs={24} xxl={12}>
          <TtsSupplyCard />
        </Col>
      </Row>
    </ConsolePageShell>
  );
}
