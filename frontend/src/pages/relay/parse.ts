export function parseProxy(input: string, report?: (reason: string) => void) {
  function reject(reason = '无法识别代理，请检查格式及端口。') {
    report?.(reason);
    return null;
  }
  // Inspect the clipboard before trim or a single-line input can discard line breaks.
  if (/[\r\n\u0085\u2028\u2029]/.test(input))
    return reject('一次只能导入一条代理，请检查换行后重新粘贴。');
  const raw = input.trim();
  const url = /^http:\/\//i.test(raw);
  if (!url && raw.includes('://')) return reject();
  const value = url ? raw.slice(7).replace(/\/$/, '') : raw;
  const plain = !url && /^(\[[^\]]+\]|[^:@/]+):(\d+):([^:]+):(.+)$/.exec(value);
  const auth = /^([^:@/]+):(.+)@(\[[^\]]+\]|[^:@/]+):(\d+)$/.exec(value);
  // Guessing the order here can expose part of a password in a visible field.
  if (plain && auth) return reject('这条代理符合两种格式，请确认地址和账号后手动填写。');
  let host, port, username, password;
  if (plain) {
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
  return { host: host.replace(/^\[|\]$/g, ''), port: +port, username, password };
}
