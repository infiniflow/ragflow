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
  createContext,
  useCallback,
  useContext,
  useMemo,
  useState,
  type PropsWithChildren,
} from 'react';

interface DatasetSidebarCollapseContextValue {
  collapsed: boolean;
  setCollapsed: (collapsed: boolean) => void;
  toggleCollapsed: () => void;
}

const DatasetSidebarCollapseContext =
  createContext<DatasetSidebarCollapseContextValue | null>(null);

// User-controlled collapse of the dataset secondary sidebar. Shared between
// the dataset pages (which hide the sidebar) and the primary AppSidebar
// (which hosts the expand entry), so the provider sits at the root layout.
export function DatasetSidebarCollapseProvider({
  children,
}: PropsWithChildren) {
  const [collapsed, setCollapsed] = useState(false);

  const toggleCollapsed = useCallback(() => {
    setCollapsed((prev) => !prev);
  }, [setCollapsed]);

  const value = useMemo(
    () => ({ collapsed, setCollapsed, toggleCollapsed }),
    [collapsed, setCollapsed, toggleCollapsed],
  );

  return (
    <DatasetSidebarCollapseContext.Provider value={value}>
      {children}
    </DatasetSidebarCollapseContext.Provider>
  );
}

export function useDatasetSidebarCollapse() {
  const context = useContext(DatasetSidebarCollapseContext);
  if (!context) {
    throw new Error(
      'useDatasetSidebarCollapse must be used within DatasetSidebarCollapseProvider',
    );
  }
  return context;
}
