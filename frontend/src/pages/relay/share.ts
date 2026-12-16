export type RelayNode = {
  label: string;
  protocol: string;
  port: number;
} & (
  | { uuid: string; publicKey: string; shortId: string; sni: string }
  | { method: string; password: string }
);

export function shareHost(address: string) {
  const server = address.trim().replace(/^\[|\]$/g, '');
  if (!server || /[^a-zA-Z0-9.:-]/.test(server)) return null;
  const host = server.includes(':') ? '[' + server + ']' : server;
  try {
    new URL('https://' + host + '/');
  } catch {
    return null;
  }
  return { host, server };
}
export function shareNode(node: RelayNode, address: string) {
  if ('method' in node) {
    return node.method === 'aes-128-gcm'
      ? shareSS(node.label, address, node.port, node.password)
      : null;
  }
  if (!node.uuid) return null;
  const addr = shareHost(address);
  if (!addr) return null;
  const { host, server } = addr;
  const { label, port, uuid, sni, shortId, publicKey } = node;
  const flow = 'xtls-rprx-vision';
  const params = new URLSearchParams({
    encryption: 'none',
    security: 'reality',
    'support-x25519mlkem768': 'true',
    type: 'tcp',
    flow,
    sni,
    fp: 'chrome',
    pbk: publicKey,
    sid: shortId,
    spx: '/',
  });
  const link =
    'vless://' + uuid + '@' + host + ':' + port + '?' + params + '#' + encodeURIComponent(label);
  const proxy = {
    name: label,
    type: 'vless',
    server,
    port,
    uuid,
    network: 'tcp',
    tls: true,
    flow,
    servername: sni,
    'client-fingerprint': 'chrome',
    'reality-opts': {
      'public-key': publicKey,
      'short-id': shortId,
      'support-x25519mlkem768': true,
    },
    udp: false,
  };
  return { link, yaml: clashFile(label, proxy) };
}

export function shareSS(label: string, address: string, port: number, password: string) {
  const addr = shareHost(address);
  if (!addr || !port || !password) return null;
  const cipher = 'aes-128-gcm';
  const auth = btoa(cipher + ':' + password)
    .replaceAll('+', '-')
    .replaceAll('/', '_')
    .replace(/=+$/, '');
  return {
    link: 'ss://' + auth + '@' + addr.host + ':' + port + '#' + encodeURIComponent(label),
    yaml: clashFile(label, {
      name: label,
      type: 'ss',
      server: addr.server,
      port,
      cipher,
      password,
      udp: false,
    }),
  };
}

function clashFile(label: string, proxy: object) {
  const group = label === 'PROXY' ? 'RELAY' : 'PROXY';
  const yaml = [
    'proxies:',
    '  - ' + JSON.stringify(proxy),
    'proxy-groups:',
    '  - ' + JSON.stringify({ name: group, type: 'select', proxies: [label] }),
    'rules:',
    '  - MATCH,' + group,
    '',
  ].join('\n');
  return yaml;
}

export function mixedLink(
  node: { username: string; password: string; port: number },
  address: string,
  scheme = 'socks5',
) {
  const addr = shareHost(address);
  if (!addr || !node.username || !node.password) return '';
  return (
    scheme +
    '://' +
    encodeURIComponent(node.username) +
    ':' +
    encodeURIComponent(node.password) +
    '@' +
    addr.host +
    ':' +
    node.port
  );
}
