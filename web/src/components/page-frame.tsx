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
import { PropsWithChildren } from 'react';

type PageFrameProps = PropsWithChildren<{
  className?: string;
}>;

/**
 * Full-bleed content surface: the pane sits directly on the app background
 * (no gutter, radius, border or shadow) so main content reads as a desktop
 * window next to the panel-coloured sidebars rather than a card floating on
 * a grey canvas.
 */
export function PageFrame({ children, className }: PageFrameProps) {
  return (
    <div className="page-frame h-full bg-bg-base">
      <article
        className={cn(
          'flex h-full min-h-0 flex-col overflow-hidden',
          className,
        )}
      >
        {children}
      </article>
    </div>
  );
}
