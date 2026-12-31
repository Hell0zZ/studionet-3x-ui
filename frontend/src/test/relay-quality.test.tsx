import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import { qualitySource, RelayPage } from './relay-fixture';
import { HttpUtil, Msg } from '@/utils';
import { renderWithProviders } from './test-utils';

const preference = '/panel/api/xray/relay/iproyal/quality';
const ip = '192.0.2.41';
const serverTime = Date.parse('2026-12-17T05:00:00Z');
const report = {
  ip,
  expected_country: 'MY',
  checked_at: new Date(serverTime).toISOString(),
  expires_at: new Date(serverTime + 300000).toISOString(),
  passed: true,
  reasons: [],
  fraud_score: 0,
  is_proxy: false,
  geo: { 'IP Address': ip, Country: 'Malaysia [MY]', 'AS Usage Type': '(ISP) Fixed Line ISP' },
  proxy: { 'IP Address': ip, 'Anonymous Proxy': 'No', 'Fraud Score': '0' },
  flags: { is_residential_proxy: false, is_ai_crawler: false, is_bogon: false },
};
const row = {
  node_id: 'saved',
  royal_session: 'Test1234',
  country: 'MY',
  id: 1,
  label: 'Klang',
  inbound: 'vless',
  protocol: 'socks',
  enabled: true,
  port: 32000,
};
const node = { ...row, health: 'ready', exit_ip: ip, quality: report };
const status = {
  server_time: serverTime,
  quality_enabled: true,
  quality_source: qualitySource,
  Nodes: [node],
};
const preview = { ip, server_time: serverTime, quality_enabled: true, quality: report };
const flagged = { ...report, passed: false, fraud_score: 39, reasons: ['风险分大于零'] };
const flaggedStatus = { ...status, Nodes: [{ ...node, quality: flagged }] };
const setting = () => screen.getByRole('switch', { name: '自动查 IP 质量' });

afterEach(() => {
  vi.useRealTimers();
  vi.restoreAllMocks();
});

function pasteRoyal() {
  fireEvent.paste(screen.getByLabelText('快速导入'), {
    clipboardData: {
      getData: () =>
        'curl -x socks5://demo:fake_country-my_session-Test1234_lifetime-15m@geo.iproyal.com:12321',
    },
  });
}

it('sends the selected country with previews, and forgets the result on country change', async () => {
  const post = vi
    .spyOn(HttpUtil, 'post')
    .mockResolvedValueOnce(new Msg(true, '', { enabled: true }))
    .mockResolvedValueOnce(new Msg(true, '', preview))
    .mockResolvedValueOnce(
      new Msg(true, '', {
        ...preview,
        quality: {
          ...report,
          expected_country: 'TH',
          passed: false,
          reasons: ['实测国家与指定出口国家不一致'],
        },
      }),
    );
  renderWithProviders(<RelayPage />);
  expect(post).not.toHaveBeenCalled();
  pasteRoyal();
  await waitFor(() => expect(setting().getAttribute('aria-checked')).toBe('true'));
  fireEvent.click(screen.getByText('检测当前 IP'));
  await screen.findByText('质量通过');
  expect(screen.getByText('风险分 0')).toBeTruthy();
  expect(screen.getByText(/查询时间 /)).toBeTruthy();
  expect(post.mock.calls[1][1]).toMatchObject({ country: 'MY' });
  fireEvent.mouseDown(screen.getByRole('combobox', { name: '出口国家' }));
  fireEvent.click(await screen.findByText('泰国 · TH'));
  await waitFor(() => expect(screen.queryByText('质量通过')).toBeNull());
  expect(screen.queryByText(/实测出口/)).toBeNull();
  expect(post).toHaveBeenCalledTimes(2);
  fireEvent.click(screen.getByText('换一个会话并检测'));
  expect(
    (await screen.findByText('质量未通过'))
      .closest('.ant-tag')
      ?.querySelector('.anticon-close-circle'),
  ).toBeTruthy();
  expect(post.mock.calls[2][1]).toMatchObject({ country: 'TH' });
  expect(screen.getByText('实测国家与指定出口国家不一致')).toBeTruthy();
  expect(screen.queryByText(/未更换会话/)).toBeNull();
});

