import { Table, Tag, Typography } from 'antd';
import { Link } from 'react-router-dom';
import { consoleApi } from '../api/client';
import type { ConsoleUser, DeliveryInterruption } from '../api/client';
import { fmtTime, talkativenessLabel } from '../api/format';
import { useAsync } from '../api/useAsync';
import ConsolePageShell from './ConsolePageShell';

export default function MatchUsers({ matchId }: { matchId: string }) {
  const users = useAsync((signal) => consoleApi.matchUsers(matchId, signal), [matchId]);
  const interruptions = useAsync((signal) => consoleApi.deliveryInterruptions(signal), [matchId]);
  return <ConsolePageShell title="本场用户" error={users.error || interruptions.error} loading={users.loading || interruptions.loading} onReload={() => { void users.reload(); void interruptions.reload(); }}>
    <Table<ConsoleUser> size="small" rowKey="userId" dataSource={users.data?.users ?? []} columns={[
      { title: '用户', dataIndex: 'userId', render: (id: string) => <Link to={`/console/match/${encodeURIComponent(matchId)}/user/${encodeURIComponent(id)}`}>{id}</Link> },
      { title: '状态', dataIndex: 'online', render: (online: boolean) => <Tag color={online ? 'blue' : undefined}>{online ? '在线' : '离线'}</Tag> },
      { title: '话痨档位', dataIndex: 'talkativeness', render: talkativenessLabel },
      { title: '开放话题', dataIndex: 'openThreads' },
      { title: '画像更新', dataIndex: 'portraitUpdatedAt', render: fmtTime },
    ]} />
    <Typography.Title level={5}>本场投递打断</Typography.Title>
    <Table<DeliveryInterruption> size="small" rowKey="traceId" pagination={false}
      dataSource={(interruptions.data?.recent ?? []).filter((row) => row.matchId === matchId)}
      locale={{ emptyText: '暂无打断记录' }} columns={[
        { title: 'Trace', dataIndex: 'traceId', render: (id: string) => <code>{id}</code> },
        { title: '时间', dataIndex: 'at', render: fmtTime },
      ]} />
  </ConsolePageShell>;
}
