import { expect, it } from 'vitest';
import { parseProxy } from '@/pages/relay/parse';
it.each([
  'example.org:8080:demo:p@ss:x',
  'demo:p@ss:x@example.org:8080',
  'http://demo:p%40ss%3Ax@example.org:8080/',
])('parses %s', (raw) => {
  expect(parseProxy(raw)).toEqual({
    host: 'example.org',
    port: 8080,
    username: 'demo',
    password: 'p@ss:x',
  });
});
it.each([
  'host:0:u:p',
  'user:p@host:65536',
  'http://demo:%zz@host:80',
  'https://demo:p@host:80',
  'host:80:user:',
  'host:80:user:secret@other.example:1234',
  'demo:1234:part:secret@host:80',
  'host:80:user:secret\nother:1080:user:secret',
  'demo:pass@proxy:1080\r\n',
  'http://demo:pass%0Aother@proxy:1080',
  'http://de%3Amo:pass@proxy:1080',
])('rejects %s', (raw) => expect(parseProxy(raw)).toBeNull());

it.each(['socks', 'http', 'direct'])(
  'exports only TCP and public REALITY parameters for %s',
  async (protocol) => {
    const { shareNode } = await import('@/pages/relay/share');
    const result = shareNode(
      {
        label: '测试',
        protocol,
        port: 443,
        uuid: 'demo',
        publicKey: 'public',
        shortId: '1234',
        sni: 'www.apple.com',
      },
      '203.0.113.1',
    )!;
    expect(result.link).toContain('vless://demo@203.0.113.1:443?');
    expect(result.link).toContain('pbk=public');
    expect(result.link).toContain('sid=1234');
    expect(result.yaml).toContain('"udp":false');
  },
);

import { publicEntry, subscriptionURL } from '@/pages/relay/address';
it('accepts public addresses and rejects private, loopback, placeholder and invalid IPs', () => {
  for (const ip of [
    '127.0.0.1',
    '10.1.2.3',
    '100.64.0.1',
    '172.16.0.1',
    '192.168.1.1',
    'N/A',
    '::1',
    'fe80::1',
    'fc00::1',
    '999.1.1.1',
    '203.0.113.1',
  ])
    expect(publicEntry(ip)).toBe('');
  for (const ip of ['8.8.8.8', '2606:4700:4700::1111']) expect(publicEntry(ip)).toBe(ip);
});
it('preserves the HTTPS subscription origin, port and base path, and blocks localhost', () => {
  expect(subscriptionURL('https://panel.example.org:2053', '/secret')).toBe(
    'https://panel.example.org:2053/secret/studionet/v1/nodes',
  );
  expect(subscriptionURL('http://192.0.2.1:56630', '/abc/')).toBe(
    'http://192.0.2.1:56630/abc/studionet/v1/nodes',
  );
  for (const host of [
    'ftp://example.org',
    'http://localhost:2053',
    'http://a:b@example.org',
    'https://127.0.0.1:2053',
    'https://[::1]',
    'https://localhost',
  ])
    expect(subscriptionURL(host, '/')).toBe('');
});
