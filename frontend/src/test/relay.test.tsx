import { fireEvent, screen, waitFor } from '@testing-library/react';
import { expect, it, vi } from 'vitest';
import RelayPage from '@/pages/relay/RelayPage';
import { HttpUtil, Msg } from '@/utils';
import { renderWithProviders } from './test-utils';

it('splits a pasted URL, sends structured fields, and clears the upstream secret', async () => {
  const post = vi.spyOn(HttpUtil, 'post').mockResolvedValue(
    new Msg(true, '', {
      port: 32000,
      username: 'local-demo',
      password: 'local-pass',
      running: true,
    }),
  );
  renderWithProviders(<RelayPage />);
  expect(screen.queryByText('入站协议')).toBeNull();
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
  fireEvent.mouseDown(screen.getByRole('combobox'));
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

it('keeps upstream credentials out of the server direct request', async () => {
  const post = vi.spyOn(HttpUtil, 'post').mockResolvedValue(
    new Msg(true, '', {
      port: 32001,
      uuid: '123',
      publicKey: 'fakekey',
      shortId: 'aa',
      sni: 'www.apple.com',
      running: true,
    }),
  );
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
  expect(yaml).toContain('xtls-rprx-vision');
  expect(yaml).toContain('www.apple.com');
  expect(yaml).not.toContain('secret');
  expect(yaml).not.toContain('example.org');
  post.mockRestore();
});

it('fetches credentials only on demand and copies the persisted VLESS node', async () => {
  const { ClipboardManager } = await import('@/utils');
  const copy = vi.spyOn(ClipboardManager, 'copyText').mockResolvedValue(true);
  const statusPost = vi.spyOn(HttpUtil, 'post').mockResolvedValue(new Msg(true, '', { Nodes: [] }));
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
  fireEvent.change(screen.getByLabelText('分享地址'), { target: { value: '203.0.113.1' } });
  fireEvent.click(screen.getByRole('button', { name: '复制链接' }));
  await waitFor(() =>
    expect(copy).toHaveBeenCalledWith(expect.stringContaining('vless://sample@203.0.113.1:32007?')),
  );
  expect(get).toHaveBeenLastCalledWith('/panel/api/xray/relay/7', undefined, { silent: true });
  statusPost.mockRestore();
  copy.mockRestore();
  get.mockRestore();
});

it('offers one import link from the relay homepage and keeps advanced settings accessible', async () => {
  const get = vi.spyOn(HttpUtil, 'get').mockResolvedValue(new Msg(true, '', []));
  const view = {
    Server: 'instance-demo',
    PreviewOrigin: 'https://panel.example.org',
    Entry: 'edge.example.org',
    Nodes: [],
    Grants: [],
    Policies: { MY: { provider: 'quad9', strict: true } },
    Running: true,
  };
  const post = vi
    .spyOn(HttpUtil, 'post')
    .mockResolvedValueOnce(new Msg(true, '', view))
    .mockResolvedValueOnce(
      new Msg(true, '', { ...view, ServerName: '香港服务器01', Token: 'test-only-secret' }),
    );
  renderWithProviders(<RelayPage />);
  fireEvent.click(screen.getByRole('button', { name: '订阅管理' }));
  await screen.findByLabelText('本服务器名称');
  fireEvent.change(screen.getByLabelText('本服务器名称'), { target: { value: '香港服务器01' } });
  expect(screen.queryByText(/修改范围|自定义同步范围/)).toBeNull();
  fireEvent.click(screen.getByText('生成订阅链接'));
  await screen.findByDisplayValue(/nodes#token=test-only-secret$/);
  expect(post).toHaveBeenLastCalledWith(
    '/panel/api/xray/studio',
    { Action: 'saveServer', Name: '香港服务器01', Entry: 'edge.example.org' },
    { silent: true },
  );
  expect(screen.getByLabelText('订阅链接')).toBeTruthy();
  expect(screen.queryByText('添加一台软路由')).toBeNull();
  post.mockResolvedValueOnce(
    new Msg(true, '', { ...view, ServerName: '香港服务器01', Token: 'changed-key' }),
  );
  fireEvent.click(screen.getByText('重置链接'));
  expect(post).toHaveBeenCalledTimes(2);
  fireEvent.click(await screen.findByText('确认重置'));
  await screen.findByDisplayValue(/nodes#token=changed-key$/);
  expect(post).toHaveBeenLastCalledWith(
    '/panel/api/xray/studio',
    { Action: 'rotate', ID: 'instance-demo' },
    { silent: true },
  );
  fireEvent.click(screen.getByText('高级设置'));
  expect(screen.queryByText('批量检测')).toBeNull();
  expect(screen.queryByText('国家 DNS')).toBeNull();
  expect(screen.queryByText('保存国家策略')).toBeNull();
  get.mockRestore();
  post.mockRestore();
});

it('prefills the server status IP and keeps an explicitly entered hostname', async () => {
  const get = vi
    .spyOn(HttpUtil, 'get')
    .mockResolvedValue(new Msg(true, '', { publicIP: { ipv4: '8.8.8.8' } }));
  const view = {
    Server: 'demo',
    ServerName: '',
    Entry: '',
    Nodes: [],
    Grants: [],
    Policies: {},
    Running: true,
  };
  const post = vi
    .spyOn(HttpUtil, 'post')
    .mockResolvedValueOnce(new Msg(true, '', view))
    .mockResolvedValueOnce(
      new Msg(true, '', { ...view, Entry: 'edge.example.org', ServerName: 'k01' }),
    );
  renderWithProviders(<RelayPage />);
  fireEvent.click(screen.getByRole('button', { name: '订阅管理' }));
  await screen.findByText(/8\.8\.8\.8/);
  fireEvent.change(screen.getByLabelText('本服务器名称'), { target: { value: 'k01' } });
  fireEvent.click(screen.getByText(/修\s*改$/));
  fireEvent.change(screen.getByLabelText('服务器公网地址'), {
    target: { value: 'edge.example.org' },
  });
  fireEvent.click(screen.getByText('生成订阅链接'));
  await waitFor(() =>
    expect(post).toHaveBeenLastCalledWith(
      '/panel/api/xray/studio',
      { Action: 'saveServer', Entry: 'edge.example.org', Name: 'k01' },
      { silent: true },
    ),
  );
  expect(get).toHaveBeenCalledTimes(1);
  post.mockRestore();
  get.mockRestore();
});

it('checks a node or all nodes only on request and keeps DNS mismatches enabled', async () => {
  const get = vi
    .spyOn(HttpUtil, 'get')
    .mockResolvedValue(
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
  const post = vi
    .spyOn(HttpUtil, 'post')
    .mockResolvedValue(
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
  expect(screen.getByRole('switch').getAttribute('aria-checked')).toBe('true');
  fireEvent.click(screen.getByRole('button', { name: /^检\s*测$/ }));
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