it('retries a failed preference read and keeps links when lookup is disabled without probing on toggle', async () => {
  const post = vi
    .spyOn(HttpUtil, 'post')
    .mockRejectedValueOnce(new Error('offline'))
    .mockResolvedValueOnce(new Msg(true, '', { enabled: false, quality_source: qualitySource }))
    .mockResolvedValueOnce(new Msg(true, '', { ip, quality_enabled: false }))
    .mockResolvedValueOnce(new Msg(true, '', { enabled: true }));
  renderWithProviders(<RelayPage />);
  pasteRoyal();
  fireEvent.click(await screen.findByText('无法读取设置，重试'));
  await waitFor(() => expect(setting().hasAttribute('disabled')).toBe(false));
  expect(setting().getAttribute('aria-checked')).toBe('false');
  fireEvent.click(screen.getByText('检测当前 IP'));
  await screen.findByText('IP 质量查询已关闭');
  expect(screen.getByText(qualitySource.label + ' ↗').closest('a')?.href).toBe(
    qualitySource.url + ip,
  );
  expect(screen.queryByText('质量未知')).toBeNull();
  fireEvent.click(setting());
  await screen.findByText('本次未查询 IP 质量');
  expect(post).toHaveBeenCalledTimes(4);
  expect(post).toHaveBeenLastCalledWith(preference, { enabled: true }, { silent: true });
});

it('opens stored details locally, with translated fields, a source link, timestamps and false/zero values', async () => {
  vi.spyOn(HttpUtil, 'get').mockResolvedValue(new Msg(true, '', [row]));
  const post = vi.spyOn(HttpUtil, 'post').mockResolvedValue(new Msg(true, '', status));
  renderWithProviders(<RelayPage />);
  fireEvent.click(screen.getByText('节点管理'));
  const verdict = await screen.findByText('质量通过');
  expect(verdict.closest('.ant-tag')?.querySelector('.anticon-check-circle')).toBeTruthy();
  fireEvent.click(screen.getByRole('button', { name: '查看 ' + ip + ' 质量详情' }));
  const dialog = within(await screen.findByRole('dialog'));
  expect(dialog.getByText(qualitySource.label + ' ↗').closest('a')?.href).toBe(
    qualitySource.url + ip,
  );
  expect(dialog.getByText(/查询时间/)).toBeTruthy();
  expect(dialog.getByText(qualitySource.criteria)).toBeTruthy();
  expect(dialog.getAllByText('IP 地址')).toHaveLength(2);
  for (const text of [
    '自治系统用途',
    '匿名代理',
    '住宅代理',
    'AI 爬虫',
    '保留地址',
    '0',
    'Malaysia [MY]',
  ])
    expect(dialog.getByText(text)).toBeTruthy();
  expect(dialog.getAllByText('否')).toHaveLength(4);
  expect(post).toHaveBeenCalledTimes(1);
});

it.each([undefined, 'http://lookup.example/', 'javascript:alert(1)', 'broken'])(
  'keeps the report but omits unsafe or missing source links for %s',
  async (url) => {
    vi.spyOn(HttpUtil, 'get').mockResolvedValue(new Msg(true, '', [row]));
    vi.spyOn(HttpUtil, 'post').mockResolvedValue(
      new Msg(true, '', {
        ...status,
        quality_source: url ? { ...qualitySource, url } : undefined,
      }),
    );
    renderWithProviders(<RelayPage path="/relay#nodes" />);
    await screen.findByText('质量通过');
    expect(screen.getByText(ip).closest('a')).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: '查看 ' + ip + ' 质量详情' }));
    const dialog = within(await screen.findByRole('dialog'));
    expect(dialog.queryByRole('link')).toBeNull();
    expect(dialog.queryByText(qualitySource.criteria)).toBeNull();
    expect(dialog.getByText('Malaysia [MY]')).toBeTruthy();
  },
);

