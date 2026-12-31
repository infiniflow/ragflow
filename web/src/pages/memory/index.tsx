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

import { PageFrame } from '@/components/page-frame';
import { CollapsibleSecondarySidebar } from '@/components/secondary-sidebar';
import Spotlight from '@/components/spotlight';
import { useMemorySidebarCollapse } from '@/hooks/use-memory-sidebar-collapse';
import { useSidebarCollapse } from '@/layouts/components/app-sidebar/use-sidebar-collapse';
import { useCallback, useEffect } from 'react';
import { Outlet } from 'react-router';
import { MemorySidebar } from './sidebar';

export default function MemoryLayout() {
  const { collapsed, setCollapsed } = useMemorySidebarCollapse();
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
    <section className="flex h-full w-full flex-col">
      <div className="flex min-h-0 flex-1">
        <CollapsibleSecondarySidebar collapsed={collapsed}>
          <MemorySidebar
            onCollapse={collapseSidebars}
            onMenuSelect={collapsePrimarySidebar}
          />
        </CollapsibleSecondarySidebar>
        <div className="relative min-h-0 min-w-0 flex-1 pt-2.5">
          <PageFrame className="overflow-hidden">
            <Spotlight />
            <Outlet />
          </PageFrame>
        </div>
      </div>
    </section>
  );
}
