import { fireEvent, screen, waitFor, within } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import { HttpUtil, Msg } from '@/utils';
import { mockRelayEditorGet, RelayPage } from './relay-fixture';
import { renderWithProviders } from './test-utils';

const typeField = '出口 IP 类型';
const typeLabel = /^(静态 IP|动态 IP|类型待确认)$/;
const royal = 'geo.iproyal.com:12321';
const sessionPassword = 'fake_country-my_session-abcd1234_lifetime-30m';
const rotatingPassword = 'fake_country-my_streaming-1';
const sessionCommand =
  'curl -x socks5://sample:' + sessionPassword + '@' + royal + ' https://check.example/';
const relay = { inbound: 'vless', protocol: 'socks', enabled: true, country: 'MY' };

afterEach(() => vi.restoreAllMocks());

function renderCreation() {
  const get = vi.spyOn(HttpUtil, 'get').mockResolvedValue(new Msg(true));
  const post = vi.spyOn(HttpUtil, 'post').mockImplementation(async (path) => {
    if (path.endsWith('/quality')) return new Msg(true, '', { enabled: true });
    if (path.endsWith('/studio')) return new Msg(true, '', { Entry: 'edge.example' });
    return new Msg(true, '', {
      port: 32000,
      running: true,
      uuid: 'sample',
      publicKey: 'test',
      shortId: 'ff',
      sni: 'example.org',
    });
  });
  renderWithProviders(<RelayPage />);
  return { get, post };
}

function paste(command: string) {
  fireEvent.paste(screen.getByLabelText('快速导入'), {
    clipboardData: { getData: () => command },
  });
}

async function choose(field: string, option: string | RegExp) {
  fireEvent.mouseDown(screen.getByRole('combobox', { name: field }));
  fireEvent.click(await screen.findByText(option, { selector: '.ant-select-item-option-content' }));
}

function typeSelect() {
  const field = screen.getByRole('combobox', { name: typeField });
  return within(field.closest<HTMLElement>('.ant-select')!);
}

async function expectSelection(type: string, mode: '自动' | '手动') {
  await typeSelect().findByText(type);
  expect(typeSelect().getByText(mode)).toBeTruthy();
}

it('suggests a type from the current gateway and account without probing or keeping stale controls', async () => {
  const { get, post } = renderCreation();
  expect(typeSelect().getByText('IP 类型 · 自动识别')).toBeTruthy();
  expect(screen.queryByText(typeLabel)).toBeNull();

  paste(
    "curl --proxy 'socks5h://isp-eu.quanticdata.io:8080' --proxy-user 'sample-192.0.2.27:dummy' https://check.example/",
  );
  await expectSelection('静态 IP', '自动');
  paste(sessionCommand);
  await expectSelection('动态 IP', '自动');
  await screen.findByRole('switch', { name: '自动查 IP 质量', checked: true });
  expect(screen.getByText('换一个会话并检测')).toBeTruthy();

  const host = screen.getByLabelText('主机');
  fireEvent.change(host, { target: { value: 'other.example' } });
  await expectSelection('动态 IP', '自动');
  expect(screen.queryByText('换一个会话并检测')).toBeNull();
  fireEvent.change(host, { target: { value: '192.0.2.17' } });
  await expectSelection('静态 IP', '自动');
  fireEvent.change(host, { target: { value: '' } });
  await waitFor(() => expect(screen.queryByText(typeLabel)).toBeNull());
  expect(typeSelect().getByText('IP 类型 · 自动识别')).toBeTruthy();
  expect(get).not.toHaveBeenCalled();
  expect(post.mock.calls).toEqual([
    ['/panel/api/xray/relay/iproyal/quality', {}, { silent: true }],
  ]);
});

