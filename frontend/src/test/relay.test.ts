import { expect, it } from 'vitest';
import { parseProxy, importProxy } from '@/pages/relay/parse';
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

it.each([
  ['http', 'http'],
  ['socks5', 'socks'],
  ['socks5h', 'socks5h'],
  ['SOCKS5H', 'socks5h'],
])('reads %s proxies from curl without using the request URL', (scheme, protocol) => {
  const fields = { host: 'proxy.example', port: 8080, username: 'demo', protocol };
  expect(
    parseProxy(
      'curl -v -x ' +
        scheme +
        '\\://demo:p%40ss%3Ax@proxy.example:8080 -L https\\://check.example/',
    ),
  ).toEqual({ ...fields, password: 'p@ss:x' });
  expect(
    parseProxy(
      "curl --proxy '" +
        scheme +
        "://proxy.example:8080' --proxy-user 'demo:a b:%40@' https://check.example",
    ),
  ).toEqual({ ...fields, password: 'a b:%40@' });
});

it('recognizes explicit curl SOCKS switches without accepting conflicting proxies', () => {
  expect(
    parseProxy('curl --socks5-hostname host:1080 -U demo:pass https://target.example')?.protocol,
  ).toBe('socks5h');
  expect(parseProxy('curl --socks5-hostname="host:1080" -U demo:pass')?.protocol).toBe('socks5h');
  expect(parseProxy('curl --socks5 host:1080 -U demo:pass')?.protocol).toBe('socks');
  expect(parseProxy('curl --socks5-hostname host:1080 -x http://demo:pass@proxy:80')).toBeNull();
});

it('handles continued curl lines, reversed options, quoted values and bracketed IPv6', () => {
  expect(
    parseProxy('curl --proxy-user="test:pass" \\\r\n --proxy="socks5h://[2001:db8::1]:1080"'),
  ).toEqual({
    host: '2001:db8::1',
    port: 1080,
    username: 'test',
    password: 'pass',
    protocol: 'socks5h',
  });
});

it.each([
  'curl https://demo:pass@target.example:443',
  'curl -x http://proxy:8080 -u demo:pass',
  'curl --proxy http://demo:pass@host:8080 --proxy-user other:pass',
  'curl -x http://demo:pass@host:8080 --proxy http://demo:pass@other:80',
  'curl -x http://demo:pass@host:8080\ncurl -x http://demo:pass@other:80',
  'curl -x socks4://demo:pass@host:80',
  'curl -x https://demo:pass@host:80',
  'curl -x socks5h://host:65536 -U demo:pass',
  'curl -x http://host:80 --proxy-user "demo:pass',
  'curl --proxy socks5h://host:80 --proxy-user demo:',
  'curl -x http://demo:pass@host:8080 && echo unexpected',
])('rejects malformed or ambiguous curl input: %s', (raw) => expect(parseProxy(raw)).toBeNull());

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
    expect(new URL(result.link).searchParams.get('support-x25519mlkem768')).toBe('true');
    const proxy = JSON.parse(result.yaml.split('\n')[1].slice(4));
    expect(proxy['reality-opts']['support-x25519mlkem768']).toBe(true);
    expect(result.yaml).toContain('"udp":false');
  },
);