it('hides every old quality result when disabled in node management and preserves the choice on the create form', async () => {
  vi.spyOn(HttpUtil, 'get').mockResolvedValue(new Msg(true, '', [row]));
  const post = vi
    .spyOn(HttpUtil, 'post')
    .mockResolvedValueOnce(new Msg(true, '', status))
    .mockResolvedValueOnce(new Msg(true, '', { enabled: false }));
  renderWithProviders(<RelayPage />);
  fireEvent.click(screen.getByText('节点管理'));
  await screen.findByText('质量通过');
  fireEvent.click(setting());
  await screen.findByText('IP 质量查询已关闭');
  expect(screen.queryByText('质量通过')).toBeNull();
  expect(screen.getByText(ip + ' ↗')).toBeTruthy();
  expect(post).toHaveBeenLastCalledWith(preference, { enabled: false }, { silent: true });
  fireEvent.click(screen.getByText('新建中转'));
  pasteRoyal();
  await waitFor(() => expect(setting().getAttribute('aria-checked')).toBe('false'));
  expect(post).toHaveBeenCalledTimes(2);
});

it('rejects stale or inconclusive results and expires the two valid reports by server time without polling', async () => {
  const cases = [
    { royal_expires_at: serverTime + 1000 },
    { quality: { ...report, expires_at: new Date(serverTime + 2000).toISOString() } },
    { exit_ip: '192.0.2.77' },
    { royal_session: 'Another1' },
    { quality: { ...report, unavailable: true } },
    { quality: { ...report, expires_at: 'invalid' } },
    { quality: { ...report, expected_country: 'TH' } },
    { quality: undefined },
  ];
  const rows = cases.map((_, i) => ({ ...row, id: 1 + i, node_id: 'node-' + i }));
  const nodes = cases.map((changes, i) => ({ ...node, ...rows[i], ...changes }));
  const get = vi.spyOn(HttpUtil, 'get').mockResolvedValue(new Msg(true, '', rows));
  const post = vi
    .spyOn(HttpUtil, 'post')
    .mockResolvedValue(new Msg(true, '', { ...status, Nodes: nodes }));
  vi.useFakeTimers({ toFake: ['Date', 'setTimeout', 'clearTimeout'] });
  vi.setSystemTime(serverTime + 5 * 3600000);
  renderWithProviders(<RelayPage />);
  await act(async () => {
    fireEvent.click(screen.getByText('节点管理'));
  });
  expect(screen.getAllByText('质量通过')).toHaveLength(2);
  expect(screen.getAllByText('质量未知')).toHaveLength(4);
  expect(screen.getByText('查询失败')).toBeTruthy();
  expect(screen.getByText('质量待测')).toBeTruthy();
  await act(async () => {
    await vi.advanceTimersByTimeAsync(1000);
  });
  expect(screen.getByRole('timer').textContent).toBe('00:00');
  expect(screen.getByText('质量通过')).toBeTruthy();
  expect(screen.getByText('质量已过期')).toBeTruthy();
  await act(async () => {
    await vi.advanceTimersByTimeAsync(1000);
  });
  expect(screen.queryByText('质量通过')).toBeNull();
  expect(screen.getAllByText('质量已过期')).toHaveLength(2);
  expect(post).toHaveBeenCalledTimes(1);
  expect(get).toHaveBeenCalledTimes(1);
});

it.each([
  ['暂时限制查询，请稍后再测', '查询受限', '质量服务限制查询，请稍后再测。'],
  ['未核实数据', '查询失败', '质量服务暂时不可用'],
])(
  'keeps %s distinct from an expired verdict across a refresh without polling',
  async (failure, label, reason) => {
    // Even contradictory stale fields must not produce a green verdict or score.
    const quality = {
      ...report,
      unavailable: true,
      reasons: [failure + ' private-error-detail'],
      expires_at: new Date(serverTime + 60_000).toISOString(),
    };
    const snapshot = { ...status, Nodes: [{ ...node, quality }] };
    const get = vi.spyOn(HttpUtil, 'get').mockResolvedValue(new Msg(true, '', [row]));
    const post = vi
      .spyOn(HttpUtil, 'post')
      .mockResolvedValueOnce(new Msg(true, '', snapshot))
      .mockResolvedValueOnce(new Msg(true, '', { ...snapshot, server_time: serverTime + 61_000 }));
    vi.useFakeTimers({ toFake: ['Date', 'setTimeout', 'clearTimeout'] });
    vi.setSystemTime(serverTime);
    renderWithProviders(<RelayPage />);
    await act(async () => {
      fireEvent.click(screen.getByText('节点管理'));
    });
    expect(screen.getByText(label)).toBeTruthy();
    await act(async () => {
      await vi.advanceTimersByTimeAsync(61_000);
    });
    expect(screen.getByText(label)).toBeTruthy();
    expect(post).toHaveBeenCalledTimes(1);
    expect(get).toHaveBeenCalledTimes(1);
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: /^刷\s*新$/ }));
    });
    expect(screen.getByText(label)).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: '查看 ' + ip + ' 质量详情' }));
    const dialog = within(screen.getByRole('dialog'));
    expect(dialog.getByText(label)).toBeTruthy();
    expect(dialog.getByText(reason)).toBeTruthy();
    expect(dialog.getByText(/查询时间/)).toBeTruthy();
    expect(
      screen.queryByText(/质量已过期|质量未通过|质量通过|风险分|重新生成|private-error-detail/),
    ).toBeNull();
    expect(post).toHaveBeenCalledTimes(2);
    expect(get).toHaveBeenCalledTimes(2);
  },
);

