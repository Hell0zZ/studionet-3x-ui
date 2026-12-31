import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import { HttpUtil, Msg } from '@/utils';
import { RelayPage } from './relay-fixture';
import { renderWithProviders } from './test-utils';

const dynamic = {
  id: 11,
  node_id: 'dynamic',
  label: '动态节点',
  royal_session: 'Test1234',
  country: 'MY',
  protocol: 'socks',
  inbound: 'shadowsocks',
  enabled: false,
};
const fixed = {
  ...dynamic,
  id: 12,
  node_id: 'fixed',
  royal_session: undefined,
  label: '固定节点',
  protocol: 'http',
  inbound: 'vless',
  enabled: true,
};
const status = (...Nodes: object[]) => new Msg(true, '', { Nodes, quality_enabled: false });
const row = (name: string) => within(screen.getByText(name).closest('tr')!);

afterEach(() => vi.restoreAllMocks());

const dnsRetry = 'DNS 地区检测失败，点击重试';
const checked_at = '2026-12-17T03:12:00Z';

it('shows proxy DNS only for SOCKS5H and preserves latency and the other rows’ DNS checks', async () => {
  const remote = { ...dynamic, protocol: 'socks5h', enabled: true, checked_at, health: 'ready' };
  vi.spyOn(HttpUtil, 'get').mockResolvedValue(new Msg(true, '', [remote, fixed]));
  const post = vi
    .spyOn(HttpUtil, 'post')
    .mockResolvedValueOnce(status(remote, { ...fixed, health: 'ready' }))
    .mockResolvedValueOnce(new Msg(true, '', { millis: 32 }));
  renderWithProviders(<RelayPage path="/relay#nodes" />);
  await screen.findByText('出口正常');
  const line = row(dynamic.label);
  expect(line.getByText('SOCKS5H')).toBeTruthy();
  expect(line.getByText('代理端解析')).toBeTruthy();
  expect(line.queryByRole('button', { name: /实测 DNS/ })).toBeNull();
  expect(row(fixed.label).getByRole('button', { name: /实测 DNS/ })).toBeTruthy();
  fireEvent.click(line.getByRole('button', { name: '测延迟' }));
  await screen.findByText('延迟 32 ms');
  expect(post.mock.calls.map((call) => call[1])).toEqual([
    { Action: '' },
    { node: 'dynamic', current: 'Test1234', kind: 'latency' },
  ]);
});

it('retries an unverified static DNS result once and keeps the previous warning out of the status column', async () => {
  const node = { ...fixed, checked_at, health: 'ready' };
  vi.spyOn(HttpUtil, 'get').mockResolvedValue(new Msg(true, '', [fixed]));
  const post = vi
    .spyOn(HttpUtil, 'post')
    .mockResolvedValueOnce(status({ ...node, Failure: '递归解析器待核验' }))
    .mockResolvedValueOnce(status({ ...node, ResolverCountry: 'MY' }));
  renderWithProviders(<RelayPage path="/relay#nodes" />);
  const retry = await screen.findByRole('button', { name: dnsRetry });
  expect(screen.queryByText('递归解析器待核验')).toBeNull();
  expect(screen.getByText('已启用 · 检测异常')).toBeTruthy();
  fireEvent.click(retry);
  fireEvent.click(retry);
  await screen.findByRole('button', { name: /实测 DNS 地区.*马来西亚/ });
  expect(screen.queryByText(dnsRetry)).toBeNull();
  expect(post.mock.calls.map((call) => call[1])).toEqual([
    { Action: '' },
    { Action: 'check', ID: fixed.node_id },
  ]);
});