it.each([
  {
    host: 'geo.iproyal.com',
    port: 12321,
    password: sessionPassword,
    initial: '动态 IP',
    chosen: '静态 IP',
    override: 'static',
  },
  {
    host: '192.0.2.18',
    port: 8080,
    password: 'fake_country-my',
    initial: '静态 IP',
    chosen: '动态 IP',
    override: 'dynamic',
  },
])(
  'sends the manual $override choice on creation without changing the proxy credentials',
  async ({ host, port, password, initial, chosen, override }) => {
    const { post } = renderCreation();
    fireEvent.change(screen.getByLabelText('中转标签'), { target: { value: 'relay-01' } });
    paste('curl -x socks5://sample:' + password + '@' + host + ':' + port);
    await expectSelection(initial, '自动');
    if (override === 'static') await screen.findByText('换一个会话并检测');
    await choose(typeField, chosen);
    await expectSelection(chosen, '手动');
    expect(screen.queryByText('换一个会话并检测')).toBeNull();
    expect(screen.queryByText('检测当前 IP')).toBeNull();
    expect(screen.getByDisplayValue(password).getAttribute('type')).toBe('password');
    fireEvent.click(screen.getByRole('button', { name: '创建中转' }));
    await screen.findByText('中转已创建');
    expect(post).toHaveBeenCalledWith(
      '/panel/api/xray/relay',
      {
        label: 'relay-01',
        country: 'MY',
        inbound: 'vless',
        protocol: 'socks',
        username: 'sample',
        host,
        port,
        password,
        ip_type: override,
      },
      { silent: true },
    );
  },
);

it('drops a previous override on paste and submits explicit rotating IPRoyal without an IP override or session', async () => {
  const { post } = renderCreation();
  fireEvent.change(screen.getByLabelText('中转标签'), { target: { value: 'relay-02' } });
  paste('other.example:8080:sample:dummy');
  await expectSelection('动态 IP', '自动');
  await choose(typeField, '静态 IP');
  await expectSelection('静态 IP', '手动');
  paste('curl -x socks5://sample:' + rotatingPassword + '@' + royal + ' https://check.example/');
  await expectSelection('动态 IP', '自动');
  await choose('代理服务商', 'IPRoyal 动态住宅');
  expect(screen.getByText('按请求轮换')).toBeTruthy();
  expect(screen.queryByText(/当前会话|设定时长|换一个会话并检测/)).toBeNull();
  expect(screen.queryByRole('timer')).toBeNull();
  expect(post).not.toHaveBeenCalled();

  fireEvent.click(screen.getByRole('button', { name: '创建中转' }));
  await screen.findByText('中转已创建');
  expect(post).toHaveBeenCalledWith(
    '/panel/api/xray/relay',
    {
      label: 'relay-02',
      country: 'MY',
      inbound: 'vless',
      protocol: 'socks',
      provider: 'iproyal',
      username: 'sample',
      host: 'geo.iproyal.com',
      port: 12321,
      password: rotatingPassword,
    },
    { silent: true },
  );
});

it('hides the type selector and omits its previous override in direct mode', async () => {
  const { post } = renderCreation();
  paste('192.0.2.17:8080:sample:dummy');
  await expectSelection('静态 IP', '自动');
  await choose(typeField, '动态 IP');
  await expectSelection('动态 IP', '手动');
  fireEvent.click(screen.getByRole('radio', { name: '服务器直连' }));
  await screen.findByLabelText('节点名称');
  expect(screen.queryByRole('combobox', { name: typeField })).toBeNull();
  fireEvent.click(screen.getByRole('button', { name: '创建中转' }));
  await screen.findByText('中转已创建');
  expect(post).toHaveBeenCalledWith(
    '/panel/api/xray/relay',
    { protocol: 'direct', inbound: 'vless', label: '服务器直连' },
    { silent: true },
  );
});

it('shows saved types per relay and omits the type selector for direct nodes', async () => {
  const rows = [
    { ...relay, id: 1, node_id: 'a', label: '节点甲', ip_type: 'static' },
    { ...relay, id: 2, node_id: 'b', label: '节点乙', ip_type: 'dynamic' },
    { ...relay, id: 3, node_id: 'c', label: '节点丙', protocol: 'direct', country: '' },
  ];
  vi.spyOn(HttpUtil, 'get').mockResolvedValue(new Msg(true, '', rows));
  vi.spyOn(HttpUtil, 'post').mockResolvedValue(new Msg(true, '', { Nodes: [] }));
  renderWithProviders(<RelayPage path="/relay#nodes" />);
  await screen.findByText('节点甲');
  const row = (label: string) => within(screen.getByText(label).closest('tr')!);
  expect(row('节点甲').getByText('静态 IP')).toBeTruthy();
  expect(row('节点乙').getByText('动态 IP')).toBeTruthy();
  expect(row('节点乙').queryByText('检测 / 更换 IP')).toBeNull();
  expect(row('节点乙').queryByRole('timer')).toBeNull();
  expect(row('节点丙').queryByText(typeLabel)).toBeNull();
  fireEvent.click(row('节点丙').getByRole('button', { name: /^编\s*辑$/ }));
  const editor = within(await screen.findByRole('dialog'));
  expect(editor.queryByRole('combobox', { name: typeField })).toBeNull();
});

