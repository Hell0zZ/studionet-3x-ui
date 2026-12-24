import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import { ClipboardManager, HttpUtil, Msg } from '@/utils';
import { RelayPage } from './relay-fixture';
import { renderWithProviders } from './test-utils';

const nodes = [1, 2, 3, 4, 5].map((n) => ({
  node_id: 'node-' + n,
  name: '线路' + n,
  country: 'JP',
  health: n === 2 ? 'paused' : 'ready',
  protocol: n === 3 ? 'ss' : 'vless',
}));
const a = {
  ID: 'user-a',
  Name: '李明',
  Scope: 'selected',
  Enabled: true,
  CanCopy: true,
  Filter: 'node-1,node-2,node-3',
  Ports: { 'node-1': 32101, 'node-2': 32102, 'node-3': 32103 },
};
const b = {
  ...a,
  ID: 'user-b',
  Name: '张三',
  Filter: 'node-3,node-4,node-5',
  Ports: { 'node-3': 32203, 'node-4': 32204, 'node-5': 32205 },
};
const main = {
  Entry: 'edge.example.org',
  Server: 'main',
  Running: true,
  PreviewOrigin: 'https://panel.example.org',
  Nodes: nodes,
  PreviewNodes: [...nodes, { ...nodes[0], node_id: 'hidden', name: '仅管理员' }],
  Grants: [a, b, { ...a, ID: 'main', Scope: 'server', Filter: '', Ports: {}, Name: '香港' }],
};
const path = '/panel/api/xray/studio';
const subscriptions = () => renderWithProviders(<RelayPage path="/relay#subscription" />);
const row = (name: string) => within(screen.getByRole('article', { name }));
const nodeRow = (subscription: string, node: string) =>
  within(row(subscription).getByRole('row', { name: new RegExp(node) }));
const click = (button: HTMLElement) => fireEvent.click(button);

afterEach(() => {
  vi.restoreAllMocks();
});

