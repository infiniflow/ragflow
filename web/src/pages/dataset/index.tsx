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

import { useDatasetSidebarCollapse } from '@/hooks/use-dataset-sidebar-collapse';
import { useFetchKnowledgeBaseConfiguration } from '@/hooks/use-knowledge-request';
import {
  ModelResourceAccessUserIdContext,
  ModelResourceTenantIdContext,
} from '@/hooks/use-llm-request';
import { useSidebarCollapse } from '@/layouts/components/app-sidebar/use-sidebar-collapse';
import { cn } from '@/lib/utils';
import { ResourceTenantIdContext } from '@/pages/agent/context';
import { KnowledgeBaseProvider } from '@/pages/dataset/contexts/knowledge-base-context';
import { Routes } from '@/routes';
import { useCallback, useEffect } from 'react';

import { Outlet, useMatch } from 'react-router';
import { DatasetSidebar } from './sidebar';

export default function DatasetWrapper() {
  const { data, loading } = useFetchKnowledgeBaseConfiguration();
  const { collapsed, setCollapsed } = useDatasetSidebarCollapse();
  const { setCollapsed: setPrimarySidebarCollapsed } = useSidebarCollapse();
  const isCompilation = Boolean(
    useMatch(`${Routes.DatasetBase}${Routes.Compilation}/:id`),
  );

  useEffect(() => {
    setCollapsed(false);
  }, [setCollapsed]);

  useEffect(() => {
    if (isCompilation) {
      setPrimarySidebarCollapsed(true);
    }
  }, [isCompilation, setPrimarySidebarCollapsed]);

  const collapsePrimarySidebar = useCallback(() => {
    setPrimarySidebarCollapsed(true);
  }, [setPrimarySidebarCollapsed]);

  // Hiding the dataset sidebar also collapses the primary sidebar. Expanding
  // it back (from the primary sidebar header) leaves the primary as-is.
  const collapseSidebars = useCallback(() => {
    setCollapsed(true);
    collapsePrimarySidebar();
  }, [setCollapsed, collapsePrimarySidebar]);

  return (
    <ModelResourceTenantIdContext.Provider value={data?.tenant_id}>
      <ModelResourceAccessUserIdContext.Provider value={data?.user_id || null}>
        <ResourceTenantIdContext.Provider value={data?.tenant_id ?? ''}>
          <KnowledgeBaseProvider knowledgeBase={data} loading={loading}>
            <article
              className={cn(
                'grid size-full grid-rows-1',
                collapsed
                  ? 'grid-cols-[minmax(0,1fr)]'
                  : 'grid-cols-[auto_minmax(0,1fr)]',
              )}
            >
              {!collapsed && (
                <DatasetSidebar
                  dataset={data}
                  onCollapse={collapseSidebars}
                  onMenuSelect={collapsePrimarySidebar}
                />
              )}

              <div
                className={cn('min-h-0 min-w-0', !isCompilation && 'pt-2.5')}
              >
                <Outlet />
              </div>
            </article>
          </KnowledgeBaseProvider>
        </ResourceTenantIdContext.Provider>
      </ModelResourceAccessUserIdContext.Provider>
    </ModelResourceTenantIdContext.Provider>
  );
}
