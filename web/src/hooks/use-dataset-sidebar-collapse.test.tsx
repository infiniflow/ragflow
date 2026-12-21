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

import { act, renderHook } from '@testing-library/react';
import { type PropsWithChildren } from 'react';
import {
  DatasetSidebarCollapseProvider,
  useDatasetSidebarCollapse,
} from './use-dataset-sidebar-collapse';

function Wrapper({ children }: PropsWithChildren) {
  return (
    <DatasetSidebarCollapseProvider>{children}</DatasetSidebarCollapseProvider>
  );
}

describe('useDatasetSidebarCollapse', () => {
  it('defaults to expanded', () => {
    const { result } = renderHook(() => useDatasetSidebarCollapse(), {
      wrapper: Wrapper,
    });

    expect(result.current.collapsed).toBe(false);
  });

  it('toggles the collapsed flag', () => {
    const { result } = renderHook(() => useDatasetSidebarCollapse(), {
      wrapper: Wrapper,
    });

    act(() => result.current.toggleCollapsed());
    expect(result.current.collapsed).toBe(true);

    act(() => result.current.toggleCollapsed());
    expect(result.current.collapsed).toBe(false);
  });

  it('throws outside the provider', () => {
    const consoleSpy = jest
      .spyOn(console, 'error')
      .mockImplementation(() => {});

    expect(() => renderHook(() => useDatasetSidebarCollapse())).toThrow(
      'useDatasetSidebarCollapse must be used within DatasetSidebarCollapseProvider',
    );

    consoleSpy.mockRestore();
  });
});
