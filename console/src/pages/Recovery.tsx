import { Button, Card, Descriptions, Empty, Input, InputNumber, Popconfirm, Select, Space, Tag, Typography, message } from 'antd';
import { useCallback, useMemo, useState } from 'react';
import type { ReactNode } from 'react';
import { useSearchParams } from 'react-router-dom';
import { consoleApi } from '../api/client';
import type { RecoveryItem } from '../api/client';
import { useOperator } from '../api/operator';
import { useAsync } from '../api/useAsync';
import ConsolePageShell from '../components/ConsolePageShell';
import { reasonCodeLabel } from '../api/format';

const { Text } = Typography;

function guardLabel(guard: string | undefined, fallback: string): string {
  const labels: Record<string, string> = {
    'match source state and source configuration': '检查比赛数据源配置及运行状态',
    'match automation policy; pause is not source stop': '检查自动播报策略；暂停播报不会停止数据源',
  };
  return guard ? labels[guard] ?? guard : fallback;
}

function statusColor(status?: string): string {
  if (status === 'completed' || status === 'delivered' || status === 'active' || status === 'scheduled') return 'success';
  if (status === 'failed' || status === 'error' || status === 'review_rejected') return 'error';
  if (status === 'pending' || status === 'in_progress' || status === 'retryable' || status === 'degraded') return 'warning';
  return 'default';
}

function StatusTag({ status }: { status?: string }) {
  const labels: Record<string, string> = { active: '正常', degraded: '需处理', completed: '已完成', pending: '待处理', failed: '失败', retryable: '可重试', no_pending_task: '无待处理任务', delivered: '已送达', suppressed: '已静默', unavailable: '未配置', in_progress: '处理中', review_rejected: '审核拒绝' };
  return <Tag color={statusColor(status)}>{status ? labels[status] || status : '未查询'}</Tag>;
}

function ItemRow({ item, action }: { item: RecoveryItem; action?: ReactNode }) {
  return (
    <Space wrap size={8} style={{ marginBottom: 8 }}>
      <Text code>{String(item.id ?? item.taskId ?? item.reminderId ?? '')}</Text>
      <StatusTag status={item.status ?? (item.retryable ? 'retryable' : undefined)} />
      {item.reasonCode ? <Text type="secondary" title={item.reasonCode}>原因：{reasonCodeLabel(item.reasonCode)}</Text> : null}
      {item.attempts !== undefined ? <Text type="secondary">尝试 {item.attempts}</Text> : null}
      {action}
    </Space>
  );
}

