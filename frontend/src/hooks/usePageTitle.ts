import { useEffect } from 'react';
import { useLocation } from 'react-router';
import { useTranslation } from 'react-i18next';

import { PANEL_TITLE_KEYS } from '@/routes/panelRoutes';
import { relaySection } from '@/routes/relaySections';

export function usePageTitle() {
  const { pathname, hash } = useLocation();
  const { t } = useTranslation();

  useEffect(() => {
    const key = PANEL_TITLE_KEYS[pathname];
    const name = key ? t(key) : '3X-UI';
    const title = pathname === '/relay' ? name + ' · ' + relaySection(hash).title : name;
    const host = window.location.hostname;
    document.title = host ? `${host} - ${title}` : title;
  }, [pathname, hash, t]);
}