it.each([true, false])(
  'retries only the saved IPRoyal session without toggling it (enabled %s)',
  async (enabled) => {
    const node = {
      ...dynamic,
      enabled,
      checked_at,
      health: enabled ? 'ready' : 'disabled',
      Failure: dnsRetry,
    };
    vi.spyOn(HttpUtil, 'get').mockResolvedValue(new Msg(true, '', [node]));
    const post = vi
      .spyOn(HttpUtil, 'post')
      .mockResolvedValueOnce(status(node))
      .mockResolvedValueOnce(
        new Msg(false, enabled ? dnsRetry : '未测到 DNS 地区，请检查代理后重试'),
      )
      .mockResolvedValueOnce(status(node))
      .mockResolvedValueOnce(new Msg(true))
      .mockResolvedValueOnce(status({ ...node, Failure: '', ResolverCountry: 'MY' }));
    renderWithProviders(<RelayPage path="/relay#nodes" />);
    const retry = await screen.findByRole('button', { name: dnsRetry });
    fireEvent.click(retry);
    fireEvent.click(retry);
    expect(retry.hasAttribute('disabled')).toBe(true);
    expect(retry.textContent).toContain('检测中');
    await screen.findByRole('button', { name: dnsRetry });
    expect(screen.getAllByText(dnsRetry)).toHaveLength(1);
    expect(screen.queryByText(/未测到 DNS 地区/)).toBeNull();
    fireEvent.click(retry);
    await screen.findByRole('button', { name: /实测 DNS 地区.*马来西亚/ });
    if (!enabled) expect(screen.getByText('已停用')).toBeTruthy();
    const measure = { node: node.node_id, current: node.royal_session, kind: 'dns' };
    const read = { Action: '' };
    expect(post.mock.calls.map((call) => call[1])).toEqual([read, measure, read, measure, read]);
  },
);

it('keeps pause and exit errors distinct and does not invite retry for a disabled static relay', async () => {
  const paused = { ...dynamic, enabled: true, checked_at, health: 'paused', Failure: dnsRetry };
  const failure = { ...fixed, checked_at, health: 'ready', Failure: '入口握手或出口检测失败' };
  const off = {
    ...fixed,
    node_id: 'off',
    id: 13,
    label: '已停用节点',
    checked_at,
    enabled: false,
    health: 'disabled',
    Failure: dnsRetry,
  };
  vi.spyOn(HttpUtil, 'get').mockResolvedValue(new Msg(true, '', [paused, failure, off]));
  vi.spyOn(HttpUtil, 'post').mockResolvedValue(status(paused, failure, off));
  renderWithProviders(<RelayPage path="/relay#nodes" />);
  await screen.findByText('已暂停 · 中国大陆 DNS');
  expect(row(paused.label).getByRole('button', { name: dnsRetry })).toBeTruthy();
  expect(row(failure.label).getByText(failure.Failure)).toBeTruthy();
  expect(row(failure.label).queryByText(dnsRetry)).toBeNull();
  const disabled = row(off.label).getByRole('button', { name: 'DNS 地区检测失败' });
  expect(disabled.hasAttribute('disabled')).toBe(true);
});

it('shows the failed stage without implying downtime or hiding it behind a previous DNS mismatch', async () => {
  const reasons = [
    '节点入口连接失败',
    '住宅代理连接失败',
    '住宅代理认证失败',
    '住宅代理拒绝连接',
    '测试网站访问失败（HTTP 403）',
    'DNS 查询失败',
    'DNS 查询失败（HTTP 503）',
    '出口检测超时，未定位原因',
    '节点链路检测失败，代理复测正常',
  ];
  const nodes = reasons.map((Failure, index) => ({
    ...fixed,
    id: index + 1,
    label: '节点 ' + index,
    node_id: 'node-' + index,
    health: 'ready',
    ResolverCountry: 'TH',
    checked_at,
    Failure,
  }));
  vi.spyOn(HttpUtil, 'get').mockResolvedValue(new Msg(true, '', nodes));
  const post = vi.spyOn(HttpUtil, 'post').mockResolvedValue(status(...nodes));
  renderWithProviders(<RelayPage path="/relay#nodes" />);
  await screen.findByText(reasons[0]);
  for (const node of nodes) {
    const line = row(node.label);
    expect(line.getByText(node.Failure)).toBeTruthy();
    expect(line.getByText('已启用 · 检测异常')).toBeTruthy();
    expect(line.getByRole('switch').getAttribute('aria-checked')).toBe('true');
  }
  expect(screen.queryByText('DNS 国家不符')).toBeNull();
  expect(post).toHaveBeenCalledTimes(1);
});

