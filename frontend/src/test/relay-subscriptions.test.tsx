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
  ServerName: '香港',
  Server: 'main',
  Running: true,
  PreviewOrigin: 'https://panel.example.org',
  Token: 'mock-owner',
  Nodes: nodes,
  PreviewNodes: [...nodes, { ...nodes[0], node_id: 'hidden', name: '仅管理员' }],
  Grants: [a, b, { ...a, ID: 'main', Scope: 'server', Name: '香港' }],
};
const path = '/panel/api/xray/studio';
const subscriptions = () => renderWithProviders(<RelayPage path="/relay#subscription" />);
const row = (name: string) => within(screen.getByRole('article', { name }));
const click = (button: HTMLElement) => fireEvent.click(button);
const owner = () => (screen.getByLabelText('订阅链接') as HTMLInputElement).value;

afterEach(() => {
  vi.restoreAllMocks();
});

it('creates a second personal subscription with overlapping nodes and keeps the owner link separate', async () => {
  const post = vi
    .spyOn(HttpUtil, 'post')
    .mockResolvedValueOnce(new Msg(true, '', { ...main, Grants: [a] }))
    .mockResolvedValueOnce(new Msg(true, '', { Nodes: nodes, Grants: [a, b], Token: 'mock-b' }));
  const copy = vi.spyOn(ClipboardManager, 'copyText').mockResolvedValue(true);
  subscriptions();
  await screen.findByText('李明');
  expect(screen.getByText(/请勿分发/)).toBeTruthy();
  const admin = owner();
  expect(admin).toMatch(/#token=mock-owner$/);
  fireEvent.change(screen.getByLabelText('本服务器名称'), { target: { value: '未保存的名称' } });
  click(screen.getByText('新建个人订阅'));
  const editor = within(await screen.findByRole('dialog'));
  expect(editor.getAllByRole('checkbox')).toHaveLength(5);
  expect(editor.queryByText(/仅管理员/)).toBeNull();
  fireEvent.change(editor.getByLabelText('订阅名称'), { target: { value: ' 张三 ' } });
  expect(editor.getByText('创建订阅').closest('button')?.disabled).toBe(true);
  for (const n of [5, 4, 3]) click(editor.getByRole('checkbox', { name: new RegExp('线路' + n) }));
  expect(editor.getByText(/线路3 · SS/)).toBeTruthy();
  fireEvent.change(editor.getByLabelText('订阅名称'), { target: { value: '李明' } });
  expect(editor.getByText('创建订阅').closest('button')?.disabled).toBe(true);
  expect(editor.getByText(/此订阅名称已被使用/)).toBeTruthy();
  fireEvent.change(editor.getByLabelText('订阅名称'), { target: { value: ' 张三 ' } });
  click(editor.getByText('创建订阅'));
  const link = (await screen.findByLabelText('个人订阅链接')) as HTMLInputElement;
  expect(link.value).toBe(admin.replace('mock-owner', 'mock-b'));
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
  click(screen.getByText('复制个人订阅链接'));
  await screen.findByText(/已复制「张三」/);
  expect(copy).toHaveBeenCalledWith(link.value);
  expect(row('李明').getByText(/线路3 · TCP 32103/)).toBeTruthy();
  expect(row('张三').getByText(/线路3 · TCP 32203/)).toBeTruthy();
  expect(row('李明').getByText(/中国大陆 DNS/)).toBeTruthy();
  expect(screen.getByText('香港 · 6 个节点 · 5 个可用')).toBeTruthy();
  expect(screen.getByDisplayValue('未保存的名称')).toBeTruthy();
  expect(owner()).toBe(admin);
  click(screen.getByText('复制管理员链接'));
  await screen.findByText('已复制');
  expect(copy).toHaveBeenLastCalledWith(admin);
  expect(screen.queryByText(/已复制「张三」/)).toBeNull();
  expect(post).toHaveBeenCalledTimes(2);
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
  expect(editor.getByText(/连接会立即断开，其他用户不受影响/)).toBeTruthy();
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
      ID: a.ID,
      Name: edited.Name,
      Filter: edited.Filter,
    },
    { silent: true },
  );
  expect(row(edited.Name).queryByText(/线路3/)).toBeNull();
  expect(row('张三').getByText(/线路3/)).toBeTruthy();
  expect(owner()).toMatch(/#token=mock-owner$/);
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
  expect(await screen.findByText(/原链接和此人的节点凭据会立即失效/)).toBeTruthy();
  expect(post).toHaveBeenCalledTimes(2);
  click(screen.getByText('确认重置'));
  await screen.findByDisplayValue(/#token=mock-b-new$/);
  expect(post).toHaveBeenLastCalledWith(path, { Action: 'rotate', ID: b.ID }, { silent: true });
  expect(owner()).toMatch(/#token=mock-owner$/);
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
  expect(owner()).toMatch(/#token=mock-owner$/);
});

it('discards late personal links after leaving subscription management', async () => {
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

it('deletes a disabled node from the node list only after confirmation', async () => {
  const enabled = {
    id: 10,
    label: '在线节点',
    node_id: 'n10',
    protocol: 'direct',
    inbound: 'vless',
    enabled: true,
  };
  const disabled = { ...enabled, id: 11, label: '离线节点', node_id: 'n11', enabled: false };
  const get = vi
    .spyOn(HttpUtil, 'get')
    .mockResolvedValueOnce(new Msg(true, '', [enabled, disabled]))
    .mockResolvedValueOnce(new Msg(true, '', [enabled]));
  const post = vi.spyOn(HttpUtil, 'post').mockResolvedValue(new Msg(true, '', { Nodes: [] }));
  renderWithProviders(<RelayPage path="/relay#nodes" />);
  click(await screen.findByText('删除节点'));
  expect(screen.queryByText('编辑节点')).toBeNull();
  expect(post).toHaveBeenCalledTimes(1);
  click(await screen.findByText('确认删除'));
  await waitFor(() => expect(get).toHaveBeenCalledTimes(2));
  expect(post).toHaveBeenCalledWith(path, { Action: 'delete', ID: 'n11' }, { silent: true });
  expect(screen.queryByText('删除节点')).toBeNull();
  expect(screen.getByText('在线节点')).toBeTruthy();
});
