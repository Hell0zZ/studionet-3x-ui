import { randomSession, RoyalCountdown, suggestedSession } from './Royal';
import { clockOffset } from './useRoyalClock';
import { QualityLink, RoyalQuality, type RoyalInfo } from './RoyalQuality';
import QualitySwitch, { type QualitySetting, type QualitySource } from './QualitySwitch';
import { countryName } from './countries';
import { CountryLabel } from './CountrySelect';
import StudioNet, { DeleteNodeButton, type NodeEditor, type NodeInfo, health } from './StudioNet';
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
  ReloadOutlined,
  SearchOutlined,
  QrcodeOutlined,
} from '@ant-design/icons';
import { HttpUtil } from '@/utils';
import CopyLink from './CopyLink';
import { missingShareAddress, readShareAddress } from './publicAddress';
import { mixedLink, shareNode, type RelayNode } from './share';
import IPTypeTag, { ipTypeNames } from './IPTypeTag';
import { type IPChoice, type IPType, proxyOptions, remoteDNSHint } from './parse';

type Row = {
  ip_type?: IPType;
  ip_type_override?: IPChoice;
  ip_type_detected?: IPType;
  sni?: string;
  royal_session?: string;
  ipdunar_ref?: string;
  node_id: string;
  country: string;
  id: number;
  label: string;
  port: number;
  inbound: string;
  protocol: string;
  enabled: boolean;
};
type Check = NodeInfo & { qualityFailed?: boolean };
const endpoint = '/panel/api/xray/relay';
const pollLimit = 20;
const pollInterval = 4000;
const names: Record<string, string> = {
  direct: '服务器直连',
  ...Object.fromEntries(proxyOptions.map(({ value, label }) => [value, label])),
};
const dnsRetry = 'DNS 地区检测失败，点击重试';

const dnsMismatch = 'DNS 解析器国家与所选国家不同';

// Keep the API's short diagnostic categories, never arbitrary upstream errors,
// proxy addresses or credentials. Only allow the numeric HTTP status to vary.
const diagnostics = new Set([
  '节点入口连接失败',
  '住宅代理连接失败',
  '住宅代理认证失败',
  '住宅代理拒绝连接',
  '测试网站访问失败',
  '测试网站未返回有效出口 IP',
  '测试网站证书验证失败',
  '测试网站响应中断',
  'DNS 查询失败',
  'DNS 查询超时',
  '出口检测超时，未定位原因',
  '出口连接中断，未定位原因',
  '节点链路检测失败，代理复测正常',
  '检测中断，请重试',
  '出口检测失败，未定位原因',
  dnsRetry,
  dnsMismatch,
  'DNS 检测超时，请重试',
  '未测到 DNS 地区，请检查代理后重试',
  '延迟测试超时',
  '延迟检测失败，请检查出口连接',
  '节点状态或会话已变化，请刷新后重试',
  '正在检测，请稍后再试',
  '节点当前不可检测',
  '入站、DNS 或路由配置异常',
  // Previously stored observations.
  '入口握手或出口检测失败',
  '本机检测通道不可用',
  '未获取到出口 IP',
  'DoH 查询失败',
]);

function diagnosticText(message?: string) {
  if (!message) return '';
  if (message === '递归解析器待核验') return dnsRetry;
  if (
    diagnostics.has(message) ||
    /^(测试网站访问失败|DNS 查询失败)（HTTP [1-5]\d{2}）$/.test(message)
  )
    return message;
  return '检测失败，未定位原因';
}

