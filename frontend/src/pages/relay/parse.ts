import { isIPv4 } from './address';
import { countries } from './countries';

export type ProxyProtocol = 'socks' | 'socks5h' | 'http';
export const proxyOptions: { label: string; value: ProxyProtocol }[] = [
  { label: 'SOCKS5', value: 'socks' },
  { label: 'SOCKS5H', value: 'socks5h' },
  { label: 'HTTP', value: 'http' },
];
export const remoteDNSHint = '上游代理解析收到的域名；已是 IP 的请求不变。面板不再检测 DNS 地区。';

function proxyProtocol(scheme?: string): ProxyProtocol {
  switch (scheme?.toLowerCase()) {
    case 'socks5h':
      return 'socks5h';
    case 'socks5':
      return 'socks';
    default:
      return 'http';
  }
}

export type Provider = '' | 'generic' | 'iproyal' | 'ipdunar';
export const providerOptions = [
  { value: '', label: '服务商 · 自动识别' },
  { value: 'iproyal', label: 'IPRoyal 动态住宅' },
  { value: 'ipdunar', label: 'ipdunar 动态住宅' },
  { value: 'generic', label: '其他服务商（通用）' },
];

export function ipdunarGateway(host?: string, port?: number) {
  return port === 7777 && /^(?:as|gate)\.ipdunar\.com$/i.test(host ?? '');
}

// Parse only; changing a session requires a separate explicit action.
export function ipdunarInfo(host?: string, port?: number, username?: string) {
  if (!ipdunarGateway(host, port) || !username) return;
  const regions = Array.from(username.matchAll(/-region-([a-z]+)(?=-|$)/gi));
  const region = regions.length === 1 ? regions[0][1].toUpperCase() : undefined;
  const country = countries.find((c) => c.value === region)?.value;
  const session =
    username.startsWith('ipdunar_') && username.toLowerCase().split('-session-').length === 2
      ? /-session-([a-zA-Z0-9]{8})(?=-|$)/.exec(username)?.[1]
      : undefined;
  const duration =
    username.split('-sesstime-').length === 2
      ? /-sesstime-([1-9]\d{0,3})(?=-|$)/.exec(username)?.[1]
      : undefined;
  const summary = [
    'ipdunar',
    /-type-mob(?=-|$)/i.test(username) && '移动网络',
    session && '会话 ' + session,
    duration && 'sesstime ' + duration,
    !country &&
      (region === 'ANY' ? '地区不限（any），手选国家只作标记，不会锁定出口' : '请手动选择出口国家'),
  ]
    .filter(Boolean)
    .join(' · ');
  return { country, summary, session, duration };
}

export type IPChoice = 'static' | 'dynamic';
export type IPType = IPChoice | 'unknown';

export function royalGateway(host?: string, port?: number) {
  return host?.toLowerCase() === 'geo.iproyal.com' && port === 12321;
}

export function royalSession(password: string) {
  if (password.split('_session-').length !== 2) return;
  return /_session-([A-Za-z0-9]{8})(?=_|$)/.exec(password)?.[1];
}

export function royalLifetime(password: string) {
  if (password.split('_lifetime-').length !== 2) return;
  return /_lifetime-([1-9]|[1-5][0-9])m(?=_|$)/.exec(password)?.[1];
}

// Local suggestion only. The server applies the same rules to saved outbounds.
export function proxyIPType({
  host,
  port,
  username,
}: {
  host?: string;
  port?: number;
  username?: string;
}): IPChoice | undefined {
  if (!host || !port || !username) return;
  if (royalGateway(host, port)) return 'dynamic';
  if (host.toLowerCase() === 'static.quanticdata.io') return 'static';
  // A literal gateway or an account ending in a fixed IP is only a hint.
  // Valid host names cannot contain colons, but IPv6 addresses do.
  if (isIPv4(host) || host.includes(':')) return 'static';
  const separator = username.lastIndexOf('-');
  if (isIPv4(username.slice(separator + 1))) return 'static';
  return 'dynamic';
}

