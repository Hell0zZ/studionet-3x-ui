import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { ConfigProvider } from 'antd';
import { afterEach, expect, it, vi } from 'vitest';
import { HttpUtil, Msg } from '@/utils';
import { mockRelayEditorGet, RelayPage, savedProxy } from './relay-fixture';
import { renderWithProviders } from './test-utils';

const endpoint = '/panel/api/xray/relay';
const studio = '/panel/api/xray/studio';
const confirmReuse = '确认将当前密码用于新代理';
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

async function renderNodes(rows: object[] = [node], status: object = { Nodes: [] }) {
  const get = mockRelayEditorGet(rows);
  const post = vi
    .spyOn(HttpUtil, 'post')
    .mockImplementation(
      async (path) => new Msg(true, '', path === endpoint + '/proxy' ? true : status),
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

it('shows the selected password on edit and keeps it through visibility and username changes', async () => {
  const { get, post } = await renderNodes();
  expect(get.mock.calls.map(([path]) => path)).toEqual([endpoint]);
  expect(screen.queryByDisplayValue(savedProxy.password)).toBeNull();
  const editor = await edit();
  await editor.findByDisplayValue(savedProxy.host);
  expect(get.mock.calls.map(([path]) => path)).toEqual([endpoint, endpoint + '/relay%2FA/proxy']);
  expect(editor.getByLabelText<HTMLInputElement>('端口').value).toBe('1080');
  expect(editor.getByLabelText<HTMLInputElement>('用户名').value).toBe(savedProxy.username);
  const password = editor.getByLabelText<HTMLTextAreaElement>('密码');
  expect(password).toBeInstanceOf(HTMLTextAreaElement);
  expect(password.value).toBe(savedProxy.password);
  fireEvent.click(editor.getByRole('button', { name: '隐藏密码' }));
  const hidden = editor.getByLabelText<HTMLInputElement>('密码');
  expect(hidden.type).toBe('password');
  expect(hidden.value).toBe(savedProxy.password);
  fireEvent.click(editor.getByRole('button', { name: '显示密码' }));
  expect(editor.getByRole<HTMLTextAreaElement>('textbox', { name: '密码' }).value).toBe(
    savedProxy.password,
  );
  change('用户名', 'updated');
  expect(editor.queryByRole('checkbox', { name: confirmReuse })).toBeNull();
  expect(editor.getByText('动态 IP')).toBeTruthy();
  fireEvent.click(editor.getByText('保存修改'));
  await waitFor(() =>
    expect(post).toHaveBeenCalledWith(
      endpoint + '/proxy',
      {
        ...savedProxy,
        node: node.node_id,
        username: 'updated',
        label: node.label,
        country: node.country,
        ip_type: 'auto',
      },
      expect.objectContaining({ silent: true }),
    ),
  );
  await waitFor(() => expect(screen.queryByDisplayValue(savedProxy.password)).toBeNull());
});

it('rejects a cleared password and omits credentials when only the label changes', async () => {
  const { post } = await renderNodes();
  const editor = await edit();
  await editor.findByDisplayValue(savedProxy.password);
  const save = editor.getByRole<HTMLButtonElement>('button', { name: '保存修改' });
  change('密码', '');
  expect(save.disabled).toBe(true);
  change('节点名称', '新名称');
  expect(save.disabled).toBe(true);
  fireEvent.click(save);
  expect(post).toHaveBeenCalledTimes(1);
  change('密码', savedProxy.password);
  fireEvent.click(save);
  await waitFor(() =>
    expect(post).toHaveBeenCalledWith(
      studio,
      { Action: 'line', ID: node.node_id, Name: '新名称', Country: node.country },
      { silent: true },
    ),
  );
  expect(post.mock.calls.every(([path]) => path === studio)).toBe(true);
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
  expect(editor.getByDisplayValue(password)).toBeInstanceOf(HTMLTextAreaElement);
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

it('keeps newly pasted credentials hidden when the user has hidden the password', async () => {
  const { post } = await renderNodes();
  const editor = await edit();
  fireEvent.click(await editor.findByRole('button', { name: '隐藏密码' }));
  fireEvent.paste(editor.getByLabelText('快速导入'), {
    clipboardData: { getData: () => 'next.example:8080:sample:replacement' },
  });
  const hidden = editor.getByLabelText<HTMLInputElement>('密码');
  expect(hidden.type).toBe('password');
  expect(hidden.value).toBe('replacement');
  expect(editor.queryByRole('checkbox', { name: confirmReuse })).toBeNull();
  fireEvent.click(editor.getByText('保存修改'));
  await waitFor(() =>
    expect(post).toHaveBeenCalledWith(
      endpoint + '/proxy',
      expect.objectContaining({ host: 'next.example', port: 8080, password: 'replacement' }),
      expect.objectContaining({ silent: true }),
    ),
  );
});

it.each([
  { field: '主机', update: { host: 'next.example' } },
  { field: '端口', update: { port: 8080 } },
  { field: '出站协议', update: { protocol: 'http' } },
])(
  'requires confirmation to send the saved password after changing $field',
  async ({ field, update }) => {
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
    const save = editor.getByRole<HTMLButtonElement>('button', { name: '保存修改' });
    expect(save.disabled).toBe(true);
    fireEvent.click(save);
    expect(post).toHaveBeenCalledTimes(1);
    const confirm = editor.getByRole<HTMLInputElement>('checkbox', { name: confirmReuse });
    expect(confirm.checked).toBe(false);
    fireEvent.click(confirm);
    expect(save.disabled).toBe(false);
    fireEvent.click(save);
    await waitFor(() =>
      expect(post).toHaveBeenCalledWith(
        endpoint + '/proxy',
        expect.objectContaining({ node: node.node_id, ...update, password: savedProxy.password }),
        expect.objectContaining({ silent: true }),
      ),
    );
  },
);

it('requires a fresh confirmation for another host unless the password changes', async () => {
  const { post } = await renderNodes();
  const editor = await edit();
  await editor.findByDisplayValue(savedProxy.password);
  change('主机', 'first.example');
  fireEvent.click(editor.getByRole('checkbox', { name: confirmReuse }));
  change('主机', 'second.example');
  const save = editor.getByRole<HTMLButtonElement>('button', { name: '保存修改' });
  expect(save.disabled).toBe(true);
  change('密码', 'replacement');
  expect(editor.queryByRole('checkbox', { name: confirmReuse })).toBeNull();
  fireEvent.click(save);
  await waitFor(() =>
    expect(post).toHaveBeenCalledWith(
      endpoint + '/proxy',
      expect.objectContaining({ host: 'second.example', password: 'replacement' }),
      expect.objectContaining({ silent: true }),
    ),
  );
});

it('previews an edited IPRoyal lifetime and reloads the deadline from the original session start', async () => {
  const row = { ...node, royal_session: 'Abcd1234' };
  const proxy = {
    ...savedProxy,
    host: 'geo.iproyal.com',
    port: 12321,
    password: 'fake_country-th_session-Abcd1234_lifetime-30m_streaming-1',
  };
  const start = Date.parse('2026-12-16T07:00:00Z');
  const status = (minutes: number, elapsedSeconds: number) => ({
    server_time: start + elapsedSeconds * 1000,
    Nodes: [
      {
        node_id: row.node_id,
        health: 'ready',
        exit_ip: '192.0.2.1',
        royal_session: row.royal_session,
        royal_minutes: minutes,
        royal_expires_at: start + minutes * 60000,
      },
    ],
  });
  // The browser clock differs from server time. Only the server knows how long the edit took.
  vi.spyOn(Date, 'now').mockReturnValue(start + 3600000);
  const { get, post } = await renderNodes([row], status(30, 240));
  expect((await screen.findByRole('timer')).textContent).toBe('26:00');
  get.mockResolvedValueOnce(new Msg(true, '', proxy));
  const editor = await edit();
  const password = await editor.findByLabelText<HTMLTextAreaElement>('密码');
  expect(password.value).toBe(proxy.password);
  expect(editor.getByText('设定时长 30 分钟')).toBeTruthy();
  const updated = password.value.replace('_lifetime-30m', '_lifetime-15m');
  change('密码', updated);
  expect(editor.getByText('设定时长 15 分钟')).toBeTruthy();
  expect(editor.queryByText('设定时长 30 分钟')).toBeNull();
  post
    .mockResolvedValueOnce(new Msg(true, '', true))
    .mockResolvedValueOnce(new Msg(true, '', status(15, 250)));
  fireEvent.click(editor.getByText('保存修改'));
  await waitFor(() => expect(screen.getByRole('timer').textContent).toBe('10:50'));
  expect(screen.getByRole('timer').title).toContain('15 分钟');
  expect(post.mock.calls.map(([path]) => path)).toEqual([studio, endpoint + '/proxy', studio]);
  expect(post.mock.calls[1][1]).toEqual({
    ...proxy,
    node: row.node_id,
    password: updated,
    label: row.label,
    country: row.country,
    ip_type: 'auto',
  });
  expect(screen.queryByDisplayValue(updated)).toBeNull();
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
  expect(post.mock.calls.map(([path]) => path)).toEqual([studio, endpoint + '/proxy']);
  fireEvent.click(editor.getByRole('button', { name: '隐藏密码' }));
  fireEvent.click(editor.getByRole('button', { name: /^取\s*消$/ }));
  await waitFor(() => expect(screen.queryByDisplayValue('temporary')).toBeNull());
  get.mockResolvedValueOnce(new Msg(true, '', { ...savedProxy, password: 'fresh-value' }));
  const reopened = await edit();
  expect(await reopened.findByDisplayValue('fresh-value')).toBeInstanceOf(HTMLTextAreaElement);
  expect(reopened.queryByDisplayValue('temporary')).toBeNull();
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
    release(
      new Msg(true, '', {
        ...savedProxy,
        host: 'late.example',
        password: 'late-value',
        revision: 'late',
      }),
    );
  });
  expect(editor.queryByDisplayValue('late.example')).toBeNull();
  expect(editor.queryByDisplayValue('late-value')).toBeNull();
  expect(editor.getByLabelText<HTMLTextAreaElement>('密码').value).toBe(savedProxy.password);
  fireEvent.click(editor.getByText('保存修改'));
  await waitFor(() =>
    expect(post).toHaveBeenCalledWith(
      endpoint + '/proxy',
      expect.objectContaining({
        node: second.node_id,
        revision: savedProxy.revision,
        host: savedProxy.host,
        password: savedProxy.password,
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

it('edits an existing proxy via ipdunar without inheriting the old country or provider controls', async () => {
  const { post } = await renderNodes([{ ...node, ip_type_override: 'static' }]);
  const editor = await edit();
  const source = await editor.findByLabelText<HTMLInputElement>('快速导入');
  const username = 'ipdunar_demo-type-mob-region-my-session-Test1234-sesstime-30';
  const paste = (s: string) => fireEvent.paste(source, { clipboardData: { getData: () => s } });
  paste(
    'socks5h://' +
      username.replace('region-my', 'region-any') +
      ':new-secret@gate.ipdunar.com:7777',
  );
  expect(editor.getByText(/上游代理解析收到的域名/)).toBeTruthy();
  expect(editor.getByText(/地区不限/)).toBeTruthy();
  expect(editor.queryByText('泰国 · TH')).toBeNull();
  expect(editor.getByRole<HTMLButtonElement>('button', { name: '保存修改' }).disabled).toBe(true);
  paste('as.ipdunar.com:7777@' + username + ':new-secret');
  expect(editor.getByText('马来西亚 · MY')).toBeTruthy();
  expect(editor.getByText('动态 IP')).toBeTruthy();
  expect(editor.getByText(/会话 Test1234.*30/)).toBeTruthy();
  expect(source.value).toBe('');
  fireEvent.click(editor.getByText('保存修改'));
  await waitFor(() =>
    expect(post).toHaveBeenCalledWith(
      endpoint + '/proxy',
      {
        node: node.node_id,
        label: node.label,
        revision: savedProxy.revision,
        protocol: 'socks5h',
        country: 'MY',
        provider: 'ipdunar',
        ip_type: 'auto',
        host: 'as.ipdunar.com',
        port: 7777,
        username,
        password: 'new-secret',
      },
      expect.objectContaining({ silent: true }),
    ),
  );
});
