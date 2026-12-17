export function isIPv4(value: string) {
  const parts = value.split('.');
  return parts.length === 4 && parts.every((p) => /^(0|[1-9]\d{0,2})$/.test(p) && Number(p) <= 255);
}

// The panel's status endpoint reports the server's address, not the browser's.
export function publicEntry(ip?: string): string {
  if (!ip) return '';
  const value = ip.trim().toLowerCase();
  if (value.includes(':')) {
    if (!/^[23][0-9a-f]{3}:[0-9a-f:]+$/.test(value) || value.startsWith('2001:db8:')) return '';
    try {
      return new URL('https://[' + value + ']/').hostname.slice(1, -1);
    } catch {
      return '';
    }
  }
  if (!isIPv4(value)) return '';
  const [a, b, c] = value.split('.').map(Number);
  if (
    !a ||
    a === 10 ||
    a === 127 ||
    a >= 224 ||
    (a === 100 && b >= 64 && b <= 127) ||
    (a === 169 && b === 254) ||
    (a === 172 && b >= 16 && b <= 31) ||
    (a === 192 && (b === 168 || (b === 0 && (c === 0 || c === 2)))) ||
    (a === 198 && (b === 18 || b === 19 || (b === 51 && c === 100))) ||
    (a === 203 && b === 0 && c === 113)
  )
    return '';
  return value;
}

// A manual entry is a host, not a panel URL or a host:port pair.
export function validEntry(host: string) {
  if (publicEntry(host)) return true;
  const parts = host.split('.');
  const tld = parts.at(-1) ?? '';
  return (
    host.length <= 253 &&
    parts.length > 1 &&
    /[a-z]/i.test(tld) &&
    tld.toLowerCase() !== 'localhost' &&
    parts.every((part) => /^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/i.test(part))
  );
}

export function subscriptionURL(origin: string, base: string) {
  const url = new URL(origin);
  const host = url.hostname.toLowerCase().replace(/\.$/, '');
  if (
    (url.protocol !== 'https:' && url.protocol !== 'http:') ||
    url.username ||
    url.password ||
    url.search ||
    url.hash ||
    host === 'localhost' ||
    host.endsWith('.localhost') ||
    host.startsWith('127.') ||
    ['[::1]', '[::]', '0.0.0.0'].includes(host)
  )
    return '';
  url.pathname = base.replace(/\/?$/, '/') + 'studionet/v1/nodes';
  return url.href;
}
