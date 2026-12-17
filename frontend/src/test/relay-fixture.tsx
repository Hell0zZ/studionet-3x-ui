import { MemoryRouter } from 'react-router';
import { RelayContent } from '@/pages/relay/RelayPage';

export function RelayPage({ path = '/relay' }: { path?: string }) {
  return (
    <MemoryRouter initialEntries={[path]}>
      <RelayContent />
    </MemoryRouter>
  );
}
