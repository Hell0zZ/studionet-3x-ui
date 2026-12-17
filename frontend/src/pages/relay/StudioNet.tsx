import { countries } from './countries';
import type { IPQuality } from './RoyalQuality';
import CountrySelect from './CountrySelect';
import { IPTypeSelect } from './IPTypeTag';
import ProxyEditor, { useProxyEdit } from './ProxyEditor';
import type { IPChoice, IPType } from './parse';
import { publicEntry, subscriptionURL, validEntry } from './address';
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
  ip_type_detected?: IPType;
  ip_type_override?: IPChoice;
};
export type NodeEditor = { edit: (n: EditableNode) => void };
export type SubscriptionDraft = { entry?: string };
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
  const [view, setView] = useState<View>();
  const [error, setError] = useState('');
  const [entryDraft, setEntryDraft] = useState<string>();
  const [grantFeedback, setGrantFeedback] = useState<GrantFeedback>();
  useEffect(() => {
    if (grantFeedback?.type !== 'success') return;
    // A repeated action with identical text still gets its own three seconds.
    const timer = window.setTimeout(() => {
      setGrantFeedback((current) => (current === grantFeedback ? undefined : current));
    }, 3000);
    return () => window.clearTimeout(timer);
  }, [grantFeedback]);
  const [sni, setSNI] = useState('');
  const proxy = useProxyEdit();
  const [manualType, setManualType] = useState<IPChoice>();
  const [line, setLine] = useState<EditableNode>(),
    [country, setCountry] = useState(''),
    [label, setLabel] = useState('');
  const url = subscriptionURL(view?.PreviewOrigin || location.origin, window.X_UI_BASE_PATH || '/');
  const [detected, setDetected] = useState('');
  const currentEntry = view?.Entry || detected;
  const entry = entryDraft ?? '';
  function changeEntryDraft(value?: string) {
    if (draftRef) draftRef.current = { entry: value };
    setEntryDraft(value);
  }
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
  // Retain only the address draft across sections. Fetch links on demand.
  const initialLoad = useEffectEvent(() => run());
  const started = useRef(false);
  useEffect(() => {
    if (draftRef && !started.current) {
      started.current = true;
      void initialLoad();
    }
  }, [draftRef]);
  async function run(Action = 'server', fields: Record<string, unknown> = {}) {
    setBusy(true);
    setError('');
    setGrantFeedback(undefined);
    try {
      const res = await HttpUtil.post<View>(
        '/panel/api/xray/studio',
        { Action, ...fields },
        { silent: true },
      );
      if (!res.success || !res.obj) {
        setError(res.msg || '读取失败，请刷新重试。');
        return;
      }
      if (res.obj.Entry) onEntry(res.obj.Entry);
      if (Action === 'line') {
        closeEditor();
        await reload?.();
        return;
      }
      const auto = res.obj.Entry ? '' : res.obj.PreviewOrigin ? '203.0.113.25' : await detect();
      setDetected(auto);
      if (Action === 'entry') {
        setView({ ...res.obj, PreviewNodes: res.obj.PreviewNodes ?? view?.PreviewNodes });
        changeEntryDraft();
        setGrantFeedback({ type: 'success', title: '公网地址已保存，软路由下次同步时更新。' });
      } else {
        setView(res.obj);
        setEntryDraft(draftRef?.current.entry);
      }
    } catch {
      setError('请求中断，请刷新后核对设置。');
    } finally {
      setBusy(false);
    }
  }
  useImperativeHandle(ref, () => ({ edit }));
  function closeEditor() {
    setLine(undefined);
    void proxy.open();
  }
  function edit(n: EditableNode) {
    setError('');
    void proxy.open(n.type === 'residential' ? n.node_id : undefined);
    setLine(n);
    setSNI(n.sni ?? '');
    setManualType(n.ip_type_override);
    setLabel(n.name);
    setCountry(n.type === 'server_direct' ? '' : n.country);
  }
  const changingSNI = !!line?.sni && line.sni !== sni;
  const typeChanged = !!line && manualType !== line.ip_type_override;
  const metadataChanged =
    !!line &&
    (label.trim() !== line.name || country !== line.country || typeChanged || proxy.changed);
  async function saveNode() {
    if (!line || busy || !proxy.canSave || (changingSNI && metadataChanged)) return;
    if (!changingSNI && !proxy.changed) {
      return run('line', {
        ID: line.node_id,
        Name: label.trim(),
        Country: country,
        ...(typeChanged && { IPType: manualType ?? 'auto' }),
      });
    }
    setBusy(true);
    setError('');
    try {
      const res = await HttpUtil.post<boolean>(
        changingSNI ? '/panel/api/xray/relay/sni' : '/panel/api/xray/relay/proxy',
        changingSNI
          ? { node: line.node_id, current: line.sni, next: sni }
          : {
              ...proxy.draft,
              node: line.node_id,
              label: label.trim(),
              country,
              ip_type: manualType ?? 'auto',
            },
        { silent: true },
      );
      if (!res.success) {
        setError(
          res.msg || (changingSNI ? '未能修改域名，请刷新重试。' : '未能修改代理，请刷新重试。'),
        );
        return;
      }
      closeEditor();
      await reload?.();
    } catch {
      setError('请刷新列表并核对当前配置。');
    } finally {
      setBusy(false);
    }
  }
  const nodeStatus = (n: NodeInfo) =>
    n.health === 'offline' && view?.Running ? '正在应用' : health[n.health] || '不可用';
  const grants = view && (
    <div className="sn-simple">
      {currentEntry && entryDraft === undefined ? (
        <div className="sn-row sn-entry">
          <Typography.Text type="secondary">
            {view.Entry ? '公网地址' : '已识别服务器公网 IP'}
          </Typography.Text>
          <span>{currentEntry}</span>
          <Button
            type="link"
            size="small"
            aria-label="修改公网地址"
            disabled={busy}
            onClick={() => {
              setGrantFeedback(undefined);
              changeEntryDraft(currentEntry);
            }}
          >
            修改
          </Button>
        </div>
      ) : (
        <>
          <div className="sn-row">
            <label htmlFor="sn-host">服务器公网地址</label>
            <Input
              id="sn-host"
              disabled={busy}
              value={entry}
              maxLength={253}
              status={entry && !validEntry(entry) ? 'error' : undefined}
              placeholder="公网 IP 或域名，不带端口"
              onChange={(e) => changeEntryDraft(e.target.value.trim())}
            />
            <Button
              type="primary"
              loading={busy}
              disabled={!validEntry(entry) || entry === view.Entry}
              onClick={() => run('entry', { Entry: entry })}
            >
              保存地址
            </Button>
            {currentEntry && (
              <Button disabled={busy} onClick={() => changeEntryDraft()}>
                取消
              </Button>
            )}
          </div>
          {entry && !validEntry(entry) ? (
            <Typography.Text type="danger">
              请输入有效的公网 IP 或域名，不含协议、端口和路径。
            </Typography.Text>
          ) : !currentEntry ? (
            <Typography.Text type="secondary">
              未识别到公网 IP，请填写并保存服务器公网地址后再创建订阅。
            </Typography.Text>
          ) : (
            entry !== currentEntry && (
              <Typography.Text type="secondary">
                保存前，创建订阅仍使用 {currentEntry}。
              </Typography.Text>
            )
          )}
        </>
      )}
      {view.PreviewOrigin && (
        <Typography.Text type="secondary">
          本地演示 · 公网 IP 和订阅链接均为模拟数据
        </Typography.Text>
      )}
      {currentEntry && !url && (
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
        configured={!!currentEntry}
        detectedEntry={view.Entry ? undefined : detected}
        nodes={view.Nodes ?? []}
        preview={view.PreviewNodes}
        feedback={grantFeedback}
        setFeedback={setGrantFeedback}
        url={url}
        busy={busy}
        setBusy={(pending) => {
          if (pending) setError('');
          setBusy(pending);
        }}
        status={nodeStatus}
        onChange={({ Entry, ...changes }) => {
          if (Entry) onEntry(Entry);
          setView({ ...view, ...changes, Entry: Entry || view.Entry });
        }}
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
        destroyOnHidden
        width={line?.type === 'residential' ? 660 : 520}
        style={{ top: 24 }}
        title="编辑节点"
        okText={changingSNI ? '保存并应用域名' : '保存修改'}
        cancelText="取消"
        okButtonProps={{
          disabled: changingSNI
            ? busy
            : !proxy.canSave ||
              !label.trim() ||
              (line?.type === 'residential' && !countries.some((c) => c.value === country)),
        }}
        confirmLoading={busy}
        cancelButtonProps={{ disabled: busy }}
        mask={{ closable: !busy }}
        keyboard={!busy}
        closable={!busy}
        onCancel={closeEditor}
        onOk={saveNode}
      >
        <Space orientation="vertical" size="middle" style={{ width: '100%' }}>
          {error && <Alert type="error" title={error} />}
          <div className={line?.type === 'residential' ? 'rl-edit-meta' : undefined}>
            <label htmlFor="sn-node" style={{ display: 'grid', gap: 6 }}>
              节点名称
              <Input
                id="sn-node"
                disabled={busy || changingSNI}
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
                  disabled={busy || changingSNI}
                  aria-label="出口国家"
                  value={country || undefined}
                  onChange={setCountry}
                />
              </label>
            )}
            {line?.type === 'residential' && (
              <div style={{ display: 'grid', gap: 6 }}>
                <label htmlFor="sn-ip-type">出口 IP 类型</label>
                <IPTypeSelect
                  id="sn-ip-type"
                  detected={proxy.changed ? proxy.detected : line.ip_type_detected}
                  manual={manualType}
                  onChange={setManualType}
                  disabled={changingSNI || busy}
                />
              </div>
            )}
          </div>
          {typeChanged && !proxy.changed && (
            <Typography.Text type="secondary">
              只调整面板功能，不会更换实际出口。选择静态 IP 会关闭会话工具并清除旧质量报告。
            </Typography.Text>
          )}
          {line?.type === 'residential' && (
            <ProxyEditor
              key={line.node_id}
              edit={proxy}
              disabled={busy || changingSNI}
              fixed={manualType === 'static'}
              onImport={(code) => {
                setManualType(undefined);
                if (code) setCountry(code);
              }}
              retry={() => void proxy.open(line.node_id)}
            />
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
                  <Typography.Text type="secondary">请先保存节点信息，再修改域名。</Typography.Text>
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
          ) : proxy.changed ? (
            <Alert
              type="warning"
              showIcon
              title="修改对所有使用此节点的订阅生效，原链接继续有效。"
              description="请确认出口国家和 IP 类型。应用时 Xray 会重启，其他节点也会短暂断开。"
            />
          ) : (
            <Typography.Text type="secondary">
              {line?.inbound === 'shadowsocks'
                ? '「StudioNet 手机管理」v1.0.9 及以上版本将在下次同步时更新 SS 节点。'
                : '名称和国家将在软路由下次同步时更新。'}
              端口和连接凭据保持不变。
            </Typography.Text>
          )}
          {line?.enabled ? (
            <Typography.Text type="secondary">
              如需删除，请在节点列表点击「删除节点」。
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
                  closeEditor();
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
  disableFirst = false,
  busy,
  setBusy,
  setError,
  onDeleted,
}: {
  id: string;
  name: string;
  disableFirst?: boolean;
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
        { Action: 'delete', ID: id, ...(disableFirst ? { DisableFirst: true } : {}) },
        { silent: true },
      );
      if (!res.success) {
        setError('删除失败。请刷新核对节点状态，并检查专属出站和路由是否被修改或被其他规则引用。');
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
      title={(disableFirst ? '确认停用并删除「' : '确认删除「') + name + '」？'}
      description={
        (disableFirst ? '所有正在使用该节点的连接将立即断开。' : '') +
        '该节点将从所有订阅中移除，已分享的链接也会失效。此操作无法撤销。'
      }
      styles={{ root: { maxWidth: 'min(340px, 92vw)' } }}
      okText={disableFirst ? '停用并删除' : '确认删除'}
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
