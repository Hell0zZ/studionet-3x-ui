import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { expect, it, vi } from 'vitest';
import { countries } from '@/pages/relay/countries';
import { mockRelayEditorGet, qualitySource, RelayPage } from './relay-fixture';
import { ClipboardManager, HttpUtil, Msg } from '@/utils';
import { renderWithProviders } from './test-utils';

function expectFlag(label: HTMLElement, code: string) {
  const flag = label.querySelector('img.rl-country-flag[alt=""]');
  expect(flag?.getAttribute('data-country')).toBe(code);
  expect(flag?.getAttribute('src')).toBeTruthy();
}

it('finds all 20 flagged exit countries by code in the creation form', () => {
  renderWithProviders(<RelayPage />);
  const input = screen.getByRole('combobox', { name: '出口国家' });
  fireEvent.mouseDown(input);
  expect(countries).toHaveLength(20);
  for (const { value, label } of countries) {
    fireEvent.change(input, { target: { value: value.toLowerCase() } });
    expectFlag(screen.getByText(label), value);
  }
});

it('splits a pasted URL, sends structured fields, and clears the upstream secret', async () => {
  const post = vi
    .spyOn(HttpUtil, 'post')
    .mockResolvedValueOnce(
      new Msg(true, '', {
        port: 32000,
        username: 'local-demo',
        password: 'local-pass',
        running: true,
      }),
    )
    .mockResolvedValue(status('ready'));
  renderWithProviders(<RelayPage />);
  expect(screen.getByRole('radio', { name: 'VLESS（默认）', checked: true })).toBeTruthy();
  expect(screen.queryByText('VLESS + REALITY + Vision')).toBeNull();
  expect(screen.queryByText(/Mixed/)).toBeNull();
  fireEvent.change(screen.getByPlaceholderText('例如 东京-01'), { target: { value: 'test-01' } });
  fireEvent.change(screen.getByPlaceholderText(/粘贴后/), {
    target: { value: 'http://demo:fake%40pass@example.org:8080' },
  });
  expect(screen.getByDisplayValue('fake@pass').getAttribute('type')).toBe('password');
  fireEvent.click(screen.getByRole('button', { name: '创建中转' }));
  await screen.findByText('请选择出口国家', { selector: '.ant-form-item-explain-error' });
  expect(post).not.toHaveBeenCalled();
  fireEvent.mouseDown(screen.getByRole('combobox', { name: '出口国家' }));
  fireEvent.click(await screen.findByText('泰国 · TH'));
  fireEvent.click(screen.getByRole('button', { name: '创建中转' }));
  await waitFor(() =>
    expect(post).toHaveBeenCalledWith(
      '/panel/api/xray/relay',
      {
        country: 'TH',
        label: 'test-01',
        inbound: 'vless',
        protocol: 'http',
        username: 'demo',
        password: 'fake@pass',
        host: 'example.org',
        port: 8080,
      },
      { silent: true },
    ),
  );
  await screen.findByText('中转已创建');
  expect(screen.queryByDisplayValue('fake@pass')).toBeNull();
  post.mockRestore();
});

it('fills HTTP and SOCKS5 curl imports, preserving session credentials and clearing stale countries', async () => {
  const post = vi.spyOn(HttpUtil, 'post').mockResolvedValue(new Msg(true));
  renderWithProviders(<RelayPage />);
  const source = screen.getByLabelText('快速导入');
  const paste = (value: string) =>
    fireEvent.paste(source, { clipboardData: { getData: () => value } });
  const password = 'demo_country-my_city-kualalumpur_session-test_lifetime-30m_streaming-1';
  fireEvent.change(screen.getByPlaceholderText('例如 东京-01'), { target: { value: 'relay-01' } });
  for (const [scheme, label] of [
    ['http', 'HTTP'],
    ['socks5', 'SOCKS5'],
    ['socks5h', 'SOCKS5H'],
  ]) {
    paste(
      'curl -v -x ' +
        scheme +
        '\\://demo:' +
        password +
        '@geo.example:12321 -L https\\://check.example/',
    );
    expect(screen.getByRole('radio', { name: label, checked: true })).toBeTruthy();
    expect(screen.getByDisplayValue('geo.example')).toBeTruthy();
    expect(screen.getByDisplayValue('12321')).toBeTruthy();
    expect(screen.getByDisplayValue('demo')).toBeTruthy();
    expect(screen.getByDisplayValue(password).getAttribute('type')).toBe('password');
    expectFlag(screen.getByText('马来西亚 · MY'), 'MY');
  }
  paste(
    "curl --proxy 'http\\://static.example:1337' --proxy-user 'demo-2:pass2' https\\://check.example",
  );
  expect(screen.getByRole('radio', { name: 'HTTP', checked: true })).toBeTruthy();
  expect(screen.queryByText('马来西亚 · MY')).toBeNull();
  fireEvent.mouseDown(screen.getByRole('combobox', { name: '出口国家' }));
  fireEvent.click(await screen.findByText('泰国 · TH'));
  paste(
    "curl --proxy 'socks5h://static.example:1337' --proxy-user 'demo-3:pass3' https\\://check.example",
  );
  expect(screen.getByRole('radio', { name: 'SOCKS5H', checked: true })).toBeTruthy();
  expect(screen.getByDisplayValue('pass3').getAttribute('type')).toBe('password');
  expect((source as HTMLInputElement).value).toBe('');
  expect(post).not.toHaveBeenCalled();
  fireEvent.click(screen.getByRole('button', { name: '创建中转' }));
  await waitFor(() =>
    expect(post).toHaveBeenCalledWith(
      '/panel/api/xray/relay',
      {
        label: 'relay-01',
        inbound: 'vless',
        country: 'TH',
        protocol: 'socks5h',
        host: 'static.example',
        port: 1337,
        username: 'demo-3',
        password: 'pass3',
      },
      { silent: true },
    ),
  );
  post.mockRestore();
});

it('keeps upstream credentials out of the server direct request', async () => {
  const post = vi
    .spyOn(HttpUtil, 'post')
    .mockResolvedValueOnce(
      new Msg(true, '', {
        port: 32001,
        uuid: '123',
        publicKey: 'fakekey',
        shortId: 'aa',
        sni: 'www.apple.com',
        running: true,
      }),
    )
    .mockResolvedValue(new Msg(true, '', { Entry: 'edge.test' }));
  renderWithProviders(<RelayPage />);
  fireEvent.change(screen.getByPlaceholderText(/粘贴后/), {
    target: { value: 'http://demo:secret@example.org:8080' },
  });
  expect(screen.queryByLabelText(/SNI/)).toBeNull();
  fireEvent.click(screen.getByRole('radio', { name: '服务器直连' }));
  await screen.findByDisplayValue('服务器直连');
  fireEvent.click(screen.getByRole('button', { name: '创建中转' }));
  await screen.findByText('中转已创建');
  expect(post).toHaveBeenCalledWith(
    '/panel/api/xray/relay',
    { protocol: 'direct', inbound: 'vless', label: '服务器直连' },
    { silent: true },
  );
  const yaml = decodeURIComponent(
    screen.getByText('下载 Clash YAML').closest('a')!.getAttribute('href')!,
  );
  expect(yaml).toContain('"udp":false');
  expect(yaml).toContain('"server":"edge.test"');
  expect(yaml).toContain('xtls-rprx-vision');
  expect(yaml).toContain('www.apple.com');
  expect(yaml).not.toContain('secret');
  expect(yaml).not.toContain('example.org');
  post.mockRestore();
});

