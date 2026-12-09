import { countryName } from './countries';
import StudioNet, { type NodeEditor, type NodeInfo, health } from './StudioNet';
import { useEffect, useState, useRef } from 'react';
import {
  Alert,
  Button,
  Card,
  Input,
  Modal,
  QRCode,
  Space,
  Switch,
  Table,
  Tag,
  Typography,
} from 'antd';
import {
  DashboardOutlined,
  EditOutlined,
  CopyOutlined,
  ReloadOutlined,
  SearchOutlined,
  QrcodeOutlined,
} from '@ant-design/icons';
import { ClipboardManager, HttpUtil } from '@/utils';
import { mixedLink, shareNode, type RelayNode } from './share';

type Row = {
  node_id: string;
  country: string;
  id: number;
  label: string;
  port: number;
  inbound: string;
  protocol: string;
  enabled: boolean;
};
const endpoint = '/panel/api/xray/relay';
const names: Record<string, string> = { direct: '服务器直连', socks: 'SOCKS5', http: 'HTTP' };
export default function RelayManager({
  server,
  setServer,
}: {
  server: string;
  setServer: (v: string) => void;
}) {
  const editor = useRef<NodeEditor>(null);
  const [rows, setRows] = useState<Row[]>([]);
  const [query, setQuery] = useState('');
  const [busy, setBusy] = useState(true);
  const [error, setError] = useState('');
  const [copied, setCopied] = useState('');
  const [selected, setSelected] = useState<{
    label: string;
    link: string;
    yaml?: string;
    http?: string;
  } | null>(null);
  const [checks, setChecks] = useState<Map<string, NodeInfo>>(new Map());
  const [checking, setChecking] = useState(false);
  const [checkError, setCheckError] = useState('');
  const sequence = useRef(0);
  async function results(Action = '', ID?: string) {
    const request = ++sequence.current;
    setChecking(true);
    const res = await HttpUtil.post<{ Nodes: NodeInfo[] }>(
      '/panel/api/xray/studio',
      ID ? { Action, ID } : { Action },
      { silent: true },
    );
    if (request !== sequence.current) return;
    setChecking(false);
    if (!res.success || !Array.isArray(res.obj?.Nodes)) {
      setCheckError(res.msg || '无法读取检测状态，请刷新重试');
      return;
    }
    setCheckError('');
    setChecks(new Map(res.obj.Nodes.map((n) => [n.node_id, n])));
  }
  useEffect(() => {
    if (checking || checkError || !Array.from(checks.values()).some((n) => n.Checking)) return;
    const timer = window.setTimeout(() => void results(), 4000);
    return () => window.clearTimeout(timer);
  }, [checks, checking, checkError]);
  function canCheck(r: Row) {
    const n = checks.get(r.node_id);
    return r.enabled && n?.health === 'ready' && !n.Checking;
  }
  function load() {
    void results();
    return HttpUtil.get<Row[]>(endpoint, undefined, { silent: true }).then((res) => {
      setError('');
      setCopied('');
      if (res.success && Array.isArray(res.obj)) setRows(res.obj);
      else setError(res.msg || '节点列表读取失败');
      setBusy(false);
    });
  }
  useEffect(() => {
    void load();
  }, []);
  async function toggle(row: Row) {
    setBusy(true);
    const res = await HttpUtil.post(
      '/panel/api/inbounds/setEnable/' + row.id,
      { enable: !row.enabled },
      { silent: true },
    );
    if (res.success) await load();
    else {
      setError(res.msg || '修改失败');
      setBusy(false);
    }
  }
  async function show(row: Row, copy: boolean) {
    setBusy(true);
    setError('');
    setCopied('');
    const res = await HttpUtil.get<RelayNode & { username: string; password: string }>(
      endpoint + '/' + row.id,
      undefined,
      { silent: true },
    );
    setBusy(false);
    if (!res.success || !res.obj) {
      setError(res.msg || '请检查节点配置');
      return;
    }
    const data = res.obj;
    const info = data.uuid
      ? shareNode({ ...data, label: row.label, protocol: row.protocol }, server)
      : { link: mixedLink(data, server), http: mixedLink(data, server, 'http') };
    if (!info?.link) {
      setError('请检查服务器公网地址或节点凭据');
      return;
    }
    if (copy && (await ClipboardManager.copyText(info.link))) {
      setCopied(row.label + ' · ' + (data.uuid ? 'VLESS' : 'SOCKS5') + ' 链接已复制');
      return;
    }
    setSelected({ ...info, label: row.label });
  }
  return (
    <Card
      className="rl-manager"
      title={'节点管理 · ' + rows.length}
      extra={
        <Space wrap>
          <Button
            type="primary"
            icon={<DashboardOutlined aria-hidden />}
            disabled={busy || checking || !rows.some(canCheck)}
            onClick={() => results('all')}
          >
            批量检测
          </Button>
          <StudioNet ref={editor} reload={load} />
          <Button
            icon={<ReloadOutlined aria-hidden />}
            disabled={busy}
            onClick={() => {
              setBusy(true);
              void load();
            }}
          >
            刷新
          </Button>
        </Space>
      }
    >
      <div className="rl-pair" style={{ rowGap: 12, marginBottom: 16 }}>
        <Input
          prefix={<SearchOutlined aria-hidden />}
          aria-label="搜索节点"
          placeholder="搜索节点、国家、端口或协议"
          allowClear
          value={query}
          onChange={(e) => setQuery(e.target.value)}
        />
        <Input
          aria-label="分享地址"
          prefix="分享地址"
          value={server}
          disabled={busy}
          onChange={(e) => setServer(e.target.value.trim())}
        />
      </div>
      {error && <Alert showIcon type="error" title={error} />}
      {checkError && <Alert type="warning" title={checkError} />}
      {copied && <Alert showIcon type="success" title={copied} />}
      <Table<Row>
        className="rl-table"
        rowKey="id"
        size="middle"
        loading={busy}
        scroll={{ x: 1080 }}
        pagination={{ pageSize: 10, hideOnSinglePage: true }}
        locale={{ emptyText: '没有匹配的中转节点' }}
        dataSource={rows.filter((r) =>
          [
            r.label,
            r.protocol === 'direct' ? '' : countryName(r.country),
            r.port,
            r.inbound,
            names[r.protocol],
          ]
            .join(' ')
            .toLowerCase()
            .includes(query.trim().toLowerCase()),
        )}
        columns={[
          { title: '节点', dataIndex: 'label', render: (v) => <strong>{v}</strong> },
          {
            title: '出口国家',
            render: (_, r) =>
              r.protocol === 'direct' ? (
                '—'
              ) : r.country ? (
                countryName(r.country)
              ) : (
                <Tag color="gold">待选择</Tag>
              ),
          },
          { title: '入站', render: (_, r) => <Tag color="blue">{r.inbound.toUpperCase()}</Tag> },
          { title: '端口', dataIndex: 'port' },
          {
            title: '出站',
            render: (_, r) => (
              <Tag color={r.protocol === 'direct' ? 'gold' : r.protocol ? 'cyan' : 'red'}>
                {names[r.protocol] || '检查路由'}
              </Tag>
            ),
          },
          {
            title: '出口 IP / DNS',
            render: (_, r) => {
              const n = checks.get(r.node_id);
              return (
                <div className="rl-result">
                  <span>IP　{n?.exit_ip || '—'}</span>
                  <Typography.Text type="secondary">
                    DNS　{n?.Resolver || '—'} {n?.ResolverCountry}
                  </Typography.Text>
                </div>
              );
            },
          },
          {
            title: '检测结果',
            render: (_, r) => {
              const n = checks.get(r.node_id);
              if (!n) return '—';
              if (n.health !== 'ready') return <Tag>{health[n.health] || '不可用'}</Tag>;
              if (n.Checking) return <Tag color="processing">检测中</Tag>;
              if (!n.checked_at) return <Tag>未检测</Tag>;
              const mismatch =
                n.Failure && n.ResolverCountry && r.country && n.ResolverCountry !== r.country;
              return (
                <div className="rl-result">
                  <span>
                    <Tag color={n.Failure ? 'orange' : 'green'}>
                      {mismatch ? 'DNS 国家不符' : n.Failure ? '检测异常' : '正常'}
                    </Tag>
                    {n.Millis} ms
                  </span>
                  {n.Failure && (
                    <Typography.Text type="warning">
                      {mismatch ? '仅提醒，未停用' : n.Failure}
                    </Typography.Text>
                  )}
                  <Typography.Text type="secondary">
                    {new Date(n.checked_at).toLocaleString()}
                  </Typography.Text>
                </div>
              );
            },
          },
          {
            title: '启用',
            render: (_, r) => (
              <Switch
                aria-label={'启用 ' + r.label}
                size="small"
                checked={r.enabled}
                disabled={busy || (!r.protocol && !r.enabled)}
                onChange={() => toggle(r)}
              />
            ),
          },
          {
            title: '操作',
            width: 355,
            render: (_, r) => (
              <Space wrap size={4}>
                <Button
                  disabled={busy || checking || !canCheck(r)}
                  onClick={() => results('check', r.node_id)}
                >
                  检测
                </Button>
                <Button
                  icon={<EditOutlined aria-hidden />}
                  disabled={!r.node_id || busy || !r.protocol}
                  onClick={() =>
                    editor.current?.edit({
                      node_id: r.node_id,
                      name: r.label,
                      country: r.country || '',
                      enabled: r.enabled,
                      type: r.protocol === 'direct' ? 'server_direct' : 'residential',
                    })
                  }
                >
                  编辑
                </Button>
                <Button
                  disabled={!r.protocol || busy}
                  type="link"
                  icon={<CopyOutlined aria-hidden />}
                  onClick={() => show(r, true)}
                >
                  复制链接
                </Button>
                <Button
                  disabled={!r.protocol || busy}
                  icon={<QrcodeOutlined aria-hidden />}
                  onClick={() => show(r, false)}
                >
                  分享
                </Button>
              </Space>
            ),
          },
        ]}
      />
      <Typography.Text type="secondary">分享地址应为中转服务器公网 IP 或域名。</Typography.Text>
      <Modal
        title={selected?.label}
        open={!!selected}
        footer={null}
        destroyOnHidden
        onCancel={() => setSelected(null)}
      >
        {selected && (
          <Space orientation="vertical" size="middle">
            <QRCode type="svg" size={220} color="#111" bgColor="#fff" value={selected.link} />
            <Typography.Text copyable={{ text: selected.link }}>
              复制 {selected.http ? 'SOCKS5' : 'VLESS'} 链接
            </Typography.Text>
            {selected.http && (
              <Typography.Text copyable={{ text: selected.http }}>复制 HTTP 链接</Typography.Text>
            )}
            {selected.yaml && (
              <Button
                download={selected.label + '.yaml'}
                href={'data:text/yaml;charset=utf-8,' + encodeURIComponent(selected.yaml)}
              >
                下载 Clash YAML
              </Button>
            )}
            <Typography.Text type="secondary">二维码和链接包含连接凭据，请勿公开。</Typography.Text>
          </Space>
        )}
      </Modal>
    </Card>
  );
}
