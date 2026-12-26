import { useState } from 'react';
import { App as AntApp, Button, Card, Collapse, ConfigProvider, Form, Input, Space, Typography } from 'antd';
import { ApiError, clearToken, login, setToken, api } from '../api/client';
import PasswordChangeModal from './PasswordChangeModal';
import './LoginPage.css';

const { Title, Paragraph, Text } = Typography;

interface LoginPageProps {
  // 登录失败原因（如 401 被全局登出后的回跳提示）。
  message?: string;
  onAuthenticated: () => void;
}

// 登录页（ADR-0010 task 2.1/2.4）：人类通道走用户名+密码；个人令牌粘贴
// 保留为「高级」页签，供 evals 与脚本使用。登录页的冷蓝色仅在此作用域
// 使用，与用户指定的运营工作室底图匹配。
export default function LoginPage({ message, onAuthenticated }: LoginPageProps) {
  const { message: messageApi } = AntApp.useApp();
  const [form] = Form.useForm();
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState(message ?? '');
  const [forceChange, setForceChange] = useState(false);
  const [machineToken, setMachineToken] = useState('');
  const [machineChecking, setMachineChecking] = useState(false);
  const [machineError, setMachineError] = useState('');

  const submit = async (values: { username: string; password: string }) => {
    setSubmitting(true);
    setError('');
    try {
      const result = await login(values.username.trim(), values.password);
      if (result.passwordChangeRequired) {
        // 首登强制改密：改完才算进入（task 2.3）。
        setForceChange(true);
        return;
      }
      onAuthenticated();
    } catch (err) {
      if (err instanceof ApiError && err.status === 401) {
        setError('用户名或密码不正确');
      } else {
        setError(`登录失败：${err instanceof Error ? err.message : String(err)}`);
      }
    } finally {
      setSubmitting(false);
    }
  };

  // 机令牌路径（原 TokenGate 逻辑原样保留）。
  const validateMachineToken = async () => {
    const candidate = machineToken.trim();
    if (!candidate) {
      setMachineError('请输入运营员令牌');
      return;
    }
    setMachineChecking(true);
    setMachineError('');
    setToken(candidate);
    try {
      await api('/api/console/overview', { skipAuthRedirect: true });
      onAuthenticated();
    } catch (err) {
      if (err instanceof ApiError && err.status === 401) {
        clearToken();
        setMachineError('运营员令牌不正确');
        messageApi.error('运营员令牌不正确');
      } else if (err instanceof ApiError && err.status === 403) {
        onAuthenticated();
        return;
      } else {
        setMachineError(`校验失败：${err instanceof Error ? err.message : String(err)}`);
      }
    } finally {
      setMachineChecking(false);
    }
  };

  return (
    <ConfigProvider
      theme={{
        token: {
          colorPrimary: '#86C8FF',
          colorPrimaryHover: '#ACDAFE',
          colorPrimaryActive: '#62AFF1',
          colorText: '#EDF4FF',
          colorTextSecondary: '#BACBE1',
          colorTextPlaceholder: '#8FA7C4',
          colorBgContainer: '#102640',
          colorBorder: '#426184',
          colorError: '#FFABA6',
          controlHeight: 46,
          borderRadius: 8,
        },
        components: {
          Button: { primaryColor: '#081B31', primaryShadow: 'none', fontWeight: 600 },
          Input: { activeShadow: '0 0 0 3px rgba(134, 200, 255, 0.16)' },
        },
      }}
    >
    <div className="console-login-shell">
      <header className="console-login-wordmark">
        <span className="console-login-brand-light" aria-hidden="true" />
        <span className="console-login-brand-name">球球 QIUQIU</span>
        <span className="console-login-brand-label">运营管理台</span>
      </header>
      <main className="console-login-main">
        <Card
          data-testid="login-page"
          className="console-login-card"
        >
          <div className="console-login-card-heading">
            <Text className="console-login-eyebrow">QIUQIU · OPERATIONS</Text>
            <Title level={2}>欢迎回来</Title>
            <Paragraph type="secondary">登录球球运营台，继续照看每一场比赛。</Paragraph>
          </div>
          <Space direction="vertical" style={{ width: '100%' }} size="middle">
            {error ? (
              <Text type="danger" data-testid="login-error">
                {error}
              </Text>
            ) : null}
            <Form form={form} layout="vertical" requiredMark={false} onFinish={submit}>
              <Form.Item name="username" label="用户名" rules={[{ required: true, message: '请输入用户名' }]}>
                <Input aria-label="用户名" placeholder="运营员用户名" autoComplete="username" />
              </Form.Item>
              <Form.Item name="password" label="密码" rules={[{ required: true, message: '请输入密码' }]}>
                <Input.Password aria-label="密码" placeholder="密码" autoComplete="current-password" />
              </Form.Item>
              <Button type="primary" htmlType="submit" block loading={submitting}>
                登录
              </Button>
            </Form>
          </Space>
          <Paragraph className="console-login-account-note" type="secondary">
            账号由导演创建，首次登录请按提示修改密码。
          </Paragraph>
          <Collapse
            className="console-login-advanced"
            ghost
            items={[
              {
                key: 'machine',
                label: <Text type="secondary">高级：使用运营员个人令牌</Text>,
                children: (
                  <Space direction="vertical" style={{ width: '100%' }} size="small">
                    <Paragraph type="secondary" style={{ marginBottom: 0 }}>
                      供脚本与评测使用的机器通道：粘贴个人令牌，行为与令牌录入一致。
                    </Paragraph>
                    {machineError ? (
                      <Text type="danger" data-testid="token-error">
                        {machineError}
                      </Text>
                    ) : null}
                    <Input.Password
                      aria-label="运营员令牌"
                      placeholder="粘贴运营员个人令牌"
                      value={machineToken}
                      onChange={(event) => setMachineToken(event.target.value)}
                    />
                    <Button block loading={machineChecking} onClick={validateMachineToken}>
                      保存并验证
                    </Button>
                  </Space>
                ),
              },
            ]}
          />
        </Card>
      </main>
      <footer className="console-login-copyright">© 2026 QiuQiu · 内部运营环境</footer>
      <PasswordChangeModal
        open={forceChange}
        forced
        onClose={() => {}}
        onChanged={() => {
          setForceChange(false);
          onAuthenticated();
        }}
      />
    </div>
    </ConfigProvider>
  );
}