it('fetches credentials only on demand and copies the persisted VLESS node', async () => {
  const copy = vi.spyOn(ClipboardManager, 'copyText').mockResolvedValue(true);
  const statusPost = vi
    .spyOn(HttpUtil, 'post')
    .mockResolvedValue(new Msg(true, '', { Nodes: [], Entry: '8.8.8.8' }));
  const get = vi
    .spyOn(HttpUtil, 'get')
    .mockResolvedValueOnce(
      new Msg(true, '', [
        { id: 7, label: '测试七', inbound: 'vless', protocol: 'socks', port: 32007, enabled: true },
      ]),
    )
    .mockResolvedValueOnce(
      new Msg(true, '', {
        uuid: 'sample',
        publicKey: 'test',
        shortId: 'aa',
        sni: 'example.org',
        port: 32007,
      }),
    );
  renderWithProviders(<RelayPage />);
  fireEvent.click(screen.getByRole('button', { name: '节点管理' }));
  await screen.findByText('测试七');
  expect(get).toHaveBeenCalledTimes(1);
  expect(screen.queryByLabelText('分享地址')).toBeNull();
  expect(screen.queryByText(/分享地址请填写/)).toBeNull();
  fireEvent.click(screen.getByRole('button', { name: '分享' }));
  const choice = await screen.findByText('PassWall2');
  expect(copy).not.toHaveBeenCalled();
  fireEvent.click(choice);
  await waitFor(() =>
    expect(copy).toHaveBeenCalledWith(expect.stringContaining('vless://sample@8.8.8.8:32007?')),
  );
  const link = copy.mock.calls[0][0];
  await screen.findByText('已复制');
  fireEvent.click(screen.getByText('V2ray'));
  await waitFor(() => expect(copy).toHaveBeenCalledTimes(2));
  expect(copy).toHaveBeenLastCalledWith(link);
  expect(screen.getAllByText('已复制')).toHaveLength(1);
  fireEvent.click(screen.getByText('Clash'));
  await waitFor(() => expect(copy).toHaveBeenLastCalledWith(expect.stringMatching(/^proxies:/)));
  expect(copy.mock.calls[2][0]).toContain('proxy-groups:');
  expect(copy.mock.calls[2][0]).toContain('"server":"8.8.8.8"');
  expect(copy.mock.calls[2][0]).toContain('"support-x25519mlkem768":true');
  expect(get).toHaveBeenLastCalledWith('/panel/api/xray/relay/7', undefined, { silent: true });
  statusPost.mockRestore();
  copy.mockRestore();
  get.mockRestore();
});

