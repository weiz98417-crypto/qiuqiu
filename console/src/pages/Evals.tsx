import { useEffect, useState } from 'react';
import { Button, Card, Drawer, Space, Table, Tag, message } from 'antd';
import { encyclopediaApi, type EvalRun } from '../api/encyclopedia';
import { useOperator } from '../api/operator';

export default function Evals() {
  const { isDirector } = useOperator();
  const [runs, setRuns] = useState<EvalRun[]>([]);
  const [loading, setLoading] = useState(false);
  const [triggering, setTriggering] = useState(false);
  const [selected, setSelected] = useState<EvalRun | null>(null);

  const load = async () => {
    setLoading(true);
    try {
      const res = await encyclopediaApi.listEvals();
      setRuns(res.items ?? []);
    } catch (err) {
      message.error(err instanceof Error ? err.message : '读取评测记录失败');
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    void load();
  }, []);

  const handleRunSmoke = async () => {
    setTriggering(true);
    try {
      const run = await encyclopediaApi.triggerEval('encyclopedia-smoke');
      message.success(`评测完成：hit@4 ${(run.hitAt4 * 100).toFixed(1)}%`);
      await load();
    } catch (err) {
      message.error(err instanceof Error ? err.message : '触发评测失败');
    } finally {
      setTriggering(false);
    }
  };

  return (
    <Space direction="vertical" size="middle" style={{ width: '100%' }}>
      <Card
        size="small"
        title="足球百科与检索评测看板"
        extra={
          isDirector && (
            <Button type="primary" loading={triggering} onClick={() => void handleRunSmoke()}>
              运行检索冒烟评测
            </Button>
          )
        }
      >
        <Table
          rowKey="id"
          size="small"
          loading={loading}
          dataSource={runs}
          pagination={{ pageSize: 15 }}
          columns={[
            { title: '批次 ID', dataIndex: 'id', key: 'id', width: 220 },
            { title: '评测套件', dataIndex: 'suite', key: 'suite', width: 170 },
            {
              title: '结果',
              dataIndex: 'status',
              key: 'status',
              width: 90,
              render: (s: EvalRun['status']) => (
                <Tag color={s === 'passed' ? 'green' : s === 'failed' ? 'red' : 'blue'}>{s}</Tag>
              ),
            },
            {
              title: '通过 / 总题数',
              key: 'ratio',
              width: 120,
              render: (_, r) => `${r.passed} / ${r.total}`,
            },
            {
              title: 'hit@4',
              dataIndex: 'hitAt4',
              key: 'hitAt4',
              width: 100,
              render: (v: number) => `${(v * 100).toFixed(2)}%`,
            },
            {
              title: 'MRR',
              dataIndex: 'mrr',
              key: 'mrr',
              width: 90,
              render: (v: number) => v.toFixed(3),
            },
            { title: '触发方', dataIndex: 'triggeredBy', key: 'triggeredBy', width: 100 },
            { title: '时间', dataIndex: 'createdAt', key: 'createdAt' },
            {
              title: '详情',
              key: 'detail',
              width: 80,
              render: (_, r) => <Button size="small" onClick={() => setSelected(r)}>查看</Button>,
            },
          ]}
        />
      </Card>

      <Drawer
        open={Boolean(selected)}
        title={selected ? `评测详情 · ${selected.id}` : ''}
        width={640}
        onClose={() => setSelected(null)}
      >
        {selected && (
          <pre style={{ whiteSpace: 'pre-wrap', fontSize: 12 }}>
            {JSON.stringify(selected.details, null, 2)}
          </pre>
        )}
      </Drawer>
    </Space>
  );
}
