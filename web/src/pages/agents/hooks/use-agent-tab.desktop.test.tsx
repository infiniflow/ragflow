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