// Read a single proxy from copied curl text. Never evaluate shell expressions or use the target URL.
function curlProxy(command: string) {
  const token =
    /\s+(?:(--proxy(?:-user)?|--socks5(?:-hostname)?)=)?(?:'([^']*)'|"([^"]*)"|([^\s'"]+))(?=\s|$)/y;
  let offset = 4;
  function next() {
    token.lastIndex = offset;
    const match = token.exec(command);
    if (!match) return null;
    offset = token.lastIndex;
    return { option: match[1], value: match[2] ?? match[3] ?? match[4] };
  }

  let address, credentials;
  while (offset < command.length) {
    const arg = next();
    if (!arg) return null;
    const flag = arg.option ?? arg.value;
    if (/^-[vLsSf46]+$/.test(flag) || /^https?\\?:\/\//i.test(flag)) continue;
    const argument = arg.option ? arg : next();
    if (!argument || (!arg.option && argument.option)) return null;
    const value = argument.value;
    if (!value) return null;
    if ((flag === '-x' || flag === '--proxy') && !address) address = value;
    else if ((flag === '--socks5-hostname' || flag === '--socks5') && !address)
      address = (flag === '--socks5-hostname' ? 'socks5h://' : 'socks5://') + value;
    else if ((flag === '-U' || flag === '--proxy-user') && !credentials) credentials = value;
    else return null;
  }
  if (!address) return null;
  const endpoint = /^(?:(http|socks5h?)\\?:\/\/)?([^/?#]+)\/?$/i.exec(address);
  if (!endpoint) return null;
  const protocol = proxyProtocol(endpoint[1]);
  return { protocol, proxy: endpoint[2], credentials };
}

export function parseProxy(
  input: string,
  report?: (reason: string) => void,
  currentProtocol?: string,
) {
  function reject(reason = '无法识别代理，请检查格式及端口。') {
    report?.(reason);
    return null;
  }
  // Only explicit curl continuations may join lines. Separate proxies must never be combined.
  const curl = /^\s*curl\s/i.test(input);
  if (curl)
    input = input
      .trim()
      .replace(/\\\r?\n/g, ' ')
      .replace(/\\$/, '')
      .trim();
  if (/[\r\n\u0085\u2028\u2029]/.test(input))
    return reject('一次只能导入一条代理，请检查换行后重新粘贴。');
  const command = curl ? curlProxy(input) : null;
  if (curl && !command)
    return reject('无法识别 curl 命令，请检查 HTTP、SOCKS5 或 SOCKS5H 代理地址和账号格式。');
  const raw = input.trim();
  const scheme = /^(http|socks5h?):\/\//i.exec(raw);
  const url = curl || !!scheme;
  if (!url && raw.includes('://')) return reject();
  const value = command?.proxy ?? (scheme ? raw.slice(scheme[0].length).replace(/\/$/, '') : raw);
  // Host-first @ syntax is ambiguous with a numeric password. Only use it
  // when the left side is an exact, known ipdunar gateway.
  const first = !url && /^([^:@/]+):(\d+)@([^:@/]+):(.+)$/.exec(value);
  if (first && /^ipdunar_/i.test(first[3]) && !ipdunarGateway(first[1], +first[2]))
    return reject('请核对 ipdunar 网关和端口。');
  const plain = !url && /^(\[[^\]]+\]|[^:@/]+):(\d+):([^:]+):(.+)$/.exec(value);
  const auth = /^([^:@/]+):(.+)@(\[[^\]]+\]|[^:@/]+):(\d+)$/.exec(value);
  // Guessing the order here can expose part of a password in a visible field.
  if (plain && auth) return reject('这条代理符合两种格式，请确认地址和账号后手动填写。');
  let host, port, username, password;
  if (command?.credentials) {
    // --proxy-user is literal text, including percent signs and any colons after the first.
    const endpoint = /^(\[[^\]]+\]|[^:@/]+):(\d+)$/.exec(value);
    const separator = command.credentials.indexOf(':');
    if (!endpoint || separator < 1) return reject();
    [, host, port] = endpoint;
    username = command.credentials.slice(0, separator);
    password = command.credentials.slice(separator + 1);
  } else if (first && ipdunarGateway(first[1], +first[2])) {
    if (auth && !/^ipdunar_/i.test(first[3]))
      return reject('账号与地址顺序不明确，请使用 socks5:// 格式。');
    [, host, port, username, password] = first;
  } else if (plain) {
    [, host, port, username, password] = plain;
  } else {
    if (!auth || (url && /[/?#]/.test(value))) return reject();
    [, username, password, host, port] = auth;
    if (url) {
      try {
        username = decodeURIComponent(username);
        password = decodeURIComponent(password);
      } catch {
        return reject();
      }
    }
  }
  if (
    !host ||
    /\s/.test(host) ||
    !port ||
    +port < 1 ||
    +port > 65535 ||
    !username ||
    username.includes(':') ||
    !password ||
    /[\p{Cc}\u2028\u2029]/u.test(username + password)
  )
    return reject();
  let protocol = command?.protocol;
  if (scheme && /^socks/i.test(scheme[1])) protocol = proxyProtocol(scheme[1]);
  // A bare ipdunar account implies SOCKS, but does not override an explicit H choice.
  if (!url && ipdunarGateway(host, +port))
    protocol = currentProtocol === 'socks5h' ? 'socks5h' : 'socks';
  return {
    host: host.replace(/^\[|\]$/g, ''),
    port: +port,
    username,
    password,
    ...(protocol && { protocol }),
  };
}

// Keep derived hints outside the fields sent to the proxy configuration.
export function importProxy(
  raw: string,
  previous: Provider,
  report: (message: string) => void,
  mode: 'create' | 'edit',
  currentProtocol?: string,
) {
  const parsed = parseProxy(raw, report, currentProtocol);
  if (!parsed) return;
  const proxy = /^http:\/\//i.test(raw.trim()) ? { ...parsed, protocol: 'http' as const } : parsed;
  const { host, port, username, password } = proxy;
  const dunar = ipdunarInfo(host, port, username);
  if (previous === 'generic') return { proxy, provider: previous, country: undefined };
  // An empty string explicitly clears a previous exit country for region-any.
  if (dunar) return { proxy, provider: 'ipdunar' as const, country: dunar.country ?? '' };
  const royal = royalGateway(host, port);
  const provider: Provider = previous === 'iproyal' && (mode === 'create' || royal) ? previous : '';
  // Preserve existing curl country hints during creation; when editing, never
  // overwrite a saved country based on an unrelated provider's password.
  const code = (mode === 'edit' ? royal : /^\s*curl\s/i.test(raw))
    ? /(?:^|_)country-([a-z]{2})(?:_|$)/i.exec(password)?.[1].toUpperCase()
    : undefined;
  return { proxy, provider, country: countries.find((c) => c.value === code)?.value };
}
