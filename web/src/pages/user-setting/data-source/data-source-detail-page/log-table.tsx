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

import { DataTableContent } from '@/components/data-table';
import { RAGFlowPagination } from '@/components/ui/ragflow-pagination';
import {
  getCoreRowModel,
  getFilteredRowModel,
  getPaginationRowModel,
  getSortedRowModel,
  useReactTable,
} from '@tanstack/react-table';
import { pick } from 'lodash';
import { useEffect, useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useNavigatePage } from '@/hooks/logic-hooks/navigate-hooks';
import { PaginatedTableLayout } from '@/components/paginated-table-layout';
import { useLogListDataSource } from '../hooks';
import { getDataSourceLogsTableColumns } from '../log-columns';

export const DataSourceLogsTable = ({
  autoRefresh,
}: {
  autoRefresh: boolean;
}) => {
  const { t } = useTranslation();
  const { data, pagination, setPagination } = useLogListDataSource(autoRefresh);
  const { navigateToDataset } = useNavigatePage();
  const [now, setNow] = useState(() => Date.now());

  useEffect(() => {
    const timer = window.setInterval(() => {
      setNow(Date.now());
    }, 1000);

    return () => window.clearInterval(timer);
  }, []);

  const currentPagination = useMemo(
    () => ({
      pageIndex: (pagination.current || 1) - 1,
      pageSize: pagination.pageSize || 10,
    }),
    [pagination],
  );

  const columns = useMemo(
    () =>
      getDataSourceLogsTableColumns({
        now,
        handleToDataSetDetail: navigateToDataset,
      }),
    [now, navigateToDataset],
  );

  const table = useReactTable({
    data: data || [],
    columns,
    manualPagination: true,
    getRowId: (log) => log.id,
    getCoreRowModel: getCoreRowModel(),
    getPaginationRowModel: getPaginationRowModel(),
    getSortedRowModel: getSortedRowModel(),
    getFilteredRowModel: getFilteredRowModel(),
    state: {
      pagination: currentPagination,
    },
    rowCount: pagination.total ?? 0,
  });

  return (
    <PaginatedTableLayout
      tableClassName="table-fixed"
      pagination={
        <RAGFlowPagination
          {...pick(pagination, 'current', 'pageSize')}
          total={pagination.total}
          onChange={(page, pageSize) => {
            setPagination({ page, pageSize });
          }}
        />
      }
    >
      <DataTableContent
        table={table}
        columnsLength={columns.length}
        bodyClassName="relative min-w-[1280px] overflow-auto"
        rowClassName="group"
        emptyContent={t('common.noData')}
        applyColumnCellClassName
        applyColumnHeaderClassName
      />
    </PaginatedTableLayout>
  );
};
