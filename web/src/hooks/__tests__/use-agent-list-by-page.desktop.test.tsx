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
