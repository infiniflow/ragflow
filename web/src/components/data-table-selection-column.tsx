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

import {
  SelectAllCheckbox,
  SelectRowCheckbox,
} from '@/components/ui/selection-checkbox';
import type { ColumnDef } from '@tanstack/react-table';

export function createSelectionColumn<TData>(): ColumnDef<TData> {
  return {
    id: 'select',
    header: ({ table }) => {
      const canSelectAnyRow = table
        .getRowModel()
        .rows.some((row) => row.getCanSelect());
      const isAllSelected = table.getIsAllPageRowsSelected();
      const isSomeSelected = table.getIsSomePageRowsSelected();
      const handleCheckedChange = () => {
        table.toggleAllPageRowsSelected(!isAllSelected && !isSomeSelected);
      };

      return (
        <SelectAllCheckbox
          visible={isAllSelected || isSomeSelected}
          checked={isAllSelected || (isSomeSelected && 'indeterminate')}
          onCheckedChange={handleCheckedChange}
          aria-label="Select all"
          disabled={!canSelectAnyRow}
        />
      );
    },
    cell: ({ row, table }) => {
      const isSelectionActive =
        table.getIsAllPageRowsSelected() || table.getIsSomePageRowsSelected();
      const handleCheckedChange = (checked: boolean | 'indeterminate') => {
        row.toggleSelected(!!checked);
      };

      return (
        <SelectRowCheckbox
          selectionActive={isSelectionActive}
          checked={row.getIsSelected()}
          onCheckedChange={handleCheckedChange}
          aria-label="Select row"
          disabled={!row.getCanSelect()}
        />
      );
    },
    enableSorting: false,
    enableHiding: false,
  };
}
