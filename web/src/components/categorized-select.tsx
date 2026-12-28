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

import { ReactNode, useCallback, useMemo } from 'react';

import {
  SelectWithSearch,
  SelectWithSearchFlagOptionType,
  SelectWithSearchFlagProps,
} from './originui/select-with-search';
import { PillToggleGroup } from './pill-toggle-group';

export type CategorizedSelectCategory = {
  value: string;
  label: ReactNode;
  icon?: ReactNode;
  // Total item count shown in the tab badge. Omit to hide the badge.
  count?: number;
};

export type CategorizedSelectProps = Omit<
  SelectWithSearchFlagProps,
  | 'options'
  | 'popoverHeader'
  | 'activeGroupValue'
  | 'onLoadMore'
  | 'hasMore'
  | 'loadingMore'
> & {
  categories: CategorizedSelectCategory[];
  // The listed category. Controlled by the consumer so it can keep the
  // pagination props below in sync with the tab.
  activeCategory: string;
  onCategoryChange(category: string): void;
  // Grouped options whose group values match the category values. Keep the
  // selected value's group in the list even when it isn't the active one,
  // so its label can still be resolved.
  options?: SelectWithSearchFlagOptionType[];
  // Scroll pagination of the active category.
  onLoadMore?(category: string): void;
  hasMore?: boolean;
  loadingMore?: boolean;
};

// Stable identity for the omitted-options default: a fresh `[]` on every render
// would invalidate the downstream memos that depend on `options`.
const EmptyOptions: SelectWithSearchFlagOptionType[] = [];

export function CategorizedSelect({
  categories,
  activeCategory,
  onCategoryChange,
  options = EmptyOptions,
  onLoadMore,
  hasMore = false,
  loadingMore = false,
  ...rest
}: CategorizedSelectProps) {
  const handleLoadMore = useCallback(() => {
    onLoadMore?.(activeCategory);
  }, [onLoadMore, activeCategory]);

  const popoverHeader = useMemo(
    () => (
      <PillToggleGroup
        className="mb-3"
        options={categories.map((category) => ({
          value: category.value,
          icon: category.icon,
          label: (
            <span className="flex items-center gap-2">
              <span>{category.label}</span>
              {category.count !== undefined && (
                <span className="rounded bg-accent-primary/10 px-1.5 text-xs tabular-nums text-accent-primary">
                  {category.count}
                </span>
              )}
            </span>
          ),
        }))}
        value={activeCategory}
        onChange={onCategoryChange}
      />
    ),
    [activeCategory, categories, onCategoryChange],
  );

  return (
    <SelectWithSearch
      {...rest}
      options={options}
      popoverHeader={popoverHeader}
      activeGroupValue={activeCategory || undefined}
      onLoadMore={handleLoadMore}
      hasMore={hasMore}
      loadingMore={loadingMore}
    />
  );
}
