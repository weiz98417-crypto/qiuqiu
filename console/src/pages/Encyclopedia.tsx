import { useEffect, useState } from 'react';
import {
  Button,
  Card,
  Col,
  Input,
  Modal,
  Popconfirm,
  Row,
  Select,
  Space,
  Statistic,
  Switch,
  Table,
  Tabs,
  Tag,
  Typography,
  message,
} from 'antd';
import {
  encyclopediaApi,
  type EncyclopediaDoc,
  type EncyclopediaStats,
  type NewsItem,
  type RSSFeed,
  type SearchResult,
} from '../api/encyclopedia';
import { useOperator } from '../api/operator';

const { Text } = Typography;

const CATEGORIES = [
  '', 'players', 'legends', 'clubs', 'national-teams', 'coaches',
  'competitions', 'classic-matches', 'worldcup', 'tactics', 'rules',
  'stadiums', 'rivalries', 'csl', 'women', 'awards', 'seasons',
  'football-cities', 'football-culture', 'gaming', 'fan-life',
];

export default function Encyclopedia() {
  const { isDirector } = useOperator();
  const [stats, setStats] = useState<EncyclopediaStats | null>(null);
  const [docs, setDocs] = useState<EncyclopediaDoc[]>([]);
  const [total, setTotal] = useState(0);
  const [loading, setLoading] = useState(false);
  const [q, setQ] = useState('');
  const [category, setCategory] = useState('');
  const [page, setPage] = useState(1);

  const [feeds, setFeeds] = useState<RSSFeed[]>([]);
  const [news, setNews] = useState<NewsItem[]>([]);
  const [fetchingRss, setFetchingRss] = useState(false);

  const [debugQuery, setDebugQuery] = useState('');
  const [debugResult, setDebugResult] = useState<SearchResult | null>(null);
  const [searching, setSearching] = useState(false);

  const [editorOpen, setEditorOpen] = useState(false);
  const [editingDoc, setEditingDoc] = useState<EncyclopediaDoc | null>(null);
  const [formSlug, setFormSlug] = useState('');
  const [formBody, setFormBody] = useState('');
  const [saving, setSaving] = useState(false);

  const loadAll = async (targetPage = page) => {
    setLoading(true);
    try {
      const [s, d, f, n] = await Promise.all([
        encyclopediaApi.stats(),
        encyclopediaApi.listDocs({ q, category, limit: 20, offset: (targetPage - 1) * 20 }),
        encyclopediaApi.listFeeds(),
        encyclopediaApi.listNews(30),
      ]);
      setStats(s);
      setDocs(d.items ?? []);
      setTotal(d.total ?? 0);
      setFeeds(f.items ?? []);
      setNews(n.items ?? []);
    } catch (err) {
      message.error(err instanceof Error ? err.message : '加载百科数据失败');
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    void loadAll(1);
    setPage(1);
  }, [category]);

  const openEdit = async (doc: EncyclopediaDoc) => {
    try {
      const full = await encyclopediaApi.getDoc(doc.id);
      setEditingDoc(full);
      setFormSlug(full.slug);
      setFormBody(full.body ?? '');
      setEditorOpen(true);
    } catch (err) {
      message.error(err instanceof Error ? err.message : '读取文档失败');
    }
  };

  const openCreate = () => {
    setEditingDoc(null);
    setFormSlug('');
    setFormBody('---\ntitle: \ndoc_type: history\nleague: \ntags: []\n---\n\n');
    setEditorOpen(true);
  };

  const handleSave = async () => {
    setSaving(true);
    try {
      if (editingDoc) {
        await encyclopediaApi.updateDoc(editingDoc.id, formBody);
        message.success('文档已更新并重嵌');
      } else {
        await encyclopediaApi.createDoc({ slug: formSlug, body: formBody });
        message.success('文档已创建并入库');
      }
      setEditorOpen(false);
      await loadAll(page);
    } catch (err) {
      message.error(err instanceof Error ? err.message : '保存失败');
    } finally {
      setSaving(false);
    }
  };

  const handleDelete = async (id: number) => {
    try {
      await encyclopediaApi.deleteDoc(id);
      message.success('已软删除');
      await loadAll(page);
    } catch (err) {
      message.error(err instanceof Error ? err.message : '删除失败');
    }
  };

  const handleDebugSearch = async () => {
    if (!debugQuery.trim()) return;
    setSearching(true);
    try {
      setDebugResult(await encyclopediaApi.search(debugQuery.trim(), 4));
    } catch (err) {
      message.error(err instanceof Error ? err.message : '检索失败');
    } finally {
      setSearching(false);
    }
  };

  const handleFetchRss = async () => {
    setFetchingRss(true);
    try {
      const rep = await encyclopediaApi.fetchFeeds();
      message.success(`抓取完成：新增 ${rep.inserted} 条，跳过 ${rep.skipped} 条`);
      await loadAll(page);
    } catch (err) {
      message.error(err instanceof Error ? err.message : 'RSS 抓取失败');
    } finally {
      setFetchingRss(false);
    }
  };

  const handleToggleWebSearch = async (checked: boolean) => {
    try {
      const res = await encyclopediaApi.updateSettings(checked);
      setStats((prev) => (prev ? { ...prev, webSearchEnabled: res.webSearchEnabled } : prev));
      message.success(res.webSearchEnabled ? '已开启日常/非赛中联网兜底' : '已关闭联网兜底');
    } catch (err) {
      message.error(err instanceof Error ? err.message : '更新开关失败');
    }
  };

  return (
    <Space direction="vertical" size="middle" style={{ width: '100%' }}>
      <Row gutter={16}>
        <Col span={4}><Card size="small"><Statistic title="百科文档" value={stats?.docs ?? 0} /></Card></Col>
        <Col span={4}><Card size="small"><Statistic title="切片总数" value={stats?.chunks ?? 0} /></Card></Col>
        <Col span={4}><Card size="small"><Statistic title="已向量化" value={stats?.embeddedChunks ?? 0} /></Card></Col>
        <Col span={4}><Card size="small"><Statistic title="足球实体" value={stats?.entities ?? 0} /></Card></Col>
        <Col span={4}><Card size="small"><Statistic title="近30天新闻" value={stats?.news ?? 0} /></Card></Col>
        <Col span={4}>
          <Card size="small">
            <div style={{ marginBottom: 6 }}><Text type="secondary">非赛中联网兜底</Text></div>
            <Switch
              checked={Boolean(stats?.webSearchEnabled)}
              disabled={!isDirector}
              onChange={handleToggleWebSearch}
              checkedChildren="开"
              unCheckedChildren="关"
            />
          </Card>
        </Col>
      </Row>

      <Tabs
        items={[
          {
            key: 'docs',
            label: '百科语料',
            children: (
              <Space direction="vertical" size="middle" style={{ width: '100%' }}>
                <Space wrap>
                  <Input.Search
                    placeholder="按标题或路径搜索"
                    value={q}
                    onChange={(e) => setQ(e.target.value)}
                    onSearch={() => { setPage(1); void loadAll(1); }}
                    style={{ width: 260 }}
                    allowClear
                  />
                  <Select
                    value={category}
                    onChange={setCategory}
                    style={{ width: 180 }}
                    options={CATEGORIES.map((c) => ({ value: c, label: c || '全部分类' }))}
                  />
                  {isDirector && <Button type="primary" onClick={openCreate}>新建文档</Button>}
                </Space>
                <Table
                  rowKey="id"
                  size="small"
                  loading={loading}
                  dataSource={docs}
                  pagination={{
                    current: page,
                    pageSize: 20,
                    total,
                    onChange: (p) => { setPage(p); void loadAll(p); },
                  }}
                  columns={[
                    { title: '标题', dataIndex: 'title', key: 'title' },
                    { title: '分类', dataIndex: 'category', key: 'category', width: 130, render: (v: string) => <Tag>{v}</Tag> },
                    { title: '联赛', dataIndex: 'league', key: 'league', width: 90 },
                    { title: '切片', dataIndex: 'chunkCount', key: 'chunkCount', width: 70 },
                    { title: '路径', dataIndex: 'slug', key: 'slug', ellipsis: true },
                    {
                      title: '操作',
                      key: 'actions',
                      width: 150,
                      render: (_, record) => (
                        <Space>
                          <Button size="small" onClick={() => void openEdit(record)}>{isDirector ? '编辑' : '查看'}</Button>
                          {isDirector && (
                            <Popconfirm title="确认软删除该文档？" onConfirm={() => void handleDelete(record.id)}>
                              <Button size="small" danger>删除</Button>
                            </Popconfirm>
                          )}
                        </Space>
                      ),
                    },
                  ]}
                />
              </Space>
            ),
          },
          {
            key: 'search',
            label: '检索验证',
            children: (
              <Space direction="vertical" size="middle" style={{ width: '100%' }}>
                <Input.Search
                  placeholder="输入足球问题验证混合召回 + Qwen3 精排"
                  enterButton="检索"
                  loading={searching}
                  value={debugQuery}
                  onChange={(e) => setDebugQuery(e.target.value)}
                  onSearch={() => void handleDebugSearch()}
                />
                {debugResult && (
                  <Space direction="vertical" style={{ width: '100%' }}>
                    <Space>
                      <Tag color={debugResult.rerankUsed ? 'blue' : 'default'}>
                        {debugResult.rerankUsed ? 'Qwen3-Reranker' : 'RRF 排序'}
                      </Tag>
                      {debugResult.degraded && <Tag color="orange">降级：{debugResult.degradeReason}</Tag>}
                      {debugResult.noMatch && <Tag color="red">无命中</Tag>}
                    </Space>
                    {debugResult.hits.map((h, i) => (
                      <Card key={i} size="small" title={`#${i + 1} ${h.titlePath}`} extra={<Tag>{h.finalScore.toFixed(3)}</Tag>}>
                        {h.contextPrefix && <div style={{ marginBottom: 4 }}><Text type="secondary">{h.contextPrefix}</Text></div>}
                        <div>{h.body}</div>
                      </Card>
                    ))}
                  </Space>
                )}
              </Space>
            ),
          },
          {
            key: 'rss',
            label: 'RSS 新闻流',
            children: (
              <Space direction="vertical" size="middle" style={{ width: '100%' }}>
                {isDirector && (
                  <Button type="primary" loading={fetchingRss} onClick={() => void handleFetchRss()}>
                    立即抓取启用源
                  </Button>
                )}
                <Table
                  rowKey="id"
                  size="small"
                  pagination={false}
                  dataSource={feeds}
                  columns={[
                    { title: '源名称', dataIndex: 'name', key: 'name' },
                    { title: '地址', dataIndex: 'url', key: 'url', ellipsis: true },
                    {
                      title: '状态',
                      dataIndex: 'lastStatus',
                      key: 'lastStatus',
                      width: 100,
                      render: (s: string) => s ? <Tag color={s === 'ok' ? 'green' : 'red'}>{s}</Tag> : '-',
                    },
                    {
                      title: '启用',
                      dataIndex: 'enabled',
                      key: 'enabled',
                      width: 90,
                      render: (v: boolean, rec) => (
                        <Switch
                          checked={v}
                          disabled={!isDirector}
                          onChange={async (checked) => {
                            await encyclopediaApi.toggleFeed(rec.id, checked);
                            await loadAll(page);
                          }}
                        />
                      ),
                    },
                  ]}
                />
                <Table
                  rowKey="id"
                  size="small"
                  dataSource={news}
                  pagination={{ pageSize: 10 }}
                  columns={[
                    { title: '源', dataIndex: 'sourceFeed', key: 'sourceFeed', width: 130 },
                    { title: '标题', dataIndex: 'title', key: 'title', width: 260 },
                    { title: '中文摘要', dataIndex: 'summaryZh', key: 'summaryZh' },
                    { title: '发布时间', dataIndex: 'publishedAt', key: 'publishedAt', width: 180 },
                  ]}
                />
              </Space>
            ),
          },
        ]}
      />

      <Modal
        open={editorOpen}
        title={editingDoc ? `编辑：${editingDoc.title}` : '新建百科文档'}
        width={760}
        onCancel={() => setEditorOpen(false)}
        footer={
          isDirector
            ? [
                <Button key="cancel" onClick={() => setEditorOpen(false)}>取消</Button>,
                <Button key="save" type="primary" loading={saving} onClick={() => void handleSave()}>保存并重嵌</Button>,
              ]
            : [<Button key="close" onClick={() => setEditorOpen(false)}>关闭</Button>]
        }
      >
        <Space direction="vertical" style={{ width: '100%' }}>
          {!editingDoc && (
            <Input
              placeholder="路径标识，例如 tactics/高位压迫新解"
              value={formSlug}
              onChange={(e) => setFormSlug(e.target.value)}
            />
          )}
          <Input.TextArea
            rows={16}
            value={formBody}
            readOnly={!isDirector}
            onChange={(e) => setFormBody(e.target.value)}
            style={{ fontFamily: 'monospace' }}
          />
        </Space>
      </Modal>
    </Space>
  );
}
