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
  FilterCollection,
  FilterValue,
} from '@/components/list-filter-bar/interface';
import { pruneFilterValue } from '@/components/list-filter-bar/utils';
import storage from '@/utils/authorization-util';
import { ChangeEventHandler, useCallback, useEffect, useState } from 'react';
import { z } from 'zod';
import { useGetPaginationWithRouter } from './logic-hooks';

const DocumentListStateSchema = z.object({
  searchString: z.string(),
  filterValue: z.record(
    z.union([z.array(z.string()), z.record(z.array(z.string()))]),
  ),
});
type DocumentListState = z.infer<typeof DocumentListStateSchema>;
const EmptyState: DocumentListState = { searchString: '', filterValue: {} };

/** Invalid or inaccessible session storage must not prevent opening a dataset. */
function readState(key: string): DocumentListState {
  if (!key) return EmptyState;
  try {
    return DocumentListStateSchema.parse(
      JSON.parse(sessionStorage.getItem(key) ?? 'null'),
    );
  } catch {
    return EmptyState;
  }
}

/** Restore user/dataset preferences synchronously so the first query uses them. */
export function useDocumentListState(datasetId: string) {
  const user = storage.getUserInfoObject()?.email ?? '';
  // Without a known user, state is kept in memory only.
  const key = user ? `RAGFlowDocumentList:${user}:${datasetId}` : '';
  const [saved, setSaved] = useState(() => {
    const value = readState(key);
    return {
      datasetId,
      key,
      value,
      initialSearch: { value: value.searchString },
    };
  });
  // Reset during render so the next dataset's first request uses its own state.
  if (saved.datasetId !== datasetId || saved.key !== key) {
    const value = readState(key);
    setSaved({
      datasetId,
      key,
      value,
      initialSearch: { value: value.searchString },
    });
  }
  const state = saved.value;
  useEffect(() => {
    if (!saved.key) return;
    try {
      sessionStorage.setItem(saved.key, JSON.stringify(saved.value));
    } catch {
      // Storage can be disabled or full; the list still works in memory.
    }
  }, [saved]);
  const { setPagination } = useGetPaginationWithRouter();

  const handleInputChange: ChangeEventHandler<HTMLInputElement> = useCallback(
    (event) => {
      const searchString = event.target.value;
      setSaved((previous) => ({
        ...previous,
        value: { ...previous.value, searchString },
      }));
      setPagination({ page: 1 });
    },
    [setPagination],
  );
  const handleFilterSubmit = useCallback(
    (filterValue: FilterValue) => {
      setSaved((previous) => ({
        ...previous,
        value: { ...previous.value, filterValue },
      }));
      setPagination({ page: 1 });
    },
    [setPagination],
  );
  const checkValue = useCallback(
    (filters: FilterCollection[], filtersLoaded: boolean) => {
      if (!filtersLoaded) return;
      setSaved((previous) => {
        const filterValue = pruneFilterValue(
          previous.value.filterValue,
          filters,
          filtersLoaded,
        );
        return filterValue === previous.value.filterValue
          ? previous
          : { ...previous, value: { ...previous.value, filterValue } };
      });
    },
    [],
  );

  return {
    ...state,
    initialSearch: saved.initialSearch,
    handleInputChange,
    handleFilterSubmit,
    checkValue,
  };
}
