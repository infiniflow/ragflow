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

import { Button } from '@/components/ui/button';
import { RAGFlowTooltip } from '@/components/ui/tooltip';
import { useVisibleIntegrationChildren } from '@/ee/hooks/use-visible-integration-children';
import { useFeatureFlags } from '@/hooks/use-system-request';
import { cn } from '@/lib/utils';
import { LucideChevronDown } from 'lucide-react';
import { useCallback, useMemo, useState, type PropsWithChildren } from 'react';
import { useTranslation } from 'react-i18next';
import { useLocation } from 'react-router';
import {
  IntegrationChildren,
  IntegrationsNavItem,
  matchesPath,
  NavItem,
  NavIcon,
  useActiveNavigation,
} from './navigation';
import { useSidebarCollapse } from './use-sidebar-collapse';

function NavItemTooltip({
  children,
  collapsed,
  label,
}: PropsWithChildren<{ collapsed: boolean; label: string }>) {
  if (!collapsed) {
    return children;
  }

  return (
    <RAGFlowTooltip asChild tooltip={label}>
      {children}
    </RAGFlowTooltip>
  );
}

export function NavItemLink({ item }: { item: NavItem }) {
  const { t } = useTranslation();
  const { activeNavKey } = useActiveNavigation();
  const { collapsed } = useSidebarCollapse();
  const isActive = activeNavKey === item.key;
  const Icon = item.icon;

  return (
    <NavItemTooltip collapsed={collapsed} label={t(item.labelKey)}>
      <Button
        asLink
        to={`${item.path}${item.search ?? ''}`}
        block={!collapsed}
        variant="ghost"
        aria-label={t(item.labelKey)}
        aria-current={isActive ? 'page' : undefined}
        className={cn(
          'h-10 justify-start gap-1 rounded-xl p-0 text-base',
          collapsed
            ? 'size-10 justify-center p-0'
            : 'max-md:size-10 max-md:justify-center max-md:p-0',
          isActive && 'bg-bg-card text-text-primary',
        )}
      >
        <span className="flex size-10 shrink-0 items-center justify-center">
          <Icon className="size-5 shrink-0 stroke-[1.5]" />
        </span>
        <span className={cn('hidden truncate', !collapsed && 'md:inline')}>
          {t(item.labelKey)}
        </span>
      </Button>
    </NavItemTooltip>
  );
}

export type NavGroupChild = {
  key: string;
  path: string;
  labelKey: string;
  icon?: NavIcon;
};

type CollapsibleNavGroupProps = {
  id: string;
  labelKey: string;
  icon: NavIcon;
  items: NavGroupChild[];
};

export function CollapsibleNavGroup({
  id,
  labelKey,
  icon: Icon,
  items,
}: CollapsibleNavGroupProps) {
  const { t } = useTranslation();
  const { pathname } = useLocation();
  const { collapsed } = useSidebarCollapse();
  const activeChildKey = items.find((child) =>
    matchesPath(pathname, child.path),
  )?.key;
  const [expanded, setExpanded] = useState(Boolean(activeChildKey));
  const [previousActiveChildKey, setPreviousActiveChildKey] =
    useState(activeChildKey);

  // Follow navigation into a child page even when the user collapsed the group before.
  // Synchronize during render to avoid committing the stale collapsed state first.
  if (activeChildKey !== previousActiveChildKey) {
    setPreviousActiveChildKey(activeChildKey);
    if (activeChildKey) {
      setExpanded(true);
    }
  }

  const toggleExpanded = useCallback(() => {
    setExpanded((prev) => !prev);
  }, []);

  const isActive = Boolean(activeChildKey);

  if (items.length === 0) {
    return null;
  }

  return (
    <div>
      <NavItemTooltip collapsed={collapsed} label={t(labelKey)}>
        <Button
          block={!collapsed}
          variant="ghost"
          aria-label={t(labelKey)}
          aria-expanded={expanded}
          aria-controls={id}
          onClick={toggleExpanded}
          className={cn(
            'h-10 justify-start gap-1 rounded-xl p-0 text-base',
            collapsed
              ? 'size-10 justify-center p-0'
              : 'max-md:size-10 max-md:justify-center max-md:p-0',
            isActive && 'text-text-primary',
          )}
        >
          <span className="flex size-10 shrink-0 items-center justify-center">
            <Icon className="size-5 shrink-0 stroke-[1.5]" />
          </span>
          <span
            className={cn(
              'hidden flex-1 truncate text-start',
              !collapsed && 'md:inline',
            )}
          >
            {t(labelKey)}
          </span>
          <LucideChevronDown
            className={cn(
              'hidden size-4 shrink-0 transition-transform md:me-3',
              !collapsed && 'md:block',
              expanded && 'rotate-180',
            )}
          />
        </Button>
      </NavItemTooltip>

      {expanded && (
        <ul
          id={id}
          className={cn(
            'mt-1 flex flex-col gap-1 transition-[padding-inline-start] duration-300 ease-in-out',
            collapsed
              ? 'items-center md:ps-0'
              : 'max-md:items-center md:ps-2.5',
          )}
        >
          {items.map((child) => {
            const isChildActive = activeChildKey === child.key;
            const ChildIcon = child.icon;
            return (
              <li key={child.key}>
                <NavItemTooltip collapsed={collapsed} label={t(child.labelKey)}>
                  <Button
                    asLink
                    to={child.path}
                    block={!collapsed}
                    variant="ghost"
                    aria-label={t(child.labelKey)}
                    aria-current={isChildActive ? 'page' : undefined}
                    className={cn(
                      'h-9 justify-start gap-2.5 rounded-xl px-3 text-sm',
                      collapsed
                        ? 'size-10 justify-center p-0'
                        : 'max-md:size-10 max-md:justify-center max-md:p-0',
                      isChildActive && 'bg-bg-card text-text-primary',
                    )}
                  >
                    {ChildIcon && <ChildIcon className="size-5 shrink-0" />}
                    <span
                      className={cn(
                        'hidden truncate',
                        !collapsed && 'md:inline',
                      )}
                    >
                      {t(child.labelKey)}
                    </span>
                  </Button>
                </NavItemTooltip>
              </li>
            );
          })}
        </ul>
      )}
    </div>
  );
}

export function IntegrationsNavGroup() {
  const { chatChannelsEnabled, dataSourceSyncEnabled } = useFeatureFlags();
  const enabledChildren = useMemo(
    () =>
      IntegrationChildren.filter((item) => {
        if (item.key === 'data-source') return dataSourceSyncEnabled;
        if (item.key === 'chat-channel') return chatChannelsEnabled;
        return true;
      }),
    [chatChannelsEnabled, dataSourceSyncEnabled],
  );
  const integrationChildren = useVisibleIntegrationChildren(enabledChildren);

  return (
    <CollapsibleNavGroup
      id="integrations-nav-children"
      labelKey={IntegrationsNavItem.labelKey}
      icon={IntegrationsNavItem.icon}
      items={integrationChildren}
    />
  );
}

// Enterprise: integration children use an EE/OSS hook for role-based visibility.
