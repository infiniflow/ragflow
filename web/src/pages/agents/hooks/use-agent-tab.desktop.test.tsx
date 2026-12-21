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

jest.mock('@/constants/build-target', () => ({
  IS_DESKTOP_BUILD: true,
}));

import { AgentListItemType } from '@/interfaces/database/agent';
import { renderHook } from '@testing-library/react';
import { MemoryRouter } from 'react-router';
import { useAgentTab } from './use-agent-tab';

function wrapper(initialEntry: string) {
  return function Wrapper({ children }: { children: any }) {
    return (
      <MemoryRouter initialEntries={[initialEntry]}>{children}</MemoryRouter>
    );
  };
}

describe('desktop Studio tab', () => {
  it('defaults to compilation templates instead of workflow', () => {
    const { result } = renderHook(() => useAgentTab(), {
      wrapper: wrapper('/agents'),
    });
    expect(result.current.activeCategory).toBe(
      AgentListItemType.CompilationTemplateGroup,
    );
  });

  it('maps a workflow query from an old link back to compilation templates', () => {
    const { result } = renderHook(() => useAgentTab(), {
      wrapper: wrapper('/agents?canvas_category=agent_canvas'),
    });
    expect(result.current.activeCategory).toBe(
      AgentListItemType.CompilationTemplateGroup,
    );
  });
});
