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

import { eeDataSourceKeys } from '@/ee/pages/user-setting/data-source/ee-extensions';
import {
  DataSourceCategory,
  DataSourceCategoryGroups,
  DataSourceKey,
} from './constant';

export const getAvailableDataSourceKeys = (): DataSourceKey[] =>
  [...Object.values(DataSourceKey), ...eeDataSourceKeys] as DataSourceKey[];

export const getCategorizedDataSourceKeys = (
  availableKeys: DataSourceKey[] = getAvailableDataSourceKeys(),
) => {
  const registeredKeys = new Set(
    DataSourceCategoryGroups.flatMap((group) => group.sources),
  );
  const availableKeySet = new Set(availableKeys);
  const groups = DataSourceCategoryGroups.map((group) => ({
    category: group.category,
    sources: group.sources.filter((source) => availableKeySet.has(source)),
  })).filter((group) => group.sources.length > 0);
  const otherSources = availableKeys.filter((key) => !registeredKeys.has(key));

  if (otherSources.length > 0) {
    groups.push({ category: DataSourceCategory.Other, sources: otherSources });
  }

  return groups;
};