// Local state is scoped to one exit and session. A late response for a replaced
// exit must never be displayed on the new one.
function RelayDiagnostics({
  row,
  info,
  disabled,
  check,
  refresh,
}: {
  row: Row;
  info?: NodeInfo;
  disabled: boolean;
  check: () => void;
  refresh: () => Promise<void>;
}) {
  const [pending, setPending] = useState<'dns' | 'latency'>();
  const [sample, setSample] = useState<{ ip?: string; ms: number }>();
  const delay = sample?.ip === info?.exit_ip ? sample?.ms : undefined;
  const [failure, setFailure] = useState<{
    kind: 'dns' | 'latency';
    text: string;
    checkedAt?: string;
  }>();
  const [previousIP, setPreviousIP] = useState(info?.exit_ip);
  if (previousIP !== info?.exit_ip) {
    setPreviousIP(info?.exit_ip);
    if (sample?.ip !== info?.exit_ip) setSample(undefined);
    setFailure(undefined);
  }
  const region = info?.ResolverCountry || info?.resolver_country;
  const locked = disabled || !!pending;
  const checkingDNS = pending === 'dns' || info?.Checking;
  const saved = diagnosticText(info?.Failure);
  const retryDNS = saved === dnsRetry;
  const dnsStatus = region ? countryName(region) : info?.checked_at ? '未知' : '未检测';
  // Use the latest snapshot for saved DNS results, including after a batch retry.
  const duplicate =
    failure?.kind === 'dns' &&
    (failure.checkedAt !== info?.checked_at ||
      failure.text === saved ||
      (retryDNS && failure.text === '未测到 DNS 地区，请检查代理后重试'));
  const hint = row.enabled ? '' : '仅测试当前代理，不会启用节点。检测会消耗代理流量。';
  async function run(kind: 'dns' | 'latency') {
    if (locked) return;
    setFailure(undefined);
    if (kind === 'dns' && !row.royal_session) {
      check();
      return;
    }
    setPending(kind);
    if (kind === 'latency') setSample(undefined);
    const label = kind === 'dns' ? 'DNS 检测' : '延迟测试';
    const fail = (text: string) => setFailure({ kind, text, checkedAt: info?.checked_at });
    try {
      const response = await HttpUtil.post<{ millis?: number; exit_ip?: string }>(
        endpoint + '/diagnose',
        { node: row.node_id, current: row.royal_session ?? '', kind },
        { silent: true, timeout: kind === 'dns' ? 35_000 : 15_000 },
      );
      const ms = response.obj?.millis;
      if (!response.success) fail(diagnosticText(response.msg) || label + '失败，请重试。');
      else if (kind === 'latency') {
        if (typeof ms !== 'number' || !Number.isFinite(ms) || ms < 0) fail('未测得延迟，请重试。');
        else {
          setSample({ ip: response.obj?.exit_ip || info?.exit_ip, ms });
          if (response.obj?.exit_ip) await refresh();
        }
      }
    } catch {
      fail(label + '中断，请重试。');
    } finally {
      // A DNS check can change the server-side pause state even on timeout.
      if (kind === 'dns') await refresh();
      setPending(undefined);
    }
  }

  return (
    <>
      <div className="rl-diagnostics" aria-live="polite">
        {row.protocol === 'socks5h' ? (
          <span title={remoteDNSHint}>代理端解析</span>
        ) : (
          <button
            type="button"
            className={retryDNS && !checkingDNS ? 'rl-dns-retry' : undefined}
            disabled={locked}
            title={
              row.royal_session
                ? '点击检测当前会话的出口 IP 和 DNS 地区。' + hint
                : '点击检测整条线路的出口 IP 和 DNS'
            }
            onClick={() => run('dns')}
          >
            {checkingDNS
              ? '实测 DNS 地区 · 检测中…'
              : retryDNS
                ? locked
                  ? 'DNS 地区检测失败'
                  : dnsRetry
                : '实测 DNS 地区 · ' + dnsStatus}
          </button>
        )}
        <button
          type="button"
          disabled={locked}
          title={'点击测试经当前出口访问测试站的 HTTPS 请求耗时。' + hint}
          onClick={() => run('latency')}
        >
          <DashboardOutlined aria-hidden />
          {pending === 'latency' ? '测试中…' : delay == null ? '测延迟' : '延迟 ' + delay + ' ms'}
        </button>
      </div>
      {failure && !duplicate && (
        <Typography.Text type="warning" role="status">
          {failure.text}
        </Typography.Text>
      )}
    </>
  );
}

