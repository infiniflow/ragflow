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

interface FilesSidebarCollapseContextValue {
  collapsed: boolean;
  setCollapsed: (collapsed: boolean) => void;
  toggleCollapsed: () => void;
}

const FilesSidebarCollapseContext =
  createContext<FilesSidebarCollapseContextValue | null>(null);

// Shared by the Files layout and the primary AppSidebar, which hosts the
// expand entry while the Library secondary sidebar is hidden.
export function FilesSidebarCollapseProvider({ children }: PropsWithChildren) {
  const [collapsed, setCollapsed] = useState(false);

  const toggleCollapsed = useCallback(() => {
    setCollapsed((previous) => !previous);
  }, []);

  const value = useMemo(
    () => ({ collapsed, setCollapsed, toggleCollapsed }),
    [collapsed, toggleCollapsed],
  );

  return (
    <FilesSidebarCollapseContext.Provider value={value}>
      {children}
    </FilesSidebarCollapseContext.Provider>
  );
}

export function useFilesSidebarCollapse() {
  const context = useContext(FilesSidebarCollapseContext);
  if (!context) {
    throw new Error(
      'useFilesSidebarCollapse must be used within FilesSidebarCollapseProvider',
    );
  }
  return context;
}
