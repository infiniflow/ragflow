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
import {
  AnimatePresence,
  LazyMotion,
  domAnimation,
  useReducedMotion,
} from 'motion/react';
import * as m from 'motion/react-m';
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
    'relative h-10 justify-start gap-2.5 rounded-xl px-3 text-base',
    item.active && 'bg-bg-card text-text-primary',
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
      className={cn('overflow-y-auto px-5 pb-5 pt-1', className)}
      aria-label={navigationLabel}
    >
      <ul className="space-y-5">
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
      className={cn('relative flex w-64 shrink-0 flex-col', className)}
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

const SecondarySidebarTransition = {
  duration: 0.3,
  ease: [0.32, 0.72, 0, 1] as const,
};

const SecondarySidebarReducedMotionTransition = {
  duration: 0.15,
};

/**
 * Slides a fixed-width SecondarySidebar in and out by animating an
 * overflow-hidden shell's width, so labels never rewrap while the main pane is
 * pushed sideways.
 */
export function CollapsibleSecondarySidebar({
  collapsed,
  children,
  className,
}: {
  collapsed: boolean;
  children: ReactNode;
  className?: string;
}) {
  const reduceMotion = useReducedMotion();
  // A bounded one-shot width reveal (not scale) keeps sibling reflow and inner
  // text undistorted, per no-layout-property-animation's intrinsic reveal exception.
  const sizeAnimationProps = reduceMotion
    ? {
        initial: { opacity: 0 },
        animate: { opacity: 1 },
        exit: { opacity: 0 },
        transition: SecondarySidebarReducedMotionTransition,
      }
    : // react-doctor-disable-next-line react-doctor/no-layout-property-animation
      {
        initial: { width: 0, opacity: 0 },
        animate: { width: 'auto', opacity: 1 },
        exit: { width: 0, opacity: 0 },
        transition: SecondarySidebarTransition,
      };

  return (
    <LazyMotion features={domAnimation}>
      <AnimatePresence initial={false}>
        {!collapsed && (
          <m.div
            key="secondary-sidebar"
            {...sizeAnimationProps}
            className={cn('flex h-full shrink-0 overflow-hidden', className)}
          >
            {children}
          </m.div>
        )}
      </AnimatePresence>
    </LazyMotion>
  );
}