it('opens the subscription page directly and keeps both drafts during section changes', async () => {
  const post = vi.spyOn(HttpUtil, 'post').mockResolvedValue(
    new Msg(true, '', {
      Entry: 'edge.example.org',
      ServerName: 'source',
      PreviewOrigin: 'https://panel.example.org',
      Token: 'mock-link',
      Nodes: [],
      Grants: [],
    }),
  );
  renderWithProviders(<RelayPage path="/relay#subscription" />);
  fireEvent.click(await screen.findByRole('button', { name: '修改公网地址' }));
  expect(screen.queryByRole('dialog')).toBeNull();
  fireEvent.change(screen.getByLabelText('服务器公网地址'), {
    target: { value: 'unsaved.example.org' },
  });
  fireEvent.click(screen.getByRole('button', { name: /刷\s*新/ }));
  await waitFor(() => expect(post).toHaveBeenCalledTimes(2));
  fireEvent.click(screen.getByText('新建中转'));
  expect(screen.queryByDisplayValue(/#token=mock-link/)).toBeNull();
  fireEvent.change(screen.getByPlaceholderText('例如 东京-01'), { target: { value: 'draft-01' } });
  fireEvent.change(screen.getByPlaceholderText('代理密码'), { target: { value: 'fake-input' } });
  fireEvent.click(screen.getByText('订阅管理'));
  await screen.findByDisplayValue('unsaved.example.org');
  fireEvent.click(screen.getByText('新建中转'));
  expect(screen.getByDisplayValue('draft-01')).toBeTruthy();
  expect(screen.getByDisplayValue('fake-input').getAttribute('type')).toBe('password');
  expect(post.mock.calls.map((c) => c[1])).toEqual([
    { Action: 'server' },
    { Action: 'server' },
    { Action: 'server' },
  ]);
  post.mockRestore();
});

it('opens the nodes deep link without fetching the subscription token', async () => {
  const get = vi.spyOn(HttpUtil, 'get').mockResolvedValue(new Msg(true, '', []));
  const post = vi.spyOn(HttpUtil, 'post').mockResolvedValue(new Msg(true, '', { Nodes: [] }));
  renderWithProviders(<RelayPage path="/relay#nodes" />);
  await screen.findByText('批量检测');
  expect(post.mock.calls.map((c) => c[1])).toEqual([{ Action: '' }]);
  expect(get).toHaveBeenCalledTimes(1);
  get.mockRestore();
  post.mockRestore();
});

it('allows creating a subscription without any separate server name', async () => {
  const view = {
    Server: 'instance-demo',
    PreviewOrigin: 'https://panel.example.org',
    Entry: 'edge.example.org',
    Nodes: [{ node_id: 'n1', name: '线路1', type: 'server_direct' }],
    Grants: [],
    Running: true,
  };
  const post = vi.spyOn(HttpUtil, 'post').mockResolvedValueOnce(new Msg(true, '', view));
  renderWithProviders(<RelayPage />);
  fireEvent.click(screen.getByRole('button', { name: '订阅管理' }));
  const create = (await screen.findByRole('button', { name: '创建订阅' })) as HTMLButtonElement;
  expect(create.disabled).toBe(false);
  expect(screen.queryByText(/服务器名称|保存名称/)).toBeNull();
  expect(screen.queryByLabelText('订阅链接')).toBeNull();
  expect(screen.queryByText(/管理员|个人订阅|生成订阅链接/)).toBeNull();
  expect(screen.queryAllByRole('article')).toHaveLength(0);
  fireEvent.click(create);
  expect(screen.getByPlaceholderText('例如 香港中转01-李明')).toBeTruthy();
  expect(post).toHaveBeenCalledTimes(1);
  post.mockRestore();
});

it('asks for a valid address when automatic detection fails', async () => {
  const get = vi
    .spyOn(HttpUtil, 'get')
    .mockResolvedValue(new Msg(true, '', { publicIP: { ipv4: '127.0.0.1' } }));
  const view = { Entry: '', Nodes: [], Grants: [] };
  const post = vi
    .spyOn(HttpUtil, 'post')
    .mockResolvedValueOnce(new Msg(true, '', view))
    .mockResolvedValueOnce(new Msg(true, '', { ...view, Entry: 'edge.example.org' }));
  renderWithProviders(<RelayPage path="/relay#subscription" />);
  const host = await screen.findByLabelText('服务器公网地址');
  const create = screen.getByRole('button', { name: '创建订阅' }) as HTMLButtonElement;
  expect(create.disabled).toBe(true);
  expect(screen.getByText(/未识别到公网 IP/)).toBeTruthy();
  fireEvent.change(host, { target: { value: 'https://edge.example.org/' } });
  expect(screen.getByText(/请输入有效的公网 IP/)).toBeTruthy();
  const save = screen.getByRole('button', { name: '保存地址' }) as HTMLButtonElement;
  expect(save.disabled).toBe(true);
  fireEvent.change(host, { target: { value: 'edge.example.org' } });
  expect(save.disabled).toBe(false);
  expect(create.disabled).toBe(true);
  fireEvent.click(save);
  await screen.findByText(/公网地址已保存/);
  expect(create.disabled).toBe(false);
  expect(post).toHaveBeenLastCalledWith(
    '/panel/api/xray/studio',
    { Action: 'entry', Entry: 'edge.example.org' },
    { silent: true },
  );
  post.mockRestore();
  get.mockRestore();
});

it('sends a detected IP only for the initial creation and never sends the unsaved entry', async () => {
  const get = vi
    .spyOn(HttpUtil, 'get')
    .mockResolvedValue(new Msg(true, '', { publicIP: { ipv4: '8.8.8.8' } }));
  const view = { Entry: '', Nodes: [], Grants: [] };
  const post = vi
    .spyOn(HttpUtil, 'post')
    .mockResolvedValueOnce(new Msg(true, '', view))
    .mockResolvedValue(new Msg(true, '', { ...view, Entry: '8.8.8.8', Token: 'test' }));
  renderWithProviders(<RelayPage path="/relay#subscription" />);
  fireEvent.click(await screen.findByRole('button', { name: '修改公网地址' }));
  fireEvent.change(screen.getByLabelText('服务器公网地址'), {
    target: { value: 'draft.example.org' },
  });
  expect(screen.getByText(/保存前，创建订阅仍使用 8\.8\.8\.8/)).toBeTruthy();
  for (const [index, Name] of ['香港中转01-李明', '香港中转01-张三'].entries()) {
    fireEvent.click(screen.getByRole('button', { name: '创建订阅' }));
    fireEvent.change(screen.getByLabelText('订阅名称'), { target: { value: Name } });
    fireEvent.click(screen.getByText('确认创建'));
    await waitFor(() => expect(screen.queryByLabelText('订阅名称')).toBeNull());
    expect(post).toHaveBeenLastCalledWith(
      '/panel/api/xray/studio',
      {
        Action: 'create',
        Name,
        Scope: 'all_nodes',
        Filter: '',
        ...(index ? {} : { Entry: '8.8.8.8' }),
      },
      { silent: true },
    );
    expect(screen.getByDisplayValue('draft.example.org')).toBeTruthy();
  }
  expect(post).toHaveBeenCalledTimes(3);
  post.mockRestore();
  get.mockRestore();
});

it('prefills the server status IP and keeps an explicitly entered hostname', async () => {
  const get = vi
    .spyOn(HttpUtil, 'get')
    .mockResolvedValue(new Msg(true, '', { publicIP: { ipv4: '8.8.8.8' } }));
  const view = {
    Server: 'demo',
    Entry: '',
    Nodes: [],
    Grants: [],
    Policies: {},
    Running: true,
  };
  const post = vi
    .spyOn(HttpUtil, 'post')
    .mockResolvedValueOnce(new Msg(true, '', view))
    .mockResolvedValueOnce(new Msg(true, '', { ...view, Entry: 'edge.example.org' }));
  renderWithProviders(<RelayPage />);
  fireEvent.click(screen.getByRole('button', { name: '订阅管理' }));
  await screen.findByText(/8\.8\.8\.8/);
  fireEvent.click(screen.getByText(/修\s*改$/));
  fireEvent.change(screen.getByLabelText('服务器公网地址'), {
    target: { value: 'edge.example.org' },
  });
  fireEvent.click(screen.getByText('保存地址'));
  await waitFor(() =>
    expect(post).toHaveBeenLastCalledWith(
      '/panel/api/xray/studio',
      { Action: 'entry', Entry: 'edge.example.org' },
      { silent: true },
    ),
  );
  expect(get).toHaveBeenCalledTimes(1);
  post.mockRestore();
  get.mockRestore();
});

it('checks a node or all nodes only on request and keeps DNS mismatches enabled', async () => {
  const get = vi.spyOn(HttpUtil, 'get').mockResolvedValue(
    new Msg(true, '', [
      {
        node_id: 'abc',
        id: 1,
        label: '测试线路',
        country: 'MY',
        enabled: true,
        inbound: 'vless',
        protocol: 'socks',
      },
    ]),
  );
  const post = vi.spyOn(HttpUtil, 'post').mockResolvedValue(
    new Msg(true, '', {
      Nodes: [
        {
          node_id: 'abc',
          health: 'ready',
          checked_at: '2026-01-01T00:00:00Z',
          Failure: 'DNS 解析器国家与所选国家不同',
          ResolverCountry: 'TH',
        },
      ],
    }),
  );
  renderWithProviders(<RelayPage />);
  fireEvent.click(screen.getByRole('button', { name: '节点管理' }));
  await screen.findByText('DNS 国家不符');
  expect(screen.queryByRole('button', { name: /^检\s*测$/ })).toBeNull();
  expect(screen.getByText('仅提醒，未停用')).toBeTruthy();
  expect(screen.getByRole('switch').getAttribute('aria-checked')).toBe('true');
  fireEvent.click(screen.getByRole('button', { name: /实测 DNS 地区.*泰国/ }));
  await waitFor(() =>
    expect(screen.getByRole('button', { name: '批量检测' }).hasAttribute('disabled')).toBe(false),
  );
  fireEvent.click(screen.getByRole('button', { name: '批量检测' }));
  expect(post.mock.calls.map((c) => c[1])).toEqual([
    { Action: '' },
    { Action: 'check', ID: 'abc' },
    { Action: 'all' },
  ]);
  post.mockRestore();
  get.mockRestore();
});

it('rejects ambiguous or multiline clipboard text and masks each new import', async () => {
  const post = vi.spyOn(HttpUtil, 'post').mockResolvedValue(new Msg(true));
  renderWithProviders(<RelayPage />);
  const paste = (value: string) =>
    fireEvent.paste(screen.getByPlaceholderText(/粘贴后/), {
      clipboardData: { getData: () => value },
    });
  paste('host:80:demo:first');
  fireEvent.click(document.querySelector('.ant-input-password-icon')!);
  expect(screen.getByDisplayValue('first').getAttribute('type')).toBe('text');
  paste('demo:second@host:81');
  expect(screen.getByDisplayValue('second').getAttribute('type')).toBe('password');
  paste('demo:1234:private:part@proxy:80');
  expect(screen.getByText(/符合两种格式/)).toBeTruthy();
  for (const name of ['代理用户名', '代理密码', 'IP 地址或域名', '1–65535']) {
    expect((screen.getByPlaceholderText(name) as HTMLInputElement).value).toBe('');
  }
  expect(document.body.textContent).not.toContain('private');
  paste('host:80:demo:first\r\nother:90:demo:second');
  expect(screen.getByText(/一次只能导入一条/)).toBeTruthy();
  expect(screen.queryByDisplayValue('second')).toBeNull();
  fireEvent.click(screen.getByRole('button', { name: '创建中转' }));
  await screen.findByText('请输入用户名');
  expect(post).not.toHaveBeenCalled();
  post.mockRestore();
});

const sampleRow = {
  id: 11,
  node_id: 'node-test',
  label: '测试节点',
  inbound: 'vless',
  protocol: 'socks',
  port: 32000,
  enabled: true,
  country: 'TH',
};
const sampleNode = {
  uuid: 'sample',
  publicKey: 'test',
  shortId: 'ff',
  sni: 'example.org',
  port: 32000,
};
function status(health: string) {
  return new Msg(true, '', {
    Entry: 'edge.example.org',
    Running: true,
    Nodes: [{ node_id: sampleRow.node_id, health }],
  });
}

it('uses the saved entry on creation and exposes a read-only link only when copying fails', async () => {
  const post = vi
    .spyOn(HttpUtil, 'post')
    .mockResolvedValueOnce(new Msg(true, '', { ...sampleNode, running: true }))
    .mockResolvedValueOnce(status('ready'));
  const copy = vi.spyOn(ClipboardManager, 'copyText').mockResolvedValue(false);
  renderWithProviders(<RelayPage />);
  fireEvent.click(screen.getByRole('radio', { name: '服务器直连' }));
  await screen.findByDisplayValue('服务器直连');
  fireEvent.click(screen.getByRole('button', { name: '创建中转' }));
  await screen.findByText('中转已创建');
  expect(screen.queryByLabelText('服务器公网 IP 或域名')).toBeNull();
  expect(screen.queryByLabelText('VLESS 链接')).toBeNull();
  fireEvent.click(screen.getByText('PassWall2'));
  const link = (await screen.findByLabelText('VLESS 链接')) as HTMLInputElement;
  expect(link.readOnly).toBe(true);
  expect(link.value).toContain('@edge.example.org:32000');
  expect(screen.queryByText(/已复制/)).toBeNull();
  copy.mockResolvedValue(true);
  fireEvent.click(screen.getByText('PassWall2'));
  await screen.findByText('已复制');
  expect(screen.queryByLabelText('VLESS 链接')).toBeNull();
  expect(copy).toHaveBeenLastCalledWith(expect.stringContaining('@edge.example.org:32000'));
  copy.mockRestore();
  post.mockRestore();
});

it('picks up an address saved elsewhere without a refresh and handles both clipboard failures', async () => {
  const post = vi.spyOn(HttpUtil, 'post').mockResolvedValue(status('ready'));
  const get = vi
    .spyOn(HttpUtil, 'get')
    .mockResolvedValueOnce(new Msg(true, '', [sampleRow]))
    .mockResolvedValueOnce(new Msg(true, '', sampleNode));
  const copy = vi.spyOn(ClipboardManager, 'copyText').mockRejectedValue(new Error('denied'));
  renderWithProviders(<RelayPage />);
  fireEvent.click(screen.getByText('节点管理'));
  await screen.findByText(sampleRow.label);
  expect(post).toHaveBeenCalledTimes(1);
  post.mockResolvedValue(new Msg(true, '', { Entry: 'updated.example.org' }));
  await waitFor(() => expect(screen.getByText('分享').closest('button')!.disabled).toBe(false));
  fireEvent.click(screen.getByText('分享'));
  fireEvent.click(await screen.findByText('PassWall2'));
  const link = (await screen.findByLabelText('VLESS 链接')) as HTMLInputElement;
  expect(link.readOnly).toBe(true);
  expect(link.value).toContain('@updated.example.org:32000');
  fireEvent.click(screen.getByText('PassWall2'));
  await waitFor(() => expect(copy).toHaveBeenCalledTimes(2));
  expect(screen.queryByText(/已复制/)).toBeNull();
  expect(screen.getByText(/复制失败/)).toBeTruthy();
  copy.mockRestore();
  post.mockRestore();
  get.mockRestore();
});

it('detects the same public IPv6 as subscription management before the first address is saved', async () => {
  const post = vi
    .spyOn(HttpUtil, 'post')
    .mockResolvedValue(new Msg(true, '', { Nodes: [], Entry: '' }));
  const get = vi
    .spyOn(HttpUtil, 'get')
    .mockResolvedValueOnce(new Msg(true, '', [sampleRow]))
    .mockResolvedValueOnce(
      new Msg(true, '', { publicIP: { ipv4: '192.168.1.5', ipv6: '2606:4700:4700::1111' } }),
    )
    .mockResolvedValueOnce(new Msg(true, '', sampleNode));
  const copy = vi.spyOn(ClipboardManager, 'copyText').mockResolvedValue(true);
  renderWithProviders(<RelayPage path="/relay#nodes" />);
  fireEvent.click(await screen.findByRole('button', { name: '分享' }));
  fireEvent.click(await screen.findByText('V2ray'));
  await waitFor(() =>
    expect(copy).toHaveBeenLastCalledWith(
      expect.stringContaining('@[2606:4700:4700::1111]:32000?'),
    ),
  );
  fireEvent.click(screen.getByText('Clash'));
  await waitFor(() =>
    expect(copy).toHaveBeenLastCalledWith(
      expect.stringContaining('"server":"2606:4700:4700::1111"'),
    ),
  );
  expect(get).toHaveBeenNthCalledWith(2, '/panel/api/server/status', undefined, { silent: true });
  copy.mockRestore();
  get.mockRestore();
  post.mockRestore();
});

it('does not fetch node credentials if no public address is available', async () => {
  const post = vi
    .spyOn(HttpUtil, 'post')
    .mockResolvedValue(new Msg(true, '', { Nodes: [], Entry: '' }));
  const get = vi
    .spyOn(HttpUtil, 'get')
    .mockResolvedValueOnce(new Msg(true, '', [sampleRow]))
    .mockResolvedValueOnce(new Msg(true, '', { publicIP: { ipv4: '127.0.0.1' } }));
  renderWithProviders(<RelayPage path="/relay#nodes" />);
  fireEvent.click(await screen.findByRole('button', { name: '分享' }));
  await screen.findByText(/无法获取公网地址.*订阅管理/);
  expect(get).toHaveBeenCalledTimes(2);
  expect(screen.queryByRole('dialog')).toBeNull();
  get.mockRestore();
  post.mockRestore();
});

it('keeps the created relay visible but omits exports when reading the saved address fails', async () => {
  const post = vi
    .spyOn(HttpUtil, 'post')
    .mockResolvedValueOnce(new Msg(true, '', { ...sampleNode, running: true }))
    .mockRejectedValueOnce(new Error('offline'));
  renderWithProviders(<RelayPage />);
  fireEvent.click(screen.getByRole('radio', { name: '服务器直连' }));
  await screen.findByDisplayValue('服务器直连');
  fireEvent.click(screen.getByRole('button', { name: '创建中转' }));
  await screen.findByText('中转已创建');
  expect(screen.getByText(/无法获取公网地址.*订阅管理/)).toBeTruthy();
  expect(screen.queryByText('下载 Clash YAML')).toBeNull();
  expect(screen.queryByText('显示节点二维码')).toBeNull();
  post.mockRestore();
});

it('previews all nodes in the existing full subscription and falls back to editable nodes without a preview', async () => {
  const owner = { node_id: 'a', name: '甲线路', country: 'MY', health: 'ready' };
  const other = { node_id: 'b', name: '乙线路', country: 'TH', health: 'disabled', protocol: 'ss' };
  const view = {
    ServerName: '整机',
    PreviewOrigin: 'https://panel.example.org',
    Entry: 'edge.example.org',
    Server: 'server-id',
    Nodes: [owner],
    Grants: [
      {
        ID: 'server-id',
        Name: '旧链接',
        Enabled: true,
        CanCopy: true,
        Scope: 'server',
        Filter: '',
      },
    ],
  };
  const post = vi
    .spyOn(HttpUtil, 'post')
    .mockResolvedValueOnce(new Msg(true, '', { ...view, PreviewNodes: [owner, other] }))
    .mockResolvedValueOnce(new Msg(true, '', view));
  renderWithProviders(<RelayPage />);
  fireEvent.click(screen.getByText('订阅管理'));
  await screen.findByText('2 个节点');
  const first = screen.getByRole('row', { name: /甲线路/ });
  const second = screen.getByRole('row', { name: /乙线路/ });
  expectFlag(first, 'MY');
  expectFlag(second, 'TH');
  expect(within(first).getByText('VLESS')).toBeTruthy();
  expect(within(second).getByText('SS')).toBeTruthy();
  expect(within(second).getByText('已停用')).toBeTruthy();
  expect(screen.getByText('旧链接')).toBeTruthy();
  fireEvent.click(screen.getByRole('button', { name: /^刷\s*新$/ }));
  await screen.findByText('1 个节点');
  expect(screen.queryByText(/乙线路/)).toBeNull();
  post.mockRestore();
});

it.each([true, false])(
  'waits for runtime confirmation when changing enabled=%s',
  async (enabled) => {
    const previous = enabled ? 'disabled' : 'ready';
    const get = vi
      .spyOn(HttpUtil, 'get')
      .mockResolvedValueOnce(new Msg(true, '', [{ ...sampleRow, enabled: !enabled }]))
      .mockResolvedValue(new Msg(true, '', [{ ...sampleRow, enabled }]));
    const post = vi
      .spyOn(HttpUtil, 'post')
      .mockResolvedValueOnce(status(previous))
      .mockResolvedValueOnce(new Msg(true))
      .mockResolvedValueOnce(status(enabled ? 'offline' : previous))
      .mockResolvedValue(status(enabled ? 'ready' : 'disabled'));
    renderWithProviders(<RelayPage />);
    fireEvent.click(screen.getByText('节点管理'));
    const toggle = await screen.findByRole('switch');
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
    try {
      await act(async () => {
        fireEvent.click(toggle);
      });
      expect(screen.getByText('正在应用')).toBeTruthy();
      expect(toggle.hasAttribute('disabled')).toBe(true);
      await act(async () => {
        await vi.advanceTimersByTimeAsync(4000);
      });
      expect(screen.queryByText('正在应用')).toBeNull();
      expect(screen.getByText(enabled ? '已启用 · 未检测' : '已停用')).toBeTruthy();
      expect(toggle.getAttribute('aria-checked')).toBe(String(enabled));
      await act(async () => {
        await vi.advanceTimersByTimeAsync(8000);
      });
      expect(post).toHaveBeenCalledTimes(4);
    } finally {
      vi.useRealTimers();
      post.mockRestore();
      get.mockRestore();
    }
  },
);

it('reloads the saved switch state on apply failure without losing the error', async () => {
  const get = vi
    .spyOn(HttpUtil, 'get')
    .mockResolvedValueOnce(new Msg(true, '', [sampleRow]))
    .mockResolvedValueOnce(new Msg(true, '', [{ ...sampleRow, enabled: false }]));
  const post = vi
    .spyOn(HttpUtil, 'post')
    .mockResolvedValueOnce(status('ready'))
    .mockResolvedValueOnce(new Msg(false, '设置已保存，但内核应用失败'))
    .mockResolvedValueOnce(status('disabled'));
  renderWithProviders(<RelayPage />);
  fireEvent.click(screen.getByText('节点管理'));
  fireEvent.click(await screen.findByRole('switch'));
  await screen.findByText('设置已保存，但内核应用失败');
  expect(screen.getByRole('switch').getAttribute('aria-checked')).toBe('false');
  expect(screen.getByText('已停用')).toBeTruthy();
  post.mockRestore();
  get.mockRestore();
});

it('stops automatic status reads after a bounded wait and allows a manual refresh', async () => {
  const get = vi
    .spyOn(HttpUtil, 'get')
    .mockResolvedValueOnce(new Msg(true, '', [{ ...sampleRow, enabled: false }]))
    .mockResolvedValue(new Msg(true, '', [sampleRow]));
  const post = vi
    .spyOn(HttpUtil, 'post')
    .mockResolvedValueOnce(status('disabled'))
    .mockResolvedValueOnce(new Msg(true))
    .mockResolvedValue(status('offline'));
  renderWithProviders(<RelayPage />);
  fireEvent.click(screen.getByText('节点管理'));
  const toggle = await screen.findByRole('switch');
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
  try {
    await act(async () => {
      fireEvent.click(toggle);
    });
    for (let i = 0; i < 20; i++) {
      await act(async () => {
        await vi.advanceTimersByTimeAsync(4000);
      });
    }
    expect(screen.getByText(/等待状态更新超时/)).toBeTruthy();
    await act(async () => {
      await vi.advanceTimersByTimeAsync(12000);
    });
    expect(post).toHaveBeenCalledTimes(23);
    post.mockResolvedValue(status('ready'));
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: /^刷\s*新$/ }));
    });
    expect(screen.queryByText(/等待状态更新超时/)).toBeNull();
    expect(screen.getByText('已启用 · 未检测')).toBeTruthy();
  } finally {
    vi.useRealTimers();
    post.mockRestore();
    get.mockRestore();
  }
});

