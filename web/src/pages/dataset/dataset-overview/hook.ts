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

import { useHandleFilterSubmit } from '@/components/list-filter-bar/use-handle-filter-submit';
import {
  useGetPaginationWithRouter,
  useHandleSearchChange,
} from '@/hooks/logic-hooks';
import {
  getKnowledgeBasicInfo,
  listDataPipelineLogDocument,
} from '@/services/knowledge-service';
import { useQuery } from '@tanstack/react-query';
import { useCallback } from 'react';
import { useParams, useSearchParams } from 'react-router';
import { LogTabs } from './dataset-common';
import { IFileLogList, IOverviewTotal } from './interface';
import { DatasetOverviewKeys, hasActiveIngestionLogs } from './utils';

const PollIntervalMs = 5000;
const EmptyOverviewSummary: IOverviewTotal = {
  doc_num: 0,
  chunk_num: 0,
  token_num: 0,
  status: {
    unstart_count: 0,
    running_count: 0,
    cancel_count: 0,
    done_count: 0,
    fail_count: 0,
  },
};

const useFetchOverviewTotal = () => {
  const [searchParams] = useSearchParams();
  const { id } = useParams();
  const knowledgeBaseId = searchParams.get('id') || id;
  const { data } = useQuery<IOverviewTotal>({
    queryKey: DatasetOverviewKeys.summary(knowledgeBaseId),
    enabled: !!knowledgeBaseId,
    refetchInterval: PollIntervalMs,
    queryFn: async () => {
      const { data: res = {} } = await getKnowledgeBasicInfo(
        knowledgeBaseId || '',
      );
      return res.data || EmptyOverviewSummary;
    },
  });
  return { data };
};

const useFetchFileLogList = () => {
  const [searchParams, setSearchParams] = useSearchParams();
  const { searchString, handleInputChange } = useHandleSearchChange();
  const { pagination, setPagination } = useGetPaginationWithRouter();
  const { filterValue, setFilterValue, handleFilterSubmit } =
    useHandleFilterSubmit();
  const { id } = useParams();
  const type = searchParams.get('type');
  const active =
    type === LogTabs.DATASET_LOGS || type === LogTabs.DATASOURCE_LOGS
      ? type
      : LogTabs.FILE_LOGS;
  const setActive = useCallback(
    (tab: LogTabs) => {
      if (tab === active) return;
      const params = new URLSearchParams(searchParams);
      params.set('type', tab);
      params.set('page', '1');
      setSearchParams(params);
    },
    [active, searchParams, setSearchParams],
  );
  const knowledgeBaseId = searchParams.get('id') || id;
  const isDataSourceLogs = active === LogTabs.DATASOURCE_LOGS;
  const { data } = useQuery<IFileLogList>({
    queryKey: DatasetOverviewKeys.logs(
      knowledgeBaseId,
      pagination.current,
      pagination.pageSize,
      searchString,
      active,
      filterValue,
    ),
    placeholderData: (previousData) => {
      if (previousData === undefined) {
        return { logs: [], total: 0 };
      }
      return previousData;
    },
    enabled: !!knowledgeBaseId && !isDataSourceLogs,
    refetchInterval: (query) =>
      hasActiveIngestionLogs(query.state.data) ? PollIntervalMs : false,
    queryFn: async () => {
      const { data: res = {} } = await listDataPipelineLogDocument(
        knowledgeBaseId || '',
        {
          page: pagination.current,
          page_size: pagination.pageSize,
          keywords: searchString,
          log_type: active,
          ...filterValue,
        },
      );
      return res.data || { logs: [], total: 0 };
    },
  });
  const onInputChange: React.ChangeEventHandler<HTMLInputElement> = useCallback(
    (e) => {
      setPagination({ page: 1 });
      handleInputChange(e);
    },
    [handleInputChange, setPagination],
  );
  return {
    data,
    searchString,
    handleInputChange: onInputChange,
    pagination: { ...pagination, total: data?.total ?? 0 },
    setPagination,
    active,
    setActive,
    filterValue,
    setFilterValue,
    handleFilterSubmit,
  };
};

export { useFetchFileLogList, useFetchOverviewTotal };
