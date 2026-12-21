/*
 *  Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
 *
 *  Licensed under the Apache License, Version 2.0 (the "License");
 *  you may not use this file except in compliance with the License.
 *  You may obtain a copy of the License at
 *
 *      http://www.apache.org/licenses/LICENSE-2.0
 *
 *  Unless required by applicable law or agreed to in writing, software
 *  distributed under the License is distributed on an "AS IS" BASIS,
 *  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 *  See the License for the specific language governing permissions and
 *  limitations under the License.
 */

import {
  SecondarySidebar,
  SecondarySidebarMenu,
} from '@/components/secondary-sidebar';
import { useDetailSidebarNavigation } from '@/hooks/logic-hooks/navigate-hooks';
import { useSearchSidebarCollapse } from '@/hooks/use-search-sidebar-collapse';
import { useSidebarCollapse } from '@/layouts/components/app-sidebar/use-sidebar-collapse';
import { Routes } from '@/routes';
import { LucideSearch, LucideSettings } from 'lucide-react';
import { useCallback, useMemo } from 'react';
import { useTranslation } from 'react-i18next';

enum SearchMenuKey {
  Search = 'search',
  Settings = 'settings',
}

type SearchSidebarProps = {
  title: string;
  settingsActive: boolean;
  onShowSearch: () => void;
  onShowSettings: () => void;
};

export function SearchSidebar({
  title,
  settingsActive,
  onShowSearch,
  onShowSettings,
}: SearchSidebarProps) {
  const { t } = useTranslation();
  const { onBack } = useDetailSidebarNavigation(Routes.Searches);
  const { setCollapsed } = useSearchSidebarCollapse();
  const { setCollapsed: setPrimarySidebarCollapsed } = useSidebarCollapse();

  const collapseSidebars = useCallback(() => {
    setCollapsed(true);
    setPrimarySidebarCollapsed(true);
  }, [setCollapsed, setPrimarySidebarCollapsed]);

  const collapsePrimarySidebar = useCallback(() => {
    setPrimarySidebarCollapsed(true);
  }, [setPrimarySidebarCollapsed]);

  const handleShowSearch = useCallback(() => {
    onShowSearch();
    collapsePrimarySidebar();
  }, [collapsePrimarySidebar, onShowSearch]);

  const handleShowSettings = useCallback(() => {
    onShowSettings();
    collapsePrimarySidebar();
  }, [collapsePrimarySidebar, onShowSettings]);

  const items = useMemo(
    () => [
      {
        key: SearchMenuKey.Search,
        icon: <LucideSearch className="size-4 shrink-0" />,
        label: t('common.search'),
        active: !settingsActive,
        onSelect: handleShowSearch,
        testId: `search-menu-${SearchMenuKey.Search}`,
      },
      {
        key: SearchMenuKey.Settings,
        icon: <LucideSettings className="size-4 shrink-0" />,
        label: t('common.configuration'),
        active: settingsActive,
        onSelect: handleShowSettings,
        testId: `search-menu-${SearchMenuKey.Settings}`,
      },
    ],
    [handleShowSearch, handleShowSettings, settingsActive, t],
  );

  return (
    <SecondarySidebar
      title={title}
      onBack={onBack}
      onCollapse={collapseSidebars}
      data-testid="search-detail-sidebar"
    >
      <SecondarySidebarMenu items={items} navigationLabel={title} />
    </SecondarySidebar>
  );
}