export default function RelayManager({ qualitySetting }: { qualitySetting: QualitySetting }) {
  const [royal, setRoyal] = useState<Row>();
  const [nextSession, setNextSession] = useState('');
  const [manualSession, setManualSession] = useState(false);
  const [probe, setProbe] = useState<RoyalInfo & { switched?: boolean; previousIP?: string }>();
  const { sync: syncQuality } = qualitySetting;
  const [royalAction, setRoyalAction] = useState<'current' | 'change'>();
  const pendingRoyal = !!royalAction;
  const [royalError, setRoyalError] = useState('');
  async function runRoyal(row: Row, next = '') {
    if (pendingRoyal) return;
    setRoyalAction(next ? 'change' : 'current');
    setProbe(undefined);
    setRoyalError('');
    if (!next) {
      // The last passing report must not outlive a failed measurement of this session.
      setChecks((current) => {
        const previous = current.get(row.node_id);
        return previous
          ? new Map(current).set(row.node_id, {
              ...previous,
              quality: undefined,
              qualityFailed: true,
            })
          : current;
      });
    }
    // Reconcile changed sessions even after an error, in case the backend rolled back.
    let refresh = !!next;
    try {
      const res = await HttpUtil.post<RoyalInfo>(
        endpoint + '/iproyal/session',
        { node: row.node_id, current: row.royal_session, next },
        { silent: true },
      );
      if (!res.success || !res.obj?.ip) {
        setRoyalError(res.msg || '检测失败，请刷新后检查节点。');
        return;
      }
      refresh = true;
      const info = res.obj;
      syncQuality(info.quality_enabled, info.quality_source);
      if (info.server_time) setServerOffset(clockOffset(info.server_time));
      setProbe({ ...info, switched: !!next, previousIP: checks.get(row.node_id)?.exit_ip });
      // Show the measured address immediately while the panel reloads its persisted checks.
      const ip = info.ip;
      const revision = info.ipdunar_ref || next || row.royal_session;
      setChecks((current) => {
        const previous = current.get(row.node_id);
        if (!previous) return current;
        const measured = {
          ...previous,
          exit_ip: ip,
          royal_session: revision,
          quality: info.quality,
          qualityFailed: info.quality_enabled !== false && !info.quality,
        };
        if (!next && previous.exit_ip === ip) return new Map(current).set(row.node_id, measured);
        return new Map(current).set(row.node_id, {
          ...measured,
          royal_expires_at: undefined,
          checked_at: '',
          Failure: '',
          Resolver: '',
          ResolverCountry: '',
          resolver_country: '',
        });
      });
      if (next) {
        setRoyal({ ...row, royal_session: revision, ipdunar_ref: info.ipdunar_ref });
        setRows((current) =>
          current.map((r) =>
            r.node_id === row.node_id
              ? { ...r, royal_session: revision, ipdunar_ref: info.ipdunar_ref }
              : r,
          ),
        );
        setManualSession(false);
        setNextSession(
          suggestedSession(info, row.country, next, row.royal_session, !!row.ipdunar_ref),
        );
      } else if (!manualSession) {
        const suggestion = suggestedSession(
          info,
          row.country,
          row.royal_session,
          nextSession,
          !!row.ipdunar_ref,
        );
        if (suggestion) setNextSession(suggestion);
      }
    } catch {
      setRoyalError('请求中断，请刷新后确认当前会话。');
    } finally {
      if (refresh) await load().catch(() => setCheckError('无法刷新线路状态，请重试。'));
      setRoyalAction(undefined);
    }
  }
  const editor = useRef<NodeEditor>(null);
  const [rows, setRows] = useState<Row[]>([]);
  const [query, setQuery] = useState('');
  const [busy, setBusy] = useState(true);
  const [error, setError] = useState('');
  const [selected, setSelected] = useState<{
    label: string;
    link: string;
    yaml?: string;
    http?: string;
  } | null>(null);
  const [checks, setChecks] = useState<Map<string, Check>>(new Map());
  useEffect(() => {
    if (qualitySetting.enabled === false) {
      setChecks(
        (current) =>
          new Map(
            [...current].map(([id, n]) => [id, { ...n, quality: undefined, qualityFailed: false }]),
          ),
      );
    }
  }, [qualitySetting.enabled]);
  const [serverOffset, setServerOffset] = useState(0);
  const [checking, setChecking] = useState(false);
  const [checkError, setCheckError] = useState('');
  const [running, setRunning] = useState<boolean>();
  const [applying, setApplying] = useState(new Map<string, boolean>());
  const [polls, setPolls] = useState(0);
  const sequence = useRef(0);
  const results = useCallback(
    async (Action = '', ID?: string) => {
      const request = ++sequence.current;
      const res = await HttpUtil.post<{
        Nodes: NodeInfo[];
        Running?: boolean;
        server_time?: number;
        quality_enabled?: boolean;
        quality_source?: QualitySource;
      }>('/panel/api/xray/studio', ID ? { Action, ID } : { Action }, { silent: true });
      if (request !== sequence.current) return;
      setChecking(false);
      if (!res.success || !Array.isArray(res.obj?.Nodes)) {
        setCheckError(res.msg || '无法读取检测状态，请刷新重试');
        return;
      }
      setCheckError('');
      syncQuality(res.obj.quality_enabled, res.obj.quality_source);
      setRunning(res.obj.Running);
      setServerOffset(clockOffset(res.obj.server_time));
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
    [setApplying, syncQuality],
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
    if (busy || checking || pendingRoyal || checkError || !pending || timedOut) return;
    const timer = window.setTimeout(() => {
      setChecking(true);
      setPolls((count) => count + 1);
      void results();
    }, pollInterval);
    return () => window.clearTimeout(timer);
  }, [busy, checking, pendingRoyal, checkError, pending, timedOut, checks, results]);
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
      if (res.success && Array.isArray(res.obj)) {
        // The session endpoint expects an opaque revision for ipdunar, never a username.
        setRows(
          res.obj.map((row) =>
            row.ipdunar_ref ? { ...row, royal_session: row.ipdunar_ref } : row,
          ),
        );
        setError(actionError);
      } else {
        setError([actionError, res.msg || '节点列表读取失败'].filter(Boolean).join(' '));
      }
      setBusy(false);
    },
    [results, setError, setBusy],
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
  async function show(row: Row) {
    setBusy(true);
    setError('');
    const server = await readShareAddress();
    if (!server) {
      setBusy(false);
      setError(missingShareAddress);
      return;
    }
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
    const info =
      row.inbound === 'mixed'
        ? { link: mixedLink(data, server), http: mixedLink(data, server, 'http') }
        : shareNode({ ...data, label: row.label, protocol: row.protocol }, server);
    if (!info?.link) {
      setError('请检查服务器公网地址或节点凭据');
      return;
    }
    setSelected({
      ...info,
      label: row.label,
    });
  }
  function qualityIssue(row: Row, n?: Check) {
    if (checkError || error) return '节点状态未确认，请刷新后重试。';
    if (n?.qualityFailed) return '本次检测未获得质量报告。';
    if (n?.quality && (n.royal_session !== row.royal_session || n.country !== row.country))
      return '会话或出口国家已变化，请重新检测。';
  }
  const royalBusy = busy || checking || pendingRoyal || qualitySetting.busy;
  function openRoyal(row: Row) {
    const n = checks.get(row.node_id);
    setRoyal(row);
    setProbe(n?.exit_ip && n.quality ? { ip: n.exit_ip, quality: n.quality } : undefined);
    setRoyalError('');
    setManualSession(false);
    setNextSession(randomSession(!!row.ipdunar_ref, row.royal_session));
  }
  const checked = royal && checks.get(royal.node_id);
  const active = royal && rows.find((row) => row.node_id === royal.node_id);
  const stale =
    !active ||
    active.royal_session !== royal?.royal_session ||
    active.country !== royal?.country ||
    (checked && checked.exit_ip !== probe?.ip);
  const search = query.trim().toLowerCase();
  return (
    <Card
      className="rl-manager"
      title={
        <Space wrap size={12}>
          <span>节点管理 · {rows.length}</span>
          {rows.some((row) => row.royal_session) && (
            <QualitySwitch setting={qualitySetting} disabled={busy || checking || pendingRoyal} />
          )}
        </Space>
      }
      extra={
        <Space wrap>
          <Button
            type="primary"
            icon={<DashboardOutlined aria-hidden />}
            title="批量检测出口 IP 和 DNS，SOCKS5H 只测出口 IP。跳过已停用节点，延迟请单独测试。"
            disabled={busy || checking || !rows.some(canCheck)}
            onClick={() => check('all')}
          >
            批量检测
          </Button>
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
      <Input
        style={{ marginBottom: 16 }}
        prefix={<SearchOutlined aria-hidden />}
        aria-label="搜索节点"
        placeholder="搜索节点、国家、IP 类型、端口或协议"
        allowClear
        value={query}
        onChange={(e) => setQuery(e.target.value)}
      />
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
      <Table<Row>
        className="rl-table"
        rowKey="id"
        size="middle"
        loading={busy}
        scroll={{ x: 1210 }}
        pagination={{ pageSize: 10, hideOnSinglePage: true }}
        locale={{ emptyText: '没有匹配的中转节点' }}
        dataSource={rows.filter((r) =>
          search === 'ss'
            ? r.inbound === 'shadowsocks'
            : [
                r.label,
                r.protocol === 'direct' ? '' : countryName(r.country),
                r.port,
                r.inbound,
                names[r.protocol],
                r.ip_type && ipTypeNames[r.ip_type],
              ]
                .join(' ')
                .toLowerCase()
                .includes(search),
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
                    <Tag color="geekblue">
                      {r.ipdunar_ref ? 'ipdunar · 动态会话' : 'IPRoyal · ' + r.royal_session}
                    </Tag>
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
                  <CountryLabel code={r.country} />
                </span>
              ) : (
                <Tag color="gold">待选择</Tag>
              ),
          },
          {
            title: '入站协议',
            width: 102,
            render: (_, r) =>
              r.inbound === 'shadowsocks' ? (
                <Tag color="purple" title="Shadowsocks · 仅 TCP">
                  SS
                </Tag>
              ) : (
                <Tag color="blue">{r.inbound.toUpperCase()}</Tag>
              ),
          },
          { title: '端口', dataIndex: 'port' },
          {
            title: '出站协议',
            width: 110,
            render: (_, r) => (
              <div className="rl-outbound">
                <Tag color={r.protocol === 'direct' ? 'gold' : r.protocol ? 'cyan' : 'red'}>
                  {names[r.protocol] || '检查路由'}
                </Tag>
                <IPTypeTag type={r.ip_type} />
              </div>
            ),
          },
          {
            title: '出口 IP / DNS',
            render: (_, r) => {
              const n = checks.get(r.node_id);
              const disabledRoyal = !!r.royal_session && !r.enabled && n?.health === 'disabled';
              return (
                <div className="rl-result">
                  <span className="rl-ip-line">
                    出口 IP
                    {n?.exit_ip ? (
                      <QualityLink source={qualitySetting.source} ip={n.exit_ip} display="ip" />
                    ) : (
                      '—'
                    )}
                    {r.royal_session &&
                    n?.exit_ip &&
                    n.royal_expires_at &&
                    n.royal_expires_at > 0 ? (
                      <RoyalCountdown
                        deadline={n.royal_expires_at - serverOffset}
                        minutes={n.royal_minutes}
                      />
                    ) : null}
                  </span>
                  {r.royal_session &&
                    (qualitySetting.enabled === false ? (
                      <Typography.Text type="secondary">IP 质量查询已关闭</Typography.Text>
                    ) : (
                      <RoyalQuality
                        compact
                        source={qualitySetting.source}
                        ip={n?.exit_ip ?? ''}
                        country={r.country}
                        quality={n?.quality}
                        invalid={qualityIssue(r, n)}
                        serverOffset={serverOffset}
                        sessionExpiry={n?.royal_expires_at}
                        failureHint={
                          <Button
                            type="link"
                            size="small"
                            aria-label={'为' + r.label + '重新生成会话号'}
                            title="生成新会话号，确认后才切换"
                            disabled={royalBusy}
                            onClick={() => openRoyal(r)}
                          >
                            重新生成
                          </Button>
                        }
                      />
                    ))}
                  <RelayDiagnostics
                    key={[r.node_id, r.protocol, r.royal_session, r.enabled].join(':')}
                    row={r}
                    info={n}
                    disabled={
                      busy ||
                      checking ||
                      !!checkError ||
                      !r.protocol ||
                      applying.has(r.node_id) ||
                      (pendingRoyal && royal?.node_id === r.node_id) ||
                      (!!n?.royal_session && n.royal_session !== r.royal_session) ||
                      (!disabledRoyal && !canCheck(r))
                    }
                    check={() => check('check', r.node_id)}
                    refresh={() =>
                      results().catch(() => setCheckError('无法更新检测结果，请刷新。'))
                    }
                  />
                  {r.protocol !== 'socks5h' && n?.Resolver && (
                    <Typography.Text type="secondary">{n.Resolver}</Typography.Text>
                  )}
                </div>
              );
            },
          },
          {
            title: '运行与检测',
            minWidth: 150,
            render: (_, r) => {
              const n = checks.get(r.node_id);
              if (checkError || (!n && r.node_id)) return <Tag>状态未确认</Tag>;
              if (!n) return '—';
              const failure = diagnosticText(n.Failure);
              const reason = failure && failure !== dnsRetry && failure !== dnsMismatch && (
                <Typography.Text type="warning">{failure}</Typography.Text>
              );
              if (n.health === 'paused')
                return (
                  <div className="rl-result">
                    <Tag color="red">已暂停 · 中国大陆 DNS</Tag>
                    {!n.Checking && reason}
                    <Typography.Text type="secondary">
                      {n.paused_at && new Date(n.paused_at).toLocaleString()}{' '}
                      {r.protocol === 'socks5h'
                        ? '请切回普通 SOCKS5 复检 DNS，换协议不会解除暂停'
                        : n.Checking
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
                      {failure || '请检查入站和路由配置'}
                    </Typography.Text>
                  </div>
                );
              if (n.health !== 'ready')
                return (
                  <div className="rl-result">
                    <Tag>{health[n.health] || '不可用'}</Tag>
                    {n.health === 'disabled' && reason}
                  </div>
                );
              if (!n.checked_at && !failure)
                return (
                  <Tag>
                    {r.royal_session && n.exit_ip
                      ? r.protocol === 'socks5h'
                        ? '已测 IP'
                        : '已测 IP · 待检 DNS'
                      : '已启用 · 未检测'}
                  </Tag>
                );
              const region = n.ResolverCountry || n.resolver_country;
              const mismatch =
                r.protocol !== 'socks5h' &&
                (!failure || failure === dnsMismatch) &&
                region &&
                r.country &&
                region !== r.country;
              return (
                <div className="rl-result">
                  <span>
                    <Tag color={mismatch || failure ? 'orange' : 'green'}>
                      {mismatch
                        ? 'DNS 国家不符'
                        : failure
                          ? '已启用 · 检测异常'
                          : r.protocol === 'socks5h'
                            ? '出口正常'
                            : '正常'}
                    </Tag>
                  </span>
                  {mismatch ? (
                    <Typography.Text type="warning">仅提醒，未停用</Typography.Text>
                  ) : (
                    reason
                  )}
                  {n.checked_at && (
                    <Typography.Text type="secondary">
                      {new Date(n.checked_at).toLocaleString()}
                    </Typography.Text>
                  )}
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
            width: 368,
            className: 'rl-action-cell',
            render: (_, r) => (
              <Space className="rl-actions" size={6}>
                {r.royal_session && (
                  <Button
                    className="rl-change-ip"
                    disabled={royalBusy}
                    onClick={() => openRoyal(r)}
                  >
                    检测 / 更换 IP
                  </Button>
                )}
                <DeleteNodeButton
                  id={r.node_id}
                  name={r.label}
                  disableFirst={r.enabled}
                  busy={busy || checking || applying.has(r.node_id)}
                  setBusy={setBusy}
                  setError={setError}
                  onDeleted={load}
                />
                <Button
                  icon={<EditOutlined aria-hidden />}
                  disabled={!r.node_id || busy || applying.has(r.node_id) || !r.protocol}
                  onClick={() =>
                    editor.current?.edit({
                      node_id: r.node_id,
                      inbound: r.inbound,
                      sni: r.sni,
                      name: r.label,
                      country: r.country || '',
                      ip_type_detected: r.ip_type_detected ?? r.ip_type,
                      ip_type_override: r.ip_type_override,
                      enabled: r.enabled,
                      type: r.protocol === 'direct' ? 'server_direct' : 'residential',
                    })
                  }
                >
                  编辑
                </Button>
                <Button
                  disabled={!r.protocol || busy || applying.has(r.node_id)}
                  icon={<QrcodeOutlined aria-hidden />}
                  onClick={() => show(r)}
                >
                  分享
                </Button>
              </Space>
            ),
          },
        ]}
      />
      <Typography.Text type="secondary">
        点击 DNS 地区可复检，点击「测延迟」可查看经出口访问测试站的耗时。
        {rows.some((r) => r.royal_session) &&
          '已停用的动态会话可单独测试，节点不会启用，检测会消耗代理流量。'}
        <br />
        首次启用或配置变化后检测一次。SOCKS5H 不检测 DNS 地区。其他线路检测到中国大陆 DNS
        会立即暂停该节点，其他地区不符仅提醒。住宅代理故障时不会切换到直连。
      </Typography.Text>
      <StudioNet ref={editor} reload={load} />
      <Modal
        open={!!royal}
        title={'检测 / 更换 IP · ' + (royal?.label ?? '')}
        footer={null}
        closable={!pendingRoyal}
        onCancel={() => {
          if (!pendingRoyal) setRoyal(undefined);
        }}
      >
        <Space orientation="vertical" size="middle" style={{ width: '100%' }}>
          <Space wrap>
            {royal?.ipdunar_ref ? (
              <Typography.Text strong>ipdunar · 仅更换用户名中的会话号</Typography.Text>
            ) : (
              <>
                当前会话 <Typography.Text code>{royal?.royal_session}</Typography.Text>
              </>
            )}
            <Button
              loading={royalAction === 'current'}
              disabled={pendingRoyal}
              onClick={() => {
                if (royal) void runRoyal(royal);
              }}
            >
              检测当前 IP
            </Button>
          </Space>
          <Typography.Text type="secondary">
            检测当前 IP 不会更换会话。
            {royal?.protocol === 'socks5h'
              ? remoteDNSHint
              : '点击列表中的「实测 DNS 地区」或「测延迟」可分别测试。'}
          </Typography.Text>
          {probe && royal && (
            <Space orientation="vertical" size={4}>
              {probe.switched && !stale && (
                <Typography.Text
                  type={probe.previousIP === probe.ip ? 'warning' : 'success'}
                  role="status"
                >
                  {probe.previousIP === probe.ip
                    ? '会话已更换，但出口 IP 与上次相同。可重新生成会话号再试。'
                    : probe.previousIP
                      ? '会话已更换，出口 IP 已变化。'
                      : '新会话已保存。'}
                </Typography.Text>
              )}
              <QualityLink source={qualitySetting.source} ip={probe.ip} display="exit" />
              {qualitySetting.enabled === false || probe.quality_enabled === false ? (
                <Typography.Text type="secondary">IP 质量查询已关闭</Typography.Text>
              ) : (
                <>
                  <RoyalQuality
                    ip={probe.ip}
                    source={qualitySetting.source}
                    country={royal.country}
                    quality={checked ? checked.quality : probe.quality}
                    invalid={
                      stale
                        ? '当前会话或出口已变化，请刷新后重新检测。'
                        : qualityIssue(royal, checked)
                    }
                    serverOffset={serverOffset}
                    sessionExpiry={checked?.royal_expires_at}
                    failureHint={
                      <Typography.Text type="warning" role="status">
                        {manualSession || !nextSession
                          ? '建议重新生成会话号，确认后再切换。'
                          : '已随机生成新会话号，点击「检测并更换IP」后才会切换。'}
                      </Typography.Text>
                    }
                  />
                  {!stale && (
                    <Typography.Text type="secondary">
                      {[probe.country_name, probe.city_name, probe.as].filter(Boolean).join(' · ')}
                    </Typography.Text>
                  )}
                </>
              )}
            </Space>
          )}
          {royalError && <Alert type="error" showIcon title={royalError} />}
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
                  setManualSession(true);
                  setNextSession(e.target.value.trim());
                }}
              />
              <Button
                disabled={pendingRoyal}
                onClick={() => {
                  setManualSession(false);
                  setNextSession(
                    randomSession(!!royal?.ipdunar_ref, royal?.royal_session, nextSession),
                  );
                }}
              >
                随机生成
              </Button>
            </Space.Compact>
          </div>
          <Typography.Text type="secondary">
            先检测新出口，成功后保存。新 IP 可能与原 IP 相同。应用时 Xray
            会重启，其他节点也会短暂断开。
          </Typography.Text>
          <Button
            type="primary"
            loading={royalAction === 'change'}
            disabled={
              pendingRoyal ||
              !/^[a-zA-Z0-9]{8}$/.test(nextSession) ||
              nextSession === royal?.royal_session
            }
            onClick={() => {
              if (royal) void runRoyal(royal, nextSession);
            }}
          >
            检测并更换IP
          </Button>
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
          <Space orientation="vertical" size="middle" style={{ width: '100%' }}>
            <Alert
              showIcon
              type="warning"
              title="此链接可直接连接节点"
              description="停用或删除订阅无法收回此链接。如需单独管理使用权限，请到「订阅管理」创建订阅。"
            />
            <QRCode type="svg" size={220} color="#111" bgColor="#fff" value={selected.link} />
            <CopyLink {...selected} />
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
