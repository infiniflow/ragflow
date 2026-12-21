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

import { AgentCategory, AgentQuery, FlowType } from '@/constants/agent';
import { IS_DESKTOP_BUILD } from '@/constants/build-target';
import { AgentTabCategory, FlowTypeConfig } from '@/constants/flow-type';
import { useCallback } from 'react';
import { useSearchParams } from 'react-router';
import { CanvasCategoryToFlowType } from '../constant';

// Desktop has no workflow canvas: Studio opens on compilation templates and an
// old/unknown workflow query falls back to the compilation tab.
const DefaultTabCategory = IS_DESKTOP_BUILD
  ? FlowTypeConfig[FlowType.Compiler].canvasCategory
  : FlowTypeConfig[FlowType.Agent].canvasCategory;

function resolveTabCategory(value: string | null): AgentTabCategory {
  if (IS_DESKTOP_BUILD && value === AgentCategory.AgentCanvas) {
    return DefaultTabCategory;
  }
  return value && CanvasCategoryToFlowType[value] !== undefined
    ? (value as AgentTabCategory)
    : DefaultTabCategory;
}

export function useAgentTab() {
  const [searchUrl, setSearchUrl] = useSearchParams();

  const activeCategory = resolveTabCategory(
    searchUrl.get(AgentQuery.CanvasCategory),
  );

  const handleTabChange = useCallback(
    (value: string | number) => {
      const nextCategory = resolveTabCategory(String(value));
      if (nextCategory === activeCategory) {
        return;
      }
      const nextParams = new URLSearchParams(searchUrl);
      nextParams.set(AgentQuery.CanvasCategory, nextCategory);
      nextParams.set('page', '1');
      setSearchUrl(nextParams, { replace: true });
    },
    [activeCategory, searchUrl, setSearchUrl],
  );

  return {
    searchUrl,
    setSearchUrl,
    activeCategory,
    activeType: CanvasCategoryToFlowType[activeCategory],
    handleTabChange,
  };
}
