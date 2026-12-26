import { useEffect, useState } from 'react';
import {
  Button,
  Card,
  Input,
  Modal,
  Popconfirm,
  Select,
  Space,
  Switch,
  Table,
  Tabs,
  Tag,
  message,
} from 'antd';
import {
  personaApi,
  type LifePoolItem,
  type PersonaFragment,
  type PersonaVersion,
} from '../api/persona';
import { useOperator } from '../api/operator';

const LP_CATEGORIES = [
  { value: 'watch_routine', label: '看球作息' },
  { value: 'gear', label: '球衣周边' },
  { value: 'pitch_life', label: '野球见闻' },
  { value: 'tactics_hobby', label: '战术数据' },
  { value: 'food_vibe', label: '看球吃喝' },
  { value: 'culture_rumor', label: '文化转会' },
];

export default function Persona() {
  const { isDirector } = useOperator();
  const [fragments, setFragments] = useState<PersonaFragment[]>([]);
  const [versions, setVersions] = useState<PersonaVersion[]>([]);
  const [lifePool, setLifePool] = useState<LifePoolItem[]>([]);
  const [loading, setLoading] = useState(false);

  const [editFrag, setEditFrag] = useState<PersonaFragment | null>(null);
  const [fragTitle, setFragTitle] = useState('');
  const [fragContent, setFragContent] = useState('');
  const [publishNote, setPublishNote] = useState('');
  const [publishOpen, setPublishOpen] = useState(false);

  const [newLpOpen, setNewLpOpen] = useState(false);
  const [newLpCat, setNewLpCat] = useState('watch_routine');
  const [newLpText, setNewLpText] = useState('');

  const loadAll = async () => {
    setLoading(true);
    try {
      const [f, v, lp] = await Promise.all([
        personaApi.listFragments(),
        personaApi.listVersions(),
        personaApi.listLifePool(),
      ]);
      setFragments(f.items ?? []);
      setVersions(v.items ?? []);
      setLifePool(lp.items ?? []);
    } catch (err) {
      message.error(err instanceof Error ? err.message : '加载人格配置失败');
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    void loadAll();
  }, []);

  const handleSaveFrag = async () => {
    if (!editFrag) return;
    try {
      await personaApi.updateFragment(editFrag.id, { title: fragTitle, content: fragContent });
      message.success('人格分片已保存为草稿');
      setEditFrag(null);
      await loadAll();
    } catch (err) {
      message.error(err instanceof Error ? err.message : '保存失败');
    }
  };

  const handlePublish = async () => {
    try {
      const res = await personaApi.publishVersion(publishNote);
      message.success(`已发布人格版本 v${res.version}`);
      setPublishOpen(false);
      setPublishNote('');
      await loadAll();
    } catch (err) {
      message.error(err instanceof Error ? err.message : '发布失败');
    }
  };

  const handleConsolidate = async () => {
    try {
      const rep = await personaApi.consolidateMemory();
      message.success(`记忆整合完成：扫描 ${rep.scanned}，沉底 ${rep.sunk}，去重 ${rep.deduplicated}`);
    } catch (err) {
      message.error(err instanceof Error ? err.message : '整合触发失败');
    }
  };

  return (
    <Space direction="vertical" size="middle" style={{ width: '100%' }}>
      <Card
        size="small"
        title="球球人格分片与足球迷生活池"
        extra={
          isDirector && (
            <Space>
              <Button onClick={() => void handleConsolidate()}>执行记忆整理</Button>
              <Button type="primary" onClick={() => setPublishOpen(true)}>发布新版本</Button>
            </Space>
          )
        }
      >
        <Tabs
          items={[
            {
              key: 'fragments',
              label: `人格分片 (${fragments.length})`,
              children: (
                <Table
                  rowKey="id"
                  size="small"
                  loading={loading}
                  pagination={false}
                  dataSource={fragments}
                  columns={[
                    { title: '段位', dataIndex: 'section', key: 'section', width: 130 },
                    { title: '标题', dataIndex: 'title', key: 'title', width: 180 },
                    { title: '内容', dataIndex: 'content', key: 'content' },
                    {
                      title: '状态',
                      dataIndex: 'status',
                      key: 'status',
                      width: 90,
                      render: (s: string) => <Tag color={s === 'published' ? 'green' : 'orange'}>{s}</Tag>,
                    },
                    { title: '版本', dataIndex: 'version', key: 'version', width: 70 },
                    {
                      title: '操作',
                      key: 'act',
                      width: 90,
                      render: (_, r) => (
                        <Button
                          size="small"
                          onClick={() => {
                            setEditFrag(r);
                            setFragTitle(r.title);
                            setFragContent(r.content);
                          }}
                        >
                          {isDirector ? '编辑' : '查看'}
                        </Button>
                      ),
                    },
                  ]}
                />
              ),
            },
            {
              key: 'lifepool',
              label: `足球迷生活池 (${lifePool.length})`,
              children: (
                <Space direction="vertical" style={{ width: '100%' }}>
                  {isDirector && (
                    <Button type="primary" onClick={() => setNewLpOpen(true)}>新增生活片段</Button>
                  )}
                  <Table
                    rowKey="id"
                    size="small"
                    loading={loading}
                    dataSource={lifePool}
                    pagination={{ pageSize: 15 }}
                    columns={[
                      { title: 'ID', dataIndex: 'id', key: 'id', width: 110 },
                      { title: '类别', dataIndex: 'category', key: 'category', width: 130, render: (c: string) => <Tag>{c}</Tag> },
                      { title: '内容', dataIndex: 'text', key: 'text' },
                      {
                        title: '启用',
                        dataIndex: 'enabled',
                        key: 'enabled',
                        width: 90,
                        render: (v: boolean, r) => (
                          <Switch
                            checked={v}
                            disabled={!isDirector}
                            onChange={async (checked) => {
                              await personaApi.updateLifePool(r.id, { enabled: checked });
                              await loadAll();
                            }}
                          />
                        ),
                      },
                    ]}
                  />
                </Space>
              ),
            },
            {
              key: 'versions',
              label: `发布历史 (${versions.length})`,
              children: (
                <Table
                  rowKey="version"
                  size="small"
                  dataSource={versions}
                  pagination={{ pageSize: 10 }}
                  columns={[
                    { title: '版本', dataIndex: 'version', key: 'version', width: 90, render: (v: number) => `v${v}` },
                    { title: '发布说明', dataIndex: 'note', key: 'note' },
                    { title: '发布人', dataIndex: 'publishedBy', key: 'publishedBy', width: 120 },
                    { title: '发布时间', dataIndex: 'publishedAt', key: 'publishedAt', width: 200 },
                    {
                      title: '操作',
                      key: 'act',
                      width: 100,
                      render: (_, r) =>
                        isDirector ? (
                          <Popconfirm
                            title={`确认回滚到 v${r.version}？`}
                            onConfirm={async () => {
                              await personaApi.rollbackVersion(r.version);
                              message.success(`已回滚至 v${r.version}`);
                              await loadAll();
                            }}
                          >
                            <Button size="small">回滚</Button>
                          </Popconfirm>
                        ) : null,
                    },
                  ]}
                />
              ),
            },
          ]}
        />
      </Card>

      <Modal
        open={Boolean(editFrag)}
        title={editFrag ? `人格分片 · ${editFrag.section}` : ''}
        onCancel={() => setEditFrag(null)}
        footer={
          isDirector
            ? [
                <Button key="c" onClick={() => setEditFrag(null)}>取消</Button>,
                <Button key="s" type="primary" onClick={() => void handleSaveFrag()}>保存草稿</Button>,
              ]
            : [<Button key="c" onClick={() => setEditFrag(null)}>关闭</Button>]
        }
      >
        <Space direction="vertical" style={{ width: '100%' }}>
          <Input value={fragTitle} readOnly={!isDirector} onChange={(e) => setFragTitle(e.target.value)} />
          <Input.TextArea rows={6} value={fragContent} readOnly={!isDirector} onChange={(e) => setFragContent(e.target.value)} />
        </Space>
      </Modal>

      <Modal
        open={publishOpen}
        title="发布人格新版本"
        onCancel={() => setPublishOpen(false)}
        onOk={() => void handlePublish()}
      >
        <Input
          placeholder="版本说明（可选）"
          value={publishNote}
          onChange={(e) => setPublishNote(e.target.value)}
        />
      </Modal>

      <Modal
        open={newLpOpen}
        title="新增足球迷生活片段（≤65字）"
        onCancel={() => setNewLpOpen(false)}
        onOk={async () => {
          try {
            await personaApi.createLifePool({ category: newLpCat, text: newLpText });
            message.success('已新增');
            setNewLpOpen(false);
            setNewLpText('');
            await loadAll();
          } catch (err) {
            message.error(err instanceof Error ? err.message : '新增失败');
          }
        }}
      >
        <Space direction="vertical" style={{ width: '100%' }}>
          <Select value={newLpCat} onChange={setNewLpCat} options={LP_CATEGORIES} style={{ width: '100%' }} />
          <Input.TextArea maxLength={65} showCount rows={3} value={newLpText} onChange={(e) => setNewLpText(e.target.value)} />
        </Space>
      </Modal>
    </Space>
  );
}
