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

import { FilterButton } from '@/components/list-filter-bar';
import { useFeatureFlags } from '@/hooks/use-system-request';
import {
  CheckboxFormMultipleProps,
  FilterPopover,
} from '@/components/list-filter-bar/filter-popover';
import { SearchInput } from '@/components/ui/input';
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { ChangeEventHandler, useMemo } from 'react';
import { useTranslation } from 'react-i18next';
import { LogTabs } from './dataset-common';

interface IProps {
  searchString?: string;
  onSearchChange?: ChangeEventHandler<HTMLInputElement>;
  active?: (typeof LogTabs)[keyof typeof LogTabs];
  setActive?: (active: (typeof LogTabs)[keyof typeof LogTabs]) => void;
}
const DatasetFilter = (
  props: IProps & Omit<CheckboxFormMultipleProps, 'setOpen'>,
) => {
  const {
    searchString,
    onSearchChange,
    value,
    onChange,
    filters,
    onOpenChange,
    active = LogTabs.FILE_LOGS,
    setActive,
  } = props;
  const { t } = useTranslation();
  const { loading: featureLoading, dataSourceSyncEnabled } = useFeatureFlags();
  const handleTabChange = (value: string) => {
    setActive?.(value as (typeof LogTabs)[keyof typeof LogTabs]);
  };
  const filterCount = useMemo(() => {
    return typeof value === 'object' && value !== null
      ? Object.values(value).reduce((pre, cur) => {
          if (Array.isArray(cur)) {
            return pre + cur.length;
          }
          if (typeof cur === 'object') {
            return (
              pre +
              Object.values(cur).reduce((pre, cur) => {
                return pre + (cur?.length || 0);
              }, 0)
            );
          }
          return pre;
        }, 0)
      : 0;
  }, [value]);
  return (
    <div className="flex items-center justify-between mb-4 shrink-0">
      <div>
        <Tabs value={active} onValueChange={handleTabChange}>
          <TabsList>
            <TabsTrigger value={LogTabs.FILE_LOGS}>
              {t('knowledgeDetails.fileLogs')}
            </TabsTrigger>
            <TabsTrigger value={LogTabs.DATASET_LOGS}>
              {t('knowledgeDetails.datasetLogs')}
            </TabsTrigger>
            {!featureLoading && dataSourceSyncEnabled && (
              <TabsTrigger value={LogTabs.DATASOURCE_LOGS}>
                {t('knowledgeDetails.datasourceLogs')}
              </TabsTrigger>
            )}
          </TabsList>
        </Tabs>
      </div>

      {active !== LogTabs.DATASOURCE_LOGS && (
        <div className="flex items-center gap-4">
          <FilterPopover
            value={value}
            onChange={onChange}
            filters={filters}
            onOpenChange={onOpenChange}
          >
            <FilterButton count={filterCount}></FilterButton>
          </FilterPopover>

          <SearchInput
            value={searchString}
            onChange={onSearchChange}
            className="w-32"
          ></SearchInput>
        </div>
      )}
    </div>
  );
};

export { DatasetFilter };