it('clears old quality when a latency check observes a different dynamic exit', async () => {
  const changed = { ...node, exit_ip: '192.0.2.72', quality: undefined };
  vi.spyOn(HttpUtil, 'get').mockResolvedValue(new Msg(true, '', [row]));
  const post = vi
    .spyOn(HttpUtil, 'post')
    .mockResolvedValueOnce(new Msg(true, '', status))
    .mockResolvedValueOnce(new Msg(true, '', { millis: 120, exit_ip: changed.exit_ip }))
    .mockResolvedValueOnce(new Msg(true, '', { ...status, Nodes: [changed] }));
  renderWithProviders(<RelayPage path="/relay#nodes" />);
  await screen.findByText('质量通过');
  fireEvent.click(screen.getByRole('button', { name: '测延迟' }));
  await screen.findByText(changed.exit_ip + ' ↗');
  expect(screen.queryByText('质量通过')).toBeNull();
  expect(screen.getByText('质量待测')).toBeTruthy();
  expect(screen.getByText('延迟 120 ms')).toBeTruthy();
  expect(post.mock.calls.map((call) => call[1])).toEqual([
    { Action: '' },
    { node: row.node_id, current: row.royal_session, kind: 'latency' },
    { Action: '' },
  ]);
});

it('removes the previous pass on a failed saved IP test without changing the address', async () => {
  vi.spyOn(HttpUtil, 'get').mockResolvedValue(new Msg(true, '', [row]));
  vi.spyOn(HttpUtil, 'post')
    .mockResolvedValueOnce(new Msg(true, '', status))
    .mockResolvedValueOnce(new Msg(false, '未获取到出口 IP'));
  renderWithProviders(<RelayPage />);
  fireEvent.click(screen.getByText('节点管理'));
  await screen.findByText('质量通过');
  fireEvent.click(screen.getByText('检测 / 更换 IP'));
  fireEvent.click(screen.getByText('检测当前 IP'));
  await screen.findByText('未获取到出口 IP');
  expect(screen.queryByText('质量通过')).toBeNull();
  expect(screen.getByText('质量未知')).toBeTruthy();
  expect(screen.getByText(ip + ' ↗')).toBeTruthy();
});

