import { useState } from 'react';
import { Breadcrumb, Button, ConfigProvider, Layout, Menu, Space, Typography, theme as antdTheme } from 'antd';
import { Outlet, Link as RouterLink, useLocation } from 'react-router-dom';
import { clearToken, logout } from '../api/client';
import { useOperator } from '../api/operator';
import PasswordChangeModal from './PasswordChangeModal';
import './ConsoleLayout.css';

const { Header, Sider, Content } = Layout;
const { Text } = Typography;

const NAV_ITEMS = [
  { key: '/console', label: '全局概览' },
  { key: '/console/threads', label: '话题台账' },
  { key: '/console/citations', label: '引用审计' },
  // 知识策展台（knowledge-curation-console）：条目 DB 化后的运营编辑面。
  { key: '/console/knowledge', label: '知识条目' },
  { key: '/console/encyclopedia', label: '足球百科' },
  { key: '/console/evals', label: '评测看板' },
  { key: '/console/persona', label: '人格与生活池' },
  // 实时运营面之观测流（operations-live-stream）：/ws/ops 只读旁路。
  { key: '/console/live', label: '直播监听' },
  // 指标观测面（operations-metrics-stack）：内嵌 Grafana 运营面板。
  { key: '/console/observation', label: '观测' },
  { key: '/console/recovery', label: '领域恢复' },
  { key: '/console/operators', label: '运营员' },
];

function ConsoleLayout({ onLogout }: { onLogout: () => void }) {
  const location = useLocation();
  const { token: antToken } = antdTheme.useToken();
  const { operator } = useOperator();
  // ADR-0010 task 2.3：自助改密入口（首登强制改密走登录页的 forced 弹窗）。
  const [passwordModalOpen, setPasswordModalOpen] = useState(false);
  // 新版导演页默认接 test 比赛老页面同款默认；在比赛层浏览时跟随当前比赛。
  const pathParts = location.pathname.split('/').filter(Boolean);
  const liveMatchId = pathParts[1] === 'match' ? pathParts[2] ?? '' : 'test';

  // 精确匹配优先于前缀匹配：否则 '/console' 作为首项会以 startsWith 抢走
  // 全部 '/console/*' 子路径（threads/citations/live 的高亮都会错位）。
  const selectedKey =
    NAV_ITEMS.find((item) => location.pathname === item.key)?.key ??
    NAV_ITEMS.find((item) => location.pathname.startsWith(`${item.key}/`))?.key ??
    '/console';
  const onMatchLayer = location.pathname.startsWith('/console/match/');
  const onDirector = /^\/console\/match\/[^/]+\/director\/?$/.test(location.pathname);

  const crumbs: { title: React.ReactNode }[] = [{ title: <RouterLink to="/console">运营台</RouterLink> }];
  if (onMatchLayer) {
    const parts = location.pathname.split('/').filter(Boolean); // console, match, :id, user, :uid
    const matchId = parts[2] ?? '';
    crumbs.push({ title: <RouterLink to={`/console/match/${encodeURIComponent(matchId)}/director`}>比赛 {matchId}</RouterLink> });
    if (parts[3] === 'user') {
      crumbs.push({ title: `用户 ${parts[4] ?? ''}` });
    }
  } else {
    const item = NAV_ITEMS.find((nav) => nav.key === selectedKey);
    if (item) crumbs.push({ title: item.label });
  }

  return (
    onDirector ? <ConfigProvider theme={{ inherit: false, algorithm: antdTheme.defaultAlgorithm, token: { colorPrimary: '#315ed1', colorBgBase: '#ffffff', colorTextBase: '#25334b', colorBorder: '#d9e3f3', borderRadius: 8 } }}>
      <Outlet />
    </ConfigProvider> :
    <Layout className="console-workspace" style={{ minHeight: '100vh' }}>
      <Sider width={208} breakpoint="lg" collapsedWidth="0" style={{ borderRight: `1px solid ${antToken.colorBorder}` }}>
        <div style={{ height: 56, display: 'flex', alignItems: 'center', padding: '0 20px' }}>
          <Text strong style={{ fontSize: 16, letterSpacing: 1 }}>
            <span style={{ color: antToken.colorPrimary }}>●</span> QiuQiu 运营台
          </Text>
        </div>
        <Menu
          mode="inline"
          selectedKeys={[selectedKey]}
          items={[
            ...NAV_ITEMS.map((item) => ({
              key: item.key,
              label: <RouterLink to={item.key}>{item.label}</RouterLink>,
            })),
            { type: 'divider' as const },
            {
              // 实战导演页（ADR-0013：operator.html 已退役，此处是唯一实时运营面）。
              key: 'director',
              label: <RouterLink to={`/console/match/${liveMatchId ?? ''}/director`}>实战导演</RouterLink>,
            },
          ]}
        />
      </Sider>
      <Layout style={{ minWidth: 0 }}>
        <Header
          style={{
            height: 56,
            lineHeight: '56px',
            padding: '0 24px',
            display: 'flex',
            alignItems: 'center',
            justifyContent: 'space-between',
            borderBottom: `1px solid ${antToken.colorBorder}`,
          }}
        >
          <Breadcrumb items={crumbs} />
          <Space size="middle">
            {/* ADR-0010 task 2.2：姓名由 OperatorProvider 单源提供（JWT claims
                即时上屏，whoami 校准）；机令牌会话由 whoami 填充。 */}
            <Text type="secondary" data-testid="operator-name">
              {operator?.name ?? '运营员'}
            </Text>
            <Button size="small" onClick={() => setPasswordModalOpen(true)}>
              修改密码
            </Button>
            <Button
              size="small"
              onClick={async () => {
                // ADR-0010 task 2.2：吊销当前设备刷新令牌；onLogout 切回登录页。
                await logout();
                clearToken();
                onLogout();
              }}
            >
              退出
            </Button>
          </Space>
        </Header>
        <Content style={{ padding: 24, minWidth: 0 }}>
          <Outlet />
        </Content>
      </Layout>
      <PasswordChangeModal
        open={passwordModalOpen}
        onClose={() => setPasswordModalOpen(false)}
        onChanged={() => setPasswordModalOpen(false)}
      />
    </Layout>
  );
}

export default ConsoleLayout;
