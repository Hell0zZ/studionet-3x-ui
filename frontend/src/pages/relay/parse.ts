export function parseProxy(input: string) {
  const raw = input.trim();
  const url = /^http:\/\//i.test(raw);
  if (!url && raw.includes('://')) return null;
  const value = url ? raw.slice(7).replace(/\/$/, '') : raw;
  const plain = !url && /^(\[[^\]]+\]|[^:@/]+):(\d+):([^:]+):(.+)$/.exec(value);
  let host, port, username, password;
  if (plain) {
    [, host, port, username, password] = plain;
  } else {
    const match = /^([^:@/]+):(.+)@(\[[^\]]+\]|[^:@/]+):(\d+)$/.exec(value);
    if (!match || (url && /[/?#]/.test(value))) return null;
    [, username, password, host, port] = match;
    if (url) {
      try {
        username = decodeURIComponent(username);
        password = decodeURIComponent(password);
      } catch {
        return null;
      }
    }
  }
  if (!host || /\s/.test(host) || !port || +port < 1 || +port > 65535 || !username || !password)
    return null;
  return { host: host.replace(/^\[|\]$/g, ''), port: +port, username, password };
}
