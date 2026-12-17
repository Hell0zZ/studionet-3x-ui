import { useEffect, useRef, useState } from 'react';
import { Alert, Button, Checkbox, Input, Modal, Popconfirm, Tag, Typography } from 'antd';
import { CopyOutlined, PlusOutlined, SearchOutlined, TeamOutlined } from '@ant-design/icons';
import { HttpUtil } from '@/utils';
import { copyLink } from './CopyLink';
import { countryName } from './countries';
import type { NodeInfo } from './StudioNet';

export type Grant = {
  CanCopy: boolean;
  ID: string;
  Name: string;
  Scope: string;
  Filter: string;
  Enabled: boolean;
  Ports?: Record<string, number>;
};

type Changes = { Grants: Grant[]; Nodes: NodeInfo[] };
type Request =
  | { Action: 'create'; Name: string; Scope: 'selected'; Filter: string }
  | { Action: 'assign'; ID: string; Name: string; Filter: string }
  | { Action: 'link' | 'rotate' | 'enable' | 'disable' | 'revoke'; ID: string };
export type GrantFeedback = { type: 'error' | 'success'; title: string };
type Props = {
  feedback?: GrantFeedback;
  setFeedback: (feedback?: GrantFeedback) => void;
  grants: Grant[];
  nodes: NodeInfo[];
  url: string;
  busy: boolean;
  setBusy: (busy: boolean) => void;
  onChange: (changes: Changes) => void;
  status: (node: NodeInfo) => string;
};
type Draft = { grant?: Grant; name: string; ids: string[] };
type Link = { name: string; value: string; failed?: boolean };

const confirmations = {
  rotate: {
    label: '重置链接',
    ok: '确认重置',
    description:
      '原链接和此人的节点凭据会立即失效，现有连接将断开。请核对新端口并把新链接发给本人。',
  },
  disable: {
    label: '停用',
    ok: '确认停用',
    description: '此人将无法拉取订阅或连接节点，现有连接会立即断开。可随时重新启用。',
  },
  revoke: {
    label: '删除',
    ok: '确认删除',
    description: '此人的订阅链接和节点凭据会立即失效，现有连接将断开。删除后无法恢复。',
  },
};

function assigned(grant: Grant) {
  return grant.Filter.split(',').filter(Boolean);
}

function nodeLabel(node: NodeInfo) {
  const location = node.type === 'server_direct' ? '直连' : countryName(node.country);
  return [node.name, node.protocol === 'ss' ? 'SS' : 'VLESS', location].join(' · ');
}