it('shows the saved DNS failure once after a manual retry without clearing the pause', async () => {
  const paused = { ...dynamic, enabled: true, health: 'paused', checked_at };
  const Failure = 'DNS 查询超时';
  vi.spyOn(HttpUtil, 'get').mockResolvedValue(new Msg(true, '', [paused]));
  const post = vi
    .spyOn(HttpUtil, 'post')
    .mockResolvedValueOnce(status(paused))
    .mockResolvedValueOnce(new Msg(false, Failure))
    .mockResolvedValueOnce(status({ ...paused, Failure }))
    .mockResolvedValueOnce(
      status({
        ...paused,
        health: 'ready',
        checked_at: '2026-12-17T03:14:00Z',
        ResolverCountry: 'MY',
      }),
    );
  renderWithProviders(<RelayPage path="/relay#nodes" />);
  fireEvent.click(await screen.findByRole('button', { name: /实测 DNS 地区/ }));
  await screen.findByText(Failure);
  expect(screen.getByText('已暂停 · 中国大陆 DNS')).toBeTruthy();
  expect(screen.getAllByText(Failure)).toHaveLength(1);
  expect(post).toHaveBeenCalledTimes(3);
  fireEvent.click(screen.getByText('批量检测'));
  await screen.findByText('正常');
  expect(screen.queryByText(Failure)).toBeNull();
  expect(post).toHaveBeenCalledTimes(4);
});

it('keeps manual latency and disabled DNS checks legible and never echoes raw errors', async () => {
  const off = { ...dynamic, health: 'disabled', checked_at, Failure: '测试网站证书验证失败' };
  const detail = 'private-error-detail';
  const unsafe = {
    ...fixed,
    health: 'ready',
    checked_at,
    Failure: 'DNS 查询失败（HTTP 503）' + detail,
  };
  vi.spyOn(HttpUtil, 'get').mockResolvedValue(new Msg(true, '', [off, fixed]));
  vi.spyOn(HttpUtil, 'post')
    .mockResolvedValueOnce(status(off, unsafe))
    .mockResolvedValueOnce(new Msg(false, '测试网站访问失败（HTTP 429）'))
    .mockResolvedValueOnce(new Msg(false, '住宅代理连接失败：' + detail));
  renderWithProviders(<RelayPage path="/relay#nodes" />);
  await screen.findByText(off.Failure);
  expect(row(fixed.label).getByText('检测失败，未定位原因')).toBeTruthy();
  const line = row(off.label);
  fireEvent.click(line.getByRole('button', { name: '测延迟' }));
  await line.findByText('测试网站访问失败（HTTP 429）');
  fireEvent.click(line.getByRole('button', { name: '测延迟' }));
  await line.findByText('检测失败，未定位原因');
  expect(screen.queryByText(/private-error-detail/)).toBeNull();
  expect(line.getByText('已停用')).toBeTruthy();
});

it('tests the saved IPRoyal session while disabled, refreshes DNS, and times HTTPS separately', async () => {
  const node = { ...dynamic, health: 'disabled' };
  vi.spyOn(HttpUtil, 'get').mockResolvedValue(new Msg(true, '', [dynamic]));
  const post = vi
    .spyOn(HttpUtil, 'post')
    .mockResolvedValueOnce(status(node))
    .mockResolvedValueOnce(new Msg(true))
    .mockResolvedValueOnce(
      status({ ...node, ResolverCountry: 'MY', Resolver: '192.0.2.1', Millis: 999 }),
    )
    .mockResolvedValueOnce(new Msg(true, '', { millis: 123 }))
    .mockResolvedValueOnce(new Msg(false, '延迟测试超时'))
    .mockResolvedValueOnce(new Msg(true, '', { millis: 88 }));

  renderWithProviders(<RelayPage path="/relay#nodes" />);
  const dns = await screen.findByRole('button', { name: /实测 DNS 地区.*未检测/ });
  expect(dns.title).toContain('不会启用节点');
  expect(screen.getByRole('button', { name: '删除节点' })).toBeTruthy();
  expect(screen.getByText('已停用')).toBeTruthy();
  expect(post).toHaveBeenCalledTimes(1);
  fireEvent.click(dns);
  await screen.findByRole('button', { name: /实测 DNS 地区.*马来西亚/ });
  expect(screen.getByText('192.0.2.1')).toBeTruthy();
  expect(screen.queryByText(/999 ms/)).toBeNull();
  fireEvent.click(screen.getByRole('button', { name: '测延迟' }));
  fireEvent.click(await screen.findByRole('button', { name: '延迟 123 ms' }));
  await screen.findByText('延迟测试超时');
  expect(screen.queryByText(/123 ms/)).toBeNull();
  fireEvent.click(screen.getByRole('button', { name: '测延迟' }));
  await screen.findByRole('button', { name: '延迟 88 ms' });
  expect(screen.getByText('已停用')).toBeTruthy();
  expect(screen.getByText('192.0.2.1')).toBeTruthy();
  const read = ['/panel/api/xray/studio', { Action: '' }, { silent: true }];
  const diagnose = (kind: string) => [
    '/panel/api/xray/relay/diagnose',
    { node: dynamic.node_id, current: dynamic.royal_session, kind },
    { silent: true, timeout: kind === 'dns' ? 35_000 : 15_000 },
  ];
  expect(post.mock.calls).toEqual([
    read,
    diagnose('dns'),
    read,
    diagnose('latency'),
    diagnose('latency'),
    diagnose('latency'),
  ]);
});

