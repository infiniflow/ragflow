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
  flexRender,
  type Row,
  type Table as TanStackTable,
} from '@tanstack/react-table';
import type { HTMLAttributes, ReactNode } from 'react';
import { TableEmpty, TableSkeleton } from './table-skeleton';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from './ui/table';

type DataTableRowProps = HTMLAttributes<HTMLTableRowElement> & {
  [key: `data-${string}`]: string | number | boolean | undefined;
};

type DataTableContentProps<TData> = {
  table: TanStackTable<TData>;
  columnsLength: number;
  headerRowClassName?: string;
  bodyClassName?: string;
  rowClassName?: string;
  emptyContent?: ReactNode;
  loading?: boolean;
  applyColumnCellClassName?: boolean;
  applyColumnHeaderClassName?: boolean;
  applyColumnSize?: boolean;
  getRowProps?: (row: Row<TData>) => DataTableRowProps;
};

type DataTableProps<TData> = DataTableContentProps<TData> & {
  rootClassName?: string;
  tableClassName?: string;
};

export function DataTableContent<TData>({
  table,
  columnsLength,
  headerRowClassName,
  bodyClassName,
  rowClassName,
  emptyContent,
  loading,
  applyColumnCellClassName,
  applyColumnHeaderClassName,
  applyColumnSize,
  getRowProps,
}: DataTableContentProps<TData>) {
  const rows = table.getRowModel().rows;

  return (
    <>
      <TableHeader>
        {table.getHeaderGroups().map((headerGroup) => (
          <TableRow
            key={headerGroup.id}
            className={cn('group', headerRowClassName)}
          >
            {headerGroup.headers.map((header) => (
              <TableHead
                key={header.id}
                className={
                  applyColumnHeaderClassName
                    ? header.column.columnDef.meta?.headerCellClassName
                    : undefined
                }
                style={
                  applyColumnSize ? { width: header.getSize() } : undefined
                }
              >
                {header.isPlaceholder
                  ? null
                  : flexRender(
                      header.column.columnDef.header,
                      header.getContext(),
                    )}
              </TableHead>
            ))}
          </TableRow>
        ))}
      </TableHeader>
      <TableBody className={bodyClassName}>
        {loading ? (
          <TableSkeleton columnsLength={columnsLength} />
        ) : rows.length ? (
          rows.map((row) => {
            const { className: customRowClassName, ...rowProps } =
              getRowProps?.(row) ?? {};

            return (
              <TableRow
                {...rowProps}
                key={row.id}
                data-state={row.getIsSelected() && 'selected'}
                className={cn('group', rowClassName, customRowClassName)}
              >
                {row.getVisibleCells().map((cell) => (
                  <TableCell
                    key={cell.id}
                    className={
                      applyColumnCellClassName
                        ? cell.column.columnDef.meta?.cellClassName
                        : undefined
                    }
                    style={
                      applyColumnSize
                        ? { width: cell.column.getSize() }
                        : undefined
                    }
                  >
                    {flexRender(cell.column.columnDef.cell, cell.getContext())}
                  </TableCell>
                ))}
              </TableRow>
            );
          })
        ) : emptyContent === undefined ? (
          <TableEmpty columnsLength={columnsLength} />
        ) : (
          <TableRow>
            <TableCell colSpan={columnsLength} className="h-24 text-center">
              {emptyContent}
            </TableCell>
          </TableRow>
        )}
      </TableBody>
    </>
  );
}

export function DataTable<TData>({
  rootClassName,
  tableClassName,
  ...contentProps
}: DataTableProps<TData>) {
  return (
    <Table rootClassName={rootClassName} className={tableClassName}>
      <DataTableContent {...contentProps} />
    </Table>
  );
}
