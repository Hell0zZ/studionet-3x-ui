import { NetworkLabel, type NetworkInfo } from './NetworkLabel';
import { randomSession } from './Royal';
import { countryName } from './countries';
import StudioNet, { type NodeEditor, type NodeInfo, health } from './StudioNet';
import { useCallback, useEffect, useState, useRef } from 'react';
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
import { HttpUtil } from '@/utils';
import CopyLink, { copyLink } from './CopyLink';
import { mixedLink, shareNode, type RelayNode } from './share';

type Row = {
  sni?: string;
  royal_session?: string;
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
const pollLimit = 20;
const pollInterval = 4000;
const names: Record<string, string> = { direct: '服务器直连', socks: 'SOCKS5', http: 'HTTP' };
export default function RelayManager({
  server,
  setServer,
  onEntry,
}: {
  server: string;
  setServer: (v: string) => void;
  onEntry: (entry: string) => void;
}) {
  const [royal, setRoyal] = useState<Row>();
  const [nextSession, setNextSession] = useState('');
  const [probe, setProbe] = useState<{
    ip: string;
    network?: NetworkInfo;
    candidate?: string;
    country_name?: string;
    city_name?: string;
    as?: string;
  }>();
  const [pendingRoyal, setPendingRoyal] = useState(false);
  const [royalError, setRoyalError] = useState('');
  async function runRoyal(row: Row, next = '', expected = '') {
    if (pendingRoyal) return;
    setRoyal(row);
    setPendingRoyal(true);
    setProbe(undefined);
    setRoyalError('');
    try {
      const res = await HttpUtil.post<NonNullable<typeof probe>>(
        endpoint + '/iproyal/session',
        {
          node: row.node_id,
          current: row.royal_session,
          next,
          ...(next ? (expected ? { expected_ip: expected } : { preview: true }) : {}),
        },
        { silent: true },
      );
      if (!res.success || !res.obj?.ip) {
        setRoyalError(res.msg || '检测失败，请刷新后检查节点。');
        return;
      }
      setProbe({ ...res.obj, candidate: expected ? '' : next });
      if (expected) {
        setRoyal({ ...row, royal_session: next });
        setNextSession('');
      }
    } catch {
      setRoyalError('请求中断，请刷新后确认当前会话。');
    } finally {
      setPendingRoyal(false);
      if (expected) await load();
    }
  }
  const editor = useRef<NodeEditor>(null);
  const [rows, setRows] = useState<Row[]>([]);
  const [query, setQuery] = useState('');
  const [busy, setBusy] = useState(true);
  const [error, setError] = useState('');
  const [copied, setCopied] = useState('');
  const [selected, setSelected] = useState<{
    label: string;
    failed: boolean;
    link: string;
    yaml?: string;
    http?: string;
  } | null>(null);
  const [checks, setChecks] = useState<Map<string, NodeInfo>>(new Map());
  const [checking, setChecking] = useState(false);
  const [checkError, setCheckError] = useState('');
  const [running, setRunning] = useState<boolean>();
  const [applying, setApplying] = useState(new Map<string, boolean>());
  const [polls, setPolls] = useState(0);
  const sequence = useRef(0);
  const results = useCallback(
    async (Action = '', ID?: string) => {
      const request = ++sequence.current;
      const res = await HttpUtil.post<{ Nodes: NodeInfo[]; Entry?: string; Running?: boolean }>(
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
      if (res.obj.Entry) onEntry(res.obj.Entry);
      setRunning(res.obj.Running);
      const nodes = new Map(res.obj.Nodes.map((n) => [n.node_id, n]));
      setChecks(nodes);
      // Only a matching runtime state confirms an enable/disable request.
      setApplying(
        (pending) =>
          new Map(
            [...pending].filter(([id, enable]) => {
              const node = nodes.get(id);
              return (
                node &&
                node.health !== 'paused' &&
                node.health !== 'failed' &&
                node.health !== (enable ? 'ready' : 'disabled')
              );
            }),
          ),
      );
    },
    [onEntry],
  );
  function check(action: 'check' | 'all', id?: string) {
    setChecking(true);
    setPolls(0);
    void results(action, id);
  }
  function waiting(n: NodeInfo) {
    return (
      applying.has(n.node_id) ||
      n.health === 'applying' ||
      (n.health === 'offline' && running !== false)
    );
  }
  const pending = Array.from(checks.values()).some((n) => n.Checking || waiting(n));
  const timedOut = pending && polls >= pollLimit && !checking;
  useEffect(() => {
    if (busy || checking || checkError || !pending || timedOut) return;
    const timer = window.setTimeout(() => {
      setChecking(true);
      setPolls((count) => count + 1);
      void results();
    }, pollInterval);
    return () => window.clearTimeout(timer);
  }, [busy, checking, checkError, pending, timedOut, checks, results]);
  function canCheck(r: Row) {
    const n = checks.get(r.node_id);
    return (
      !checkError &&
      r.enabled &&
      (n?.health === 'ready' || n?.health === 'paused') &&
      !n.Checking &&
      !waiting(n)
    );
  }
  const load = useCallback(
    async (actionError = '') => {
      const [res] = await Promise.all([
        HttpUtil.get<Row[]>(endpoint, undefined, { silent: true }),
        results(),
      ]);
      setPolls(0);
      setCopied('');
      if (res.success && Array.isArray(res.obj)) {
        setRows(res.obj);
        setError(actionError);
      } else {
        setError([actionError, res.msg || '节点列表读取失败'].filter(Boolean).join(' '));
      }
      setBusy(false);
    },
    [results],
  );
  useEffect(() => {
    // Skip transient mounts and ignore late status responses after leaving the list.
    const requests = sequence;
    let active = true;
    queueMicrotask(() => {
      if (active) void load();
    });
    return () => {
      active = false;
      requests.current++;
    };
  }, [load]);
  async function toggle(row: Row) {
    setBusy(true);
    setError('');
    if (row.node_id) setApplying((pending) => new Map(pending).set(row.node_id, !row.enabled));
    const res = await HttpUtil.post(
      '/panel/api/inbounds/setEnable/' + row.id,
      { enable: !row.enabled },
      { silent: true },
    );
    if (!res.success)
      setApplying((pending) => {
        const next = new Map(pending);
        next.delete(row.node_id);
        return next;
      });
    // A failed runtime apply can still leave the requested setting saved.
    await load(res.success ? '' : res.msg || '修改失败，请核对节点状态。');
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
    if (copy && (await copyLink(info.link))) {
      setCopied(row.label + ' · ' + (data.uuid ? 'VLESS' : 'SOCKS5') + ' 链接已复制');
      return;
    }
    setSelected({ ...info, label: row.label, failed: copy });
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
            onClick={() => check('all')}
          >
            批量检测
          </Button>
          <StudioNet ref={editor} reload={load} onEntry={onEntry} />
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
      {checkError && (
        <Alert
          type="warning"
          title={checkError}
          description="当前状态未确认，请点击「刷新」重试。"
        />
      )}
      {timedOut && !checkError && (
        <Alert
          showIcon
          type="warning"
          title="等待状态更新超时，请检查 Xray 运行状态后点击「刷新」。"
        />
      )}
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
          {
            title: '节点',
            dataIndex: 'label',
            render: (v, r) => (
              <div>
                <strong>{v}</strong>
                {r.royal_session && (
                  <div>
                    <Tag color="geekblue">IPRoyal · {r.royal_session}</Tag>
                  </div>
                )}
              </div>
            ),
          },
          {
            title: '指定出口国家',
            render: (_, r) =>
              r.protocol === 'direct' ? (
                '—'
              ) : r.country ? (
                <span>
                  <span className="rl-mobile">指定出口国家　</span>
                  {countryName(r.country)}
                </span>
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
              const region = n?.ResolverCountry || n?.resolver_country;
              return (
                <div className="rl-result">
                  <span>
                    出口 IP　
                    {n?.exit_ip ? (
                      <a
                        target="_blank"
                        rel="noreferrer"
                        href={'https://www.ip2location.com/' + encodeURIComponent(n.exit_ip)}
                      >
                        {n.exit_ip} ↗
                      </a>
                    ) : (
                      '—'
                    )}
                  </span>
                  {n?.exit_ip && n.network && <NetworkLabel network={n.network} compact />}

                  <Typography.Text type="secondary">
                    实测 DNS 地区　
                    {region ? countryName(region) : n?.checked_at ? '未知' : '未检测'}
                  </Typography.Text>
                  {n?.Resolver && <Typography.Text type="secondary">{n.Resolver}</Typography.Text>}
                </div>
              );
            },
          },
          {
            title: '运行与检测',
            render: (_, r) => {
              const n = checks.get(r.node_id);
              if (checkError || (!n && r.node_id)) return <Tag>状态未确认</Tag>;
              if (!n) return '—';
              if (n.health === 'paused')
                return (
                  <div className="rl-result">
                    <Tag color="red">已暂停 · 中国大陆 DNS</Tag>
                    <Typography.Text type="secondary">
                      {n.paused_at && new Date(n.paused_at).toLocaleString()}{' '}
                      {n.Checking
                        ? timedOut
                          ? '复检超时，仍暂停'
                          : '正在复检'
                        : '复检确认非大陆 DNS 后恢复'}
                    </Typography.Text>
                  </div>
                );
              if (waiting(n) || n.Checking) {
                if (timedOut) return <Tag color="gold">等待超时</Tag>;
                return <Tag color="processing">{waiting(n) ? '正在应用' : '检测中'}</Tag>;
              }
              if (n.health === 'failed')
                return (
                  <div className="rl-result">
                    <Tag color="red">配置异常</Tag>
                    <Typography.Text type="danger">
                      {n.Failure || '请检查入站和路由配置'}
                    </Typography.Text>
                  </div>
                );
              if (n.health !== 'ready') return <Tag>{health[n.health] || '不可用'}</Tag>;
              if (!n.checked_at) return <Tag>已启用 · 未检测</Tag>;
              const region = n.ResolverCountry || n.resolver_country;
              const mismatch = region && r.country && region !== r.country;
              return (
                <div className="rl-result">
                  <span>
                    <Tag color={mismatch || n.Failure ? 'orange' : 'green'}>
                      {mismatch ? 'DNS 国家不符' : n.Failure ? '检测异常' : '正常'}
                    </Tag>
                    {n.Millis != null && n.Millis + ' ms'}
                  </span>
                  {(mismatch || n.Failure) && (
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
                loading={applying.has(r.node_id) && !timedOut && !checkError}
                disabled={
                  busy ||
                  checking ||
                  (applying.has(r.node_id) && !timedOut && !checkError) ||
                  (!r.protocol && !r.enabled)
                }
                onChange={() => toggle(r)}
              />
            ),
          },
          {
            title: '操作',
            width: 355,
            render: (_, r) => (
              <Space wrap size={4}>
                {r.royal_session && (
                  <>
                    <Button
                      disabled={busy || checking || pendingRoyal}
                      onClick={() => {
                        setNextSession('');
                        void runRoyal(r);
                      }}
                    >
                      测 IP
                    </Button>
                    <Button
                      type="primary"
                      ghost
                      disabled={busy || checking || pendingRoyal}
                      onClick={() => {
                        setRoyal(r);
                        setProbe(undefined);
                        setRoyalError('');
                        setNextSession(randomSession());
                      }}
                    >
                      换会话
                    </Button>
                  </>
                )}
                <Button
                  disabled={busy || checking || !canCheck(r)}
                  onClick={() => check('check', r.node_id)}
                >
                  {checks.get(r.node_id)?.health === 'paused' ? '复检' : '检测'}
                </Button>
                <Button
                  icon={<EditOutlined aria-hidden />}
                  disabled={!r.node_id || busy || applying.has(r.node_id) || !r.protocol}
                  onClick={() =>
                    editor.current?.edit({
                      node_id: r.node_id,
                      sni: r.sni,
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
                  disabled={!r.protocol || busy || applying.has(r.node_id)}
                  type="link"
                  icon={<CopyOutlined aria-hidden />}
                  onClick={() => show(r, true)}
                >
                  复制链接
                </Button>
                <Button
                  disabled={!r.protocol || busy || applying.has(r.node_id)}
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
      <Typography.Text type="secondary">
        网络类型按上次检测的 IP 标注（OpenASN
        2026-07），动态出口可能变化。首次启用或配置变化后检测一次。检测到中国大陆 DNS
        会立即暂停该节点，其他地区不符仅提醒。住宅代理故障时不会切换到直连。
      </Typography.Text>
      <Modal
        open={!!royal}
        title={'IPRoyal 动态住宅 · ' + (royal?.label ?? '')}
        footer={null}
        closable={!pendingRoyal}
        onCancel={() => {
          if (!pendingRoyal) setRoyal(undefined);
        }}
      >
        <Space orientation="vertical" size="middle" style={{ width: '100%' }}>
          <Space wrap>
            当前会话 <Typography.Text code>{royal?.royal_session}</Typography.Text>
            <Button
              loading={pendingRoyal && !nextSession}
              disabled={pendingRoyal}
              onClick={() => {
                setNextSession('');
                if (royal) void runRoyal(royal);
              }}
            >
              检测当前 IP
            </Button>
          </Space>
          {probe && (
            <>
              <Space wrap>
                <Typography.Text strong>
                  {probe.candidate ? '候选 IP（尚未保存）' : '当前 IP'}
                </Typography.Text>
                <a
                  target="_blank"
                  rel="noreferrer"
                  href={'https://www.ip2location.com/' + encodeURIComponent(probe.ip)}
                >
                  实测出口 {probe.ip} · IP2Location ↗
                </a>
              </Space>
              <NetworkLabel network={probe.network} />
              <Typography.Text type="secondary">
                {[probe.country_name, probe.city_name, probe.as].filter(Boolean).join(' · ')}
              </Typography.Text>
            </>
          )}
          {royalError && <Alert type="error" title={royalError} />}
          <div>
            <label htmlFor="royal-next">新会话号（8 位英文字母或数字）</label>
            <Space.Compact style={{ width: '100%', marginTop: 8 }}>
              <Input
                id="royal-next"
                autoComplete="off"
                placeholder="手动输入或随机生成"
                value={nextSession}
                disabled={pendingRoyal}
                onChange={(e) => {
                  setNextSession(e.target.value.trim());
                  if (probe?.candidate) setProbe(undefined);
                  setRoyalError('');
                }}
              />
              <Button
                disabled={pendingRoyal}
                onClick={() => {
                  setNextSession(randomSession());
                  if (probe?.candidate) setProbe(undefined);
                  setRoyalError('');
                }}
              >
                随机生成
              </Button>
            </Space.Compact>
          </div>
          <Typography.Text type="secondary">
            检测不影响当前节点。确认后会复测，IP 变化或未通过初筛时保留原会话。保存会重启
            Xray，连接短暂中断。
          </Typography.Text>
          <Space wrap>
            <Button
              disabled={pendingRoyal}
              onClick={() => {
                const next = randomSession();
                setNextSession(next);
                if (royal) void runRoyal(royal, next);
              }}
            >
              换一个 IP 并检测
            </Button>
            {probe?.candidate && probe.candidate === nextSession ? (
              <Button
                type="primary"
                disabled={pendingRoyal || probe.network?.kind !== 'isp'}
                onClick={() => {
                  if (royal) void runRoyal(royal, nextSession, probe.ip);
                }}
              >
                确认使用此 IP
              </Button>
            ) : (
              <Button
                type="primary"
                loading={pendingRoyal && !!nextSession}
                disabled={
                  pendingRoyal ||
                  !/^[a-zA-Z0-9]{8}$/.test(nextSession) ||
                  nextSession === royal?.royal_session
                }
                onClick={() => {
                  if (royal) void runRoyal(royal, nextSession);
                }}
              >
                检测新会话
              </Button>
            )}
          </Space>
        </Space>
      </Modal>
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
            <CopyLink
              link={selected.link}
              protocol={selected.http ? 'SOCKS5' : 'VLESS'}
              failed={selected.failed}
            />
            {selected.http && <CopyLink link={selected.http} protocol="HTTP" />}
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