it('shows the saved flag in the list and editor, searches by Chinese name and saves the new code', async () => {
  const get = mockRelayEditorGet([sampleRow]);
  const post = vi.spyOn(HttpUtil, 'post').mockResolvedValue(status('ready'));
  renderWithProviders(<RelayPage />);
  fireEvent.click(screen.getByText('节点管理'));
  fireEvent.change(screen.getByLabelText('搜索节点'), { target: { value: 'th' } });
  expectFlag(await screen.findByText('泰国 · TH'), 'TH');
  fireEvent.click(screen.getByRole('button', { name: /^编\s*辑$/ }));
  const editor = within(await screen.findByRole('dialog'));
  expectFlag(editor.getByText('泰国 · TH'), 'TH');
  const input = editor.getByRole('combobox', { name: '出口国家' });
  fireEvent.mouseDown(input);
  fireEvent.change(input, { target: { value: '马来' } });
  const option = await screen.findByText('马来西亚 · MY');
  expectFlag(option, 'MY');
  expect(screen.queryByText('美国 · US')).toBeNull();
  fireEvent.click(option);
  expectFlag(editor.getByText('马来西亚 · MY'), 'MY');
  fireEvent.click(editor.getByText('保存修改'));
  await waitFor(() =>
    expect(get.mock.calls.filter(([path]) => path === '/panel/api/xray/relay')).toHaveLength(2),
  );
  expect(post.mock.calls[1][1]).toEqual({
    Action: 'line',
    ID: sampleRow.node_id,
    Name: sampleRow.label,
    Country: 'MY',
  });
  get.mockRestore();
  post.mockRestore();
});

