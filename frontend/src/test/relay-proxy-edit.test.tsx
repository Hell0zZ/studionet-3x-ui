import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { ConfigProvider } from 'antd';
import { afterEach, expect, it, vi } from 'vitest';
import { HttpUtil, Msg } from '@/utils';
import { mockRelayEditorGet, RelayPage, savedProxy } from './relay-fixture';
import { renderWithProviders } from './test-utils';

const endpoint = '/panel/api/xray/relay';
const node = {
  id: 7,
  node_id: 'relay/A',
  label: '节点甲',
  protocol: 'socks',
  inbound: 'vless',
  port: 32007,
  country: 'TH',
  ip_type_detected: 'dynamic',
  enabled: true,
};

afterEach(() => vi.restoreAllMocks());

async function renderNodes(rows: object[] = [node]) {
  const get = mockRelayEditorGet(rows);
  const post = vi
    .spyOn(HttpUtil, 'post')
    .mockImplementation(
      async (path) => new Msg(true, '', path === endpoint + '/proxy' ? true : { Nodes: [] }),
    );
  // jsdom does not finish CSS animations, so let the modal unmount on close.
  renderWithProviders(
    <ConfigProvider theme={{ token: { motion: false } }}>
      <RelayPage path="/relay#nodes" />
    </ConfigProvider>,
  );
  await screen.findByText(node.label);
  return { get, post };
}

async function edit(label = node.label) {
  const row = within(screen.getByText(label).closest('tr')!);
  fireEvent.click(row.getByRole('button', { name: /^编\s*辑$/ }));
  return within(await screen.findByRole('dialog'));
}

function change(field: string, value: string) {
  fireEvent.change(within(screen.getByRole('dialog')).getByLabelText(field), { target: { value } });
}

it('loads only the selected upstream on edit and keeps the saved password for a username change', async () => {
  const { get, post } = await renderNodes();
  expect(get.mock.calls.map(([path]) => path)).toEqual([endpoint]);
  const editor = await edit();
  await editor.findByDisplayValue(savedProxy.host);
  expect(get.mock.calls.map(([path]) => path)).toEqual([endpoint, endpoint + '/relay%2FA/proxy']);
  expect(editor.getByLabelText<HTMLInputElement>('端口').value).toBe('1080');
  expect(editor.getByLabelText<HTMLInputElement>('用户名').value).toBe(savedProxy.username);
  const password = editor.getByLabelText<HTMLInputElement>('密码');
  expect(password.type).toBe('password');
  expect(password.value).toBe('');
  change('用户名', 'updated');
  expect(editor.getByText('动态 IP')).toBeTruthy();
  fireEvent.click(editor.getByText('保存修改'));
  await waitFor(() =>
    expect(post).toHaveBeenCalledWith(
      endpoint + '/proxy',
      {
        ...savedProxy,
        node: node.node_id,
        username: 'updated',
        password: '',
        label: node.label,
        country: node.country,
        ip_type: 'auto',
      },
      expect.objectContaining({ silent: true }),
    ),
  );
});

it('imports curl into the existing node, infers its country and IP type, and clears the secret after saving', async () => {
  const { post } = await renderNodes([{ ...node, ip_type_override: 'static' }]);
  const editor = await edit();
  const source = await editor.findByLabelText<HTMLInputElement>('快速导入');
  expect(editor.getByText('静态 IP')).toBeTruthy();
  fireEvent.paste(source, {
    clipboardData: { getData: () => 'example:8080:sample:invalid\nsecond' },
  });
  expect(source.value).toBe('');
  expect(editor.getByRole('button', { name: '保存修改' }).hasAttribute('disabled')).toBe(true);
  expect(editor.getByDisplayValue(savedProxy.host)).toBeTruthy();
  const password = 'fake_country-my_session-Abcd1234_lifetime-30m';
  fireEvent.paste(source, {
    clipboardData: {
      getData: () =>
        'curl -x http://example:' + password + '@geo.iproyal.com:12321 https://check.example/',
    },
  });
  expect(source.value).toBe('');
  expect(editor.getByDisplayValue(password).getAttribute('type')).toBe('password');
  expect(editor.getByText('马来西亚 · MY')).toBeTruthy();
  expect(editor.getByText('动态 IP')).toBeTruthy();
  change('节点名称', '新名称');
  fireEvent.click(editor.getByText('保存修改'));
  await waitFor(() => expect(screen.queryByDisplayValue(password)).toBeNull());
  expect(post).toHaveBeenCalledWith(
    endpoint + '/proxy',
    {
      node: node.node_id,
      revision: savedProxy.revision,
      label: '新名称',
      country: 'MY',
      ip_type: 'auto',
      host: 'geo.iproyal.com',
      port: 12321,
      protocol: 'http',
      username: 'example',
      password,
      provider: '',
    },
    expect.objectContaining({ silent: true }),
  );
});

