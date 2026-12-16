jest.mock('@/constants/build-target', () => ({
  IS_DESKTOP_BUILD: true,
}));

const mockListGroups = jest.fn();
jest.mock('@/services/compilation-template-group-service', () => ({
  __esModule: true,
  compilationTemplateGroupService: {
    listGroups: (...args: unknown[]) => mockListGroups(...args),
  },
}));
const mockListAgents = jest.fn();
jest.mock('@/services/agent-service', () => ({
  __esModule: true,
  default: {
    listAgents: (...args: unknown[]) => mockListAgents(...args),
  },
}));

import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { renderHook, waitFor } from '@testing-library/react';
import { MemoryRouter } from 'react-router';
import { AgentListItemType } from '@/interfaces/database/agent';
import { useFetchAgentListByPage } from '../use-agent-request';

const wrapper = ({ children }: { children: any }) => (
  <QueryClientProvider client={new QueryClient()}>
    <MemoryRouter>{children}</MemoryRouter>
  </QueryClientProvider>
);

describe('desktop Studio list', () => {
  it('loads compilation template groups without calling /agents', async () => {
    mockListGroups.mockResolvedValue({
      data: {
        data: {
          groups: [{ id: 'g1', name: 'Group', templates: [] }],
          total: 1,
        },
      },
    });
    const { result } = renderHook(
      () => useFetchAgentListByPage(AgentListItemType.CompilationTemplateGroup),
      { wrapper },
    );
    await waitFor(() => expect(result.current.data).toHaveLength(1));
    expect(result.current.data[0]).toEqual(
      expect.objectContaining({
        id: 'g1',
        type: AgentListItemType.CompilationTemplateGroup,
      }),
    );
    expect(mockListGroups).toHaveBeenCalled();
    expect(mockListAgents).not.toHaveBeenCalled();
  });

  it('loads user dataflow pipelines from /agents', async () => {
    mockListAgents.mockResolvedValue({
      data: {
        data: {
          canvas: [
            {
              id: 'pipe-1',
              title: 'Pipeline',
              canvas_category: 'dataflow_canvas',
            },
          ],
          total: 1,
        },
      },
    });
    const { result } = renderHook(
      () => useFetchAgentListByPage('dataflow_canvas'),
      { wrapper },
    );
    await waitFor(() => expect(result.current.data).toHaveLength(1));
    expect(result.current.data[0]).toEqual(
      expect.objectContaining({ id: 'pipe-1', title: 'Pipeline' }),
    );
    expect(mockListAgents).toHaveBeenCalled();
  });
});