import { publicEntry, subscriptionURL, validEntry } from '@/pages/relay/address';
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
it('validates manual subscription hosts before saving', () => {
  for (const host of ['edge.example.org', '8.8.8.8', '2606:4700:4700::1111'])
    expect(validEntry(host)).toBe(true);
  for (const host of [
    'https://edge.example.org',
    'example.org:123',
    'user@example.org',
    '127.0.0.1',
    '999.1.2.3',
    'localhost',
    'a..b',
    'foo.-com',
    '::1',
  ])
    expect(validEntry(host)).toBe(false);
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

import { shareSS } from '../pages/relay/share';
it('exports an independent SIP002 link and TCP-only Clash profile', () => {
  const result = shareSS('马来 #1', '::1', 30001, 'demo')!;
  expect(result.link).toBe(
    'ss://' +
      btoa('aes-128-gcm:demo').replace(/=+$/, '') +
      '@[::1]:30001#' +
      encodeURIComponent('马来 #1'),
  );
  expect(result.yaml).toContain('"type":"ss"');
  expect(result.yaml).toContain('"udp":false');
  expect(shareSS('a', 'invalid/test', 1, 'demo')).toBeNull();
});

const dunarUser = 'ipdunar_demo_test-type-mob-region-my-session-AbCd1234-sesstime-30';
const dunarGateway = 'as.ipdunar.com:7777';
it.each([
  dunarGateway + ':' + dunarUser + ':fake',
  'socks5://' + dunarUser + ':fake@' + dunarGateway,
  'socks5h://' + dunarUser + ':fake@' + dunarGateway,
  dunarUser + ':fake@' + dunarGateway,
  dunarGateway + '@' + dunarUser + ':fake',
  'curl -x socks5h://' + dunarUser + ':fake@' + dunarGateway + ' http://check.example',
])('parses ipdunar SOCKS5 format %# without modifying the account', (raw) => {
  expect(parseProxy(raw)).toEqual({
    host: 'as.ipdunar.com',
    port: 7777,
    protocol: raw.includes('socks5h://') ? 'socks5h' : 'socks',
    username: dunarUser,
    password: 'fake',
  });
});

it('distinguishes reversed ipdunar credentials, URL escapes and literal secrets', () => {
  const gateway = 'gate.ipdunar.com:7777';
  const user = dunarUser.replace('region-my', 'region-any');
  const info = { host: 'gate.ipdunar.com', port: 7777, username: user, protocol: 'socks' };
  expect(
    parseProxy(
      'curl -x socks5h://' + user + ':test%40key%3A1@' + gateway + ' http\\://check.example',
    ),
  ).toEqual({
    ...info,
    protocol: 'socks5h',
    password: 'test@key:1',
  });
  for (const password of ['123456', 'a:b@c%23']) {
    expect(parseProxy(gateway + '@' + user + ':' + password)).toEqual({ ...info, password });
  }
  expect(parseProxy('demo:1234@proxy.example:8080')).toEqual({
    host: 'proxy.example',
    port: 8080,
    username: 'demo',
    password: '1234',
  });
  expect(parseProxy('socks5://user:key@host:1234')?.protocol).toBe('socks');
  expect(parseProxy('socks5h://user:key@host:1234')?.protocol).toBe('socks5h');
});

it.each([
  'as.ipdunar.com:7777@user:',
  'gate.ipdunar.com:7777@:pass',
  'gate.ipdunar.com:7778@ipdunar_demo:1234',
  'as.ipdunar.com.example:7777@ipdunar_demo:1234',
  'as.ipdunar.com:7777@ambiguous:1234',
  'as.ipdunar.com:7777@user:pass\nother:80:name:pass',
  'socks5h://user:p%0A@as.ipdunar.com:7777',
  'socks5://user:key@as.ipdunar.com:65536',
  'socks5://user:pass@as.ipdunar.com:7777?x=y',
  'socks5h://user:bad%gg@as.ipdunar.com:7777',
  'curl -x socks5h://demo:fake@as.ipdunar.com:7777 http://check.example ; echo text',
])('rejects unsafe or malformed imports %#', (text) => expect(parseProxy(text)).toBeNull());

it('uses only the ipdunar username region and never infers a country for unknown or conflicting regions', () => {
  for (const [region, country] of [
    ['MY', 'MY'],
    ['br', 'BR'],
    ['any', ''],
    ['zz', ''],
    ['my-region-th', ''],
  ]) {
    const user = dunarUser.replace('region-my', 'region-' + region);
    const raw = 'socks5h://' + user + ':fake_country-th@GATE.IPDUNAR.COM:7777';
    const data = importProxy(
      raw,
      'iproyal',
      () => {
        throw new Error('unexpected parse failure');
      },
      'edit',
    );
    expect(data?.provider).toBe('ipdunar');
    expect(data?.country).toBe(country);
    expect(data?.proxy.username).toBe(user);
  }
});
