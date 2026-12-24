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

import { Table } from '@/components/ui/table';
import { cn } from '@/lib/utils';
import { PropsWithChildren, ReactNode } from 'react';

type PaginatedTableLayoutProps = PropsWithChildren<{
  pagination: ReactNode;
  footerLeading?: ReactNode;
  tableClassName?: string;
  // Floats above the footer, clear of its text and pagination.
  floatingBar?: ReactNode;
}>;

export function PaginatedTableLayout({
  children,
  pagination,
  footerLeading,
  tableClassName,
  floatingBar,
}: PaginatedTableLayoutProps) {
  return (
    <div className="w-full flex-1 min-h-0 flex flex-col">
      <Table
        rootClassName={cn(
          'flex-1 min-h-0',
          // Keep the table's own scrollbar clear of the floating bar's.
          floatingBar ? 'mb-10 pb-16' : 'mb-4',
        )}
        className={tableClassName}
      >
        {children}
      </Table>
      <div className="relative mt-auto shrink-0 flex items-center justify-end gap-4 pb-5">
        {footerLeading && <div className="min-w-0 flex-1">{footerLeading}</div>}
        <div className="ml-auto shrink-0">{pagination}</div>
        {floatingBar}
      </div>
    </div>
  );
}