it('keeps a DNS pause visible when a manual check fails, and does not unblock on a latency sample', async () => {
  const paused = { ...dynamic, enabled: true, health: 'paused', ResolverCountry: 'CN' };
  vi.spyOn(HttpUtil, 'get').mockResolvedValue(new Msg(true, '', [paused]));
  const post = vi
    .spyOn(HttpUtil, 'post')
    .mockResolvedValueOnce(status(paused))
    .mockRejectedValueOnce(new Error('offline'))
    .mockResolvedValueOnce(status(paused))
    .mockResolvedValueOnce(new Msg(true, '', { millis: 54 }));
  renderWithProviders(<RelayPage path="/relay#nodes" />);
  fireEvent.click(await screen.findByRole('button', { name: /实测 DNS 地区.*CN/ }));
  await screen.findByText('DNS 检测中断，请重试。');
  expect(post.mock.calls[2][1]).toEqual({ Action: '' });
  fireEvent.click(screen.getByRole('button', { name: '测延迟' }));
  await screen.findByText('延迟 54 ms');
  expect(screen.getByText('已暂停 · 中国大陆 DNS')).toBeTruthy();
  expect(post.mock.calls[3][1]).toEqual({ node: 'dynamic', current: 'Test1234', kind: 'latency' });
  expect(post).toHaveBeenCalledTimes(4);
});

it('keeps other rows usable and ignores a late result from a replaced session', async () => {
  const replacement = { ...dynamic, royal_session: 'Next1234' };
  const fixedNode = { ...fixed, health: 'ready' };
  const initial = status({ ...dynamic, health: 'disabled' }, fixedNode);
  const next = status({ ...replacement, health: 'disabled' }, fixedNode);
  vi.spyOn(HttpUtil, 'get')
    .mockResolvedValueOnce(new Msg(true, '', [dynamic, fixed]))
    .mockResolvedValueOnce(new Msg(true, '', [replacement, fixed]));
  let finish!: (value: Msg) => void;
  const delayed = new Promise<Msg>((resolve) => {
    finish = resolve;
  });
  const post = vi
    .spyOn(HttpUtil, 'post')
    .mockResolvedValueOnce(initial)
    .mockReturnValueOnce(delayed)
    .mockResolvedValueOnce(new Msg(true, '', { millis: 72 }))
    .mockResolvedValueOnce(next)
    .mockResolvedValueOnce(next);
  renderWithProviders(<RelayPage path="/relay#nodes" />);
  await screen.findByText(dynamic.label);
  const latency = row(dynamic.label).getByRole('button', { name: '测延迟' });
  fireEvent.click(latency);
  fireEvent.click(latency);
  expect(latency.hasAttribute('disabled')).toBe(true);
  expect(post).toHaveBeenCalledTimes(2);
  fireEvent.click(row(fixed.label).getByRole('button', { name: '测延迟' }));
  await screen.findByText('延迟 72 ms');
  expect(post.mock.calls[2][1]).toEqual({ node: 'fixed', current: '', kind: 'latency' });
  fireEvent.click(screen.getByRole('button', { name: /^刷\s*新$/ }));
  await screen.findByText('IPRoyal · Next1234');
  await act(async () => finish(new Msg(true, '', { millis: 455 })));
  expect(screen.queryByText(/455 ms/)).toBeNull();
  expect(row(dynamic.label).getByRole('button', { name: '测延迟' })).toBeTruthy();
  fireEvent.click(row(fixed.label).getByRole('button', { name: /实测 DNS 地区/ }));
  await waitFor(() => expect(post.mock.calls[4][1]).toEqual({ Action: 'check', ID: 'fixed' }));
});
