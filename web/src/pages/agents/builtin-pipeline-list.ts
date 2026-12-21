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

import { AgentCategory } from '@/constants/agent';
import { useFetchBuiltinPipelines } from '@/hooks/use-agent-request';
import {
  AgentListItemType,
  IBuiltinPipeline,
  IBuiltinPipelineListItem,
} from '@/interfaces/database/agent';
import { useMemo } from 'react';

// Built-in pipelines are parsing methods, so they appear only in the Pipeline
// tab alongside user-owned dataflow canvases.
export function shouldShowBuiltinForCategory(canvasCategory: string): boolean {
  return canvasCategory === AgentCategory.DataflowCanvas;
}

// Filters built-in pipelines by a case-insensitive keyword over title and
// description. An empty/whitespace/undefined keyword returns the list
// unchanged.
export function filterBuiltinByKeyword(
  items: IBuiltinPipeline[],
  keywords?: string,
): IBuiltinPipeline[] {
  if (!keywords || keywords.trim() === '') {
    return items;
  }
  const kw = keywords.trim().toLowerCase();
  return items.filter((item) => {
    const title = (item.title ?? '').toLowerCase();
    const description = (item.description ?? '').toLowerCase();
    return title.includes(kw) || description.includes(kw);
  });
}

// Normalises a built-in pipeline catalog entry into the list-item shape the
// agents list renders, tagging it as a read-only built-in dataflow canvas.
export function toBuiltinListItem(
  item: IBuiltinPipeline,
): IBuiltinPipelineListItem {
  return {
    ...item,
    canvas_category: AgentCategory.DataflowCanvas,
    type: AgentListItemType.BuiltinPipeline,
    builtin: true,
  };
}

// Shared hook that resolves the filtered, rendered built-in pipeline items for
// the given category view and search keyword. Both the section and the
// agents-list empty-state decision call this with the same arguments; React
// Query dedupes the underlying catalog request by key, so the request fires
// once.
export function useBuiltinItems(
  canvasCategory: string,
  searchString?: string,
): { items: IBuiltinPipelineListItem[]; loading: boolean; isError: boolean } {
  const { data: builtinData, loading, isError } = useFetchBuiltinPipelines();
  const items = useMemo(() => {
    if (!shouldShowBuiltinForCategory(canvasCategory)) {
      return [];
    }
    return filterBuiltinByKeyword(builtinData?.canvas ?? [], searchString).map(
      toBuiltinListItem,
    );
  }, [canvasCategory, builtinData, searchString]);
  return { items, loading, isError };
}

export type AgentsEmptyState = 'content' | 'search-empty' | 'loading' | 'empty';

// Decides what the agents list should render when there are no user-owned
// canvases. The decision must account for *filtered* built-in pipeline matches,
// not merely whether the built-in section is *eligible* for the current
// category (a category-eligibility boolean would wrongly keep the empty
// CardContainer mounted on a zero-result search). `builtinVisible` and
// `builtinLoading` describe the eligible built-in catalog; `listLoading`
// describes the user-owned list.
export function resolveAgentsEmptyState(params: {
  dataLength: number;
  builtinItemsLength: number;
  searchString?: string;
  listLoading: boolean;
  builtinVisible: boolean;
  builtinLoading: boolean;
}): AgentsEmptyState {
  const hasContent = params.dataLength > 0 || params.builtinItemsLength > 0;

  // While the user-owned list is still loading, render nothing.
  if (params.listLoading) {
    return 'loading';
  }

  // Keep the container mounted while the eligible built-in catalog is still
  // loading, so we don't briefly flash an empty card before its items arrive
  // (matches the prior behaviour of showing the bare container during load).
  if (params.builtinVisible && params.builtinLoading && !hasContent) {
    return 'content';
  }

  if (hasContent) {
    return 'content';
  }

  if (params.searchString) {
    return 'search-empty';
  }

  return 'empty';
}
