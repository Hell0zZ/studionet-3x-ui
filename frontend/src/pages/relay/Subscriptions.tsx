import { useEffect, useId, useRef, useState, type ReactNode } from 'react';
import {
  Alert,
  Button,
  Checkbox,
  Input,
  Modal,
  Popconfirm,
  Radio,
  Tag,
  Typography,
  theme,
} from 'antd';
import {
  ApiOutlined,
  AppstoreOutlined,
  BranchesOutlined,
  CopyOutlined,
  DownOutlined,
  EditOutlined,
  InfoCircleOutlined,
  PlusOutlined,
  ReloadOutlined,
  SearchOutlined,
} from '@ant-design/icons';
import { HttpUtil } from '@/utils';
import { copyLink } from './CopyLink';
import { CountryLabel } from './CountrySelect';
import { countryName } from './countries';
import type { NodeInfo } from './StudioNet';
import './subscriptions.css';

export type Grant = {
  CanCopy: boolean;
  ID: string;
  Name: string;
  Scope: string;
  Filter: string;
  Enabled: boolean;
  Ports?: Record<string, number>;
};

type Changes = { Entry?: string; Grants: Grant[]; Nodes: NodeInfo[]; PreviewNodes?: NodeInfo[] };
type Scope = 'all_nodes' | 'selected';
type Assignment = { Name: string; Scope: Scope; Filter: string };
type Request =
  | ({ Action: 'create'; Entry?: string } & Assignment)
  | { Action: 'rename'; ID: string; Name: string }
  | ({ Action: 'assign'; ID: string } & Assignment)
  | { Action: 'link' | 'rotate' | 'enable' | 'disable' | 'revoke'; ID: string };
export type GrantFeedback = { type: 'error' | 'success'; title: string };
type Props = {
  address: ReactNode;
  onRefresh: () => void;
  feedback?: GrantFeedback;
  setFeedback: (feedback?: GrantFeedback) => void;
  grants: Grant[];
  serverID: string;
  configured: boolean;
  detectedEntry?: string;
  preview?: NodeInfo[];
  nodes: NodeInfo[];
  url: string;
  busy: boolean;
  setBusy: (busy: boolean) => void;
  onChange: (changes: Changes) => void;
  status: (node: NodeInfo) => string;
};
type Draft = { grant?: Grant; name: string; scope: Scope; ids: string[]; convert?: boolean };
type Link = { name: string; value: string; failed?: boolean };

const confirmations = {
  rotate: {
    label: '重置链接',
    ok: '确认重置',
    description: '旧链接和本订阅的凭据会立即失效，现有连接将断开。请核对新端口并更新订阅链接。',
  },
  disable: {
    label: '停用',
    ok: '确认停用',
    description: '此订阅的连接会立即断开，重新启用后可继续使用。',
  },
  revoke: {
    label: '删除',
    ok: '确认删除',
    description: '此订阅的链接和节点凭据会立即失效，现有连接将断开。删除后无法恢复。',
  },
};

const oldCredentials = '以前下载的原节点凭据仍可能有效。如需收回，请停用并重建原节点。';

function includesAll(grant: Grant) {
  return grant.Scope === 'all_nodes' || grant.Scope === 'server';
}

function scopeLabel(grant: Grant) {
  if (includesAll(grant)) return '全部节点 · 自动加入';
  if (grant.Scope === 'all') return '全部住宅节点';
  if (grant.Scope === 'country') return countryName(grant.Filter) + '住宅节点';
  return '指定节点';
}

function assigned(grant: Grant, nodes: NodeInfo[], preview?: NodeInfo[]) {
  if (grant.Scope === 'selected') return grant.Filter.split(',').filter(Boolean);
  // Older links followed changes in inventory. Only show cross-account previews for the full feed.
  if (grant.Scope === 'server') return (preview ?? nodes).map((n) => n.node_id);
  return nodes
    .filter(
      (n) =>
        grant.Scope === 'all_nodes' ||
        (n.type === 'residential' &&
          (grant.Scope === 'all' || (grant.Scope === 'country' && n.country === grant.Filter))),
    )
    .map((n) => n.node_id);
}

