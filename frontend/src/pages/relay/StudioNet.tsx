import { countries } from './countries';
import type { IPQuality } from './RoyalQuality';
import CountrySelect, { CountryLabel } from './CountrySelect';
import { publicEntry, subscriptionURL } from './address';
import {
  useEffect,
  useEffectEvent,
  useRef,
  useState,
  useImperativeHandle,
  type Ref,
  type RefObject,
} from 'react';
import {
  Alert,
  Button,
  Card,
  Input,
  Modal,
  Popconfirm,
  Select,
  Space,
  Tag,
  Typography,
} from 'antd';
import {
  ApiOutlined,
  ReloadOutlined,
  CopyOutlined,
  CheckOutlined,
  SettingOutlined,
} from '@ant-design/icons';
import { HttpUtil } from '@/utils';
import { copyLink } from './CopyLink';

type DNS = { provider: string; strict: boolean };
export type NodeInfo = {
  protocol?: string;
  node_id: string;
  type: string;
  name: string;
  enabled: boolean;
  health: string;
  block_reason?: string;
  paused_at?: string;
  country: string;
  exit_ip: string;
  royal_session?: string;
  quality?: IPQuality;
  royal_minutes?: number;
  royal_expires_at?: number;
  checked_at: string;
  dns: DNS;
  Checking: boolean;

  Resolver: string;
  ResolverCountry: string;
  resolver_country?: string;
  Evidence: string;
  Failure: string;
  Millis: number;
};
type Grant = {
  CanCopy: boolean;
  ID: string;
  Name: string;
  Scope: string;
  Filter: string;
  Enabled: boolean;
};
type View = {
  PreviewOrigin?: string;
  ServerName: string;
  Entry: string;
  Server: string;
  Running: boolean;
  Token: string;
  Nodes: NodeInfo[];
  PreviewNodes?: NodeInfo[];
  Grants: Grant[];
};
export const health: Record<string, string> = {
  ready: '可用',
  paused: '中国大陆 DNS · 已暂停',
  changed: '出口变更',
  pending: '待检测',
  disabled: '已停用',
  offline: '内核离线',
  applying: '正在应用',
  failed: '配置异常',
  unknown: '待核验',
  stale: '检测过期',
};
type EditableNode = Pick<NodeInfo, 'name' | 'type' | 'country' | 'node_id' | 'enabled'> & {
  inbound: string;
  sni?: string;
};
export type NodeEditor = { edit: (n: EditableNode) => void };
export type SubscriptionDraft = { name?: string; entry?: string };
export default function StudioNet({
  reload,
  onEntry,
  ref,
  draftRef,
}: {
  reload?: () => Promise<void>;
  onEntry: (entry: string) => void;
  ref?: Ref<NodeEditor>;
  draftRef?: RefObject<SubscriptionDraft>;
}) {
  const [busy, setBusy] = useState(!!draftRef);
  const [view, setView] = useState<View>(),
    [error, setError] = useState(''),
    [entry, setEntry] = useState('');
  const [name, setName] = useState('');
  const [notice, setNotice] = useState('');
  const [sni, setSNI] = useState('');
  const [line, setLine] = useState<EditableNode>(),
    [country, setCountry] = useState(''),
    [label, setLabel] = useState('');
  const [advanced, setAdvanced] = useState(false),
    [editing, setEditing] = useState(false),
    [copied, setCopied] = useState('');
  const url = subscriptionURL(view?.PreviewOrigin || location.origin, window.X_UI_BASE_PATH || '/');
  const [detected, setDetected] = useState('');
  async function detect() {
    const status = await HttpUtil.get<{ publicIP?: { ipv4?: string; ipv6?: string } }>(
      '/panel/api/server/status',
      undefined,
      { silent: true },
    );
    const ips = status.obj?.publicIP;
    return (
      publicEntry(ips?.ipv4) ||
      publicEntry(ips?.ipv6) ||
      publicEntry(location.hostname.replace(/^\[|\]$/g, ''))
    );
  }
  // Only the subscription page requests the subscription token. Keep unsaved
  // name/address edits in memory across relay views, never the token.
  const initialLoad = useEffectEvent(() => run('server', {}, true));
  const started = useRef(false);
  useEffect(() => {
    if (draftRef && !started.current) {
      started.current = true;
      void initialLoad();
    }
  }, [draftRef]);
  async function run(Action = 'server', fields: Record<string, unknown> = {}, restore = false) {
    setBusy(true);
    setError('');
    setNotice('');
    const res = await HttpUtil.post<View>(
      '/panel/api/xray/studio',
      { Action, ...fields },
      { silent: true },
    );
    if (!res.success || !res.obj) {
      setBusy(false);
      setError(
        Action === 'delete'
          ? '删除失败。请确认节点已停用，且专属出站和路由没有被修改或被其他规则引用。'
          : res.msg || '读取失败，请刷新重试。',
      );
      return;
    }
    if (res.obj.Entry) onEntry(res.obj.Entry);
    if (Action === 'line' || Action === 'delete') {
      setLine(undefined);
      await reload?.();
      setBusy(false);
      return;
    }
    const auto = res.obj.Entry ? '' : res.obj.PreviewOrigin ? '203.0.113.25' : await detect();
    setBusy(false);
    setDetected(auto);
    setView(res.obj);
    if (draftRef && !restore) draftRef.current = {};
    setName(draftRef?.current.name ?? res.obj.ServerName ?? '');
    setCopied('');
    setEntry(draftRef?.current.entry ?? (res.obj.Entry || auto));
    setEditing(draftRef?.current.entry !== undefined);
    if (Action === 'rotate') setNotice('链接已重置，请复制新链接并更新所有使用它的软路由。');
    if (Action === 'saveServer' && view?.ServerName && view.ServerName !== res.obj.ServerName)
      setNotice('名称已保存，订阅链接不变。下次拉取时会返回新名称。');
    if (!res.obj.Token && res.obj.ServerName && Action !== 'server') await run('server');
  }
  useImperativeHandle(ref, () => ({ edit }));
  function edit(n: EditableNode) {
    setError('');
    setLine(n);
    setSNI(n.sni ?? '');
    setLabel(n.name);
    setCountry(n.type === 'server_direct' ? '' : n.country);
  }
  const changingSNI = !!line?.sni && line.sni !== sni;
  const metadataChanged = !!line && (label.trim() !== line.name || country !== line.country);
  async function saveSNI() {
    if (!line || busy || metadataChanged) return;
    setBusy(true);
    setError('');
    try {
      const res = await HttpUtil.post<boolean>(
        '/panel/api/xray/relay/sni',
        { node: line.node_id, current: line.sni, next: sni },
        { silent: true },
      );
      if (!res.success) {
        setError(res.msg || '未能修改域名，请刷新重试。');
        return;
      }
      setLine(undefined);
      await reload?.();
    } catch {
      setError('请刷新列表并核对当前域名。');
    } finally {
      setBusy(false);
    }
  }
  const link = url && view?.Token ? url + '#token=' + view.Token : '';
  const preview = view?.PreviewNodes ?? view?.Nodes ?? [];
  const ready = preview.filter((n) => n.health === 'ready').length;
  const grants = view && (
    <div className="sn-simple">
      <Typography.Text type="secondary">
        每台服务器一个订阅链接。「StudioNet 手机管理」v1.0.9 及以上版本可同步 VLESS 和 SS
        节点，旧版只同步 VLESS。
      </Typography.Text>
      <div className="sn-box">
        <label htmlFor="sn-name">
          <strong>本服务器名称</strong>
        </label>
        <div className="sn-row">
          <Input
            id="sn-name"
            value={name}
            maxLength={64}
            placeholder="例如 香港服务器01"
            onChange={(e) => {
              if (draftRef) draftRef.current.name = e.target.value;
              setName(e.target.value);
            }}
          />
          {(view.Entry || detected) && !editing && (
            <Button
              type={name.trim() === view.ServerName ? 'default' : 'primary'}
              disabled={!name.trim() || name.trim() === view.ServerName}
              loading={busy}
              onClick={() => run('saveServer', { Name: name.trim(), Entry: entry })}
            >
              {view.ServerName ? '保存名称' : '生成订阅链接'}
            </Button>
          )}
        </div>
        {detected && !editing && (
          <Typography.Text type="secondary">
            已识别服务器公网 IP　{detected}{' '}
            <Button type="link" size="small" onClick={() => setEditing(true)}>
              修改
            </Button>
          </Typography.Text>
        )}
        {(!view.Entry && !detected) || editing ? (
          <>
            <label htmlFor="sn-host">服务器公网地址</label>
            {!view.Entry && !detected && (
              <Typography.Text type="secondary">
                暂未识别到公网 IP，请刷新重试，或手动填写服务器地址。
              </Typography.Text>
            )}
            <Input
              id="sn-host"
              value={entry}
              placeholder="公网 IP 或域名，不带端口"
              onChange={(e) => {
                if (draftRef) draftRef.current.entry = e.target.value.trim();
                setEntry(e.target.value.trim());
              }}
            />
            <Space>
              <Button
                type="primary"
                loading={busy}
                disabled={!entry || !name.trim()}
                onClick={() => run('saveServer', { Name: name.trim(), Entry: entry })}
              >
                {view.ServerName ? '保存' : '生成订阅链接'}
              </Button>
              {editing && (
                <Button
                  onClick={() => {
                    if (draftRef) delete draftRef.current.entry;
                    setEntry(view.Entry || detected);
                    setEditing(false);
                  }}
                >
                  取消
                </Button>
              )}
            </Space>
          </>
        ) : null}
      </div>
      {view.PreviewOrigin && (
        <Typography.Text type="secondary">
          本地演示 · 公网 IP 和订阅链接均为模拟数据
        </Typography.Text>
      )}
      {view.Token && !url && (
        <Alert
          type="warning"
          showIcon
          title="请用软路由可访问的 HTTP 或 HTTPS 地址打开面板，再复制订阅链接。"
          description="本机地址仅在当前电脑有效。"
        />
      )}
      {link && (
        <>
          <div>
            <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between' }}>
              <strong>订阅链接</strong>
              <Popconfirm
                title="确认重置订阅链接？"
                description="旧链接将无法再拉取订阅，已下载的节点凭据仍可能有效。请给所有软路由更换链接。"
                okText="确认重置"
                cancelText="取消"
                okButtonProps={{ danger: true }}
                onConfirm={() => run('rotate', { ID: view.Server })}
              >
                <Button
                  type="text"
                  size="small"
                  disabled={busy || editing || name.trim() !== view.ServerName}
                  icon={<ReloadOutlined aria-hidden />}
                >
                  重置链接
                </Button>
              </Popconfirm>
            </div>
            <div className="sn-row">
              <Input
                aria-label="订阅链接"
                value={link}
                readOnly
                onFocus={(e) => e.target.select()}
              />
              <Button
                type="primary"
                disabled={busy}
                icon={
                  copied === 'ok' ? <CheckOutlined aria-hidden /> : <CopyOutlined aria-hidden />
                }
                onClick={async () => setCopied((await copyLink(link)) ? 'ok' : 'error')}
              >
                {copied === 'ok' ? '已复制' : '复制订阅链接'}
              </Button>
            </div>
          </div>
          {notice && <Alert showIcon type="success" title={notice} />}
          {copied === 'error' && (
            <Typography.Text type="danger">请手动选择并复制链接</Typography.Text>
          )}
          <Typography.Text type="secondary">
            将链接粘贴到软路由的「StudioNet 手机管理」。通常约 30
            分钟同步一次，修改节点后可在软路由点击「立即同步」。
          </Typography.Text>
        </>
      )}
      {view.ServerName && (
        <div>
          <strong>
            {view.ServerName} · {preview.length} 个节点 · {ready} 个可用
          </strong>
          <div className="sn-row" style={{ flexWrap: 'wrap' }}>
            {preview.map((n) => (
              <Tag key={n.node_id} color={n.health === 'ready' ? 'green' : 'default'}>
                {n.name} · {n.protocol === 'ss' ? 'SS' : 'VLESS'}
                {' · '}
                {n.type === 'server_direct' ? '直连' : <CountryLabel code={n.country} />}
                {n.health === 'ready'
                  ? ''
                  : ' · ' +
                    (n.health === 'offline' && view.Running
                      ? '正在应用'
                      : health[n.health] || '不可用')}
              </Tag>
            ))}
          </div>
        </div>
      )}
      <div className="sn-bottom">
        <Button
          type="text"
          icon={<SettingOutlined aria-hidden />}
          onClick={() => setAdvanced(true)}
        >
          高级设置
        </Button>
        <Button
          type="text"
          loading={busy}
          icon={<ReloadOutlined aria-hidden />}
          onClick={() => run()}
        >
          刷新
        </Button>
      </div>
    </div>
  );
  if (draftRef) {
    return (
      <Card
        className="sn-subscription"
        title={
          <Space>
            <ApiOutlined aria-hidden />
            {advanced ? '订阅管理 · 高级设置' : '订阅管理'}
          </Space>
        }
      >
        {error && !line && (
          <Alert
            type="error"
            title={error}
            action={<Button onClick={() => run()}>重新读取</Button>}
          />
        )}
        {!advanced ? (
          view ? (
            grants
          ) : busy ? (
            '正在读取…'
          ) : null
        ) : (
          <>
            <Space wrap>
              <Button onClick={() => setAdvanced(false)}>返回订阅管理</Button>
              <Tag>{view?.Running ? 'Xray 运行中' : 'Xray 未运行'}</Tag>
              <Typography.Text type="secondary">{view?.Entry}</Typography.Text>
              <Button
                onClick={() => {
                  setEditing(true);
                  setAdvanced(false);
                }}
              >
                修改公网地址
              </Button>
              {view?.Grants?.filter((g) => g.ID !== view.Server).map((g) => (
                <Popconfirm
                  key={g.ID}
                  title="确认停用这个旧版订阅？"
                  onConfirm={() => run('revoke', { ID: g.ID })}
                >
                  <Button danger>移除旧订阅 · {g.Name}</Button>
                </Popconfirm>
              ))}
              <Button loading={busy} onClick={() => run()}>
                刷新
              </Button>
            </Space>
          </>
        )}
      </Card>
    );
  }
  return (
    <>
      <Modal
        open={!!line}
        title="编辑节点"
        okText={changingSNI ? '保存并应用域名' : '保存修改'}
        cancelText="取消"
        okButtonProps={{
          disabled: changingSNI
            ? busy
            : !label.trim() ||
              (line?.type === 'residential' && !countries.some((c) => c.value === country)),
        }}
        confirmLoading={busy}
        cancelButtonProps={{ disabled: busy }}
        mask={{ closable: !busy }}
        keyboard={!busy}
        closable={!busy}
        onCancel={() => setLine(undefined)}
        onOk={() =>
          changingSNI
            ? saveSNI()
            : run('line', {
                ID: line?.node_id,
                Name: label.trim(),
                Country: country,
              })
        }
      >
        <Space orientation="vertical" size="middle" style={{ width: '100%' }}>
          {error && <Alert type="error" title={error} />}
          <label htmlFor="sn-node" style={{ display: 'grid', gap: 6 }}>
            节点名称
            <Input
              id="sn-node"
              disabled={changingSNI}
              aria-label="节点名称"
              maxLength={64}
              placeholder="请输入节点名称"
              value={label}
              onChange={(e) => setLabel(e.target.value)}
            />
          </label>
          {line?.type === 'residential' && (
            <label htmlFor="sn-country" style={{ display: 'grid', gap: 6 }}>
              出口国家
              <CountrySelect
                id="sn-country"
                disabled={changingSNI}
                aria-label="出口国家"
                value={country || undefined}
                onChange={setCountry}
              />
            </label>
          )}
          {line?.sni && (
            <details key={line.node_id}>
              <summary style={{ cursor: 'pointer' }}>高级设置 · REALITY 域名</summary>
              <div style={{ display: 'grid', gap: 8, marginTop: 12 }}>
                <label htmlFor="sn-sni">目标域名（SNI）</label>
                <Select
                  id="sn-sni"
                  aria-label="目标域名（SNI）"
                  value={sni}
                  disabled={busy || metadataChanged}
                  onChange={setSNI}
                  options={[
                    'www.apple.com',
                    'www.intel.com',
                    'www.adobe.com',
                    'www.python.org',
                    'www.kernel.org',
                    'www.mozilla.org',
                    'www.cisco.com',
                    'www.microsoft.com',
                  ].map((value) => ({
                    value,
                    label: value === 'www.apple.com' ? value + '（默认）' : value,
                  }))}
                />
                {metadataChanged && (
                  <Typography.Text type="secondary">
                    请先保存名称或国家，再修改域名。
                  </Typography.Text>
                )}
              </div>
            </details>
          )}
          {changingSNI ? (
            <Alert
              type="warning"
              showIcon
              title="保存后请重新分享节点链接"
              description="应用时连接可能短暂中断。旧链接需要重新导入，软路由下次同步后生效。节点端口、密钥和出口代理保持不变。"
            />
          ) : (
            <Typography.Text type="secondary">
              {line?.inbound === 'shadowsocks'
                ? '「StudioNet 手机管理」v1.0.9 及以上版本将在下次同步时更新 SS 节点。'
                : '修改将在软路由下次同步时生效。'}
              端口和连接凭据保持不变。
            </Typography.Text>
          )}
          {line?.enabled ? (
            <Typography.Text type="secondary">
              如需删除，请先在节点列表停用，再打开「编辑」。
            </Typography.Text>
          ) : (
            <Popconfirm
              title={'确认删除「' + line?.name + '」？'}
              description={
                line?.inbound === 'shadowsocks'
                  ? '删除后 SS 链接失效。重建同名节点后，需在软路由重新绑定。此操作无法撤销。'
                  : '将移除节点及其专属配置，无法撤销。重建同名节点后，需在软路由重新绑定。'
              }
              okText="确认删除"
              okButtonProps={{ danger: true }}
              cancelText="取消"
              onConfirm={() => run('delete', { ID: line?.node_id })}
            >
              <Button danger disabled={busy}>
                删除节点
              </Button>
            </Popconfirm>
          )}
        </Space>
      </Modal>
    </>
  );
}
