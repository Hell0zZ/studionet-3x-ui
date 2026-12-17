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
