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

import type { ListUsersParams } from '@/interfaces/request/admin';
import { listUsers } from '@/services/admin-service';
import { hashKey, keepPreviousData, useQuery } from '@tanstack/react-query';
import { useDebounceFn } from 'ahooks';
import { useState } from 'react';

export const AdminUserKeys = {
  all: () => ['admin/listUsers'] as const,
  page: (params: ListUsersParams) => [...AdminUserKeys.all(), params] as const,
};

const DefaultOrder = { order: 'create_time', sort: 'desc' } as const;

export function useAdminUsers() {
  const [params, setParams] = useState<ListUsersParams>({
    page: 1,
    page_size: 10,
    ...DefaultOrder,
  });

  const query = useQuery({
    queryKey: AdminUserKeys.page(params),
    queryFn: async () => {
      const { data } = await listUsers(params);
      if (data.code !== 0) throw new Error(data.message);
      return data;
    },
    retry: false,
    placeholderData: keepPreviousData,
  });

  // Keep the count when a page fails to load, but only for the same filters.
  const { page: _page, page_size: _pageSize, ...filters } = params;
  const filterKey = hashKey([filters]);
  const [lastCount, setLastCount] = useState({ filterKey, total: 0 });
  if (
    query.data &&
    !query.isPlaceholderData &&
    (lastCount.filterKey !== filterKey || lastCount.total !== query.data.total)
  ) {
    setLastCount({ filterKey, total: query.data.total });
  }
  const total =
    query.data?.total ??
    (lastCount.filterKey === filterKey ? lastCount.total : 0);
  // A mutation can remove the last match on this page. Only use a
  // settled response for this request when correcting the page.
  const lastPage = Math.max(1, Math.ceil(total / params.page_size));
  if (
    query.isSuccess &&
    !query.isFetching &&
    !query.isPlaceholderData &&
    params.page > lastPage
  ) {
    setParams({ ...params, page: lastPage });
  }

  function changePage(page: number, pageSize: number) {
    setParams((current) => ({ ...current, page, page_size: pageSize }));
  }

  function changeFilters(
    filters: Omit<Partial<ListUsersParams>, 'page' | 'page_size'>,
  ) {
    setParams((current) => ({ ...current, ...filters, page: 1 }));
  }

  const { run: search } = useDebounceFn(
    (value: string) => {
      changeFilters({ keyword: value.trim() || undefined });
    },
    { wait: 300 },
  );

  function resetFilters() {
    changeFilters({ status: undefined, ...DefaultOrder });
  }

  return {
    params,
    total,
    changePage,
    changeFilters,
    resetFilters,
    search,
    users: query.isPlaceholderData ? undefined : query.data?.data,
    isLoading: query.isFetching,
    isError: query.isError,
  };
}
