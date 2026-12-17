import { ApiOutlined, PlusOutlined, UnorderedListOutlined } from '@ant-design/icons';

const create = { path: '/relay#create', title: '新建中转', icon: PlusOutlined } as const;

export const RELAY_SECTIONS = [
  { path: '/relay#nodes', title: '节点管理', icon: UnorderedListOutlined },
  { path: '/relay#subscription', title: '订阅管理', icon: ApiOutlined },
  create,
] as const;

// Bookmarks to the original /relay URL still open the creation form.
export function relaySection(hash: string) {
  return RELAY_SECTIONS.find((s) => s.path === '/relay' + hash) ?? create;
}