it('saves a node override, reads it back and restores the detected type in the editor', async () => {
  const detected = {
    ...relay,
    id: 1,
    node_id: 'a',
    label: '节点甲',
    ip_type: 'dynamic',
    ip_type_detected: 'dynamic',
  };
  const manual = { ...detected, ip_type: 'static', ip_type_override: 'static' };
  const get = mockRelayEditorGet([detected]);
  const post = vi.spyOn(HttpUtil, 'post').mockResolvedValue(new Msg(true, '', { Nodes: [] }));
  renderWithProviders(<RelayPage path="/relay#nodes" />);
  const edit = async () => {
    fireEvent.click(await screen.findByRole('button', { name: /^编\s*辑$/ }));
    return within(await screen.findByRole('dialog'));
  };
  const fields = { Action: 'line', ID: 'a', Name: '节点甲', Country: 'MY' };
  const editor = await edit();
  await expectSelection('动态 IP', '自动');
  await choose(typeField, '静态 IP');
  await expectSelection('静态 IP', '手动');
  get.mockResolvedValueOnce(new Msg(true, '', [manual]));
  fireEvent.click(editor.getByText('保存修改'));
  await within(screen.getByRole('table')).findByText('静态 IP');
  expect(post).toHaveBeenCalledWith(
    '/panel/api/xray/studio',
    { ...fields, IPType: 'static' },
    { silent: true },
  );
  const reopened = await edit();
  await expectSelection('静态 IP', '手动');
  await choose(typeField, /恢复自动识别/);
  await expectSelection('动态 IP', '自动');
  fireEvent.click(reopened.getByText('保存修改'));
  await within(screen.getByRole('table')).findByText('动态 IP');
  expect(post).toHaveBeenCalledWith(
    '/panel/api/xray/studio',
    { ...fields, IPType: 'auto' },
    { silent: true },
  );
});

it('keeps the saved override out of a rename-only request', async () => {
  const row = {
    ...relay,
    id: 1,
    node_id: 'a',
    label: '节点甲',
    ip_type: 'dynamic',
    ip_type_detected: 'static',
    ip_type_override: 'dynamic',
  };
  mockRelayEditorGet([row]);
  const post = vi.spyOn(HttpUtil, 'post').mockResolvedValue(new Msg(true, '', { Nodes: [] }));
  renderWithProviders(<RelayPage path="/relay#nodes" />);
  fireEvent.click(await screen.findByRole('button', { name: /^编\s*辑$/ }));
  const editor = within(await screen.findByRole('dialog'));
  await expectSelection('动态 IP', '手动');
  fireEvent.change(editor.getByLabelText('节点名称'), { target: { value: '新名称' } });
  fireEvent.click(editor.getByText('保存修改'));
  await waitFor(() =>
    expect(post).toHaveBeenCalledWith(
      '/panel/api/xray/studio',
      { Action: 'line', ID: 'a', Name: '新名称', Country: 'MY' },
      { silent: true },
    ),
  );
});