it('keeps DNS overrides out of rename requests for a direct node', async () => {
  const get = vi
    .spyOn(HttpUtil, 'get')
    .mockResolvedValue(new Msg(true, '', [{ ...sampleRow, protocol: 'direct', country: '' }]));
  const post = vi.spyOn(HttpUtil, 'post').mockResolvedValue(status('ready'));
  renderWithProviders(<RelayPage />);
  fireEvent.click(screen.getByText('节点管理'));
  fireEvent.click(await screen.findByRole('button', { name: /^编\s*辑$/ }));
  const editor = within(await screen.findByRole('dialog'));
  expect(editor.queryByText(/请先在节点列表停用/)).toBeNull();
  expect(document.querySelector('img.rl-country-flag')).toBeNull();
  fireEvent.change(screen.getByLabelText('节点名称'), { target: { value: '新名称' } });
  fireEvent.click(screen.getByText('保存修改'));
  await waitFor(() => expect(get).toHaveBeenCalledTimes(2));
  expect(post.mock.calls[1][1]).toEqual({
    Action: 'line',
    ID: sampleRow.node_id,
    Name: '新名称',
    Country: '',
  });
  get.mockRestore();
  post.mockRestore();
});

it('shows the DNS pause reason and keeps manual retest available', async () => {
  const get = vi.spyOn(HttpUtil, 'get').mockResolvedValue(new Msg(true, '', [sampleRow]));
  const post = vi.spyOn(HttpUtil, 'post').mockResolvedValue(status('paused'));
  renderWithProviders(<RelayPage />);
  fireEvent.click(screen.getByText('节点管理'));
  await screen.findByText('已暂停 · 中国大陆 DNS');
  expect(screen.queryByRole('button', { name: /^复\s*检$/ })).toBeNull();
  fireEvent.click(screen.getByRole('button', { name: /实测 DNS 地区/ }));
  expect(post).toHaveBeenCalledWith(
    '/panel/api/xray/studio',
    { Action: 'check', ID: sampleRow.node_id },
    { silent: true },
  );
  post.mockRestore();
  get.mockRestore();
});

it('shows only explicitly configured IPRoyal lifetimes from real-world curl syntax', async () => {
  const post = vi.spyOn(HttpUtil, 'post').mockResolvedValue(new Msg(false));
  renderWithProviders(<RelayPage />);
  const paste = (lifetime: string, host = 'geo.iproyal.com') => {
    fireEvent.paste(screen.getByLabelText('快速导入'), {
      clipboardData: {
        getData: () =>
          'curl -v -x socks5://sample:fake_country-my_session-7Demo7QA' +
          lifetime +
          '_streaming-1@' +
          host +
          ':12321 -L https://ipv4.icanhazip.com',
      },
    });
  };
  try {
    for (const minutes of [1, 15, 30, 59]) {
      paste('_lifetime-' + minutes + 'm');
      await screen.findByText('设定时长 ' + minutes + ' 分钟');
    }
    for (const duration of [
      '',
      '_lifetime-0m',
      '_lifetime-60m',
      '_lifetime-3h',
      '_lifetime-30min',
      '_lifetime-5m_lifetime-9m',
    ]) {
      paste(duration);
      await waitFor(() => expect(screen.queryByText(/设定时长/)).toBeNull());
    }
    paste('_lifetime-15m', 'example.org');
    expect(screen.queryByText(/设定时长/)).toBeNull();
    expect(post).toHaveBeenCalledTimes(1);
    expect(post).toHaveBeenCalledWith(
      '/panel/api/xray/relay/iproyal/quality',
      {},
      { silent: true },
    );
  } finally {
    post.mockRestore();
  }
});