function NodeLabel({ node }: { node: NodeInfo }) {
  return (
    <>
      {node.name} · {node.protocol === 'ss' ? 'SS' : 'VLESS'} ·{' '}
      {node.type === 'server_direct' ? '直连' : <CountryLabel code={node.country} />}
    </>
  );
}

function SubscriptionCard({
  grant,
  ids,
  inventory,
  status,
  actions,
}: {
  grant: Grant;
  ids: string[];
  inventory: Map<string, NodeInfo>;
  status: Props['status'];
  actions: ReactNode;
}) {
  const [expanded, setExpanded] = useState(true);
  const listId = useId();
  const available = ids.filter((id) => inventory.get(id)?.health === 'ready').length;
  const ScopeIcon = includesAll(grant) ? AppstoreOutlined : BranchesOutlined;
  return (
    <article aria-label={grant.Name} className="sn-grant" data-enabled={grant.Enabled}>
      <header className="sn-grant-head">
        <button
          className="sn-grant-summary"
          type="button"
          aria-label={(expanded ? '收起' : '展开') + '「' + grant.Name + '」的节点'}
          aria-expanded={expanded}
          aria-controls={listId}
          onClick={() => setExpanded(!expanded)}
        >
          <span className="sn-grant-icon">
            <ScopeIcon aria-hidden />
          </span>
          <span className="sn-grant-info">
            <span className="sn-grant-name">
              <strong>{grant.Name}</strong>
              <span className="sn-grant-state">{grant.Enabled ? '已启用' : '已停用'}</span>
              <DownOutlined className="sn-grant-caret" aria-hidden />
            </span>
            <span className="sn-grant-meta">
              <span>{scopeLabel(grant)}</span>
              <span>{ids.length} 个节点</span>
              {grant.Enabled && ids.length > 0 && <span>{available} 个可用</span>}
            </span>
          </span>
        </button>
        <div className="sn-grant-actions">{actions}</div>
      </header>
      <div id={listId} hidden={!expanded}>
        {ids.length ? (
          <table className="sn-nodes" aria-label={grant.Name + '的节点'}>
            <thead>
              <tr>
                <th scope="col">节点名称</th>
                <th scope="col">出口地区</th>
                <th scope="col">入站协议</th>
                <th scope="col">TCP 端口</th>
                <th scope="col">节点状态</th>
              </tr>
            </thead>
            <tbody>
              {ids.map((id) => {
                const node = inventory.get(id);
                const port = grant.Ports?.[id];
                const ready = node?.health === 'ready';
                const muted = !grant.Enabled || !node || node.health === 'disabled';
                return (
                  <tr key={id} data-muted={muted}>
                    <th scope="row">{node ? node.name : '节点已移除'}</th>
                    <td className="sn-region">
                      {!node ? (
                        '—'
                      ) : node.type === 'server_direct' ? (
                        '服务器直连'
                      ) : (
                        <CountryLabel code={node.country} />
                      )}
                    </td>
                    <td className="sn-protocol">
                      {node ? (
                        <Tag color={node.protocol === 'ss' ? 'purple' : 'blue'}>
                          {node.protocol === 'ss' ? 'SS' : 'VLESS'}
                        </Tag>
                      ) : (
                        '—'
                      )}
                    </td>
                    <td className="sn-port">
                      {port ? (
                        <>
                          <span>TCP </span>
                          {port}
                        </>
                      ) : (
                        '—'
                      )}
                    </td>
                    <td className="sn-node-state" data-health={node?.health}>
                      {!node ? '不可用' : !grant.Enabled && ready ? '订阅停用' : status(node)}
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        ) : (
          <div className="sn-grant-note">
            {grant.Scope === 'selected' ? (
              <Typography.Text type="warning">请编辑并重新分配节点</Typography.Text>
            ) : (
              <Typography.Text type="secondary">
                暂无节点，新增符合范围的节点后会自动加入。
              </Typography.Text>
            )}
          </div>
        )}
      </div>
      {grant.Scope === 'server' && (
        <div className="sn-grant-note">
          旧链接包含全部节点，已下载的凭据无法按人收回，请勿外发。
        </div>
      )}
      {grant.Enabled && !grant.CanCopy && (
        <div className="sn-grant-note">
          <Typography.Text type="warning">此链接无法读取，请先重置链接。</Typography.Text>
        </div>
      )}
    </article>
  );
}

function matchesQuery(node: NodeInfo, term: string) {
  // SS is a suffix of VLESS. A protocol query must match the entire protocol.
  const protocol = node.protocol === 'ss' ? 'ss' : 'vless';
  if (term === 'ss' || term === 'vless') return term === protocol;
  const location = node.type === 'server_direct' ? '直连' : countryName(node.country);
  return [node.name, protocol, location].join(' · ').toLowerCase().includes(term);
}

export default function Subscriptions({
  address,
  onRefresh,
  serverID,
  configured,
  detectedEntry,
  preview,
  grants,
  nodes,
  feedback,
  setFeedback,
  url,
  busy,
  setBusy,
  onChange,
  status,
}: Props) {
  const { token } = theme.useToken();
  const [draft, setDraft] = useState<Draft>();
  const [query, setQuery] = useState('');
  const [link, setLink] = useState<Link>();
  const setError = (title: string) => setFeedback({ type: 'error', title });
  const setNotice = (title: string) => setFeedback({ type: 'success', title });
  const active = useRef(false);
  const copyAttempt = useRef(0);
  useEffect(() => {
    active.current = true;
    return () => {
      active.current = false;
    };
  }, []);
  const byId = new Map(nodes.map((n) => [n.node_id, n]));
  const previewById = new Map((preview ?? nodes).map((n) => [n.node_id, n]));

  function edit(grant?: Grant) {
    setFeedback();
    setQuery('');
    setDraft({
      grant,
      name: grant?.Name || '',
      // Never expand a fixed grant just because it currently covers every node.
      scope: !grant || includesAll(grant) ? 'all_nodes' : 'selected',
      ids: grant ? assigned(grant, nodes, preview).filter((id) => byId.has(id)) : [],
    });
  }

  async function request(data: Request, name: string) {
    if (busy) return;
    setBusy(true);
    setFeedback();
    try {
      const res = await HttpUtil.post<Changes & { Token?: string }>(
        '/panel/api/xray/studio',
        data,
        { silent: true },
      );
      // A late response must never replace the clipboard after leaving this page.
      if (!active.current) return;
      if (!res.success || !res.obj) {
        setError(res.msg || '操作失败，请刷新后核对订阅状态。');
        return;
      }
      const { Entry, Grants, Nodes, Token, PreviewNodes } = res.obj;
      if (data.Action !== 'link') {
        onChange({ Entry, Grants, Nodes, PreviewNodes: PreviewNodes ?? preview });
        setDraft(undefined);
      }
      if (data.Action === 'link' || data.Action === 'create' || data.Action === 'rotate') {
        if (!Token || !url) {
          const result = { link: '', create: '订阅已创建。', rotate: '链接已重置。' };
          setError(
            result[data.Action] +
              '暂时无法显示链接，请用软路由可访问的面板地址打开页面，再复制订阅链接。',
          );
          return;
        }
        const value = url + '#token=' + Token;
        if (data.Action !== 'link') setLink({ name, value });
        else if (await copyLink(value)) setNotice('已复制「' + name + '」的订阅链接。');
        else setLink({ name, value, failed: true });
      } else {
        const message = {
          assign: '已保存',
          rename: '已保存',
          disable: '已停用',
          enable: '已启用',
          revoke: '已删除',
        };
        setNotice(message[data.Action] + '「' + name + '」。');
      }
    } catch {
      setError('请求中断，请刷新后核对订阅状态。');
    } finally {
      setBusy(false);
    }
  }

  const name = draft?.name.trim() ?? '';
  const validName = /^[\p{L}\p{N}_. -]{1,64}$/u.test(name);
  const duplicate = grants.some(
    (g) => g.ID !== draft?.grant?.ID && g.Name.toLowerCase() === name.toLowerCase(),
  );
  const automatic = draft?.scope === 'all_nodes';
  const selected = new Set(draft?.ids);
  const selectedIds = nodes.filter((n) => selected.has(n.node_id)).map((n) => n.node_id);
  const grant = draft?.grant;
  const before = grant ? assigned(grant, nodes, preview) : [];
  const editable = before.filter((id) => byId.has(id));
  const scopeChanged =
    grant &&
    (draft.convert ||
      automatic !== includesAll(grant) ||
      (!automatic &&
        (editable.length !== selectedIds.length || editable.some((id) => !selected.has(id)))));
  const renameOnly = grant && !scopeChanged;
  const canSave =
    validName &&
    !duplicate &&
    (renameOnly ? name !== grant.Name : automatic || selectedIds.length > 0);
  const removed = scopeChanged
    ? before.filter((id) => !byId.has(id) || (!automatic && !selected.has(id)))
    : [];
  const notEditable = removed.filter((id) => !byId.has(id)).length;
  const term = query.trim().toLowerCase();
  const matches = term ? nodes.filter((n) => matchesQuery(n, term)) : nodes;
  const legacy = (grant: Grant) =>
    grant.ID === serverID || (grant.Scope !== 'selected' && grant.Scope !== 'all_nodes');

  function save() {
    if (!draft || !canSave) return;
    if (renameOnly) {
      return request({ Action: 'rename', ID: grant.ID, Name: name }, name);
    }
    const assignment = {
      Name: name,
      Scope: draft.scope,
      Filter: automatic ? '' : selectedIds.join(','),
    };
    return request(
      draft.grant
        ? { Action: 'assign', ID: draft.grant.ID, ...assignment }
        : { Action: 'create', ...assignment, ...(detectedEntry ? { Entry: detectedEntry } : {}) },
      name,
    );
  }

  function confirm(grant: Grant, action: keyof typeof confirmations) {
    const { label, ok, description } = confirmations[action];
    const caution =
      grant.Scope === 'server'
        ? '原链接将无法继续拉取节点。' + oldCredentials
        : description + (legacy(grant) ? oldCredentials : '其他订阅不受影响。');
    return (
      <Popconfirm
        title={'确认' + label + '「' + grant.Name + '」？'}
        description={caution}
        styles={{ root: { maxWidth: 'min(340px, 92vw)' } }}
        okText={ok}
        cancelText="取消"
        okButtonProps={{ danger: true }}
        onConfirm={() => request({ Action: action, ID: grant.ID }, grant.Name)}
      >
        <Button type="text" danger={action === 'revoke'} disabled={busy}>
          {label}
        </Button>
      </Popconfirm>
    );
  }

  return (
    <section
      className="sn-grants"
      aria-label="订阅列表"
      style={
        {
          '--sn-surface': token.colorBgContainer,
          '--sn-warning': token.colorWarningText,
          '--sn-text': token.colorText,
        } as React.CSSProperties
      }
    >
      <div className="sn-toolbar">
        <h2>
          <ApiOutlined aria-hidden />
          订阅管理<span>{grants.length}</span>
        </h2>
        {address}
        <div className="sn-toolbar-actions">
          <Button
            type="text"
            className="sn-refresh"
            aria-label="刷新"
            loading={busy}
            icon={<ReloadOutlined aria-hidden />}
            onClick={onRefresh}
          >
            <span className="sn-refresh-label">刷新</span>
          </Button>
          <Button
            type="primary"
            icon={<PlusOutlined aria-hidden />}
            disabled={busy || !configured}
            onClick={() => edit()}
          >
            创建订阅
          </Button>
        </div>
      </div>
      {configured && !grants.length && (
        <div className="sn-empty">
          <ApiOutlined aria-hidden />
          <strong>还没有订阅</strong>
          <Typography.Text type="secondary">
            {!nodes.length
              ? '可以先创建「全部节点」订阅，之后新增的节点会自动加入。'
              : '点击「创建订阅」，可订阅全部节点或指定节点。'}
          </Typography.Text>
        </div>
      )}
      {!draft && feedback && <Alert showIcon {...feedback} />}
      {grants.map((g) => (
        <SubscriptionCard
          key={g.ID}
          grant={g}
          ids={assigned(g, nodes, preview)}
          inventory={g.Scope === 'server' ? previewById : byId}
          status={status}
          actions={
            <>
              <Button
                className="sn-copy"
                disabled={busy || !g.Enabled || !g.CanCopy || !url}
                icon={<CopyOutlined aria-hidden />}
                onClick={() => request({ Action: 'link', ID: g.ID }, g.Name)}
              >
                复制链接
              </Button>
              <Button disabled={busy} icon={<EditOutlined aria-hidden />} onClick={() => edit(g)}>
                编辑
              </Button>
              <span className="sn-action-divider" aria-hidden />
              {g.Enabled ? (
                confirm(g, 'disable')
              ) : (
                <Button
                  type="link"
                  disabled={busy}
                  onClick={() => request({ Action: 'enable', ID: g.ID }, g.Name)}
                >
                  启用
                </Button>
              )}
              {confirm(g, 'rotate')}
              {confirm(g, 'revoke')}
            </>
          }
        />
      ))}
      {nodes.some((node) => node.royal_session && !node.royal_session.startsWith('ipdunar:')) && (
        <div className="sn-sharing-note">
          <InfoCircleOutlined aria-hidden />
          订阅用户可在软路由查看 IPRoyal 节点质量和更换 IP。换 IP 会影响共用该节点的所有人。
        </div>
      )}
      {draft && (
        <Modal
          open
          title={draft.grant ? '编辑订阅' : '创建订阅'}
          okText={draft.grant ? '保存修改' : '确认创建'}
          cancelText="取消"
          confirmLoading={busy}
          okButtonProps={{ disabled: !canSave }}
          cancelButtonProps={{ disabled: busy }}
          mask={{ closable: !busy }}
          keyboard={!busy}
          closable={!busy}
          onCancel={() => {
            setDraft(undefined);
            setFeedback();
          }}
          onOk={save}
        >
          <div className="sn-grant-editor">
            {feedback && <Alert showIcon {...feedback} />}
            <label htmlFor="sn-grant-name">订阅名称</label>
            <Input
              id="sn-grant-name"
              autoComplete="off"
              maxLength={64}
              placeholder="例如 香港中转01-李明"
              disabled={busy}
              value={draft.name}
              onChange={(e) => setDraft({ ...draft, name: e.target.value })}
            />
            {duplicate && (
              <Typography.Text type="danger">此订阅名称已被使用，请更换名称。</Typography.Text>
            )}
            {name && !validName && (
              <Typography.Text type="danger">
                可用文字、数字、空格、点、下划线和短横线。
              </Typography.Text>
            )}
            <div className="sn-grant-heading">
              <strong>订阅范围</strong>
              {!automatic && (
                <Typography.Text type="secondary">
                  已选 {selectedIds.length} / {nodes.length}
                </Typography.Text>
              )}
            </div>
            <Radio.Group
              aria-label="订阅范围"
              block
              optionType="button"
              buttonStyle="solid"
              value={draft.scope}
              options={[
                { label: '全部节点', value: 'all_nodes' },
                { label: '指定节点', value: 'selected' },
              ]}
              disabled={busy}
              onChange={(e) => {
                setQuery('');
                setDraft({ ...draft, scope: e.target.value });
              }}
            />
            {automatic ? (
              <Typography.Text type="secondary">
                当前和以后新增的节点都会自动加入，包括服务器直连。
              </Typography.Text>
            ) : !nodes.length ? (
              <Typography.Text type="secondary">
                暂无节点，请先到「新建中转」创建节点。
              </Typography.Text>
            ) : (
              <>
                {nodes.length > 6 && (
                  <Input
                    allowClear
                    prefix={<SearchOutlined aria-hidden />}
                    aria-label="筛选可分配节点"
                    placeholder="搜索节点、国家或协议"
                    value={query}
                    onChange={(e) => setQuery(e.target.value)}
                  />
                )}
                <div role="group" aria-label="分配节点" className="sn-grant-choices">
                  {matches.map((node) => {
                    const id = node.node_id;
                    return (
                      <Checkbox
                        key={id}
                        checked={selected.has(id)}
                        disabled={busy}
                        onChange={(e) =>
                          setDraft({
                            ...draft,
                            ids: e.target.checked
                              ? [...draft.ids, id]
                              : draft.ids.filter((n) => n !== id),
                          })
                        }
                      >
                        <NodeLabel node={node} />
                        {node.health !== 'ready' && <Tag>{status(node)}</Tag>}
                      </Checkbox>
                    );
                  })}
                  {!matches.length && (
                    <Typography.Text type="secondary">没有匹配的节点</Typography.Text>
                  )}
                </div>
                {selectedIds.length === nodes.length && (
                  <Typography.Text type="secondary">
                    仅同步当前勾选的节点。要自动加入新增节点，请选择「全部节点」。
                  </Typography.Text>
                )}
                {!selectedIds.length && (
                  <Typography.Text type="secondary">请至少勾选一个节点。</Typography.Text>
                )}
              </>
            )}
            {draft.grant?.Scope === 'server' && automatic && (
              <Checkbox
                checked={!!draft.convert}
                disabled={busy}
                onChange={(e) => setDraft({ ...draft, convert: e.target.checked })}
              >
                改用独立端口和凭据
              </Checkbox>
            )}
            {draft.grant && legacy(draft.grant) && (
              <Alert
                type="warning"
                showIcon
                title="旧版凭据说明"
                description={
                  <>
                    {draft.grant.Scope === 'server' &&
                      (scopeChanged
                        ? '原订阅链接不变，系统将分配独立端口，请在软路由上立即同步。'
                        : '只修改名称会保留原有端口和凭据。')}
                    {oldCredentials}
                  </>
                }
              />
            )}
            {(automatic || selectedIds.length > 0) && removed.length > 0 && (
              <Alert
                type="warning"
                showIcon
                title={'保存后将取消分配 ' + removed.length + ' 个节点'}
                description={
                  draft.grant?.Scope === 'server'
                    ? notEditable
                      ? '其中 ' +
                        notEditable +
                        ' 个节点属于其他账号，无法在此勾选，下次同步时将移除。'
                      : '原订阅中未勾选的节点将在下次同步时移除。'
                    : '此订阅在这些节点上的连接会立即断开，其他订阅不受影响。'
                }
              />
            )}
          </div>
        </Modal>
      )}
      {link && (
        <Modal
          open
          title={link.name + ' · 订阅链接'}
          footer={null}
          onCancel={() => {
            copyAttempt.current++;
            setLink(undefined);
          }}
        >
          <div className="sn-grant-editor">
            <Typography.Text type="secondary">
              将链接粘贴到软路由的「StudioNet 手机管理」。请在防火墙和安全组放通订阅列表中的 TCP
              端口。
            </Typography.Text>
            <Input
              aria-label="订阅链接"
              value={link.value}
              readOnly
              onFocus={(e) => e.target.select()}
            />
            {link.failed && (
              <Typography.Text type="warning">复制失败，请手动选择并复制。</Typography.Text>
            )}
            <Button
              type="primary"
              icon={<CopyOutlined aria-hidden />}
              onClick={async () => {
                const attempt = ++copyAttempt.current;
                const copied = await copyLink(link.value);
                if (!active.current || attempt !== copyAttempt.current) return;
                if (copied) {
                  setNotice('已复制「' + link.name + '」的订阅链接。');
                  setLink(undefined);
                } else setLink({ ...link, failed: true });
              }}
            >
              复制订阅链接
            </Button>
          </div>
        </Modal>
      )}
    </section>
  );
}
