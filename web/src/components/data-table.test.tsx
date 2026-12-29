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

import { fireEvent, render, screen } from '@testing-library/react';
import {
  type ColumnDef,
  getCoreRowModel,
  getExpandedRowModel,
  type Row,
  type RowSelectionState,
  useReactTable,
} from '@tanstack/react-table';
import { useState } from 'react';
import { DataTable } from './data-table';
import { createSelectionColumn } from './data-table-selection-column';

type TestRow = {
  id: string;
  name: string;
  selectable?: boolean;
};

const TestColumns: ColumnDef<TestRow>[] = [
  createSelectionColumn<TestRow>(),
  {
    accessorKey: 'name',
    header: 'Name',
    meta: { headerCellClassName: 'w-44', cellClassName: 'test-cell' },
  },
];

function getTestRowProps(row: Row<TestRow>) {
  return {
    'data-testid': 'test-row',
    'data-row-name': row.original.name,
  };
}

function SelectionTable({
  rows,
  loading = false,
}: {
  rows: TestRow[];
  loading?: boolean;
}) {
  const [rowSelection, setRowSelection] = useState<RowSelectionState>({});
  const table = useReactTable({
    data: rows,
    columns: TestColumns,
    getCoreRowModel: getCoreRowModel(),
    getRowId: (row) => row.id,
    enableRowSelection: (row) => row.original.selectable !== false,
    onRowSelectionChange: setRowSelection,
    state: { rowSelection },
  });

  return (
    <DataTable
      table={table}
      columnsLength={TestColumns.length}
      loading={loading}
      getRowProps={getTestRowProps}
      applyColumnCellClassName
      applyColumnHeaderClassName
    />
  );
}

describe('DataTable selection', () => {
  it('selects all enabled rows without selecting disabled rows', () => {
    render(
      <SelectionTable
        rows={[
          { id: 'editable', name: 'Editable' },
          { id: 'disabled', name: 'Disabled', selectable: false },
        ]}
      />,
    );

    const selectAll = screen.getByRole('checkbox', { name: 'Select all' });
    const rowCheckboxes = screen.getAllByRole('checkbox', {
      name: 'Select row',
    });

    expect(selectAll).toBeEnabled();
    expect(rowCheckboxes[1]).toBeDisabled();
    expect(screen.getAllByTestId('test-row')[0]).toHaveAttribute(
      'data-row-name',
      'Editable',
    );

    fireEvent.click(selectAll);

    expect(rowCheckboxes[0]).toBeChecked();
    expect(rowCheckboxes[1]).not.toBeChecked();
    expect(selectAll).toBeChecked();
  });

  it('disables select all when no row can be selected', () => {
    render(
      <SelectionTable
        rows={[{ id: 'disabled', name: 'Disabled', selectable: false }]}
      />,
    );

    expect(screen.getByRole('checkbox', { name: 'Select all' })).toBeDisabled();
    expect(screen.getByRole('checkbox', { name: 'Select row' })).toBeDisabled();
  });

  it('renders the loading state instead of data rows', () => {
    const { container } = render(
      <SelectionTable rows={[{ id: 'editable', name: 'Editable' }]} loading />,
    );

    expect(screen.queryByText('Editable')).not.toBeInTheDocument();
    expect(container.querySelector('tbody svg')).toHaveClass('animate-spin');
  });

  it('applies header and cell metadata class names', () => {
    render(<SelectionTable rows={[{ id: 'editable', name: 'Editable' }]} />);

    expect(screen.getByRole('columnheader', { name: 'Name' })).toHaveClass(
      'w-44',
    );
    expect(screen.getByText('Editable').closest('td')).toHaveClass('test-cell');
  });

  it('preserves table layout classes and TanStack column sizes', () => {
    function SizedTable() {
      const columns: ColumnDef<TestRow>[] = [
        { accessorKey: 'name', header: 'Name', size: 50 },
      ];
      const table = useReactTable({
        data: [{ id: 'editable', name: 'Editable' }],
        columns,
        getCoreRowModel: getCoreRowModel(),
      });

      return (
        <DataTable
          table={table}
          columnsLength={columns.length}
          tableClassName="table-fixed"
          headerRowClassName="group/header"
          applyColumnSize
        />
      );
    }

    const { container } = render(<SizedTable />);
    const header = screen.getByRole('columnheader', { name: 'Name' });

    expect(container.querySelector('table')).toHaveClass('table-fixed');
    expect(header.closest('tr')).toHaveClass('group', 'group/header');
    expect(screen.getByText('Editable').closest('tr')).toHaveClass('group');
    expect(header).toHaveStyle({ width: '50px' });
    expect(screen.getByText('Editable').closest('td')).toHaveStyle({
      width: '50px',
    });
  });

  it('renders expanded subrows from the table row model', () => {
    type ExpandableRow = TestRow & { subRows?: ExpandableRow[] };

    function ExpandedTable() {
      const columns: ColumnDef<ExpandableRow>[] = [
        { accessorKey: 'name', header: 'Name' },
      ];
      const table = useReactTable({
        data: [
          {
            id: 'parent',
            name: 'Parent',
            subRows: [{ id: 'child', name: 'Child' }],
          },
        ],
        columns,
        getRowId: (row) => row.id,
        getSubRows: (row) => row.subRows,
        getCoreRowModel: getCoreRowModel(),
        getExpandedRowModel: getExpandedRowModel(),
        initialState: { expanded: { parent: true } },
      });

      return <DataTable table={table} columnsLength={columns.length} />;
    }

    render(<ExpandedTable />);

    expect(screen.getByText('Parent')).toBeInTheDocument();
    expect(screen.getByText('Child')).toBeInTheDocument();
  });
});
