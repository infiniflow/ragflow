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

import { PageFrame } from '@/components/page-frame';
import { Separator } from '@/components/ui/separator';
import { cn } from '@/lib/utils';
import { PropsWithChildren, ReactNode } from 'react';

type SidebarPageFrameProps = PropsWithChildren<{
  sidebar?: ReactNode;
  closeButton?: ReactNode;
  containerClassName?: string;
  panelClassName?: string;
  contentPanelClassName?: string;
  className?: string;
  frameClassName?: string;
}>;

export function SidebarPageFrame({
  sidebar,
  closeButton,
  containerClassName,
  panelClassName,
  contentPanelClassName,
  className,
  frameClassName,
  children,
}: SidebarPageFrameProps) {
  return (
    <div
      className={cn(
        'size-full p-2.5 [&>.page-frame]:pr-0 [&>.page-frame]:pb-0',
        className,
      )}
    >
      <PageFrame className={cn('relative', frameClassName)}>
        {closeButton}
        <div
          className={cn(
            'mx-auto min-h-0 min-w-0 w-full max-w-5xl flex-1',
            sidebar
              ? 'grid grid-cols-[4rem_1px_minmax(0,1fr)] gap-x-[clamp(0.5rem,2.5vw,2.5rem)] md:grid-cols-[16rem_1px_minmax(0,1fr)]'
              : 'flex',
            containerClassName,
          )}
        >
          {sidebar && (
            <div
              className={cn(
                'flex min-h-0 min-w-0 flex-col pb-6 pl-4 pt-16 md:pl-8',
                panelClassName,
              )}
            >
              {sidebar}
            </div>
          )}
          {sidebar && (
            <Separator
              orientation="vertical"
              className="w-[0.5px] bg-border-button"
            />
          )}
          <div
            className={cn(
              'flex min-h-0 min-w-0 flex-1 overflow-hidden pb-6 pr-4 pt-16 md:pr-8',
              panelClassName,
              contentPanelClassName,
            )}
          >
            {children}
          </div>
        </div>
      </PageFrame>
    </div>
  );
}
