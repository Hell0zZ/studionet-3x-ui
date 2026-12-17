import { countries } from './countries';
import type { IPQuality } from './RoyalQuality';
import CountrySelect from './CountrySelect';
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
import { Alert, Button, Card, Input, Modal, Popconfirm, Select, Space, Typography } from 'antd';
import { ApiOutlined, ReloadOutlined } from '@ant-design/icons';
import { HttpUtil } from '@/utils';
import Subscriptions, { type Grant, type GrantFeedback } from './Subscriptions';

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
type View = {
  PreviewOrigin?: string;
  ServerName: string;
  Entry: string;
  Server: string;
  Running: boolean;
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
  const [grantFeedback, setGrantFeedback] = useState<GrantFeedback>();
  const [sni, setSNI] = useState('');
  const [line, setLine] = useState<EditableNode>(),
    [country, setCountry] = useState(''),
    [label, setLabel] = useState('');
  const [editing, setEditing] = useState(false);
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
  // Only name and address drafts survive page changes. Fetch links on demand.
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
    setGrantFeedback(undefined);
    const res = await HttpUtil.post<View>(
      '/panel/api/xray/studio',
      { Action, ...fields },
      { silent: true },
    );
    if (!res.success || !res.obj) {
      setBusy(false);
      setError(res.msg || '读取失败，请刷新重试。');
      return;
    }
    if (res.obj.Entry) onEntry(res.obj.Entry);
    if (Action === 'line') {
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
    setEntry(draftRef?.current.entry ?? (res.obj.Entry || auto));
    setEditing(draftRef?.current.entry !== undefined);
    if (Action === 'saveServer') {
      setNotice(view?.ServerName ? '设置已保存，软路由下次同步时更新。' : '服务器设置已保存。');
    }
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
  const nodeStatus = (n: NodeInfo) =>
    n.health === 'offline' && view?.Running ? '正在应用' : health[n.health] || '不可用';
  const grants = view && (
    <div className="sn-simple">
      <div className="sn-box">
        <label htmlFor="sn-name">
          <strong>本服务器名称</strong>
        </label>
        <div className="sn-row">
          <Input
            id="sn-name"
            disabled={busy}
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
              保存名称
            </Button>
          )}
        </div>
        {(view.Entry || detected) && !editing && (
          <Typography.Text type="secondary">
            {view.Entry ? '公网地址' : '已识别服务器公网 IP'}　{view.Entry || detected}
            <Button
              type="link"
              size="small"
              aria-label="修改公网地址"
              disabled={busy}
              onClick={() => setEditing(true)}
            >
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
              disabled={busy}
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
                保存设置
              </Button>
              {editing && (
                <Button
                  disabled={busy}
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
      {notice && <Alert showIcon type="success" title={notice} />}
      {view.Entry && !url && (
        <Alert
          type="warning"
          showIcon
          title="请用软路由可访问的 HTTP 或 HTTPS 地址打开面板，再复制订阅链接。"
          description="本机地址仅在当前电脑有效。"
        />
      )}
      <Subscriptions
        grants={view.Grants ?? []}
        serverID={view.Server}
        configured={!!(view.ServerName && view.Entry)}
        nodes={view.Nodes ?? []}
        preview={view.PreviewNodes}
        feedback={grantFeedback}
        setFeedback={setGrantFeedback}
        url={url}
        busy={busy}
        setBusy={(pending) => {
          if (pending) {
            setNotice('');
            setError('');
          }
          setBusy(pending);
        }}
        status={nodeStatus}
        onChange={(changes) => setView({ ...view, ...changes })}
      />
    </div>
  );
  if (draftRef) {
    return (
      <Card
        className="sn-subscription"
        title={
          <Space>
            <ApiOutlined aria-hidden />
            订阅管理
          </Space>
        }
        extra={
          <Button
            type="text"
            loading={busy}
            icon={<ReloadOutlined aria-hidden />}
            onClick={() => run()}
          >
            刷新
          </Button>
        }
      >
        {error && !line && (
          <Alert
            type="error"
            title={error}
            action={<Button onClick={() => run()}>重新读取</Button>}
          />
        )}
        {grants ?? (busy ? '正在读取…' : null)}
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
              如需删除，请先在节点列表停用，再点击「删除节点」。
            </Typography.Text>
          ) : (
            line && (
              <DeleteNodeButton
                id={line.node_id}
                name={line.name}
                busy={busy}
                setBusy={setBusy}
                setError={setError}
                onDeleted={async () => {
                  setLine(undefined);
                  await reload?.();
                }}
              />
            )
          )}
        </Space>
      </Modal>
    </>
  );
}

export function DeleteNodeButton({
  id,
  name,
  busy,
  setBusy,
  setError,
  onDeleted,
}: {
  id: string;
  name: string;
  busy: boolean;
  setBusy: (busy: boolean) => void;
  setError: (error: string) => void;
  onDeleted: () => Promise<void>;
}) {
  async function remove() {
    if (!id || busy) return;
    setBusy(true);
    setError('');
    try {
      const res = await HttpUtil.post(
        '/panel/api/xray/studio',
        { Action: 'delete', ID: id },
        { silent: true },
      );
      if (!res.success) {
        setError('删除失败。请确认节点已停用，且专属出站和路由没有被修改或被其他规则引用。');
        return;
      }
      await onDeleted();
    } catch {
      setError('请求中断，请刷新后核对节点状态。');
    } finally {
      setBusy(false);
    }
  }
  return (
    <Popconfirm
      title={'确认删除「' + name + '」？'}
      description="将移除节点和专属配置，所有用户的该节点链接均会失效。重建同名节点后需重新绑定。此操作无法撤销。"
      styles={{ root: { maxWidth: 'min(340px, 92vw)' } }}
      okText="确认删除"
      okButtonProps={{ danger: true }}
      cancelText="取消"
      onConfirm={remove}
    >
      <Button danger disabled={!id || busy}>
        删除节点
      </Button>
    </Popconfirm>
  );
}