export default function Recovery() {
  const { isDirector } = useOperator();
  const [search, setSearch] = useSearchParams();
  const [userIdInput, setUserIdInput] = useState(search.get('userId') || '');
  const [matchIdInput, setMatchIdInput] = useState(search.get('matchId') || '');
  const userId = search.get('userId') || '';
  const matchId = search.get('matchId') || '';
  const [sourceType, setSourceType] = useState('manual');
  const [fixtureId, setFixtureId] = useState<number | null>(null);
  const [busy, setBusy] = useState('');
  const snapshot = useAsync(
    async (signal) => ({ userId, matchId, ...(await consoleApi.recovery({ userId: userId || undefined, matchId: matchId || undefined }, signal)) }),
    [userId, matchId],
  );

  const currentScope = snapshot.data?.userId === userId && snapshot.data?.matchId === matchId;
  const domains = currentScope ? snapshot.data?.domains ?? {} : {};
  const actionsBlocked = !currentScope || snapshot.loading || Boolean(snapshot.error);
  const memory = domains.memory_backlog ?? {};
  const deletion = domains.deletion ?? {};
  const reflection = domains.reflection ?? {};
  const reminder = domains.reminder ?? {};
  const factOutbox = domains.fact_outbox ?? {};
  const datasource = domains.datasource ?? {};
  const autoBroadcast = domains.auto_broadcast ?? {};
  const memoryItems = useMemo(() => memory.items ?? [], [memory.items]);
  const reminderItems = useMemo(() => reminder.items ?? [], [reminder.items]);

  const run = useCallback(
    async (key: string, action: () => Promise<unknown>, success: string) => {
      if (!isDirector || actionsBlocked || busy !== '') return;
      setBusy(key);
      try {
        await action();
        message.success(success);
      } catch (error) {
        message.error(error instanceof Error ? error.message : '恢复失败');
      } finally {
        await snapshot.reload();
        setBusy('');
      }
    },
    [snapshot.reload, isDirector, actionsBlocked, busy],
  );

  const guarded = (key: string, label: string, action: () => Promise<unknown>, success: string, disabled = false) => (
    <Popconfirm
      key={JSON.stringify([key, userId, matchId])}
      title={`确认${label}？`}
      description={key === 'memory-backlog' ? '将重试全局所有用户的到期任务，不受当前用户和比赛筛选限制；操作会写入审计。' : '操作会写入领域审计，并再次检查删除和状态屏障。'}
      okText="确认"
      cancelText="取消"
      okButtonProps={{ disabled: actionsBlocked || !isDirector || busy !== '' }}
      onConfirm={() => void run(key, action, success)}
    >
      <Button size="small" type="link" disabled={!isDirector || actionsBlocked || disabled || busy !== ''} loading={busy === key}>
        {label}
      </Button>
    </Popconfirm>
  );

  const applyFilters = () => {
    if (busy !== '') return;
    setSearch({ ...(userIdInput.trim() ? { userId: userIdInput.trim() } : {}), ...(matchIdInput.trim() ? { matchId: matchIdInput.trim() } : {}) });
  };

  return (
    <ConsolePageShell
      title="领域恢复"
      subtitle={<Text type="secondary">每个领域独立恢复，操作带权限、幂等键和审计</Text>}
      loading={snapshot.loading}
      error={snapshot.error}
      onReload={() => void snapshot.reload()}
      extra={(
        <Space wrap>
          <Input
            aria-label="恢复用户 ID"
            placeholder="用户 ID（可选）"
            allowClear
            value={userIdInput}
            onChange={(event) => setUserIdInput(event.target.value)}
            onPressEnter={applyFilters}
            style={{ width: 180 }}
          />
          <Input
            aria-label="恢复比赛 ID"
            placeholder="比赛 ID（可选）"
            allowClear
            value={matchIdInput}
            onChange={(event) => setMatchIdInput(event.target.value)}
            onPressEnter={applyFilters}
            style={{ width: 180 }}
          />
          <Button onClick={applyFilters} disabled={busy !== ''}>查询范围</Button>
          {['127.0.0.1', 'localhost', '[::1]'].includes(location.hostname) ? <Button disabled={busy !== ''} onClick={() => {
            setUserIdInput('demo-recovery-viewer'); setMatchIdInput('demo-recovery');
            setSearch({ userId: 'demo-recovery-viewer', matchId: 'demo-recovery' });
          }}>查看恢复演示</Button> : null}
        </Space>
      )}
    >
      <Space direction="vertical" size={16} style={{ width: '100%' }}>
        {userId === 'demo-recovery-viewer' ? <Text type="warning">独立恢复演示任务，可使用下方按钮演练。</Text> : null}
        {!isDirector ? <Text type="warning">当前为只读运营员；恢复按钮需要 operator:match:write。</Text> : null}
        <Card title="记忆 backlog" extra={<StatusTag status={!currentScope || snapshot.error ? undefined : memory.available === false ? 'unavailable' : memory.degraded || (memory.backlogDepth ?? memory.pending ?? 0) > 0 || (memory.parked ?? 0) > 0 ? 'degraded' : 'active'} />}>
          <Text type="secondary" style={{ display: 'block', marginBottom: 12 }}>以下计数为全局统计；下方任务列表按用户筛选。</Text>
          <Descriptions column={{ xs: 1, sm: 2, lg: 4 }} size="small">
            <Descriptions.Item label="总积压（含停放）">{memory.backlogDepth ?? (memory.pending ?? 0) + (memory.parked ?? 0)}</Descriptions.Item>
            <Descriptions.Item label="待处理">{memory.pending ?? Math.max(0, (memory.backlogDepth ?? 0) - (memory.parked ?? 0))}</Descriptions.Item>
            <Descriptions.Item label="到期">{memory.due ?? 0}</Descriptions.Item>
            <Descriptions.Item label="停放">{memory.parked ?? 0}</Descriptions.Item>
          </Descriptions>
          <Space wrap>
            {guarded('memory-backlog', '重试全局到期 backlog', () => consoleApi.recoverMemoryBacklog(), 'backlog 已提交恢复', memory.available !== true || (memory.due ?? 0) === 0)}
            {!userId ? <Text type="secondary">填写用户 ID 后可恢复单条 backlog。</Text> : null}
          </Space>
          {userId && memoryItems.length > 0 ? (
            <div style={{ marginTop: 12 }}>
              {memoryItems.map((item) => (
                <ItemRow
                  key={String(item.id)}
                  item={item}
                  action={item.id === undefined ? null : guarded(`backlog-${item.id}`, '重试单条', () => consoleApi.recoverBacklogEntry(userId, item.id!), 'backlog 条目已提交', !item.retryable && item.status !== 'pending' && item.status !== 'failed')}
                />
              ))}
            </div>
          ) : userId ? <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description="没有可恢复 backlog" /> : null}
        </Card>

        <Card title="用户生命周期与反思" extra={userId ? <Text code>{userId}</Text> : <Text type="secondary">需要用户 ID</Text>}>
          <Descriptions column={2} size="small">
            <Descriptions.Item label="删除状态"><StatusTag status={deletion.status} /></Descriptions.Item>
            <Descriptions.Item label="删除阶段">{deletion.phase ?? '—'}</Descriptions.Item>
            <Descriptions.Item label="反思任务"><StatusTag status={reflection.status} /></Descriptions.Item>
            <Descriptions.Item label="反思原因">{reflection.reasonCode ? reasonCodeLabel(reflection.reasonCode) : '—'}</Descriptions.Item>
          </Descriptions>
          <Space wrap>
            {guarded('deletion', '重试删除', () => consoleApi.recoverDeletion(userId), '删除恢复已提交', !userId || (deletion.status !== 'pending' && deletion.status !== 'failed'))}
            {guarded('reflection', '重试反思', () => consoleApi.recoverReflection(userId, reflection.taskId ?? ''), '反思恢复已提交', !userId || !reflection.taskId || reflection.retryable !== true)}
          </Space>
          {deletion.reasonCode ? <Text type="secondary" style={{ display: 'block', marginTop: 8 }}>删除守卫：{deletion.reasonCode}</Text> : null}
        </Card>

        <Card title="主动提醒" extra={<StatusTag status={reminder.eligible ? 'retryable' : 'active'} />}>
          <Descriptions column={3} size="small">
            <Descriptions.Item label="到期">{reminder.due ?? 0}</Descriptions.Item>
            <Descriptions.Item label="可恢复">{reminder.eligible ?? 0}</Descriptions.Item>
            <Descriptions.Item label="已过期">{reminder.expired ?? 0}</Descriptions.Item>
          </Descriptions>
          {userId && reminderItems.length > 0 ? reminderItems.map((item) => (
            <ItemRow
              key={String(item.id ?? item.reminderId)}
              item={item}
              action={item.id === undefined ? null : guarded(`reminder-${item.id}`, '重试提醒', () => consoleApi.recoverReminder(userId, String(item.id)), '提醒已提交恢复', item.retryable !== true)}
            />
          )) : <Text type="secondary">{userId ? '该用户没有提醒记录。' : '填写用户 ID 后显示可恢复提醒；已送达、静默或过期项不会重放。'}</Text>}
        </Card>

        <Card title="比赛事实与投递恢复" extra={matchId ? <Text code>{matchId}</Text> : <Text type="secondary">需要比赛 ID</Text>}>
          <Descriptions column={2} size="small">
            <Descriptions.Item label="事实投递">{!matchId ? '请选择比赛后查询' : factOutbox.available === false ? '当前不可用' : <>待处理 {factOutbox.pending ?? 0}，失败 {factOutbox.failed ?? 0}</>}</Descriptions.Item>
            <Descriptions.Item label="数据源守卫">{guardLabel(datasource.guard, '检查比赛数据源配置及运行状态')}</Descriptions.Item>
            <Descriptions.Item label="自动播报守卫">{guardLabel(autoBroadcast.guard, '检查自动播报策略')}</Descriptions.Item>
            <Descriptions.Item label="事实守卫">撤销事实只能纠正或创建新事实</Descriptions.Item>
          </Descriptions>
          <Space wrap>
            {guarded('fact-outbox', '重试事实 outbox', () => consoleApi.recoverFactOutbox(matchId), '事实 outbox 已提交恢复', !matchId || factOutbox.available !== true || (typeof factOutbox.retryable === 'number' ? factOutbox.retryable === 0 : (factOutbox.pending ?? 0) + (factOutbox.failed ?? 0) === 0))}
            <Select aria-label="恢复数据源类型" value={sourceType} onChange={setSourceType} options={[{ value: 'manual', label: '人工数据源' }, { value: 'replay', label: '回放数据源' }, { value: 'api-sports', label: 'API-Sports' }]} disabled={!isDirector || !matchId || busy !== ''} style={{ width: 140 }} />
            {sourceType === 'api-sports' ? <InputNumber aria-label="恢复数据源 Fixture ID" min={1} precision={0} placeholder="Fixture ID" value={fixtureId} onChange={setFixtureId} disabled={!isDirector || busy !== ''} /> : null}
            {guarded('source', '重启数据源', () => consoleApi.recoverSource(matchId, { type: sourceType, ...(sourceType === 'api-sports' && fixtureId ? { fixtureId } : {}) }), '数据源已提交重启', !matchId || (sourceType === 'api-sports' && !fixtureId))}
            {guarded('auto-broadcast', '恢复自动播报', () => consoleApi.recoverAutoBroadcast(matchId), '自动播报已恢复', !matchId)}
          </Space>
        </Card>
      </Space>
    </ConsolePageShell>
  );
}