it.each([
  { field: '主机', update: { host: 'next.example' } },
  { field: '端口', update: { port: 8080 } },
  { field: '出站协议', update: { protocol: 'http' } },
])('requires a new password when only $field changes', async ({ field, update }) => {
  const { post } = await renderNodes();
  const editor = await edit();
  await editor.findByDisplayValue(savedProxy.host);
  if (field === '出站协议') {
    fireEvent.mouseDown(editor.getByRole('combobox', { name: field }));
    fireEvent.click(
      await screen.findByText('HTTP', { selector: '.ant-select-item-option-content' }),
    );
  } else {
    change(field, String(update.host ?? update.port));
  }
  const save = editor.getByRole('button', { name: '保存修改' });
  expect(save.hasAttribute('disabled')).toBe(true);
  fireEvent.click(save);
  expect(post).toHaveBeenCalledTimes(1);
  change('密码', 'replacement');
  fireEvent.click(save);
  await waitFor(() =>
    expect(post).toHaveBeenCalledWith(
      endpoint + '/proxy',
      expect.objectContaining({ node: node.node_id, ...update, password: 'replacement' }),
      expect.objectContaining({ silent: true }),
    ),
  );
});

it('retries a failed read and clears a rejected password edit when the editor is closed', async () => {
  const { get, post } = await renderNodes();
  get.mockResolvedValueOnce(new Msg(false));
  const editor = await edit();
  await editor.findByText('代理信息读取失败');
  expect(editor.queryByLabelText('密码')).toBeNull();
  fireEvent.click(editor.getByText('重新读取'));
  await editor.findByDisplayValue(savedProxy.host);
  change('密码', 'temporary');
  post.mockResolvedValueOnce(new Msg(false, '代理配置已变更'));
  const save = editor.getByText('保存修改');
  fireEvent.click(save);
  fireEvent.click(save);
  await editor.findByText('代理配置已变更');
  expect(post.mock.calls.map(([path]) => path)).toEqual([
    '/panel/api/xray/studio',
    endpoint + '/proxy',
  ]);
  fireEvent.click(editor.getByRole('button', { name: /^取\s*消$/ }));
  const reopened = await edit();
  await reopened.findByDisplayValue(savedProxy.host);
  expect(reopened.getByLabelText<HTMLInputElement>('密码').value).toBe('');
  expect(reopened.queryByText('代理配置已变更')).toBeNull();
});

it('ignores late proxy details from a cancelled editor when saving another node', async () => {
  const second = { ...node, id: 8, node_id: 'relay-b', label: '节点乙' };
  const { get, post } = await renderNodes([node, second]);
  let release!: (value: Msg) => void;
  get.mockImplementationOnce(
    () =>
      new Promise((resolve) => {
        release = resolve;
      }),
  );
  const first = await edit();
  fireEvent.click(first.getByRole('button', { name: /^取\s*消$/ }));
  const editor = await edit(second.label);
  await editor.findByDisplayValue(savedProxy.host);
  change('用户名', 'second');
  await act(async () => {
    release(new Msg(true, '', { ...savedProxy, host: 'late.example', revision: 'late' }));
  });
  expect(editor.queryByDisplayValue('late.example')).toBeNull();
  fireEvent.click(editor.getByText('保存修改'));
  await waitFor(() =>
    expect(post).toHaveBeenCalledWith(
      endpoint + '/proxy',
      expect.objectContaining({
        node: second.node_id,
        revision: savedProxy.revision,
        host: savedProxy.host,
        username: 'second',
      }),
      expect.objectContaining({ silent: true }),
    ),
  );
});

it('never fetches or exposes upstream fields for a direct node', async () => {
  const { get } = await renderNodes([{ ...node, protocol: 'direct', country: '' }]);
  const editor = await edit();
  expect(editor.queryByLabelText('快速导入')).toBeNull();
  expect(editor.queryByLabelText('密码')).toBeNull();
  expect(get.mock.calls.map(([path]) => path)).toEqual([endpoint]);
});
