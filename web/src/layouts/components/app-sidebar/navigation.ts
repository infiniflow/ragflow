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

import { AgentQuery } from '@/constants/agent';
import { IS_DESKTOP_BUILD } from '@/constants/build-target';
import { AgentListItemType } from '@/interfaces/database/agent';
import { Routes } from '@/routes';
import {
  CirclePile,
  DatabaseZap,
  LucideBotMessageSquare,
  LucideHome,
  LucideLayoutGrid,
  LucideLibraryBig,
  LucidePlug,
  LucideServer,
  LucideSparkles,
  LucideUserGroup,
  MessagesSquare,
  PackageSearch,
} from 'lucide-react';
import { useMemo, type ComponentType } from 'react';
import { useLocation } from 'react-router';
import { ContextIcon, McpIcon, ModelIcon } from './nav-icons';

// Match on path-segment boundaries, not a loose substring, so e.g.
// "/user-setting/chat-channel" does not match the "/chat" prefix.
export function matchesPath(pathname: string, candidate: string) {
  return pathname === candidate || pathname.startsWith(`${candidate}/`);
}

export enum NavItemKey {
  Home = 'home',
  Context = 'context',
  Application = 'application',
  Studio = 'studio',
  Library = 'library',
  Integrations = 'integrations',
  Team = 'team',
}

export type NavIcon = ComponentType<{ className?: string }>;

export interface NavItem {
  key: NavItemKey;
  path: string;
  search?: string;
  labelKey: string;
  icon: NavIcon;
  // Path prefixes (besides the destination itself) that keep this item
  // highlighted, e.g. detail pages living outside the list route.
  activeAliases: string[];
}

export const NavItems: NavItem[] = [
  {
    key: NavItemKey.Home,
    path: Routes.Root,
    labelKey: 'header.home',
    icon: LucideHome,
    activeAliases: [],
  },
  {
    key: NavItemKey.Context,
    path: Routes.Datasets,
    labelKey: 'sidebar.context',
    icon: ContextIcon,
    activeAliases: [Routes.DatasetBase, Routes.Memories, Routes.Memory],
  },
  {
    key: NavItemKey.Application,
    path: Routes.Chats,
    labelKey: 'sidebar.application',
    icon: LucideLayoutGrid,
    activeAliases: [Routes.Chat, Routes.Searches, Routes.Search],
  },
  ...(IS_DESKTOP_BUILD
    ? []
    : [
        {
          key: NavItemKey.Studio,
          path: Routes.Agents,
          search: `?${AgentQuery.CanvasCategory}=${AgentListItemType.CompilationTemplateGroup}`,
          labelKey: 'sidebar.studio',
          icon: LucideSparkles,
          activeAliases: [
            Routes.AgentTemplates,
            Routes.Agent,
            Routes.Pipeline,
            Routes.AgentLogPage,
            Routes.CompilationTemplatesEditNext,
          ],
        },
      ]),
  ...(IS_DESKTOP_BUILD
    ? []
    : [
        {
          key: NavItemKey.Library,
          path: Routes.Files,
          labelKey: 'sidebar.library',
          icon: LucideLibraryBig,
          activeAliases: [],
        },
        {
          key: NavItemKey.Team,
          path: Routes.Team,
          labelKey: 'sidebar.team',
          icon: LucideUserGroup,
          activeAliases: [],
        },
      ]),
];

export interface IntegrationChild {
  key: string;
  path: string;
  labelKey: string;
  icon: NavIcon;
  children?: Omit<IntegrationChild, 'children'>[];
}

export const IntegrationChildren: IntegrationChild[] = [
  {
    key: 'model',
    path: `${Routes.Integrations}${Routes.Model}`,
    labelKey: 'setting.model',
    icon: ModelIcon,
  },
  ...(IS_DESKTOP_BUILD
    ? []
    : [
        {
          key: 'data-source',
          path: `${Routes.Integrations}${Routes.DataSource}`,
          labelKey: 'setting.dataSources',
          icon: LucideServer,
        },
        {
          key: 'chat-channel',
          path: `${Routes.Integrations}${Routes.ChatChannel}`,
          labelKey: 'setting.chatChannels',
          icon: LucideBotMessageSquare,
        },
      ]),
  {
    key: 'mcp',
    path: `${Routes.Integrations}${Routes.Mcp}`,
    labelKey: 'sidebar.mcp',
    icon: McpIcon,
  },
];

export const IntegrationsNavItem = {
  key: NavItemKey.Integrations,
  labelKey: 'sidebar.integrations',
  icon: LucidePlug,
};

// Runtime guards complement the build-time IS_DESKTOP_BUILD branches above:
// they are no-ops when isDesktop is false (server UI unchanged) and filter out
// the same server-only items when a desktop backend is connected at runtime.
export function filterNavItemsForDesktop(
  items: NavItem[],
  isDesktop: boolean,
): NavItem[] {
  if (!isDesktop) return items;
  return items.filter(
    (item) =>
      item.key !== NavItemKey.Studio &&
      item.key !== NavItemKey.Library &&
      item.key !== NavItemKey.Team,
  );
}

export function filterIntegrationChildrenForDesktop(
  items: IntegrationChild[],
  isDesktop: boolean,
): IntegrationChild[] {
  if (!isDesktop) return items;
  return items.filter(
    (item) => item.key !== 'data-source' && item.key !== 'chat-channel',
  );
}

// Page-level pill tabs rendered above the list pages of a sidebar group.
export interface PageTabGroup {
  key: NavItemKey.Context | NavItemKey.Application;
  tabs: { path: string; labelKey: string; icon?: NavIcon }[];
}

export const PageTabGroups: PageTabGroup[] = [
  {
    key: NavItemKey.Context,
    tabs: [
      {
        path: Routes.Datasets,
        labelKey: 'header.dataset',
        icon: DatabaseZap,
      },
      {
        path: Routes.Memories,
        labelKey: 'header.memories',
        icon: CirclePile,
      },
    ],
  },
  {
    key: NavItemKey.Application,
    tabs: [
      {
        path: Routes.Chats,
        labelKey: 'header.chat',
        icon: MessagesSquare,
      },
      {
        path: Routes.Searches,
        labelKey: 'header.search',
        icon: PackageSearch,
      },
    ],
  },
];

export function getActiveNavItemKey(pathname: string): NavItemKey | undefined {
  const item = NavItems.find(
    (x) =>
      (x.path === Routes.Root
        ? pathname === Routes.Root
        : matchesPath(pathname, x.path)) ||
      x.activeAliases.some((alias) => matchesPath(pathname, alias)),
  );
  return item?.key;
}

export function getActiveIntegrationKey(pathname: string): string | undefined {
  return IntegrationChildren.find((x) => matchesPath(pathname, x.path))?.key;
}

export function getActivePageTab(pathname: string) {
  const group = PageTabGroups.find((g) =>
    g.tabs.some((tab) => matchesPath(pathname, tab.path)),
  );
  if (!group) {
    return undefined;
  }
  const activeTab = group.tabs.find((tab) => matchesPath(pathname, tab.path));
  return { group, activePath: activeTab?.path ?? group.tabs[0].path };
}

export function useActiveNavigation() {
  const { pathname } = useLocation();

  return useMemo(
    () => ({
      activeNavKey: getActiveNavItemKey(pathname),
      activeIntegrationKey: getActiveIntegrationKey(pathname),
      pageTab: getActivePageTab(pathname),
    }),
    [pathname],
  );
}
