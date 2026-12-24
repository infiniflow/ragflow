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

import { Card } from '@/components/ui/card';
import { cn } from '@/lib/utils';
import type { ComponentPropsWithoutRef } from 'react';

export function ListPageCard({
  className,
  ...props
}: ComponentPropsWithoutRef<typeof Card>) {
  return (
    <div className="size-full min-h-0 min-w-0 py-2.5 pr-2.5">
      <Card
        className={cn(
          'flex size-full min-h-0 min-w-0 flex-col overflow-hidden rounded-2xl border border-border-default bg-bg-base shadow-none',
          className,
        )}
        {...props}
      />
    </div>
  );
}
