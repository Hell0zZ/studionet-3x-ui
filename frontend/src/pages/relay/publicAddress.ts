import { HttpUtil } from '@/utils';
import { publicEntry, validEntry } from './address';

export const missingShareAddress = '无法获取公网地址，请在「订阅管理」中确认公网地址后再分享。';

export async function detectPublicAddress(previewOrigin?: string) {
  if (previewOrigin) return '203.0.113.25';
  const status = await HttpUtil.get<{ publicIP?: { ipv4?: string; ipv6?: string } }>(
    '/panel/api/server/status',
    undefined,
    { silent: true },
  );
  const ips = status.obj?.publicIP;
  return (
    publicEntry(ips?.ipv4) ||
    publicEntry(ips?.ipv6) ||
    publicEntry(location.hostname.replace(/^\[|\]$/g, ''))
  );
}

// Read on demand so an address saved in another tab takes effect on the next share.
export async function readShareAddress() {
  try {
    const res = await HttpUtil.post<{ Entry?: string; PreviewOrigin?: string }>(
      '/panel/api/xray/studio',
      { Action: '' },
      { silent: true },
    );
    if (!res.success || !res.obj) return '';
    const { Entry, PreviewOrigin } = res.obj;
    if (Entry) return validEntry(Entry) ? Entry : '';
    return await detectPublicAddress(PreviewOrigin);
  } catch {
    // The relay may already be created. Only sharing is unavailable.
    return '';
  }
}
