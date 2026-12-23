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

import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { renderHook, waitFor } from '@testing-library/react';

jest.mock('react-router', () => ({
  useParams: () => ({ id: 'kb-1' }),
}));

jest.mock('@/services/knowledge-service', () => ({
  getArtifactsStructure: jest.fn(),
}));

import { getArtifactsStructure } from '@/services/knowledge-service';
import { useFetchDatasetStructureGraph } from '../use-knowledge-request';

const getArtifactsStructureMock = getArtifactsStructure as jest.Mock;

function makeGraph(name: string) {
  return {
    data: {
      code: 0,
      data: {
        templates: [
          {
            kind: 'graph',
            entities: [{ id: name, name, type: 'entity' }],
            relations: [],
          },
        ],
      },
    },
  };
}

describe('useFetchDatasetStructureGraph', () => {
  it('keeps the previous graph while a keyword refetch is pending', async () => {
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    });
    getArtifactsStructureMock.mockResolvedValueOnce(makeGraph('Tokyo'));
    let resolveRefetch: (value: unknown) => void = () => {};
    const pendingRefetch = new Promise((resolve) => {
      resolveRefetch = resolve;
    });
    getArtifactsStructureMock.mockReturnValueOnce(pendingRefetch);

    const wrapper = ({ children }: { children: React.ReactNode }) => (
      <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
    );

    const { result, rerender } = renderHook(
      ({ keywords }: { keywords?: string }) =>
        useFetchDatasetStructureGraph('graph', keywords),
      { wrapper, initialProps: { keywords: undefined as string | undefined } },
    );

    await waitFor(() => {
      expect(result.current.data?.templates?.[0]?.entities?.[0]?.name).toBe(
        'Tokyo',
      );
    });

    rerender({ keywords: 'Tokyo' });

    await waitFor(() => {
      expect(result.current.loading).toBe(true);
    });
    expect(result.current.data?.templates?.[0]?.entities?.[0]?.name).toBe(
      'Tokyo',
    );

    resolveRefetch(makeGraph('Cao Cao'));
    await waitFor(() => {
      expect(result.current.data?.templates?.[0]?.entities?.[0]?.name).toBe(
        'Cao Cao',
      );
    });

    queryClient.clear();
  });
});
