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
import { useFetchDataOnMount } from './use-fetch-data';

const mockSetGraphInfo = jest.fn();
const mockRefetch = jest.fn();
const mockUseFetchAgent = jest.fn();
const mockUseParams = jest.fn();

jest.mock('@/hooks/use-agent-request', () => ({
  useFetchAgent: () => mockUseFetchAgent(),
}));

jest.mock('./use-set-graph', () => ({
  useSetGraphInfo: () => mockSetGraphInfo,
}));

jest.mock('react-router', () => ({
  useParams: () => mockUseParams(),
}));

jest.mock('../utils/dsl-bridge', () => ({
  dslToGraph: (dsl: { graph?: { nodes: unknown[]; edges: unknown[] } }) => ({
    nodes: dsl.graph?.nodes ?? [],
    edges: dsl.graph?.edges ?? [],
  }),
}));

describe('useFetchDataOnMount', () => {
  beforeEach(() => {
    mockSetGraphInfo.mockClear();
    mockRefetch.mockClear();
    mockUseParams.mockReturnValue({});
  });

  it('does not apply an empty graph while agent detail has no dsl', () => {
    mockUseFetchAgent.mockReturnValue({
      loading: true,
      data: {},
      refetch: mockRefetch,
    });

    renderHook(() => useFetchDataOnMount());

    expect(mockSetGraphInfo).not.toHaveBeenCalled();
  });

  it('applies the fetched dsl once it is present', () => {
    mockUseFetchAgent.mockReturnValue({
      loading: false,
      data: {
        id: 'agent-1',
        dsl: { graph: { nodes: [{ id: 'begin:0' }], edges: [] } },
      },
      refetch: mockRefetch,
    });

    renderHook(() => useFetchDataOnMount());

    expect(mockSetGraphInfo).toHaveBeenCalledWith({
      nodes: [{ id: 'begin:0' }],
      edges: [],
      canvasBackground: { mode: 'default' },
    });
  });

  it('does not clear a loaded canvas when later detail snapshots omit dsl', () => {
    mockUseFetchAgent.mockReturnValue({
      loading: false,
      data: {
        id: 'agent-1',
        dsl: { graph: { nodes: [{ id: 'begin:0' }], edges: [] } },
      },
      refetch: mockRefetch,
    });

    const { rerender } = renderHook(() => useFetchDataOnMount());

    mockUseFetchAgent.mockReturnValue({
      loading: false,
      data: {},
      refetch: mockRefetch,
    });

    act(() => {
      rerender();
    });

    expect(mockSetGraphInfo).toHaveBeenCalledTimes(1);
  });

  it('clears the previous canvas before loading a different agent', () => {
    mockUseParams.mockReturnValue({ id: 'agent-1' });
    mockUseFetchAgent.mockReturnValue({
      loading: false,
      data: {
        id: 'agent-1',
        dsl: { graph: { nodes: [{ id: 'old' }], edges: [] } },
      },
      refetch: mockRefetch,
    });

    const { rerender } = renderHook(() => useFetchDataOnMount());

    mockUseParams.mockReturnValue({ id: 'agent-2' });
    mockUseFetchAgent.mockReturnValue({
      loading: true,
      data: {},
      refetch: mockRefetch,
    });
    rerender();

    expect(mockSetGraphInfo).toHaveBeenLastCalledWith({
      nodes: [],
      edges: [],
      replaceCanvasBackground: true,
    });
  });
});
