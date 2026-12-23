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

import { useAgentSidebarCollapse } from '@/hooks/use-agent-sidebar-collapse';
import { useSidebarCollapse } from '@/layouts/components/app-sidebar/use-sidebar-collapse';
import { cn } from '@/lib/utils';
import { useCallback, useEffect } from 'react';
import { Outlet } from 'react-router';
import { useFetchDataOnMount } from './hooks/use-fetch-data';
import { AgentSidebar } from './sidebar';

export default function AgentLayout() {
  const { flowDetail } = useFetchDataOnMount();
  const { collapsed, setCollapsed } = useAgentSidebarCollapse();
  const { setCollapsed: setPrimarySidebarCollapsed } = useSidebarCollapse();

  useEffect(() => {
    setCollapsed(false);
  }, [setCollapsed]);

  const collapsePrimarySidebar = useCallback(() => {
    setPrimarySidebarCollapsed(true);
  }, [setPrimarySidebarCollapsed]);

  const collapseSidebars = useCallback(() => {
    setCollapsed(true);
    collapsePrimarySidebar();
  }, [collapsePrimarySidebar, setCollapsed]);

  return (
    <article
      className={cn(
        'grid size-full grid-rows-1',
        collapsed
          ? 'grid-cols-[minmax(0,1fr)]'
          : 'grid-cols-[auto_minmax(0,1fr)]',
      )}
    >
      {!collapsed && (
        <AgentSidebar
          title={flowDetail.title ?? ''}
          onCollapse={collapseSidebars}
          onMenuSelect={collapsePrimarySidebar}
        />
      )}
      <div className="min-h-0 min-w-0 pt-2.5">
        <Outlet />
      </div>
    </article>
  );
}