it('runs IPRoyal timers from server deadlines, with no timer for other providers, missing IPs or missing deadlines', async () => {
  const serverTime = Date.parse('2026-12-16T07:00:00Z');
  const browserTime = serverTime + 5 * 3600000;
  const expires = serverTime + 15 * 60000;
  const rows = ['short', 'long', 'generic', 'no-ip', 'no-deadline'].map((name, i) => ({
    ...sampleRow,
    id: i + 1,
    label: name,
    node_id: name,
    royal_session: name === 'generic' ? undefined : 'Session' + i,
  }));
  const nodes = rows.map((r, i) => ({
    node_id: r.node_id,
    health: 'ready',
    exit_ip: r.label === 'no-ip' ? '' : '192.0.2.' + (i + 1),
    royal_minutes: i === 1 ? 59 : 15,
    royal_expires_at:
      r.label === 'no-deadline' ? undefined : i === 1 ? serverTime + 59 * 60000 : expires,
  }));
  const get = vi.spyOn(HttpUtil, 'get').mockResolvedValue(new Msg(true, '', rows));
  const post = vi
    .spyOn(HttpUtil, 'post')
    .mockResolvedValueOnce(
      new Msg(true, '', { Nodes: nodes, server_time: serverTime, quality_source: qualitySource }),
    )
    .mockResolvedValueOnce(new Msg(true, '', { Nodes: nodes, server_time: serverTime + 3200 }));
  vi.useFakeTimers({ toFake: ['Date', 'setTimeout', 'clearTimeout'] });
  vi.setSystemTime(browserTime);
  try {
    renderWithProviders(<RelayPage />);
    await act(async () => {
      fireEvent.click(screen.getByText('节点管理'));
    });
    const timers = () => screen.getAllByRole('timer').map((t) => t.textContent);
    expect(timers()).toEqual(['15:00', '59:00']);
    const link = screen.getByText('192.0.2.1 ↗').closest('a')!;
    expect(link.href).toBe(qualitySource.url + '192.0.2.1');
    expect(link.nextElementSibling?.getAttribute('title')).toMatch(/预计.*15 分钟.*提前变化/);
    await act(async () => {
      await vi.advanceTimersByTimeAsync(3200);
    });
    expect(timers()).toEqual(['14:57', '58:57']);
    expect(post).toHaveBeenCalledTimes(1);
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: /^刷\s*新$/ }));
    });
    expect(timers()).toEqual(['14:57', '58:57']);
    await act(async () => {
      vi.setSystemTime(browserTime + 15 * 60000 - 1);
      document.dispatchEvent(new Event('visibilitychange'));
    });
    expect(timers()).toEqual(['00:01', '44:01']);
    await act(async () => {
      await vi.advanceTimersByTimeAsync(1);
    });
    expect(timers()).toEqual(['00:00', '44:00']);
    expect(screen.getByTitle('预计已到期，可检测当前 IP')).toBeTruthy();
    await act(async () => {
      await vi.advanceTimersByTimeAsync(3000);
    });
    expect(timers()).toEqual(['00:00', '43:57']);
    expect(post).toHaveBeenCalledTimes(2);
    expect(get).toHaveBeenCalledTimes(2);
  } finally {
    vi.useRealTimers();
    get.mockRestore();
    post.mockRestore();
  }
});

it('tests an IPRoyal session before replacing it, keeps settings and shows zero scores', async () => {
  const post = vi.spyOn(HttpUtil, 'post').mockResolvedValue(new Msg(true));
  renderWithProviders(<RelayPage />);
  const password = 'demo_country-my_session-abcD1234_lifetime-30m_streaming-1';
  fireEvent.paste(screen.getByLabelText('快速导入'), {
    clipboardData: {
      getData: () => 'curl -x socks5://demo:' + password + '@geo.iproyal.com:12321',
    },
  });
  const change = await screen.findByText('换一个会话并检测');
  post.mockResolvedValueOnce(new Msg(false));
  fireEvent.click(change);
  await screen.findByText(/检测失败，未更换/);
  expect(screen.getByDisplayValue(password)).toBeTruthy();
  post.mockResolvedValueOnce(
    new Msg(true, '', {
      ip: '192.0.2.1',
      country_code: 'MY',
      city_name: 'Kuala Lumpur',
      fraud_score: 0,
    }),
  );
  fireEvent.click(change);
  await screen.findByText('Kuala Lumpur');
  expect(screen.getByText('0')).toBeTruthy();
  const request = post.mock.calls.at(-1)?.[1] as { password: string };
  expect(request.password).toMatch(
    /^demo_country-my_session-[a-zA-Z0-9]{8}_lifetime-30m_streaming-1$/,
  );
  expect(request.password).not.toBe(password);
  expect(screen.getByDisplayValue(request.password).getAttribute('type')).toBe('password');
  fireEvent.change(screen.getByDisplayValue(request.password), {
    target: { value: request.password.replace('_lifetime-30m', '_lifetime-15m') },
  });
  await screen.findByText('设定时长 15 分钟');
  expect(screen.queryByText('Kuala Lumpur')).toBeNull();
  post.mockRestore();
});

it('only offers switching for saved IPRoyal nodes and links the measured address', async () => {
  const row = {
    node_id: 'node-a',
    id: 5,
    label: 'Dynamic',
    inbound: 'vless',
    protocol: 'socks',
    port: 32000,
    enabled: true,
    royal_session: 'A1234567',
  };
  const get = vi
    .spyOn(HttpUtil, 'get')
    .mockResolvedValue(
      new Msg(true, '', [
        row,
        { ...row, id: 7, label: 'Generic', node_id: 'other', royal_session: undefined },
      ]),
    );
  const post = vi
    .spyOn(HttpUtil, 'post')
    .mockImplementation(
      async (path) =>
        new Msg(
          true,
          '',
          path.endsWith('/session')
            ? { ip: '192.0.2.5', quality_source: qualitySource }
            : { Nodes: [] },
        ),
    );
  renderWithProviders(<RelayPage />);
  fireEvent.click(screen.getByText('节点管理'));
  const changeIP = await screen.findByText('检测 / 更换 IP');
  expect(changeIP.closest('button')!.classList.contains('rl-change-ip')).toBe(true);
  expect(screen.getByRole('columnheader', { name: '入站协议' })).toBeTruthy();
  expect(screen.getByRole('columnheader', { name: '出站协议' })).toBeTruthy();
  expect(screen.queryByText('复制链接')).toBeNull();
  const actions = changeIP.closest('.rl-actions')!;
  expect(
    Array.from(actions.querySelectorAll('button'), (b) => b.textContent?.replace(/\s/g, '')),
  ).toEqual(['检测/更换IP', '删除节点', '编辑', '分享']);
  fireEvent.click(changeIP);
  expect(post).toHaveBeenCalledTimes(1);
  expect(screen.getByText('检测当前 IP')).toBeTruthy();
  const field = screen.getByLabelText(/新会话号/);
  fireEvent.change(field, { target: { value: 'New12345' } });
  fireEvent.click(screen.getByText('检测并更换IP'));
  expect((await screen.findByText(/实测出口 192/)).closest('a')?.href).toBe(
    qualitySource.url + '192.0.2.5',
  );
  expect(post).toHaveBeenCalledWith(
    '/panel/api/xray/relay/iproyal/session',
    { node: 'node-a', current: 'A1234567', next: 'New12345' },
    { silent: true },
  );
  post.mockRestore();
  get.mockRestore();
});