export default function PersonalSubscriptions({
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
  const [draft, setDraft] = useState<Draft>();
  const [query, setQuery] = useState('');
  const [link, setLink] = useState<Link>();
  const setError = (title: string) => setFeedback({ type: 'error', title });
  const setNotice = (title: string) => setFeedback({ type: 'success', title });
  const active = useRef(false);
  useEffect(() => {
    active.current = true;
    return () => {
      active.current = false;
    };
  }, []);
  const byId = new Map(nodes.map((n) => [n.node_id, n]));

  function edit(grant?: Grant) {
    setFeedback();
    setQuery('');
    setDraft({
      grant,
      name: grant?.Name || '',
      ids: grant ? assigned(grant).filter((id) => byId.has(id)) : [],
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
      const { Grants, Nodes, Token } = res.obj;
      if (data.Action !== 'link') {
        onChange({ Grants, Nodes });
        setDraft(undefined);
      }
      if (data.Action === 'link' || data.Action === 'create' || data.Action === 'rotate') {
        if (!Token || !url) {
          const result = { link: '', create: '个人订阅已创建。', rotate: '链接已重置。' };
          setError(
            result[data.Action] +
              '暂时无法显示链接，请用软路由可访问的面板地址打开页面，再复制此人的链接。',
          );
          return;
        }
        const value = url + '#token=' + Token;
        if (data.Action !== 'link') setLink({ name, value });
        else if (await copyLink(value)) setNotice('已复制「' + name + '」的个人订阅链接。');
        else setLink({ name, value, failed: true });
      } else {
        const message = { assign: '已保存', disable: '已停用', enable: '已启用', revoke: '已删除' };
        setNotice(message[data.Action] + '「' + name + '」的个人订阅。');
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
  const removed = draft?.grant ? assigned(draft.grant).filter((id) => !draft.ids.includes(id)) : [];
  const matches = nodes.filter((n) =>
    nodeLabel(n).toLowerCase().includes(query.trim().toLowerCase()),
  );
  function save() {
    if (!draft || !validName || duplicate || !draft.ids.length) return;
    const Filter = nodes
      .filter((n) => draft.ids.includes(n.node_id))
      .map((n) => n.node_id)
      .join(',');
    return request(
      draft.grant
        ? { Action: 'assign', ID: draft.grant.ID, Name: name, Filter }
        : { Action: 'create', Name: name, Scope: 'selected', Filter },
      name,
    );
  }

  function confirm(grant: Grant, action: keyof typeof confirmations) {
    const { label, ok, description } = confirmations[action];
    return (
      <Popconfirm
        title={'确认' + label + '「' + grant.Name + '」的订阅？'}
        description={description + '其他用户不受影响。'}
        styles={{ root: { maxWidth: 'min(340px, 92vw)' } }}
        okText={ok}
        cancelText="取消"
        okButtonProps={{ danger: true }}
        onConfirm={() => request({ Action: action, ID: grant.ID }, grant.Name)}
      >
        <Button size="small" type="text" danger={action === 'revoke'} disabled={busy}>
          {label}
        </Button>
      </Popconfirm>
    );
  }

  return (
    <section className="sn-grants" aria-label="个人订阅">
      <div className="sn-grant-heading">
        <strong>
          <TeamOutlined aria-hidden /> 个人订阅 · {grants.length}
        </strong>
        <Button
          type="primary"
          icon={<PlusOutlined aria-hidden />}
          disabled={busy || !nodes.length}
          onClick={() => edit()}
        >
          新建个人订阅
        </Button>
      </div>
      <Typography.Text type="secondary">
        {nodes.length
          ? '同一节点可分给多人，每人使用独立凭据。请在防火墙和安全组放通对应的 TCP 端口。'
          : '暂无可分配节点，请先到「新建中转」创建节点。'}
      </Typography.Text>
      {!draft && feedback && <Alert showIcon {...feedback} />}
      {grants.map((g) => {
        const ids = assigned(g);
        return (
          <article key={g.ID} aria-label={g.Name} className="sn-grant">
            <div className="sn-grant-heading">
              <div className="sn-grant-name">
                <strong>{g.Name}</strong>
                <Tag color={g.Enabled ? 'green' : 'default'}>{g.Enabled ? '已启用' : '已停用'}</Tag>
                <Typography.Text type="secondary">{ids.length} 个节点</Typography.Text>
              </div>
              <div className="sn-grant-actions">
                <Button
                  size="small"
                  disabled={busy || !g.Enabled || !g.CanCopy || !url}
                  icon={<CopyOutlined aria-hidden />}
                  onClick={() => request({ Action: 'link', ID: g.ID }, g.Name)}
                >
                  复制链接
                </Button>
                <Button size="small" disabled={busy} onClick={() => edit(g)}>
                  编辑
                </Button>
                {g.Enabled ? (
                  confirm(g, 'disable')
                ) : (
                  <Button
                    size="small"
                    type="link"
                    disabled={busy}
                    onClick={() => request({ Action: 'enable', ID: g.ID }, g.Name)}
                  >
                    启用
                  </Button>
                )}
                {confirm(g, 'rotate')}
                {confirm(g, 'revoke')}
              </div>
            </div>
            <div className="sn-row">
              {ids.map((id) => {
                const node = byId.get(id);
                const port = g.Ports?.[id];
                return (
                  <Tag key={id} color={node && node.health === 'ready' ? 'blue' : 'default'}>
                    {node?.name || '节点已移除'}
                    {port ? ' · TCP ' + port : ''}
                    {node && node.health !== 'ready' ? ' · ' + status(node) : ''}
                  </Tag>
                );
              })}
              {!ids.length && (
                <Typography.Text type="warning">请编辑并重新分配节点</Typography.Text>
              )}
            </div>
            {g.Enabled && !g.CanCopy && (
              <Typography.Text type="warning">此链接无法读取，请先重置链接。</Typography.Text>
            )}
          </article>
        );
      })}
      {draft && (
        <Modal
          open
          title={draft.grant ? '编辑个人订阅' : '新建个人订阅'}
          okText={draft.grant ? '保存修改' : '创建订阅'}
          cancelText="取消"
          confirmLoading={busy}
          okButtonProps={{ disabled: !validName || duplicate || !draft.ids.length }}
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
              placeholder="例如 李明"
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
              <strong>分配节点</strong>
              <Typography.Text type="secondary">
                已选 {draft.ids.length} / {nodes.length}
              </Typography.Text>
            </div>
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
                    checked={draft.ids.includes(id)}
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
                    {nodeLabel(node)}
                    {node.health !== 'ready' && <Tag>{status(node)}</Tag>}
                  </Checkbox>
                );
              })}
              {!matches.length && (
                <Typography.Text type="secondary">没有匹配的节点</Typography.Text>
              )}
            </div>
            {!draft.ids.length ? (
              <Typography.Text type="secondary">请至少勾选一个节点。</Typography.Text>
            ) : (
              removed.length > 0 && (
                <Alert
                  type="warning"
                  showIcon
                  title={'保存后将取消分配 ' + removed.length + ' 个节点'}
                  description="此人在这些节点上的连接会立即断开，其他用户不受影响。"
                />
              )
            )}
          </div>
        </Modal>
      )}
      {link && (
        <Modal
          open
          title={link.name + ' · 个人订阅链接'}
          footer={null}
          onCancel={() => setLink(undefined)}
        >
          <div className="sn-grant-editor">
            <Typography.Text type="secondary">
              仅发给「{link.name}」本人。请核对列表中的 TCP 端口并在防火墙和安全组放通。
            </Typography.Text>
            <Input
              aria-label="个人订阅链接"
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
                if (await copyLink(link.value)) {
                  setNotice('已复制「' + link.name + '」的个人订阅链接。');
                  setLink(undefined);
                } else setLink({ ...link, failed: true });
              }}
            >
              复制个人订阅链接
            </Button>
          </div>
        </Modal>
      )}
    </section>
  );
}