it('creates overlapping subscriptions from a single list and preserves unsaved server edits', async () => {
  const post = vi
    .spyOn(HttpUtil, 'post')
    .mockResolvedValueOnce(new Msg(true, '', { ...main, Grants: [a] }))
    .mockResolvedValueOnce(new Msg(true, '', { Nodes: nodes, Grants: [a, b], Token: 'mock-b' }));
  const copy = vi.spyOn(ClipboardManager, 'copyText').mockResolvedValue(true);
  subscriptions();
  await screen.findByText('李明');
  expect(screen.queryByText(/管理员|个人订阅/)).toBeNull();
  expect(screen.getAllByRole('button', { name: '创建订阅' })).toHaveLength(1);
  expect(screen.queryByLabelText('订阅链接')).toBeNull();
  click(screen.getByRole('button', { name: '修改公网地址' }));
  fireEvent.change(screen.getByLabelText('服务器公网地址'), {
    target: { value: 'draft.example.org' },
  });
  click(screen.getByText('创建订阅'));
  const editor = within(await screen.findByRole('dialog'));
  click(editor.getByRole('radio', { name: '指定节点' }));
  expect(editor.getAllByRole('checkbox')).toHaveLength(5);
  expect(editor.queryByText(/仅管理员/)).toBeNull();
  fireEvent.change(editor.getByLabelText('订阅名称'), { target: { value: ' 张三 ' } });
  expect(editor.getByText('确认创建').closest('button')?.disabled).toBe(true);
  for (const n of [5, 4, 3]) click(editor.getByRole('checkbox', { name: new RegExp('线路' + n) }));
  expect(editor.getByText(/线路3 · SS/)).toBeTruthy();
  fireEvent.change(editor.getByLabelText('订阅名称'), { target: { value: '李明' } });
  expect(editor.getByText('确认创建').closest('button')?.disabled).toBe(true);
  expect(editor.getByText(/此订阅名称已被使用/)).toBeTruthy();
  fireEvent.change(editor.getByLabelText('订阅名称'), { target: { value: ' 张三 ' } });
  click(editor.getByText('确认创建'));
  const link = (await screen.findByLabelText('订阅链接')) as HTMLInputElement;
  expect(link.value).toMatch(/#token=mock-b$/);
  expect(post).toHaveBeenLastCalledWith(
    path,
    {
      Action: 'create',
      Name: '张三',
      Scope: 'selected',
      Filter: b.Filter,
    },
    { silent: true },
  );
  expect(copy).not.toHaveBeenCalled();
  click(screen.getByText('复制订阅链接'));
  await screen.findByText(/已复制「张三」/);
  expect(copy).toHaveBeenCalledWith(link.value);
  expect(nodeRow('李明', '线路3').getByText('32103')).toBeTruthy();
  expect(nodeRow('张三', '线路3').getByText('32203')).toBeTruthy();
  expect(row('李明').getByText(/中国大陆 DNS/)).toBeTruthy();
  expect(screen.getByDisplayValue('draft.example.org')).toBeTruthy();
  expect(post).toHaveBeenCalledTimes(2);
});

const full = { ...a, Name: '自用', Scope: 'all_nodes', Filter: '' };

it('collapses one subscription independently and keeps its own node totals and actions', async () => {
  const post = vi
    .spyOn(HttpUtil, 'post')
    .mockResolvedValue(new Msg(true, '', { ...main, Grants: [a, b] }));
  subscriptions();
  await screen.findByText('李明');
  const toggle = row('李明').getByRole('button', { name: '收起「李明」的节点' });
  expect(toggle.getAttribute('aria-expanded')).toBe('true');
  click(toggle);
  expect(toggle.getAttribute('aria-expanded')).toBe('false');
  expect(row('李明').queryByRole('table')).toBeNull();
  expect(row('李明').getByText('3 个节点')).toBeTruthy();
  expect(row('李明').getByText('2 个可用')).toBeTruthy();
  expect(row('李明').getByRole('button', { name: '复制链接' })).toBeTruthy();
  expect(row('张三').getByText('3 个可用')).toBeTruthy();
  expect(nodeRow('张三', '线路3').getByText('32203')).toBeTruthy();
  click(row('李明').getByRole('button', { name: '展开「李明」的节点' }));
  expect(nodeRow('李明', '线路3').getByText('32103')).toBeTruthy();
  expect(post).toHaveBeenCalledTimes(1);
});

it('does not advertise ready nodes in a disabled subscription as available', async () => {
  vi.spyOn(HttpUtil, 'post').mockResolvedValue(
    new Msg(true, '', { ...main, Grants: [{ ...a, Enabled: false }, b] }),
  );
  subscriptions();
  await screen.findByText('李明');
  expect(row('李明').queryByText(/个可用/)).toBeNull();
  expect(nodeRow('李明', '线路3').getByText('订阅停用')).toBeTruthy();
  expect(nodeRow('张三', '线路3').getByText('可用')).toBeTruthy();
  expect(nodeRow('李明', '线路2').getByText(/中国大陆 DNS/)).toBeTruthy();
});

it.each(['Test0123', 'ipdunar:' + 'x'.repeat(43)])(
  'explains shared IP changes without exposing a provider session or restricting assignments, case %#',
  async (revision) => {
    const shared = nodes.map((n) =>
      n.node_id === 'node-3' ? { ...n, royal_session: revision } : n,
    );
    vi.spyOn(HttpUtil, 'post').mockResolvedValue(
      new Msg(true, '', { ...main, Nodes: shared, Grants: [a, b] }),
    );
    subscriptions();
    await screen.findByText(/换 IP 会影响共用该节点的所有人/);
    expect(nodeRow('李明', '线路3').getByText('32103')).toBeTruthy();
    expect(nodeRow('张三', '线路3').getByText('32203')).toBeTruthy();
    expect(document.body.textContent).not.toContain(revision);
  },
);

it('creates a subscription before any nodes exist and includes new nodes on refresh', async () => {
  const empty = { ...main, Nodes: [], Grants: [], PreviewNodes: [] };
  const direct = { ...nodes[0], name: '直连6', node_id: 'node-6', type: 'server_direct' };
  const post = vi
    .spyOn(HttpUtil, 'post')
    .mockResolvedValueOnce(new Msg(true, '', empty))
    .mockResolvedValueOnce(new Msg(true, '', { ...empty, Grants: [full], Token: 'mock-all' }))
    .mockResolvedValueOnce(
      new Msg(true, '', { ...main, Nodes: [...nodes, direct], Grants: [full] }),
    );
  subscriptions();
  click(await screen.findByRole('button', { name: '创建订阅' }));
  const editor = within(await screen.findByRole('dialog'));
  expect(editor.getByRole('radio', { name: '全部节点', checked: true })).toBeTruthy();
  expect(editor.queryByRole('checkbox')).toBeNull();
  expect(editor.getByText(/新增的节点都会自动加入，包括服务器直连/)).toBeTruthy();
  fireEvent.change(editor.getByLabelText('订阅名称'), { target: { value: '自用' } });
  click(editor.getByText('确认创建'));
  await screen.findByDisplayValue(/#token=mock-all$/);
  expect(post).toHaveBeenLastCalledWith(
    path,
    { Action: 'create', Scope: 'all_nodes', Name: '自用', Filter: '' },
    { silent: true },
  );
  expect(row('自用').getByText('0 个节点')).toBeTruthy();
  expect(row('自用').queryByText(/重新分配/)).toBeNull();
  click(screen.getByRole('button', { name: /Close|关.*闭/ }));
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
  click(screen.getByRole('button', { name: /刷\s*新/ }));
  await row('自用').findByText('6 个节点');
  expect(row('自用').getByText(/全部节点.*自动加入/)).toBeTruthy();
  expect(row('自用').getByText(/直连6/)).toBeTruthy();
  expect(nodeRow('自用', '线路3').getByText('SS')).toBeTruthy();
  expect(row('自用').queryByText(/仅管理员/)).toBeNull();
  expect(post.mock.calls.map((c) => c[1])).toEqual([
    { Action: 'server' },
    { Action: 'create', Scope: 'all_nodes', Name: '自用', Filter: '' },
    { Action: 'server' },
  ]);
});

it('switches a filtered selection to all nodes without sending stale or hidden ids', async () => {
  const inventory = [
    ...nodes,
    { ...nodes[0], name: '线路6', node_id: 'node-6', health: 'disabled' },
    { ...nodes[0], name: '直连7', node_id: 'node-7', type: 'server_direct' },
  ];
  const post = vi
    .spyOn(HttpUtil, 'post')
    .mockResolvedValueOnce(new Msg(true, '', { ...main, Nodes: inventory, Grants: [] }))
    .mockResolvedValueOnce(
      new Msg(true, '', { Nodes: inventory, Grants: [full], Token: 'mock-all' }),
    );
  subscriptions();
  click(await screen.findByRole('button', { name: '创建订阅' }));
  const editor = within(await screen.findByRole('dialog'));
  fireEvent.change(editor.getByLabelText('订阅名称'), { target: { value: '自用' } });
  expect(editor.queryByLabelText('筛选可分配节点')).toBeNull();
  click(editor.getByRole('radio', { name: '指定节点' }));
  expect(editor.getByText('确认创建').closest('button')?.disabled).toBe(true);
  fireEvent.change(editor.getByLabelText('筛选可分配节点'), { target: { value: 'ss' } });
  expect(editor.getAllByRole('checkbox')).toHaveLength(1);
  click(editor.getByRole('checkbox', { name: /线路3/ }));
  expect(editor.getByText('已选 1 / 7')).toBeTruthy();
  click(editor.getByRole('radio', { name: '全部节点' }));
  expect(editor.queryByRole('checkbox')).toBeNull();
  click(editor.getByText('确认创建'));
  await screen.findByDisplayValue(/#token=mock-all$/);
  expect(post).toHaveBeenLastCalledWith(
    path,
    { Action: 'create', Scope: 'all_nodes', Name: '自用', Filter: '' },
    { silent: true },
  );
});

it('narrows an automatic subscription and warns only for the nodes being removed', async () => {
  const post = vi
    .spyOn(HttpUtil, 'post')
    .mockResolvedValueOnce(new Msg(true, '', { ...main, Grants: [full] }))
    .mockResolvedValueOnce(
      new Msg(true, '', { Nodes: nodes, Grants: [{ ...a, Name: full.Name }] }),
    );
  subscriptions();
  await screen.findByText('自用');
  click(row('自用').getByRole('button', { name: /编\s*辑/ }));
  const editor = within(await screen.findByRole('dialog'));
  expect(editor.getByRole('radio', { name: '全部节点', checked: true })).toBeTruthy();
  expect(editor.queryByText(/旧版凭据说明/)).toBeNull();
  click(editor.getByRole('radio', { name: '指定节点' }));
  expect(editor.getAllByRole('checkbox', { checked: true })).toHaveLength(5);
  click(editor.getByRole('checkbox', { name: /线路4/ }));
  click(editor.getByRole('checkbox', { name: /线路5/ }));
  expect(editor.getByText(/取消分配 2 个节点/)).toBeTruthy();
  click(editor.getByRole('radio', { name: '全部节点' }));
  expect(editor.queryByText(/取消分配/)).toBeNull();
  click(editor.getByRole('radio', { name: '指定节点' }));
  expect(editor.getByText('已选 3 / 5')).toBeTruthy();
  click(editor.getByText('保存修改'));
  await row('自用').findByText('指定节点');
  expect(post).toHaveBeenLastCalledWith(
    path,
    { Action: 'assign', ID: full.ID, Scope: 'selected', Name: full.Name, Filter: a.Filter },
    { silent: true },
  );
});

it('does not expand a fixed list covering all existing nodes until the scope is changed', async () => {
  const fixed = { ...full, Scope: 'selected', Filter: nodes.map((n) => n.node_id).join(',') };
  const post = vi
    .spyOn(HttpUtil, 'post')
    .mockResolvedValueOnce(new Msg(true, '', { ...main, Grants: [fixed] }))
    .mockResolvedValueOnce(new Msg(true, '', { Nodes: nodes, Grants: [full] }));
  subscriptions();
  await screen.findByText('自用');
  click(row('自用').getByRole('button', { name: /编\s*辑/ }));
  const editor = within(await screen.findByRole('dialog'));
  expect(editor.getByRole('radio', { name: '指定节点', checked: true })).toBeTruthy();
  expect(editor.getAllByRole('checkbox', { checked: true })).toHaveLength(5);
  expect(editor.getByText(/仅同步当前勾选/)).toBeTruthy();
  click(editor.getByRole('radio', { name: '全部节点' }));
  click(editor.getByText('保存修改'));
  await row('自用').findByText(/全部节点.*自动加入/);
  expect(post).toHaveBeenLastCalledWith(
    path,
    { Action: 'assign', ID: fixed.ID, Scope: 'all_nodes', Name: fixed.Name, Filter: '' },
    { silent: true },
  );
  click(row('自用').getByRole('button', { name: /停\s*用/ }));
  expect(await screen.findByText(/此订阅的连接会立即断开/)).toBeTruthy();
  expect(screen.queryByText(/原节点凭据仍可能有效/)).toBeNull();
});

it('lists the existing full feed alongside other subscriptions, and only migrates it on save', async () => {
  const edited = { ...full, ID: 'main' };
  const post = vi
    .spyOn(HttpUtil, 'post')
    .mockResolvedValueOnce(new Msg(true, '', main))
    .mockResolvedValueOnce(new Msg(true, '', { Token: 'previous-link' }))
    .mockResolvedValueOnce(new Msg(true, '', { Nodes: nodes, Grants: [a, b, edited] }));
  const copy = vi.spyOn(ClipboardManager, 'copyText').mockResolvedValue(true);
  subscriptions();
  await screen.findByText('香港');
  expect(screen.getAllByRole('article')).toHaveLength(3);
  expect(screen.getAllByRole('button', { name: '创建订阅' })).toHaveLength(1);
  expect(row('香港').getByText('6 个节点')).toBeTruthy();
  expect(row('香港').getByText(/仅管理员/)).toBeTruthy();
  expect(screen.queryByLabelText('订阅链接')).toBeNull();
  click(row('香港').getByText('复制链接'));
  await screen.findByText(/已复制「香港」/);
  expect(post).toHaveBeenLastCalledWith(path, { Action: 'link', ID: 'main' }, { silent: true });
  expect(copy).toHaveBeenCalledWith(expect.stringMatching(/#token=previous-link$/));
  click(row('香港').getByRole('button', { name: /编\s*辑/ }));
  const editor = within(await screen.findByRole('dialog'));
  expect(editor.getByText(/只修改名称会保留原有端口和凭据/)).toBeTruthy();
  expect(editor.queryByText(/取消分配/)).toBeNull();
  click(editor.getByRole('checkbox', { name: '改用独立端口和凭据' }));
  expect(editor.getByText(/原订阅链接不变/)).toBeTruthy();
  expect(editor.getByText(/1 个节点属于其他账号/)).toBeTruthy();
  expect(editor.getByText(/原节点凭据仍可能有效/)).toBeTruthy();
  expect(editor.getByRole('radio', { name: '全部节点', checked: true })).toBeTruthy();
  expect(editor.queryByRole('group', { name: '分配节点' })).toBeNull();
  expect(editor.queryByText(/仅管理员/)).toBeNull();
  fireEvent.change(editor.getByLabelText('订阅名称'), { target: { value: '自用' } });
  expect(post).toHaveBeenCalledTimes(2);
  click(editor.getByText('保存修改'));
  await screen.findByText('自用');
  expect(post).toHaveBeenLastCalledWith(
    path,
    { Action: 'assign', ID: 'main', Name: '自用', Scope: 'all_nodes', Filter: '' },
    { silent: true },
  );
  expect(row('自用').queryByText(/仅管理员/)).toBeNull();
  expect(row('自用').getByText('5 个节点')).toBeTruthy();
  expect(row('李明').getByText('3 个节点')).toBeTruthy();
  click(row('自用').getByRole('button', { name: /停\s*用/ }));
  expect(await screen.findByText(/原节点凭据仍可能有效/)).toBeTruthy();
});

it.each([/停\s*用/, /删\s*除/, /重置链接/])(
  'warns about previously issued raw credentials before %s of an old full feed',
  async (button) => {
    const post = vi.spyOn(HttpUtil, 'post').mockResolvedValueOnce(new Msg(true, '', main));
    subscriptions();
    await screen.findByText('香港');
    click(row('香港').getByRole('button', { name: button }));
    expect(await screen.findByText(/原节点凭据仍可能有效/)).toBeTruthy();
    expect(post).toHaveBeenCalledTimes(1);
  },
);

it.each([a, full, main.Grants[2]])(
  'renames $Scope in place without changing scope, credentials or ports',
  async (grant) => {
    const renamed = { ...grant, Name: '香港中转01-李明' };
    const post = vi
      .spyOn(HttpUtil, 'post')
      .mockResolvedValueOnce(new Msg(true, '', { ...main, Grants: [grant] }))
      .mockResolvedValueOnce(new Msg(true, '', { Nodes: nodes, Grants: [renamed] }));
    subscriptions();
    await screen.findByText(grant.Name);
    click(row(grant.Name).getByRole('button', { name: /编\s*辑/ }));
    const editor = within(await screen.findByRole('dialog'));
    expect(editor.getByText('保存修改').closest('button')?.disabled).toBe(true);
    fireEvent.change(editor.getByLabelText('订阅名称'), { target: { value: renamed.Name } });
    expect(editor.queryByText(/取消分配/)).toBeNull();
    click(editor.getByText('保存修改'));
    await screen.findByText(renamed.Name);
    expect(post).toHaveBeenLastCalledWith(
      path,
      { Action: 'rename', ID: grant.ID, Name: renamed.Name },
      { silent: true },
    );
    if (grant.Scope === 'server') {
      expect(row(renamed.Name).getByText('6 个节点')).toBeTruthy();
      expect(row(renamed.Name).getByText(/仅管理员/)).toBeTruthy();
    } else {
      expect(nodeRow(renamed.Name, '线路1').getByText('32101')).toBeTruthy();
    }
  },
);

it('preserves the legacy preview after saving the public address and dismisses the success notice', async () => {
  const post = vi
    .spyOn(HttpUtil, 'post')
    .mockResolvedValueOnce(new Msg(true, '', main))
    .mockResolvedValueOnce(
      new Msg(true, '', { ...main, Entry: 'new.example.org', PreviewNodes: undefined }),
    );
  subscriptions();
  click(await screen.findByRole('button', { name: '修改公网地址' }));
  fireEvent.change(screen.getByLabelText('服务器公网地址'), {
    target: { value: 'new.example.org' },
  });
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
  try {
    await act(async () => {
      click(screen.getByText('保存地址'));
    });
    expect(screen.getByText(/公网地址已保存/)).toBeTruthy();
    expect(row('香港').getByText(/仅管理员/)).toBeTruthy();
    await act(async () => {
      await vi.advanceTimersByTimeAsync(3000);
    });
    expect(screen.queryByText(/公网地址已保存/)).toBeNull();
    expect(screen.getByText('new.example.org')).toBeTruthy();
    expect(post).toHaveBeenCalledTimes(2);
  } finally {
    vi.useRealTimers();
  }
});

it('removes a disable notice after three seconds but keeps the disabled status', async () => {
  vi.spyOn(HttpUtil, 'post')
    .mockResolvedValueOnce(new Msg(true, '', main))
    .mockResolvedValueOnce(
      new Msg(true, '', { Nodes: nodes, Grants: [{ ...a, Enabled: false }, b] }),
    );
  subscriptions();
  await screen.findByText('李明');
  click(row('李明').getByRole('button', { name: /停\s*用/ }));
  const confirm = await screen.findByText('确认停用');
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
  try {
    await act(async () => {
      click(confirm);
    });
    await act(async () => {
      await vi.advanceTimersByTimeAsync(2999);
    });
    expect(screen.getByText(/已停用「李明」/)).toBeTruthy();
    await act(async () => {
      await vi.advanceTimersByTimeAsync(1);
    });
    expect(screen.queryByText(/已停用「李明」/)).toBeNull();
    expect(row('李明').getByText('已停用')).toBeTruthy();
    expect(row('张三').getByText('已启用')).toBeTruthy();
  } finally {
    vi.useRealTimers();
  }
});

it('restarts the notice timer for repeated copies and never clears a later error', async () => {
  const link = new Msg(true, '', { Token: 'mock-link' });
  vi.spyOn(HttpUtil, 'post')
    .mockResolvedValueOnce(new Msg(true, '', main))
    .mockResolvedValueOnce(link)
    .mockResolvedValueOnce(link)
    .mockResolvedValueOnce(link)
    .mockResolvedValueOnce(new Msg(false, '无法读取这个订阅'));
  vi.spyOn(ClipboardManager, 'copyText').mockResolvedValue(true);
  subscriptions();
  await screen.findByText('李明');
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
  try {
    const copy = () => click(row('李明').getByText('复制链接'));
    await act(async () => {
      copy();
    });
    await act(async () => {
      await vi.advanceTimersByTimeAsync(2000);
    });
    await act(async () => {
      copy();
    });
    await act(async () => {
      await vi.advanceTimersByTimeAsync(2999);
    });
    expect(screen.getByText(/已复制「李明」/)).toBeTruthy();
    await act(async () => {
      await vi.advanceTimersByTimeAsync(1);
    });
    expect(screen.queryByText(/已复制「李明」/)).toBeNull();
    await act(async () => {
      copy();
    });
    click(row('张三').getByRole('button', { name: /编\s*辑/ }));
    expect(screen.queryByText(/已复制「李明」/)).toBeNull();
    fireEvent.change(screen.getByLabelText('订阅名称'), { target: { value: '香港中转01-张三' } });
    await act(async () => {
      click(screen.getByText('保存修改'));
    });
    await act(async () => {
      await vi.advanceTimersByTimeAsync(5000);
    });
    expect(screen.getByText('无法读取这个订阅')).toBeTruthy();
  } finally {
    vi.useRealTimers();
  }
});

it('submits rename and node changes together, warns about disconnects and keeps edits on failure', async () => {
  const edited = { ...a, Name: '李明 01', Filter: 'node-1,node-2' };
  const post = vi
    .spyOn(HttpUtil, 'post')
    .mockResolvedValueOnce(new Msg(true, '', main))
    .mockResolvedValueOnce(new Msg(false, '保存失败'))
    .mockResolvedValueOnce(new Msg(true, '', { Nodes: nodes, Grants: [edited, b] }));
  subscriptions();
  await screen.findByText('李明');
  click(row('李明').getByRole('button', { name: /^编\s*辑$/ }));
  const editor = within(await screen.findByRole('dialog'));
  expect(editor.getAllByRole('checkbox', { checked: true })).toHaveLength(3);
  click(editor.getByRole('checkbox', { name: /线路3/ }));
  expect(editor.getByText(/连接会立即断开，其他订阅不受影响/)).toBeTruthy();
  fireEvent.change(editor.getByLabelText('订阅名称'), { target: { value: edited.Name } });
  click(editor.getByText('保存修改'));
  await editor.findByText('保存失败');
  expect(editor.getAllByRole('checkbox', { checked: true })).toHaveLength(2);
  click(editor.getByText('保存修改'));
  await screen.findByText(edited.Name);
  expect(post).toHaveBeenLastCalledWith(
    path,
    {
      Action: 'assign',
      Scope: 'selected',
      ID: a.ID,
      Name: edited.Name,
      Filter: edited.Filter,
    },
    { silent: true },
  );
  expect(row(edited.Name).queryByText(/线路3/)).toBeNull();
  expect(row('张三').getByText(/线路3/)).toBeTruthy();
});

it('copies only the requested link and confirms a credential reset for that user', async () => {
  const post = vi
    .spyOn(HttpUtil, 'post')
    .mockResolvedValueOnce(new Msg(true, '', main))
    .mockResolvedValueOnce(new Msg(true, '', { Token: 'mock-a' }))
    .mockResolvedValueOnce(
      new Msg(true, '', { Grants: [a, b], Nodes: nodes, Token: 'mock-b-new' }),
    );
  const copy = vi.spyOn(ClipboardManager, 'copyText').mockResolvedValue(true);
  subscriptions();
  await screen.findByText('李明');
  click(row('李明').getByText('复制链接'));
  await screen.findByText(/已复制「李明」/);
  expect(post).toHaveBeenLastCalledWith(path, { Action: 'link', ID: a.ID }, { silent: true });
  expect(copy).toHaveBeenCalledWith(expect.stringMatching(/#token=mock-a$/));
  click(row('张三').getByText('重置链接'));
  expect(await screen.findByText(/旧链接和本订阅的凭据会立即失效/)).toBeTruthy();
  expect(post).toHaveBeenCalledTimes(2);
  click(screen.getByText('确认重置'));
  await screen.findByDisplayValue(/#token=mock-b-new$/);
  expect(post).toHaveBeenLastCalledWith(path, { Action: 'rotate', ID: b.ID }, { silent: true });
  expect(copy).toHaveBeenCalledTimes(1);
});

it('requires confirmation to disable or revoke one grant, and uses explicit enable', async () => {
  const post = vi
    .spyOn(HttpUtil, 'post')
    .mockResolvedValueOnce(new Msg(true, '', main))
    .mockResolvedValueOnce(
      new Msg(true, '', { Nodes: nodes, Grants: [{ ...a, Enabled: false }, b] }),
    )
    .mockResolvedValueOnce(new Msg(true, '', { Nodes: nodes, Grants: [a, b] }))
    .mockResolvedValueOnce(new Msg(true, '', { Nodes: nodes, Grants: [b] }));
  subscriptions();
  await screen.findByText('李明');
  click(row('李明').getByRole('button', { name: /^停\s*用$/ }));
  expect(post).toHaveBeenCalledTimes(1);
  click(await screen.findByText('确认停用'));
  await row('李明').findByText('已停用');
  expect(row('李明').getByText('复制链接').closest('button')?.disabled).toBe(true);
  expect(row('张三').getByText('已启用')).toBeTruthy();
  click(row('李明').getByRole('button', { name: /^启\s*用$/ }));
  await row('李明').findByText('已启用');
  click(row('李明').getByRole('button', { name: /^删\s*除$/ }));
  expect(post).toHaveBeenCalledTimes(3);
  click(await screen.findByText('确认删除'));
  await waitFor(() => expect(screen.queryByRole('article', { name: a.Name })).toBeNull());
  expect(row('张三').getByText(/线路3/)).toBeTruthy();
  expect(post.mock.calls.map((c) => c[1])).toEqual([
    { Action: 'server' },
    { Action: 'disable', ID: a.ID },
    { Action: 'enable', ID: a.ID },
    { Action: 'revoke', ID: a.ID },
  ]);
});

it('discards late subscription links after leaving subscription management', async () => {
  let finish!: (result: Msg) => void;
  const pending = new Promise<Msg>((resolve) => {
    finish = resolve;
  });
  vi.spyOn(HttpUtil, 'post')
    .mockResolvedValueOnce(new Msg(true, '', main))
    .mockReturnValueOnce(pending);
  const copy = vi.spyOn(ClipboardManager, 'copyText').mockResolvedValue(true);
  subscriptions();
  await screen.findByText('李明');
  click(row('李明').getByText('复制链接'));
  click(screen.getByText('新建中转'));
  await act(async () => finish(new Msg(true, '', { Token: 'late' })));
  expect(copy).not.toHaveBeenCalled();
});

const enabled = {
  id: 10,
  label: '在线节点',
  node_id: 'n10',
  protocol: 'direct',
  inbound: 'vless',
  enabled: true,
};
const iproyal = { protocol: 'socks', inbound: 'shadowsocks', royal_session: 'Test1234' };

it.each([{ protocol: 'direct' }, iproyal])(
  'deletes a disabled $protocol node from the node list only after confirmation',
  async (outbound) => {
    const disabled = {
      ...enabled,
      ...outbound,
      id: 11,
      label: '离线节点',
      node_id: 'n11',
      enabled: false,
    };
    const other = {
      ...enabled,
      enabled: false,
      id: 12,
      label: '静态节点',
      node_id: 'n12',
      protocol: 'socks',
    };
    const get = vi
      .spyOn(HttpUtil, 'get')
      .mockResolvedValueOnce(new Msg(true, '', [enabled, disabled, other]))
      .mockResolvedValueOnce(new Msg(true, '', [enabled, other]));
    const post = vi.spyOn(HttpUtil, 'post').mockResolvedValue(new Msg(true, '', { Nodes: [] }));
    renderWithProviders(<RelayPage path="/relay#nodes" />);
    const offline = within((await screen.findByText(disabled.label)).closest('tr')!);
    expect(screen.getAllByRole('button', { name: '删除节点' })).toHaveLength(3);
    expect(screen.queryByRole('button', { name: /^检\s*测$/ })).toBeNull();
    click(offline.getByText('删除节点'));
    expect(screen.queryByText('编辑节点')).toBeNull();
    expect(post).toHaveBeenCalledTimes(1);
    click(await screen.findByText('确认删除'));
    await waitFor(() => expect(get).toHaveBeenCalledTimes(2));
    expect(post).toHaveBeenCalledWith(path, { Action: 'delete', ID: 'n11' }, { silent: true });
    expect(screen.queryByText(disabled.label)).toBeNull();
    expect(screen.getByText(enabled.label)).toBeTruthy();
  },
);

it.each([{ protocol: 'direct' }, { protocol: 'socks' }, { protocol: 'http' }, iproyal])(
  'requires explicit confirmation before disabling and deleting a live %o node in one request',
  async (outbound) => {
    const node = { ...enabled, ...outbound, health: 'ready' };
    const get = vi
      .spyOn(HttpUtil, 'get')
      .mockResolvedValueOnce(new Msg(true, '', [node]))
      .mockResolvedValueOnce(new Msg(true, '', []));
    const post = vi.spyOn(HttpUtil, 'post').mockResolvedValue(new Msg(true, '', { Nodes: [node] }));
    renderWithProviders(<RelayPage path="/relay#nodes" />);
    const remove = await screen.findByRole('button', { name: '删除节点' });
    expect(screen.queryByRole('button', { name: /^检\s*测$/ })).toBeNull();
    click(remove);
    await screen.findByText('确认停用并删除「在线节点」？');
    click(screen.getByRole('button', { name: /^取\s*消$/ }));
    expect(post).toHaveBeenCalledTimes(1);
    expect(screen.getByRole('switch', { name: '启用 在线节点' }).getAttribute('aria-checked')).toBe(
      'true',
    );
    click(remove);
    click(await screen.findByRole('button', { name: '停用并删除' }));
    await waitFor(() => expect(screen.queryByText(node.label)).toBeNull());
    expect(get).toHaveBeenCalledTimes(2);
    expect(post.mock.calls.map((call) => call[1])).toEqual([
      { Action: '' },
      { Action: 'delete', ID: node.node_id, DisableFirst: true },
      { Action: '' },
    ]);
  },
);

it.each([{ protocol: 'socks' }, iproyal])(
  'keeps the enabled %o node visible when deletion is rejected',
  async (outbound) => {
    const node = { ...enabled, ...outbound, health: 'ready' };
    vi.spyOn(HttpUtil, 'get').mockResolvedValue(new Msg(true, '', [node]));
    vi.spyOn(HttpUtil, 'post')
      .mockResolvedValueOnce(new Msg(true, '', { Nodes: [node] }))
      .mockResolvedValueOnce(new Msg(false, '删除失败'));
    renderWithProviders(<RelayPage path="/relay#nodes" />);
    click(await screen.findByText('删除节点'));
    click(await screen.findByText('停用并删除'));
    await screen.findByText(/删除失败/);
    expect(screen.getByText(node.label)).toBeTruthy();
    expect(screen.getByRole('switch', { name: '启用 在线节点' }).getAttribute('aria-checked')).toBe(
      'true',
    );
    if ('royal_session' in outbound) {
      expect(screen.getByText('IPRoyal · ' + outbound.royal_session)).toBeTruthy();
      expect(screen.getByText('检测 / 更换 IP').closest('button')?.disabled).toBe(false);
    }
  },
);
