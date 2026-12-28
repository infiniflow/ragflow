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

import { cn } from '@/lib/utils';
import type { ComponentPropsWithoutRef, ReactNode } from 'react';
import type { LinkProps, To } from 'react-router';
import { SecondarySidebarHeader } from './sidebar-header';
import { Button } from './ui/button';

type SecondarySidebarMenuItemBase = {
  key: string;
  icon: ReactNode;
  label: ReactNode;
  active: boolean;
  testId?: string;
};

export type SecondarySidebarMenuItem = SecondarySidebarMenuItemBase &
  (
    | { to: To; state?: LinkProps['state']; onSelect?: () => void }
    | { to?: never; state?: never; onSelect: () => void }
  );

type SecondarySidebarMenuProps = {
  items: SecondarySidebarMenuItem[];
  navigationLabel: string;
  className?: string;
};

function SecondarySidebarMenuButton({
  item,
}: {
  item: SecondarySidebarMenuItem;
}) {
  const className = cn(
    'relative h-8 justify-start gap-2 rounded-lg px-2 text-[12.5px] font-medium',
    item.active
      ? 'bg-accent-primary/10 text-accent-primary'
      : 'text-text-secondary',
  );
  const content = (
    <>
      {item.icon}
      <span className="min-w-0 truncate">{item.label}</span>
    </>
  );

  if (item.to !== undefined) {
    return (
      <Button
        asLink
        block
        variant="ghost"
        to={item.to}
        state={item.state}
        aria-current={item.active ? 'page' : undefined}
        className={className}
        onClick={item.onSelect}
        data-testid={item.testId}
      >
        {content}
      </Button>
    );
  }

  return (
    <Button
      type="button"
      block
      variant="ghost"
      aria-pressed={item.active}
      className={className}
      onClick={item.onSelect}
      data-testid={item.testId}
    >
      {content}
    </Button>
  );
}

export function SecondarySidebarMenu({
  items,
  navigationLabel,
  className,
}: SecondarySidebarMenuProps) {
  return (
    <nav
      className={cn('overflow-y-auto px-3 pb-3 pt-1', className)}
      aria-label={navigationLabel}
    >
      <ul className="space-y-0.5">
        {items.map((item) => (
          <li key={item.key}>
            <SecondarySidebarMenuButton item={item} />
          </li>
        ))}
      </ul>
    </nav>
  );
}

type SecondarySidebarProps = ComponentPropsWithoutRef<'aside'> & {
  title?: string;
  onBack?: () => void;
  onCollapse?: () => void;
};

export function SecondarySidebar({
  title,
  onBack,
  onCollapse,
  className,
  children,
  ...props
}: SecondarySidebarProps) {
  return (
    <aside
      className={cn(
        'relative flex w-[254px] shrink-0 flex-col border-r border-border-button bg-bg-list',
        className,
      )}
      {...props}
    >
      {title !== undefined && (
        <SecondarySidebarHeader
          title={title}
          onBack={onBack}
          onCollapse={onCollapse}
        />
      )}
      {children}
    </aside>
  );
}
