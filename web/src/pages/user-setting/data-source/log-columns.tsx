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

import { DataSourceLogExtraColumns } from '@/ee/pages/user-setting/data-source/log-columns';
import FileStatusBadge from '@/components/file-status-badge';
import { RAGFlowAvatar } from '@/components/ragflow-avatar';
import { RunningStatusMap } from '@/constants/knowledge';
import { RunningStatus } from '@/pages/dataset/dataset/constant';
import { formatDate } from '@/utils/date';
import { ColumnDef } from '@tanstack/react-table';
import { t } from 'i18next';
import { IDataSourceLog } from './interface';
import { getSummary } from './log-summary';

// The data source sync log table is shared by the data source detail page and
// the dataset logs page. The dataset page already scopes every row to one
// knowledge base, so it renders the table without the dataset column.
export const getDataSourceLogsTableColumns = ({
  now,
  showDatasetColumn = true,
  getSourceName,
  handleToDataSetDetail,
}: {
  now: number;
  showDatasetColumn?: boolean;
  getSourceName?: (connectorId: string) => string | undefined;
  handleToDataSetDetail?: (id: string) => () => void;
}): ColumnDef<IDataSourceLog>[] => {
  const columns: ColumnDef<IDataSourceLog>[] = [
    {
      accessorKey: 'update_time',
      header: t('setting.timeStarted'),
      meta: { headerCellClassName: 'w-44' },
      cell: ({ row }) => {
        const time = row.original.update_time ?? row.original.update_date;
        return (
          <div className="flex items-center gap-2 text-text-primary">
            {time ? formatDate(time) : '-'}
          </div>
        );
      },
    },
    {
      accessorKey: 'status',
      header: t('knowledgeDetails.status'),
      meta: { headerCellClassName: 'w-28' },
      cell: ({ row }) => (
        <FileStatusBadge
          status={row.original.status as RunningStatus}
          name={RunningStatusMap[row.original.status as RunningStatus]}
          className="!w-20"
        />
      ),
    },
  ];

  if (getSourceName) {
    columns.push({
      id: 'connector_name',
      header: t('knowledgeDetails.datasourceLogs'),
      meta: { headerCellClassName: 'w-40' },
      cell: ({ row }) => (
        <div className="text-text-primary truncate">
          {getSourceName?.(row.original.connector_id) ||
            row.original.connector_id ||
            '-'}
        </div>
      ),
    });
  }

  if (showDatasetColumn) {
    columns.push({
      accessorKey: 'kb_name',
      header: t('knowledgeDetails.dataset'),
      meta: { headerCellClassName: 'w-1/4' },
      cell: ({ row }) => (
        <div
          className="flex items-center gap-2 text-text-primary cursor-pointer"
          onClick={handleToDataSetDetail?.(row.original.kb_id)}
        >
          <RAGFlowAvatar
            avatar={row.original.avatar}
            name={row.original.kb_name}
            className="size-4"
          />
          <span className="truncate">{row.original.kb_name}</span>
        </div>
      ),
    });
  }

  columns.push(
    {
      accessorKey: 'task_type',
      header: 'Task Type',
      meta: { headerCellClassName: 'w-28' },
      cell: ({ row }) => row.original.task_type || 'sync',
    },
    {
      id: 'summary',
      header: 'Summary',
      cell: ({ row }) => (
        <div className="max-w-[32rem] whitespace-normal break-words text-text-primary">
          {getSummary(row.original, now)}
        </div>
      ),
    },
  );

  return [...columns, ...DataSourceLogExtraColumns];
};
