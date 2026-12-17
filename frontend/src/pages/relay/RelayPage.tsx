import {
  ThunderboltFilled,
  ApiOutlined,
  BranchesOutlined,
  GlobalOutlined,
  CloudServerOutlined,
  CopyOutlined,
  SafetyCertificateOutlined,
  SettingOutlined,
  ReloadOutlined,
  CheckCircleFilled,
  LockOutlined,
  UserOutlined,
} from '@ant-design/icons';
import { useEffect, useRef, useState } from 'react';
import { useLocation, useNavigate } from 'react-router';
import { RELAY_SECTIONS, relaySection } from '@/routes/relaySections';
import { useTheme } from '@/hooks/useTheme';
import AppSidebar from '@/layouts/AppSidebar';
import { setMessageInstance } from '@/utils/messageBus';
import {
  ConfigProvider,
  Layout,
  message,
  Alert,
  Button,
  Card,
  Form,
  Input,
  InputNumber,
  Radio,
  Select,
  QRCode,
  Popover,
  Space,
  Typography,
  theme,
} from 'antd';
import Royal from './Royal';
import { useQualitySetting } from './QualitySwitch';
import { countries } from './countries';
import CountrySelect from './CountrySelect';
import { HttpUtil } from '@/utils';
import './relay.css';
import RelayManager from './RelayManager';
import StudioNet, { type SubscriptionDraft } from './StudioNet';
import CopyLink from './CopyLink';
import { shareNode, type RelayNode } from './share';
import IPTypeTag, { IPTypeSelect } from './IPTypeTag';
import {
  parseProxy,
  proxyIPType,
  royalGateway,
  royalSession,
  type IPChoice,
  type IPType,
} from './parse';

type Result = RelayNode & { running: boolean; ip_type?: IPType };

export default function RelayPage() {
  const { isDark, isUltra, antdThemeConfig } = useTheme();
  const [api, holder] = message.useMessage();
  useEffect(() => {
    setMessageInstance(api);
  }, [api]);
  return (
    <ConfigProvider theme={antdThemeConfig}>
      {holder}
      <Layout
        className={['relay-shell', isDark && 'is-dark', isUltra && 'is-ultra']
          .filter(Boolean)
          .join(' ')}
      >
        <AppSidebar />
        <Layout className="content-shell">
          <Layout.Content id="content-layout" className="content-area">
            <RelayContent />
          </Layout.Content>
        </Layout>
      </Layout>
    </ConfigProvider>
  );
}

