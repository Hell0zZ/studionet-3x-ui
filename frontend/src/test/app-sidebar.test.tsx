import { act, fireEvent, screen } from '@testing-library/react';
import i18next from 'i18next';
import { MemoryRouter, useLocation } from 'react-router';
import { afterAll, afterEach, beforeAll, describe, expect, test, vi } from 'vitest';

import RelayPage from '@/pages/relay/RelayPage';
import AppSidebar from '@/layouts/AppSidebar';
import zhCN from '../../../internal/web/translation/zh-CN.json';
import { renderWithProviders } from './test-utils';

vi.mock('@/api/queries/useAllSettings', () => ({
  useAllSettings: () => ({ allSetting: {} }),
}));

afterEach(() => {
  localStorage.clear();
});

function LocationProbe() {
  const { pathname, hash } = useLocation();
  return <output>{pathname + hash}</output>;
}

// rc-menu registers its items in a microtask after render; settle it inside act().
async function renderSidebar(initialEntry = '/') {
  const view = renderWithProviders(
    <MemoryRouter initialEntries={[initialEntry]}>
      <AppSidebar />
      <LocationProbe />
    </MemoryRouter>,
  );
  await act(async () => {});
  return view;
}

test('keeps the sidebar expanded after pinning it from the header and restores the choice', async () => {
  const first = await renderSidebar();
  const sidebar = first.container.querySelector('.ant-layout-sider');
  const sidebarRoot = first.container.querySelector('.ant-sidebar');

  expect(sidebar?.classList.contains('ant-layout-sider-collapsed')).toBe(true);

  fireEvent.mouseEnter(sidebarRoot!);

  const pinButton = screen.getByRole('button', { name: 'Pin sidebar' });
  expect(pinButton.closest('.brand-actions')).not.toBeNull();

  fireEvent.click(pinButton);
  fireEvent.mouseLeave(sidebarRoot!);

  expect(sidebar?.classList.contains('ant-layout-sider-collapsed')).toBe(false);
  expect(sidebarRoot?.getAttribute('style')).toContain('--sider-rail: 220px');
  expect(localStorage.getItem('sidebar-pinned')).toBe('true');

  first.unmount();

  const second = await renderSidebar();
  const restoredSidebar = second.container.querySelector('.ant-layout-sider');
  const restoredSidebarRoot = second.container.querySelector('.ant-sidebar');

  expect(restoredSidebar?.classList.contains('ant-layout-sider-collapsed')).toBe(false);
  expect(restoredSidebarRoot?.getAttribute('style')).toContain('--sider-rail: 220px');
  expect(screen.getByRole('button', { name: 'Pin sidebar' })).not.toBeNull();
});

test('returns to the compact rail after unpinning', async () => {
  const view = await renderSidebar();
  const sidebar = view.container.querySelector('.ant-layout-sider');
  const sidebarRoot = view.container.querySelector('.ant-sidebar');

  fireEvent.mouseEnter(sidebarRoot!);
  fireEvent.click(screen.getByRole('button', { name: 'Pin sidebar' }));
  fireEvent.click(screen.getByRole('button', { name: 'Pin sidebar' }));
  fireEvent.mouseLeave(sidebarRoot!);

  expect(sidebar?.classList.contains('ant-layout-sider-collapsed')).toBe(true);
  expect(sidebarRoot?.getAttribute('style')).toContain('--sider-rail: 72px');
  expect(localStorage.getItem('sidebar-pinned')).toBe('false');
});

test('labels the palette shortcut with the modifier the platform actually uses', async () => {
  const view = await renderSidebar();
  const chip = view.container.querySelector('.sidebar-command-kbd');
  expect(chip?.textContent).toBe('CtrlK');
});

describe('relay submenu', () => {
  beforeAll(async () => {
    i18next.addResourceBundle('zh-CN', 'translation', zhCN);
    await i18next.changeLanguage('zh-CN');
  });

  afterAll(async () => {
    await i18next.changeLanguage('en-US');
  });

  test.each(['/', '/relay'])('opens by default and can be toggled on %s', async (route) => {
    await renderSidebar(route);
    const sidebar = screen.getByRole('complementary');
    if (route === '/') fireEvent.mouseEnter(sidebar);

    const relay = screen.getByRole('menuitem', { name: '一键中转', expanded: true });
    fireEvent.click(relay);
    expect(relay.getAttribute('aria-expanded')).toBe('false');
    fireEvent.click(relay);
    expect(relay.getAttribute('aria-expanded')).toBe('true');
    fireEvent.mouseLeave(sidebar);
  });

  test('respects an explicitly unpinned sidebar on the relay page', async () => {
    localStorage.setItem('sidebar-pinned', 'false');
    await renderSidebar('/relay');
    const sidebar = screen.getByRole('complementary');
    fireEvent.mouseEnter(sidebar);
    expect(screen.getByRole('button', { name: '固定侧边栏', pressed: false })).toBeTruthy();
    fireEvent.mouseLeave(sidebar);
    expect(screen.queryByRole('button', { name: '固定侧边栏' })).toBeNull();
    expect(localStorage.getItem('sidebar-pinned')).toBe('false');
  });

  test('selects creation on /relay and follows each submenu link and hash', async () => {
    const { container } = await renderSidebar('/relay');
    const selected = () => container.querySelector('.ant-menu-item-selected')?.textContent;
    expect(selected()).toBe('新建中转');

    for (const [name, path] of [
      ['节点管理', '/relay#nodes'],
      ['订阅管理', '/relay#subscription'],
      ['新建中转', '/relay#create'],
    ]) {
      fireEvent.click(screen.getByRole('menuitem', { name }));
      await screen.findByText(path);
      expect(selected()).toBe(name);
    }
  });
});

test('relay route mounts the official sidebar and themed panel shell', async () => {
  localStorage.setItem('theme-mode', 'dark');
  const { container } = renderWithProviders(
    <MemoryRouter initialEntries={['/relay']}>
      <RelayPage />
    </MemoryRouter>,
  );
  await act(async () => {});
  expect(container.querySelector('.relay-shell.is-dark .ant-sidebar.sidebar-pinned')).toBeTruthy();
  expect(container.querySelector('.content-shell .content-area .relay-page')).toBeTruthy();
});