it('recognizes ipdunar on paste, clears an unspecified region and submits only proxy fields', async () => {
  const { post } = renderCreation();
  const username = 'ipdunar_demo-type-mob-region-my-session-Demo1234-sesstime-30';
  fireEvent.change(screen.getByPlaceholderText('例如 东京-01'), { target: { value: 'dunar-my' } });
  fireEvent.click(screen.getByRole('radio', { name: 'HTTP' }));
  paste('as.ipdunar.com:7777@' + username + ':demo-secret');
  expect(screen.getByRole('radio', { name: 'SOCKS5', checked: true })).toBeTruthy();
  expect(screen.getByText('ipdunar 动态住宅')).toBeTruthy();
  expect(screen.getByText('马来西亚 · MY')).toBeTruthy();
  expect(await screen.findByText(/会话 Demo1234.*30/)).toBeTruthy();
  await expectSelection('动态 IP', '自动');
  expect(screen.getByDisplayValue('demo-secret').getAttribute('type')).toBe('password');
  expect(screen.getByLabelText<HTMLInputElement>('快速导入').value).toBe('');
  const any = username.replace('region-my', 'region-any');
  paste('curl -x socks5h://' + any + ':demo-secret@gate.ipdunar.com:7777 http://check.example');
  expect(screen.queryByText('马来西亚 · MY')).toBeNull();
  expect(screen.getByRole('radio', { name: 'SOCKS5H', checked: true })).toBeTruthy();
  expect(await screen.findByText(/地区不限/)).toBeTruthy();
  expect(screen.getByDisplayValue('gate.ipdunar.com')).toBeTruthy();
  fireEvent.click(screen.getByRole('button', { name: '创建中转' }));
  await screen.findByText('请选择出口国家', { selector: '.ant-form-item-explain-error' });
  expect(post.mock.calls.some(([path]) => path.endsWith('/relay'))).toBe(false);
  paste('socks5://' + username + ':demo-secret@as.ipdunar.com:7777');
  expect(screen.getByRole('radio', { name: 'SOCKS5', checked: true })).toBeTruthy();
  fireEvent.click(screen.getByRole('radio', { name: 'SOCKS5H' }));
  expect(screen.getByText(/上游代理解析收到的域名/)).toBeTruthy();
  fireEvent.click(screen.getByRole('button', { name: '创建中转' }));
  await waitFor(() =>
    expect(post).toHaveBeenCalledWith(
      '/panel/api/xray/relay',
      {
        inbound: 'vless',
        label: 'dunar-my',
        country: 'MY',
        provider: 'ipdunar',
        host: 'as.ipdunar.com',
        port: 7777,
        protocol: 'socks5h',
        username,
        password: 'demo-secret',
      },
      { silent: true },
    ),
  );
});

it('does not infer ipdunar from a lookalike host or override a generic provider', async () => {
  renderCreation();
  const tail = ':7777:ipdunar_demo-region-my-session-Demo1234-sesstime-15:key';
  paste('as.ipdunar.com.example' + tail);
  expect(screen.queryByText('ipdunar 动态住宅')).toBeNull();
  expect(screen.queryByText('马来西亚 · MY')).toBeNull();
  await choose('代理服务商', '其他服务商（通用）');
  paste('as.ipdunar.com' + tail);
  expect(screen.queryByText('马来西亚 · MY')).toBeNull();
  expect(screen.queryByText(/会话 Demo1234/)).toBeNull();
});

it('changes only the ipdunar username session after a successful SOCKS5H preview', async () => {
  const { post } = renderCreation();
  const user = 'ipdunar_demo-type-mob-region-any-session-test1234-sesstime-30';
  const pass = 'example_session-test1234';
  paste('socks5h://' + user + ':' + pass + '@gate.ipdunar.com:7777');
  const change = await screen.findByText('换一个会话并检测');
  await waitFor(() => expect(change.closest('button')?.disabled).toBe(false));
  post.mockResolvedValueOnce(new Msg(false));
  fireEvent.click(change);
  await screen.findByText(/检测失败，未更换/);
  expect(screen.getByDisplayValue(user)).toBeTruthy();
  post.mockResolvedValueOnce(new Msg(true, '', { ip: '192.0.2.3', quality_enabled: false }));
  fireEvent.click(change);
  await screen.findByText(/实测出口 192/);
  const sent = post.mock.calls.at(-1)?.[1] as {
    username: string;
    password: string;
    protocol: string;
  };
  expect(sent.username).toMatch(
    /^ipdunar_demo-type-mob-region-any-session-[a-z0-9]{8}-sesstime-30$/,
  );
  expect(sent.username).not.toBe(user);
  expect(sent.password).toBe(pass);
  expect(sent.protocol).toBe('socks5h');
  expect(screen.getByDisplayValue(sent.username)).toBeTruthy();
  expect(screen.getByDisplayValue(pass)).toBeTruthy();
  expect(screen.getByText(/设定时长 30 分钟/)).toBeTruthy();
  paste('socks5://' + user + '-session-demo1234:' + pass + '@gate.ipdunar.com:7777');
  await screen.findByDisplayValue(user + '-session-demo1234');
  await waitFor(() => expect(screen.queryByText('换一个会话并检测')).toBeNull());
});