export function RelayContent() {
  const { hash } = useLocation();
  const navigate = useNavigate();
  const section = relaySection(hash);
  const creating = section.path === '/relay#create';
  const subscriptionDraft = useRef<SubscriptionDraft>({});
  const [form] = Form.useForm();
  const [testing, setTesting] = useState(false);
  const qualitySetting = useQualitySetting();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [result, setResult] = useState<Result | null>(null);
  const { token } = theme.useToken();
  const label = Form.useWatch('label', form);
  const host = Form.useWatch('host', form);
  const port = Form.useWatch('port', form);
  const username = Form.useWatch('username', form);
  const password = Form.useWatch('password', form);
  const [manualType, setManualType] = useState<IPChoice>();
  const detected = password ? proxyIPType({ host, port, username }) : undefined;
  const ipType = manualType ?? detected;
  const protocol = Form.useWatch('protocol', form);
  const inbound = Form.useWatch('inbound', form);
  const [provider, setProvider] = useState('auto');
  const direct = protocol === 'direct';
  const [entry, setEntry] = useState('');
  const [manualServer, setServer] = useState<string>();
  const server = manualServer ?? (entry || window.location.hostname);
  const share = result ? shareNode(result, server) : null;
  const [parsed, setParsed] = useState(false);
  const importedCountry = useRef(false);
  if (!creating && result) setResult(null);
  function reset() {
    form.resetFields();
    setProvider('auto');
    setManualType(undefined);
    setParsed(false);
    setResult(null);
    setError('');
  }
  function fill(raw: string) {
    // Remount the password input so a previous reveal cannot expose the new value.
    form.resetFields(['password']);
    setError('');
    const proxy = parseProxy(raw, setError);
    setManualType(undefined);
    setParsed(Boolean(proxy));
    form.setFieldsValue(proxy || { host: '', port: null, username: '', password: '' });
    if (proxy && /^http:\/\//i.test(raw.trim())) form.setFieldValue('protocol', 'http');
    const code =
      provider !== 'generic' && proxy?.protocol
        ? /(?:^|_)country-([a-z]{2})(?:_|$)/i.exec(proxy.password)?.[1].toUpperCase()
        : undefined;
    const country = countries.find((item) => item.value === code);
    // Clear a previous import's country, but keep a manually selected country.
    if (country || importedCountry.current) form.setFieldValue('country', country?.value);
    importedCountry.current = Boolean(country);
    setResult(null);
  }
  async function create(data: Record<string, unknown>) {
    if (busy || testing) return;
    if (
      !direct &&
      provider === 'iproyal' &&
      (!royalGateway(String(data.host), Number(data.port)) ||
        (String(data.password).includes('_session-') && !royalSession(String(data.password))))
    ) {
      setError(
        'IPRoyal 动态住宅请使用 geo.iproyal.com:12321。会话号可省略，填写时需为 8 位字母或数字。',
      );
      return;
    }
    setBusy(true);
    setResult(null);
    setError('');
    try {
      const request = direct
        ? { protocol: 'direct', inbound, label: '服务器直连' }
        : {
            ...data,
            ...(provider === 'auto' ? {} : { provider }),
            ...(manualType && { ip_type: manualType }),
            inbound,
          };
      const msg = await HttpUtil.post<Result>('/panel/api/xray/relay', request, { silent: true });
      if (!msg.success || !msg.obj) setError(msg.msg || '创建失败');
      else {
        setParsed(false);
        form.resetFields();
        form.setFieldValue('inbound', inbound);
        setProvider('auto');
        setManualType(undefined);
        if (manualServer === undefined) {
          const saved = await HttpUtil.post<{ Entry: string }>(
            '/panel/api/xray/studio',
            { Action: '' },
            { silent: true },
          );
          if (saved.success && saved.obj?.Entry) setEntry(saved.obj.Entry);
        }
        setResult({ ...msg.obj, label: String(request.label), protocol: String(request.protocol) });
      }
    } finally {
      setBusy(false);
    }
  }
  const steps = [
    {
      icon: <ApiOutlined aria-hidden />,
      name: '本机入站',
      value: direct ? '服务器直连' : label || '等待填写标签',
      detail: (inbound === 'shadowsocks' ? 'SS' : 'VLESS') + ' · 自动分配 TCP 端口',
    },
    {
      icon: <BranchesOutlined aria-hidden />,
      name: '路由绑定',
      value: direct ? 'in-server-direct' : label ? 'in-relay-' + label : '按入站标签匹配',
      detail: direct ? 'direct' : label ? 'relay-' + label : '自动关联专属出站',
    },
    {
      icon: <GlobalOutlined aria-hidden />,
      name: direct ? '直连出站' : '上游代理',
      value: direct
        ? '服务器本机出口'
        : host
          ? (host.includes(':') ? '[' + host + ']' : host) + (port ? ':' + port : '')
          : '等待填写代理地址',
      detail: direct ? '不经过上游代理' : protocol === 'http' ? 'HTTP' : 'SOCKS5',
    },
  ];
  return (
    <div
      className="relay-page"
      style={
        {
          color: token.colorText,
          '--rl-border': token.colorBorderSecondary,
          '--rl-muted': token.colorTextSecondary,
          '--rl-fill': token.colorFillQuaternary,
          '--rl-blue': token.colorPrimaryText,
        } as React.CSSProperties
      }
    >
      <div className="rl-bar">
        <h1>
          <ThunderboltFilled aria-hidden style={{ color: '#f6b63d' }} />
          一键中转
        </h1>
        <Space wrap>
          {RELAY_SECTIONS.filter((item) => item !== section).map(({ path, icon: Icon, title }) => (
            <Button
              key={path}
              icon={<Icon aria-hidden />}
              disabled={busy || testing}
              onClick={() => navigate(path)}
            >
              {title}
            </Button>
          ))}
          {creating && (
            <Button
              type="text"
              disabled={busy || testing}
              icon={<ReloadOutlined aria-hidden />}
              onClick={reset}
            >
              重置
            </Button>
          )}
        </Space>
      </div>
      {section.path === '/relay#nodes' && (
        <RelayManager
          qualitySetting={qualitySetting}
          server={server}
          setServer={setServer}
          onEntry={setEntry}
        />
      )}
      {section.path === '/relay#subscription' && (
        <StudioNet draftRef={subscriptionDraft} onEntry={setEntry} />
      )}
      <div className="rl-grid" style={creating ? undefined : { display: 'none' }}>
        <Card
          title={
            <Space>
              <SettingOutlined aria-hidden />
              中转配置
            </Space>
          }
        >
          <Form
            form={form}
            layout="vertical"
            requiredMark={false}
            onFinish={create}
            onValuesChange={(changed) => {
              if ('country' in changed) importedCountry.current = false;
              setResult(null);
              setError('');
              setParsed(false);
            }}
            initialValues={{ inbound: 'vless', protocol: 'socks' }}
            disabled={busy || testing}
            autoComplete="off"
          >
            <Form.Item
              label="入站协议"
              name="inbound"
              extra={
                inbound === 'shadowsocks'
                  ? 'SS 仅支持 TCP。同步到软路由需「StudioNet 手机管理」v1.0.9 或更高版本。'
                  : undefined
              }
            >
              <Radio.Group
                optionType="button"
                buttonStyle="solid"
                options={[
                  { label: 'VLESS（默认）', value: 'vless' },
                  { label: 'Shadowsocks（SS）', value: 'shadowsocks' },
                ]}
              />
            </Form.Item>
            <div className="rl-pair">
              {direct ? (
                <Form.Item label="节点名称" htmlFor="direct-name">
                  <Input id="direct-name" value="服务器直连" readOnly />
                </Form.Item>
              ) : (
                <Form.Item
                  label="中转标签"
                  name="label"
                  rules={[
                    {
                      required: true,
                      pattern: /^[\p{L}\p{N}_.-]{1,64}$/u,
                      message: '请输入 1 至 64 个文字、数字、点、短横线或下划线',
                    },
                  ]}
                >
                  <Input placeholder="例如 东京-01" />
                </Form.Item>
              )}
              <Form.Item label="出站方式" name="protocol">
                <Radio.Group
                  optionType="button"
                  buttonStyle="solid"
                  options={[
                    { label: 'SOCKS5', value: 'socks' },
                    { label: 'HTTP', value: 'http' },
                    { label: '服务器直连', value: 'direct' },
                  ]}
                />
              </Form.Item>
            </div>
            {!direct && (
              <>
                <div className="rl-import">
                  <label htmlFor="relay-source">快速导入</label>
                  <Select
                    aria-label="代理服务商"
                    value={provider}
                    onChange={setProvider}
                    className="rl-provider"
                    options={[
                      { value: 'auto', label: '服务商 · 自动识别' },
                      { value: 'iproyal', label: 'IPRoyal 动态住宅' },
                      { value: 'generic', label: '其他服务商（通用）' },
                    ]}
                  />
                  <IPTypeSelect
                    detected={detected}
                    manual={manualType}
                    onChange={(choice) => {
                      setManualType(choice);
                      setResult(null);
                      setError('');
                    }}
                  />
                  {ipType === 'dynamic' &&
                    royalGateway(host, port) &&
                    password &&
                    !password.includes('_session-') && (
                      <Typography.Text type="secondary">按请求轮换</Typography.Text>
                    )}
                  <Popover
                    trigger="click"
                    placement="bottomRight"
                    title="支持的代理格式"
                    content={
                      <div className="rl-formats">
                        <code>Host:Port:Username:Password</code>
                        <code>Username:Password@Host:Port</code>
                        <code>http://user:pass@host:port</code>
                        <code>curl -x http://user:pass@host:port</code>
                        <code>curl -x socks5://user:pass@host:port</code>
                        <code>curl --proxy 'http://host:port' --proxy-user 'user:pass'</code>
                        <code>curl --proxy 'socks5h://host:port' --proxy-user 'user:pass'</code>
                        <span>socks5 和 socks5h 均按 SOCKS5 导入，沿用现有 DNS 设置。</span>
                      </div>
                    }
                  >
                    <Button type="link" size="small">
                      查看格式
                    </Button>
                  </Popover>
                </div>
                <Form.Item className="rl-source">
                  <Input.Password
                    id="relay-source"
                    value=""
                    prefix={<CopyOutlined aria-hidden />}
                    autoComplete="new-password"
                    visibilityToggle={false}
                    placeholder="粘贴后自动识别代理信息或 curl 命令"
                    onPaste={(e) => {
                      e.preventDefault();
                      fill(e.clipboardData.getData('text/plain'));
                    }}
                    onChange={(e) => fill(e.target.value)}
                  />
                </Form.Item>
                <div className="rl-sub">
                  代理信息
                  {parsed && (
                    <span>
                      <CheckCircleFilled aria-hidden /> 已解析
                    </span>
                  )}
                </div>
                <div className="rl-address">
                  <Form.Item
                    name="country"
                    label="出口国家"
                    rules={[{ required: true, message: '请选择出口国家' }]}
                  >
                    <CountrySelect />
                  </Form.Item>
                  <Form.Item
                    label="主机"
                    name="host"
                    rules={[{ required: true, message: '请输入主机地址' }]}
                  >
                    <Input placeholder="IP 地址或域名" />
                  </Form.Item>
                  <Form.Item
                    label="端口"
                    name="port"
                    rules={[
                      {
                        required: true,
                        type: 'integer',
                        min: 1,
                        max: 65535,
                        message: '请输入有效端口',
                      },
                    ]}
                  >
                    <InputNumber controls={false} placeholder="1–65535" style={{ width: '100%' }} />
                  </Form.Item>
                </div>
                <div className="rl-pair">
                  <Form.Item
                    label="用户名"
                    name="username"
                    rules={[{ required: true, message: '请输入用户名' }]}
                  >
                    <Input prefix={<UserOutlined aria-hidden />} placeholder="代理用户名" />
                  </Form.Item>
                  <Form.Item
                    label="密码"
                    name="password"
                    rules={[{ required: true, message: '请输入密码' }]}
                  >
                    <Input.Password
                      key={creating ? 'active' : 'hidden'}
                      prefix={<LockOutlined aria-hidden />}
                      autoComplete="new-password"
                      placeholder="代理密码"
                    />
                  </Form.Item>
                </div>
                {manualType && detected && manualType !== detected && (
                  <Alert
                    type="info"
                    showIcon
                    title="已手动选择 IP 类型。此设置只影响面板功能，不能改变服务商的实际出口。"
                  />
                )}
                {provider !== 'generic' && ipType !== 'static' && (
                  <Royal lock={setTesting} qualitySetting={qualitySetting} />
                )}
              </>
            )}
            {direct && (
              <Alert
                type="info"
                showIcon
                title="使用当前服务器的出口 IP，无需填写代理。每台服务器可创建一个直连节点。"
              />
            )}
            {error && <Alert type="error" title={error} showIcon />}
            <div className="rl-foot">
              <span>
                <SafetyCertificateOutlined aria-hidden /> 自动生成独立入站凭据
              </span>
              <Button
                type="primary"
                htmlType="submit"
                loading={busy}
                icon={<ThunderboltFilled aria-hidden />}
              >
                创建中转
              </Button>
            </div>
          </Form>
        </Card>
        <div className="rl-side">
          {result ? (
            <Card
              title={
                <Space>
                  <CheckCircleFilled aria-hidden style={{ color: token.colorSuccess }} />
                  {result.running ? '中转已创建' : '配置已保存，启动 Xray 后生效'}
                </Space>
              }
            >
              <Space orientation="vertical" size="middle" style={{ width: '100%' }}>
                <Space wrap>
                  <Typography.Text>
                    {result.label} · {'method' in result ? 'Shadowsocks（SS）' : 'VLESS'} · TCP{' '}
                    {result.port}
                  </Typography.Text>
                  <IPTypeTag type={result.ip_type} />
                </Space>
                <label htmlFor="share-server">服务器公网 IP 或域名</label>
                <Input
                  id="share-server"
                  value={server}
                  onChange={(e) => setServer(e.target.value)}
                />
                {share ? (
                  <>
                    <Space orientation="vertical" style={{ width: '100%' }}>
                      <CopyLink key={server} {...share} />
                      <Button
                        download={result.label + '.yaml'}
                        href={'data:text/yaml;charset=utf-8,' + encodeURIComponent(share.yaml)}
                      >
                        下载 Clash YAML
                      </Button>
                    </Space>
                    <details>
                      <summary style={{ cursor: 'pointer' }}>显示节点二维码</summary>
                      <QRCode
                        type="svg"
                        value={share.link}
                        size={224}
                        bgColor="#fff"
                        color="#111"
                      />
                    </details>
                    <Typography.Text type="secondary">
                      请确认地址可从公网访问。链接、二维码和配置文件均含连接凭据，请妥善保管。
                    </Typography.Text>
                  </>
                ) : (
                  <Alert type="warning" title="请输入有效的服务器地址" />
                )}
                <Button onClick={() => setResult(null)}>隐藏连接信息</Button>
              </Space>
            </Card>
          ) : (
            <Card
              title={
                <Space>
                  <BranchesOutlined aria-hidden />
                  中转路径
                </Space>
              }
              extra={<span className="rl-note">配置预览</span>}
            >
              {steps.map((step) => (
                <div key={step.name} className="rl-step">
                  <div className="rl-node">{step.icon}</div>
                  <div>
                    <div className="rl-note">{step.name}</div>
                    <strong>{step.value}</strong>
                    <div className="rl-note">{step.detail}</div>
                  </div>
                </div>
              ))}
            </Card>
          )}
          <Card size="small">
            <div className="rl-tip">
              <CloudServerOutlined aria-hidden />
              <div>
                <b>连接说明</b>
                <p>
                  {(result ? result.protocol === 'direct' : direct)
                    ? '直连节点使用当前服务器的出口 IP。'
                    : '住宅线路只走指定代理。代理故障时连接会失败，不会自动切换到服务器直连。'}
                </p>
                <p>请放行对应 TCP 端口。在「节点管理」中可检测出口 IP、DNS 地区和网络延迟。</p>
              </div>
            </div>
          </Card>
        </div>
      </div>
    </div>
  );
}
