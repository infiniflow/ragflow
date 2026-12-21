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
  SidebarCollapseProvider,
  useSidebarCollapse,
} from './use-sidebar-collapse';

const SidebarCollapsedStorageKey = 'ragflow-sidebar-collapsed';

function Wrapper({ children }: PropsWithChildren) {
  return <SidebarCollapseProvider>{children}</SidebarCollapseProvider>;
}

describe('useSidebarCollapse', () => {
  beforeEach(() => {
    localStorage.clear();
  });

  it('defaults to expanded', () => {
    const { result } = renderHook(() => useSidebarCollapse(), {
      wrapper: Wrapper,
    });

    expect(result.current.collapsed).toBe(false);
  });

  it('toggles and persists the collapsed flag', () => {
    const { result } = renderHook(() => useSidebarCollapse(), {
      wrapper: Wrapper,
    });

    act(() => result.current.toggleCollapsed());

    expect(result.current.collapsed).toBe(true);
    expect(localStorage.getItem(SidebarCollapsedStorageKey)).toBe('true');
  });

  it('restores the persisted collapsed flag', () => {
    localStorage.setItem(SidebarCollapsedStorageKey, 'true');

    const { result } = renderHook(() => useSidebarCollapse(), {
      wrapper: Wrapper,
    });

    expect(result.current.collapsed).toBe(true);
  });

  it('throws outside the provider', () => {
    const consoleSpy = jest
      .spyOn(console, 'error')
      .mockImplementation(() => {});

    expect(() => renderHook(() => useSidebarCollapse())).toThrow(
      'useSidebarCollapse must be used within SidebarCollapseProvider',
    );

    consoleSpy.mockRestore();
  });
});
