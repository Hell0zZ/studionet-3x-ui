import { isIPv4 } from './address';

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
  const token = /\s+(?:(--proxy(?:-user)?)=)?(?:'([^']*)'|"([^"]*)"|([^\s'"]+))(?=\s|$)/y;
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
    else if ((flag === '-U' || flag === '--proxy-user') && !credentials) credentials = value;
    else return null;
  }
  if (!address) return null;
  const endpoint = /^(?:(http|socks5h?)\\?:\/\/)?([^/?#]+)\/?$/i.exec(address);
  if (!endpoint) return null;
  const protocol = endpoint[1]?.toLowerCase().startsWith('socks') ? 'socks' : 'http';
  return { protocol, proxy: endpoint[2], credentials };
}

export function parseProxy(input: string, report?: (reason: string) => void) {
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
    return reject('无法识别 curl 命令，请检查 HTTP 或 SOCKS5 代理地址和账号格式。');
  const raw = input.trim();
  const url = curl || /^http:\/\//i.test(raw);
  if (!url && raw.includes('://')) return reject();
  const value = command?.proxy ?? (url ? raw.slice(7).replace(/\/$/, '') : raw);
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
  return {
    host: host.replace(/^\[|\]$/g, ''),
    port: +port,
    username,
    password,
    ...(command && { protocol: command.protocol }),
  };
}
