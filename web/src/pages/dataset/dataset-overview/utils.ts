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

import { LogTabs } from './dataset-common';
import { IFileLogList, IOverviewTotal } from './interface';

const ActiveLogStatuses = new Set([
  'UNSTART',
  'RUNNING',
  'SCHEDULE',
  '0',
  '1',
  '5',
]);

export const DatasetOverviewKeys = {
  summary: (datasetId?: string) =>
    ['datasetOverview', datasetId, 'summary'] as const,
  logs: (
    datasetId: string | undefined,
    page: number | undefined,
    pageSize: number | undefined,
    searchString: string,
    active: (typeof LogTabs)[keyof typeof LogTabs],
    filterValue: Record<string, unknown>,
  ) =>
    [
      'datasetOverview',
      datasetId,
      'logs',
      page,
      pageSize,
      searchString,
      active,
      filterValue,
    ] as const,
};

export const buildDatasetOverviewStats = (summary?: IOverviewTotal) => ({
  totalFiles: summary?.doc_num ?? 0,
  downloads: {
    value: summary?.download_status?.running_count ?? 0,
    success: summary?.download_status?.done_count ?? 0,
    failed: summary?.download_status?.fail_count ?? 0,
  },
  processing: {
    value: summary?.status.running_count ?? 0,
    success: summary?.status.done_count ?? 0,
    failed: summary?.status.fail_count ?? 0,
  },
});

export const hasActiveIngestionLogs = (logs?: IFileLogList) =>
  logs?.logs.some((log) => ActiveLogStatuses.has(log.operation_status)) ??
  false;