it('reports a successful session change separately from quality failure even if the IP is identical', async () => {
  const royal_session = 'Next1234';
  const unavailable = {
    ...report,
    passed: false,
    unavailable: true,
    reasons: ['质量服务暂时不可用'],
  };
  vi.spyOn(HttpUtil, 'get')
    .mockResolvedValueOnce(new Msg(true, '', [row]))
    .mockResolvedValueOnce(new Msg(true, '', [{ ...row, royal_session }]));
  const post = vi
    .spyOn(HttpUtil, 'post')
    .mockResolvedValueOnce(new Msg(true, '', status))
    .mockResolvedValueOnce(new Msg(true, '', { ...preview, quality: unavailable }))
    .mockResolvedValueOnce(
      new Msg(true, '', { ...status, Nodes: [{ ...node, royal_session, quality: unavailable }] }),
    );
  renderWithProviders(<RelayPage />);
  fireEvent.click(screen.getByText('节点管理'));
  await screen.findByText('质量通过');
  fireEvent.click(screen.getByText('检测 / 更换 IP'));
  fireEvent.change(screen.getByLabelText(/新会话号/), { target: { value: royal_session } });
  fireEvent.click(screen.getByText('检测并更换IP'));
  await screen.findByText('质量服务暂时不可用');
  expect(screen.queryByText('质量通过')).toBeNull();
  expect(screen.getAllByText('查询失败')).toHaveLength(2);
  expect(screen.getByText('IPRoyal · ' + royal_session)).toBeTruthy();
  expect(screen.getByText('实测出口 ' + ip + ' · ' + qualitySource.label + ' ↗')).toBeTruthy();
  expect(screen.queryByText('重新生成')).toBeNull();
  expect(screen.getByLabelText<HTMLInputElement>(/新会话号/).value).toBe('');
  expect(post).toHaveBeenCalledTimes(3);
});

it('opens a local draft only for the matching, current failed report, and lets the user cancel', async () => {
  const cases = [
    { royal_expires_at: serverTime + 1500 },
    { quality: report },
    { quality: { ...flagged, unavailable: true } },
    { exit_ip: '192.0.2.42' },
    { royal_session: 'Another1' },
    { country: 'TH' },
    { quality: { ...flagged, expires_at: 'invalid' } },
    { quality: undefined },
  ];
  const rows = cases.map((_, i) => ({ ...row, label: 'KL' + i, id: i + 1, node_id: 'node' + i }));
  const Nodes = cases.map((change, i) => ({ ...node, ...rows[i], quality: flagged, ...change }));
  vi.useFakeTimers({ toFake: ['Date', 'setTimeout', 'clearTimeout'] });
  vi.setSystemTime(serverTime + 3600000);
  const get = vi.spyOn(HttpUtil, 'get').mockResolvedValue(new Msg(true, '', rows));
  const post = vi
    .spyOn(HttpUtil, 'post')
    .mockResolvedValue(new Msg(true, '', { ...status, Nodes }));
  renderWithProviders(<RelayPage />);
  await act(async () => {
    fireEvent.click(screen.getByText('节点管理'));
  });
  fireEvent.click(screen.getByText('重新生成'));
  const dialog = within(screen.getByRole('dialog'));
  expect(dialog.getByText(/检测 .*更换 IP · KL0/)).toBeTruthy();
  expect(dialog.getByText('风险分 39')).toBeTruthy();
  expect(dialog.getByText(/已随机生成新会话号/)).toBeTruthy();
  const input = dialog.getByLabelText<HTMLInputElement>(/新会话号/);
  const first = input.value;
  expect(first).toMatch(/^[a-zA-Z0-9]{8}$/);
  expect(first).not.toBe(row.royal_session);
  fireEvent.click(dialog.getByText('随机生成'));
  expect(input.value).not.toBe(first);
  expect(input.value).not.toBe(row.royal_session);
  fireEvent.change(input, { target: { value: 'Manual01' } });
  await act(async () => {
    await vi.advanceTimersByTimeAsync(1600);
  });
  expect(input.value).toBe('Manual01');
  expect(screen.queryByText('重新生成')).toBeNull();
  expect(screen.queryByText(/建议重新生成会话号/)).toBeNull();
  fireEvent.click(screen.getByRole('dialog').querySelector('.ant-modal-close')!);
  expect(post).toHaveBeenCalledTimes(1);
  expect(get).toHaveBeenCalledTimes(1);
});