it.each([
  { inbound: 'vless', next: '', ip: '192.0.2.6', reuseDNS: false },
  { inbound: 'shadowsocks', next: '', ip: '192.0.2.1', reuseDNS: true },
  { inbound: 'shadowsocks', next: 'New12345', ip: '192.0.2.6', reuseDNS: false },
  { inbound: 'vless', next: 'New12345', ip: '192.0.2.1', reuseDNS: false },
])(
  'publishes $inbound IPRoyal IP $ip for session "$next" before the fresh checks arrive',
  async ({ inbound, next, ip, reuseDNS }) => {
    const row = { ...sampleRow, inbound, royal_session: 'Abcd1234' };
    const other = { ...sampleRow, id: 45, node_id: 'other', label: 'Other' };
    const previous = {
      node_id: row.node_id,
      health: 'ready',
      exit_ip: '192.0.2.1',
      Resolver: '198.51.100.1',
      ResolverCountry: 'TH',
      checked_at: '2026-01-01T00:00:00Z',
      Millis: 201,
      royal_minutes: 30,
      royal_expires_at: Date.now() + 30 * 60000,
    };
    const unchanged = {
      ...previous,
      node_id: other.node_id,
      exit_ip: '192.0.2.9',
      Resolver: '198.51.100.9',
      Millis: 109,
    };
    const get = vi
      .spyOn(HttpUtil, 'get')
      .mockResolvedValueOnce(new Msg(true, '', [row, other]))
      .mockResolvedValueOnce(
        new Msg(true, '', [{ ...row, royal_session: next || row.royal_session }, other]),
      );
    let release!: () => void;
    const refresh = new Promise<void>((resolve) => {
      release = resolve;
    });
    const post = vi
      .spyOn(HttpUtil, 'post')
      .mockResolvedValueOnce(
        new Msg(true, '', { Nodes: [previous, unchanged], quality_source: qualitySource }),
      )
      .mockResolvedValueOnce(new Msg(true, '', { ip }))
      .mockImplementationOnce(async () => {
        await refresh;
        const refreshed = {
          ...previous,
          exit_ip: ip,
          Resolver: '198.51.100.7',
          royal_expires_at: Date.now() + 15 * 60000,
          Millis: 307,
          checked_at: '2026-01-01T00:01:00Z',
        };
        return new Msg(true, '', { Nodes: [refreshed, unchanged] });
      });
    try {
      renderWithProviders(<RelayPage />);
      fireEvent.click(screen.getByText('节点管理'));
      fireEvent.click(await screen.findByText('检测 / 更换 IP'));
      if (next) {
        fireEvent.change(screen.getByLabelText(/新会话号/), { target: { value: next } });
        fireEvent.click(screen.getByText('检测并更换IP'));
      } else {
        fireEvent.click(screen.getByText('检测当前 IP'));
      }
      const lookup = qualitySource.url + ip;
      expect((await screen.findByText(/实测出口 192/)).closest('a')?.href).toBe(lookup);
      if (next && ip === previous.exit_ip)
        expect(screen.getByText(/会话已更换，但出口 IP 与上次相同/)).toBeTruthy();
      expect(screen.getByText(ip + ' ↗').closest('a')?.href).toBe(lookup);
      expect(screen.getByText('IPRoyal · ' + (next || row.royal_session))).toBeTruthy();
      expect(!!screen.queryByText('198.51.100.1')).toBe(reuseDNS);
      expect(screen.queryByText('201 ms')).toBeNull();
      expect(!!screen.queryByRole('timer', { hidden: true })).toBe(reuseDNS);
      expect(!!screen.queryByText('已测 IP · 待检 DNS')).toBe(!reuseDNS);
      expect(screen.getByText('192.0.2.9 ↗').closest('a')?.href).toBe(
        qualitySource.url + '192.0.2.9',
      );
      expect(screen.getByText('198.51.100.9')).toBeTruthy();
      expect(post).toHaveBeenNthCalledWith(
        2,
        '/panel/api/xray/relay/iproyal/session',
        { node: row.node_id, current: row.royal_session, next },
        { silent: true },
      );
      expect(post).toHaveBeenLastCalledWith(
        '/panel/api/xray/studio',
        { Action: '' },
        { silent: true },
      );
      release();
      await screen.findByText('198.51.100.7');
      expect(screen.getByRole('timer', { hidden: true }).textContent).toMatch(/^(15:00|14:59)$/);
      expect(screen.getByText(ip + ' ↗').closest('a')?.href).toBe(lookup);
      expect(get).toHaveBeenCalledTimes(2);
    } finally {
      release();
      post.mockRestore();
      get.mockRestore();
    }
  },
);

it.each(['', 'Next1234'])(
  'preserves the current address and session if IPRoyal fails for "%s"',
  async (next) => {
    const row = { ...sampleRow, royal_session: 'Abcd1234' };
    const get = vi.spyOn(HttpUtil, 'get').mockResolvedValue(new Msg(true, '', [row]));
    const snapshot = new Msg(true, '', {
      quality_source: qualitySource,
      Nodes: [
        { node_id: row.node_id, health: 'ready', exit_ip: '192.0.2.1', Resolver: '198.51.100.1' },
      ],
    });
    const post = vi
      .spyOn(HttpUtil, 'post')
      .mockResolvedValueOnce(snapshot)
      .mockResolvedValueOnce(new Msg(false, '代理检测失败'))
      .mockResolvedValue(snapshot);
    try {
      renderWithProviders(<RelayPage />);
      fireEvent.click(screen.getByText('节点管理'));
      fireEvent.click(await screen.findByText('检测 / 更换 IP'));
      if (next) fireEvent.change(screen.getByLabelText(/新会话号/), { target: { value: next } });
      fireEvent.click(screen.getByText(next ? '检测并更换IP' : '检测当前 IP'));
      await screen.findByText('代理检测失败');
      expect(screen.queryByText(/实测出口 192/)).toBeNull();
      expect(screen.getByText('192.0.2.1 ↗').closest('a')?.href).toBe(
        qualitySource.url + '192.0.2.1',
      );
      expect(screen.getByText('IPRoyal · Abcd1234')).toBeTruthy();
      expect(screen.getByText('198.51.100.1')).toBeTruthy();
    } finally {
      post.mockRestore();
      get.mockRestore();
    }
  },
);

it('applies a saved node SNI change without submitting any credentials or metadata', async () => {
  const get = mockRelayEditorGet([{ ...sampleRow, sni: 'www.intel.com' }]);
  const post = vi.spyOn(HttpUtil, 'post').mockResolvedValue(status('ready'));
  renderWithProviders(<RelayPage />);
  fireEvent.click(screen.getByText('节点管理'));
  fireEvent.click(await screen.findByRole('button', { name: /^编\s*辑$/ }));
  fireEvent.click(await screen.findByText(/高级设置 · REALITY/));
  fireEvent.mouseDown(screen.getByRole('combobox', { name: '目标域名（SNI）' }));
  fireEvent.click(await screen.findByText('www.apple.com（默认）'));
  fireEvent.click(await screen.findByText('保存并应用域名'));
  await waitFor(() =>
    expect(post).toHaveBeenCalledWith(
      '/panel/api/xray/relay/sni',
      { node: sampleRow.node_id, current: 'www.intel.com', next: 'www.apple.com' },
      { silent: true },
    ),
  );
  get.mockRestore();
  post.mockRestore();
});

const ssDetails = { port: 32012, method: 'aes-128-gcm', password: 'example-secret' };

