import { MemoryRouter } from 'react-router';
import { vi } from 'vitest';
import { RelayContent } from '@/pages/relay/RelayPage';
import { HttpUtil, Msg } from '@/utils';

export const qualitySource = {
  label: 'Example Lookup',
  url: 'https://lookup.example/ip/',
  criteria: '通过条件由管理员设置。',
};

export const savedProxy = {
  protocol: 'socks',
  host: 'proxy.example',
  port: 1080,
  username: 'sample',
  password: 'sample-password+@:&',
  provider: '',
  revision: 'revision-a',
};

export function mockRelayEditorGet(rows: object[]) {
  return vi
    .spyOn(HttpUtil, 'get')
    .mockImplementation(
      async (path) => new Msg(true, '', path.endsWith('/proxy') ? savedProxy : rows),
    );
}

export function RelayPage({ path = '/relay' }: { path?: string }) {
  return (
    <MemoryRouter initialEntries={[path]}>
      <RelayContent />
    </MemoryRouter>
  );
}