it('prepares another draft on a failed measurement and after a confirmed change without retrying', async () => {
  const updated = 'New12345';
  vi.spyOn(HttpUtil, 'get')
    .mockResolvedValueOnce(new Msg(true, '', [row]))
    .mockResolvedValueOnce(new Msg(true, '', [row]))
    .mockResolvedValueOnce(new Msg(true, '', [{ ...row, royal_session: updated }]));
  const measured = new Msg(true, '', { ...preview, quality: flagged });
  const post = vi
    .spyOn(HttpUtil, 'post')
    .mockResolvedValueOnce(new Msg(true, '', status))
    .mockResolvedValueOnce(measured)
    .mockResolvedValueOnce(new Msg(true, '', flaggedStatus))
    .mockResolvedValueOnce(measured)
    .mockResolvedValueOnce(
      new Msg(true, '', {
        ...status,
        Nodes: [{ ...node, quality: flagged, royal_session: updated }],
      }),
    );
  renderWithProviders(<RelayPage />);
  fireEvent.click(screen.getByText('节点管理'));
  fireEvent.click(await screen.findByText('检测 / 更换 IP'));
  const dialog = within(screen.getByRole('dialog'));
  const field = dialog.getByLabelText<HTMLInputElement>(/新会话号/);
  const initial = field.value;
  fireEvent.click(dialog.getByText('检测当前 IP'));
  await dialog.findByText(/已随机生成新会话号/);
  expect(field.value).toMatch(/^[a-zA-Z0-9]{8}$/);
  expect(field.value).not.toBe(initial);
  expect(field.value).not.toBe(row.royal_session);
  expect(post.mock.calls[1][1]).toMatchObject({ current: row.royal_session, next: '' });
  expect(post).toHaveBeenCalledTimes(3);
  fireEvent.change(field, { target: { value: updated } });
  fireEvent.click(dialog.getByText('检测并更换IP'));
  await dialog.findByText(updated);
  expect(dialog.getByText(/已随机生成新会话号/)).toBeTruthy();
  expect(field.value).toMatch(/^[a-zA-Z0-9]{8}$/);
  expect([updated, row.royal_session]).not.toContain(field.value);
  expect(post.mock.calls[3][1]).toMatchObject({ current: row.royal_session, next: updated });
  expect(post).toHaveBeenCalledTimes(5);
});

it('preserves a manually entered draft when the current IP fails a quality recheck', async () => {
  vi.spyOn(HttpUtil, 'get').mockResolvedValue(new Msg(true, '', [row]));
  const post = vi
    .spyOn(HttpUtil, 'post')
    .mockResolvedValueOnce(new Msg(true, '', status))
    .mockResolvedValueOnce(new Msg(true, '', { ...preview, quality: flagged }))
    .mockResolvedValueOnce(new Msg(true, '', flaggedStatus));
  renderWithProviders(<RelayPage />);
  fireEvent.click(screen.getByText('节点管理'));
  fireEvent.click(await screen.findByText('检测 / 更换 IP'));
  const field = screen.getByLabelText<HTMLInputElement>(/新会话号/);
  fireEvent.change(field, { target: { value: 'Manual01' } });
  fireEvent.click(screen.getByText('检测当前 IP'));
  await screen.findByText(/建议重新生成会话号/);
  expect(field.value).toBe('Manual01');
  expect(post.mock.calls[1][1]).toMatchObject({ current: row.royal_session, next: '' });
  expect(post).toHaveBeenCalledTimes(3);
});

it('leaves the imported password unchanged until the suggested session is confirmed', async () => {
  const post = vi
    .spyOn(HttpUtil, 'post')
    .mockResolvedValueOnce(new Msg(true, '', { enabled: true }))
    .mockResolvedValueOnce(new Msg(true, '', { ...preview, quality: flagged }))
    .mockResolvedValueOnce(new Msg(true, '', preview));
  renderWithProviders(<RelayPage />);
  pasteRoyal();
  await waitFor(() => expect(setting().getAttribute('aria-checked')).toBe('true'));
  fireEvent.click(screen.getByText('检测当前 IP'));
  const notice = await screen.findByText(/已生成新会话号/);
  const draft = notice.querySelector('code')?.textContent;
  expect(draft).toMatch(/^[a-zA-Z0-9]{8}$/);
  expect(draft).not.toBe(row.royal_session);
  expect(screen.getByDisplayValue('fake_country-my_session-Test1234_lifetime-15m')).toBeTruthy();
  expect(post).toHaveBeenCalledTimes(2);
  fireEvent.click(screen.getByText('换一个会话并检测'));
  await screen.findByText('质量通过');
  expect(screen.queryByText(/已生成新会话号/)).toBeNull();
  expect(post.mock.calls[2][1]).toMatchObject({
    password: 'fake_country-my_session-' + draft + '_lifetime-15m',
  });
  expect(post).toHaveBeenCalledTimes(3);
});
