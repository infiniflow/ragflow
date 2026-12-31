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
  FilterType,
} from '@/components/list-filter-bar/interface';
import { useTranslate } from '@/hooks/common-hooks';
import { useGetDocumentFilter } from '@/hooks/use-document-request';
import { formatDate } from '@/utils/date';
import { RunningStatus } from '@/constants/knowledge';
import { buildPermissionFilterCollection } from '@/ee/utils/permission-filter';
import { useMemo } from 'react';
import { useTranslation } from 'react-i18next';

export const EMPTY_METADATA_FIELD = 'empty_metadata';

/** Expose catalog readiness alongside options so empty results remain distinguishable from loading. */
export function useSelectDatasetFilters() {
  const { t } = useTranslate('knowledgeDetails');
  const { t: translate } = useTranslation();
  const { filter, filterLoaded, onOpenChange } = useGetDocumentFilter();
  const permissionFilters = useMemo(
    () =>
      buildPermissionFilterCollection(
        { permission: filter.permission },
        translate,
      ),
    [filter.permission, translate],
  );

  const fileTypes = useMemo(() => {
    if (filter.suffix) {
      return Object.keys(filter.suffix).map((x) => ({
        id: x,
        label: x.toUpperCase(),
        count: filter.suffix[x],
      }));
    }
  }, [filter.suffix]);
  const fileStatus = useMemo(() => {
    let list = [] as FilterType[];
    if (filter.run_status) {
      list = Object.keys(filter.run_status).map((x) => ({
        id: x,
        label: t(
          x === RunningStatus.QUEUED
            ? 'runningStatusQueued'
            : `runningStatus${x}`,
        ),
        count: filter.run_status[x],
      }));
    }
    if (filter.metadata) {
      const emptyMetadata = filter.metadata?.empty_metadata;
      if (emptyMetadata) {
        list.push({
          id: EMPTY_METADATA_FIELD,
          label: t('emptyMetadata'),
          count: emptyMetadata.true,
        });
      }
    }
    return list;
  }, [filter.run_status, filter.metadata, t]);
  const metaDataList = useMemo(() => {
    if (filter.metadata) {
      const list = Object.keys(filter.metadata)
        ?.filter((m) => m !== EMPTY_METADATA_FIELD)
        ?.map((x) => {
          return {
            id: x.toString(),
            field: x.toString(),
            label: x.toString(),
            list: Object.keys(filter.metadata[x]).map((y) => ({
              id: y.toString(),
              field: y.toString(),
              label: /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}$/.test(y)
                ? formatDate(y)
                : y.toString(),
              value: [y],
              count: filter.metadata[x][y],
            })),
            count: Object.keys(filter.metadata[x]).reduce(
              (acc, cur) => acc + filter.metadata[x][cur],
              0,
            ),
          };
        });
      return list;
    }
  }, [filter.metadata]);

  const filters: FilterCollection[] = useMemo(() => {
    return [
      { field: 'type', label: t('fileType'), list: fileTypes },
      { field: 'run', label: t('status'), list: fileStatus },
      {
        field: 'metadata',
        label: t('metadataField'),
        canSearch: true,
        list: metaDataList,
      },
      ...permissionFilters,
    ] as FilterCollection[];
  }, [fileStatus, fileTypes, metaDataList, permissionFilters, t]);

  const filterGroup = {
    [t('systemAttribute')]: ['type', 'run', 'permission'],
    // [t('metadataField')]: ['metadata'],
  };
  return { filters, filterLoaded, onOpenChange, filterGroup };
}

/*
 * Enterprise modifications - keep on sync from open-source ragflow.
 * - Format ISO metadata datetime labels for display in this dataset-only hook;
 *   the shared filter component has no enterprise overlay for value formatting.
 */