it('creates an independent SS inbound with the selected proxy, then shares the node password only', async () => {
  const post = vi
    .spyOn(HttpUtil, 'post')
    .mockResolvedValueOnce(new Msg(true, '', { ...ssDetails, running: true }))
    .mockResolvedValueOnce(status('ready'));
  const copy = vi.spyOn(ClipboardManager, 'copyText').mockResolvedValue(true);
  renderWithProviders(<RelayPage />);
  fireEvent.click(screen.getByRole('radio', { name: 'Shadowsocks（SS）' }));
  expect(await screen.findByText(/SS 仅支持 TCP.*v1\.0\.9 或更高版本/)).toBeTruthy();
  fireEvent.change(screen.getByPlaceholderText('例如 东京-01'), { target: { value: '马来-01' } });
  fireEvent.change(screen.getByLabelText('快速导入'), {
    target: { value: 'curl -x socks5://demo:fake_country-my@proxy.example.org:1337' },
  });
  fireEvent.click(screen.getByRole('button', { name: '创建中转' }));
  await screen.findByText('马来-01 · Shadowsocks（SS） · TCP 32012');
  expect(post).toHaveBeenCalledWith(
    '/panel/api/xray/relay',
    {
      inbound: 'shadowsocks',
      protocol: 'socks',
      label: '马来-01',
      host: 'proxy.example.org',
      port: 1337,
      username: 'demo',
      password: 'fake_country-my',
      country: 'MY',
    },
    { silent: true },
  );
  fireEvent.click(screen.getByText('PassWall2'));
  await waitFor(() =>
    expect(copy).toHaveBeenCalledWith(
      'ss://' +
        btoa('aes-128-gcm:example-secret').replace(/=+$/, '') +
        '@edge.example.org:32012#' +
        encodeURIComponent('马来-01'),
    ),
  );
  const yaml = decodeURIComponent(
    screen.getByText('下载 Clash YAML').closest('a')!.getAttribute('href')!,
  );
  expect(yaml).toContain('"type":"ss"');
  expect(yaml).toContain('"password":"example-secret"');
  expect(yaml).not.toMatch(/fake_country-my|proxy.example.org|vless|reality/);
  fireEvent.click(screen.getByRole('button', { name: /重\s*置/ }));
  expect(screen.getByRole('radio', { name: 'VLESS（默认）', checked: true })).toBeTruthy();
  post.mockRestore();
  copy.mockRestore();
});

it('offers a saved SS node with an SS QR code, link and Clash file, without a secondary switch', async () => {
  const get = vi
    .spyOn(HttpUtil, 'get')
    .mockResolvedValueOnce(
      new Msg(true, '', [
        { ...sampleRow, inbound: 'shadowsocks', port: ssDetails.port },
        { ...sampleRow, label: 'VLESS-only', id: 17, node_id: 'different' },
      ]),
    )
    .mockResolvedValueOnce(new Msg(true, '', ssDetails));
  const post = vi.spyOn(HttpUtil, 'post').mockResolvedValue(status('ready'));
  const copy = vi.spyOn(ClipboardManager, 'copyText').mockResolvedValue(false);
  renderWithProviders(<RelayPage />);
  fireEvent.click(screen.getByText('节点管理'));
  await screen.findByText('SS');
  expect(screen.queryByLabelText('分享地址')).toBeNull();
  fireEvent.change(screen.getByLabelText('搜索节点'), { target: { value: 'SS' } });
  expect(screen.queryByText('VLESS-only')).toBeNull();
  expect(get).toHaveBeenCalledTimes(1);
  fireEvent.click(screen.getByRole('button', { name: /分\s*享/ }));
  const dialog = await screen.findByRole('dialog');
  expect(dialog.querySelector('.ant-qrcode')).toBeTruthy();
  expect(dialog.textContent).not.toMatch(/VLESS|开启 SS|旧设备兼容|SOCKS5 链接/);
  expect(dialog.textContent).toContain('ss-local');
  fireEvent.click(screen.getByText('PassWall2'));
  const manual = (await screen.findByLabelText('SS 链接')) as HTMLTextAreaElement;
  expect(manual.value).toMatch(/^ss:\/\/[^@]+@edge\.example\.org:32012#/);
  expect(manual.readOnly).toBe(true);
  fireEvent.click(screen.getByText('Clash'));
  await waitFor(() =>
    expect(copy).toHaveBeenLastCalledWith(expect.stringContaining('"cipher":"aes-128-gcm"')),
  );
  get.mockRestore();
  post.mockRestore();
  copy.mockRestore();
});

it('submits SS direct without any saved upstream fields', async () => {
  const post = vi
    .spyOn(HttpUtil, 'post')
    .mockResolvedValueOnce(new Msg(true, '', { ...ssDetails, running: true }))
    .mockResolvedValueOnce(status('ready'));
  renderWithProviders(<RelayPage />);
  fireEvent.change(screen.getByLabelText('快速导入'), {
    target: { value: 'host.example:8080:demo:password' },
  });
  fireEvent.click(screen.getByRole('radio', { name: 'Shadowsocks（SS）' }));
  fireEvent.click(screen.getByRole('radio', { name: '服务器直连' }));
  await screen.findByDisplayValue('服务器直连');
  fireEvent.click(screen.getByRole('button', { name: '创建中转' }));
  await screen.findByText('中转已创建');
  expect(post).toHaveBeenCalledWith(
    '/panel/api/xray/relay',
    { protocol: 'direct', inbound: 'shadowsocks', label: '服务器直连' },
    { silent: true },
  );
  post.mockRestore();
});

it('manually changes a disabled ipdunar SS node and reuses the refreshed revision without enabling it', async () => {
  const row = { ...sampleRow, inbound: 'shadowsocks', enabled: false, ip_type: 'dynamic' };
  let revision = 'ipdunar:before';
  let ip = '192.0.2.1';
  const get = vi
    .spyOn(HttpUtil, 'get')
    .mockImplementation(async () => new Msg(true, '', [{ ...row, ipdunar_ref: revision }]));
  const post = vi.spyOn(HttpUtil, 'post').mockImplementation(async (path, data) => {
    if (path.endsWith('/session')) {
      if ((data as { next: string }).next) {
        revision = 'ipdunar:after';
        ip = '198.51.100.9';
      }
      return new Msg(true, '', { ip, ipdunar_ref: revision, quality_enabled: false });
    }
    return new Msg(true, '', {
      Running: true,
      Nodes: [
        {
          node_id: row.node_id,
          health: 'disabled',
          exit_ip: ip,
          royal_session: revision,
          royal_minutes: 30,
          royal_expires_at: Date.now() + 1800000,
        },
      ],
      quality_source: qualitySource,
    });
  });
  try {
    renderWithProviders(<RelayPage />);
    fireEvent.click(screen.getByText('节点管理'));
    const button = await screen.findByText('检测 / 更换 IP');
    expect(button.closest('button')?.disabled).toBe(false);
    expect(screen.getByText('ipdunar · 动态会话')).toBeTruthy();
    fireEvent.click(button);
    expect(screen.queryByText(/ipdunar:before/)).toBeNull();
    const field = screen.getByLabelText<HTMLInputElement>(/新会话号/);
    const first = field.value;
    expect(first).toMatch(/^[a-z0-9]{8}$/);
    fireEvent.click(screen.getByText('随机生成'));
    expect(field.value).not.toBe(first);
    fireEvent.change(field, { target: { value: 'bad' } });
    expect(screen.getByText('检测并更换IP').closest('button')?.disabled).toBe(true);
    fireEvent.change(field, { target: { value: 'next1234' } });
    fireEvent.click(screen.getByText('检测并更换IP'));
    await screen.findByText(/实测出口 198/);
    expect(post).toHaveBeenCalledWith(
      '/panel/api/xray/relay/iproyal/session',
      { node: row.node_id, current: 'ipdunar:before', next: 'next1234' },
      { silent: true },
    );
    await waitFor(() =>
      expect(screen.getByText('检测当前 IP').closest('button')?.disabled).toBe(false),
    );
    expect(screen.getByText('会话已更换，出口 IP 已变化。')).toBeTruthy();
    expect(screen.getByText('198.51.100.9 ↗').closest('a')?.href).toBe(
      qualitySource.url + '198.51.100.9',
    );
    fireEvent.click(screen.getByText('检测当前 IP'));
    await waitFor(() =>
      expect(post).toHaveBeenCalledWith(
        '/panel/api/xray/relay/iproyal/session',
        { node: row.node_id, current: 'ipdunar:after', next: '' },
        { silent: true },
      ),
    );
    expect(post.mock.calls.some(([path]) => path.includes('setEnable'))).toBe(false);
    expect(screen.queryByText(/ipdunar:after/)).toBeNull();
  } finally {
    get.mockRestore();
    post.mockRestore();
  }
});
