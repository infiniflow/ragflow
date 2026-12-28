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
import type { ComponentPropsWithoutRef, ReactNode, Ref } from 'react';
import { SettingsFormContainer } from './settings-form-container';

type SettingsFormLayoutProps = ComponentPropsWithoutRef<'section'> & {
  children: ReactNode;
  header?: ReactNode;
  actions?: ReactNode;
  scrollContainerRef?: Ref<HTMLDivElement>;
  /**
   * Width class for the inner column. Settings forms keep the default 780px
   * reading column; a workspace whose main view is a canvas passes
   * `max-w-none` so the view gets the whole width instead of a column.
   */
  contentClassName?: string;
};

export function SettingsFormLayout({
  children,
  header,
  actions,
  scrollContainerRef,
  contentClassName,
  className,
  ...props
}: SettingsFormLayoutProps) {
  return (
    <section
      className={cn(
        'flex min-h-0 w-full min-w-0 flex-1 flex-col overflow-hidden pt-5',
        className,
      )}
      {...props}
    >
      {header && (
        <SettingsFormContainer className={cn('shrink-0', contentClassName)}>
          {header}
        </SettingsFormContainer>
      )}
      {/* The scroll container spans the full width so its scrollbar sits at the
          container's right edge; the content column keeps its max-width inside.
          Reserving the gutter on both edges keeps that column centred on the
          same axis as the header and footer, which sit outside the scroll area. */}
      <div
        ref={scrollContainerRef}
        className="min-h-0 w-full flex-1 overflow-y-auto scrollbar-auto [scrollbar-gutter:stable_both-edges]"
      >
        <SettingsFormContainer
          className={cn('flex min-h-full flex-col', contentClassName)}
        >
          {children}
        </SettingsFormContainer>
      </div>
      {actions && (
        <SettingsFormContainer className={contentClassName}>
          <footer className="flex w-full shrink-0 items-center justify-end gap-3 py-5 text-right">
            {actions}
          </footer>
        </SettingsFormContainer>
      )}
    </section>
  );
}
