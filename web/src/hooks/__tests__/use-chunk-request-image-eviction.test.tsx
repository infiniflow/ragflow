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

import { useDocumentImageUrl } from '@/components/image';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, renderHook, waitFor } from '@testing-library/react';
import { useCreateChunk } from '../use-chunk-request';

const mockSetChunk = jest.fn();
const mockGetChunk = jest.fn();

jest.mock('@/services/knowledge-service', () => ({
  __esModule: true,
  default: {
    setChunk: (...args: unknown[]) => mockSetChunk(...args),
    getChunk: (...args: unknown[]) => mockGetChunk(...args),
  },
}));

// route-hook reads react-router's search params, which jsdom has no router for.
jest.mock('@/hooks/route-hook', () => ({
  useGetKnowledgeSearchParams: () => ({
    type: '',
    documentId: 'doc-1',
    knowledgeId: 'kb-1',
  }),
}));

// The list hook asks the enterprise seam whether the box is an id lookup. This
// test is about the image cache, so the seam answers "text search".
jest.mock('@/ee/hooks/use-chunk-id-query', () => ({
  useChunkIdQuery: () => undefined,
}));

// route-hook (imported by the hook chain) pulls in the app shell — routes
// constructs a browser router at module scope, which jsdom cannot survive.
jest.mock('@/routes', () => ({ Routes: {} }));

function createWrapper() {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  // `any` on purpose: files with jest.mock go through esbuild-jest's babel
  // pass, which cannot strip imported bindings used as type annotations.
  return function Wrapper({ children }: { children?: any }) {
    return (
      <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
    );
  };
}

describe('useCreateChunk image eviction', () => {
  let fetchMock: jest.Mock;

  beforeEach(() => {
    jest.useFakeTimers();
    mockSetChunk.mockReset();
    mockGetChunk.mockReset();
    mockSetChunk.mockResolvedValue({
      data: { code: 0, data: { status: 'processing' } },
    });
    mockGetChunk.mockResolvedValue({
      data: {
        code: 0,
        data: {
          id: 'chunk-1',
          content_with_weight: 'aGVsbG8=',
          img_id: 'kb-1-object-key',
        },
      },
    });
    fetchMock = jest.fn().mockResolvedValue({
      ok: true,
      blob: async () => new Blob(['image-bytes']),
    });
    global.fetch = fetchMock as unknown as typeof fetch;
    URL.createObjectURL = jest.fn(
      () => 'blob:cached',
    ) as unknown as typeof URL.createObjectURL;
    URL.revokeObjectURL = jest.fn() as unknown as typeof URL.revokeObjectURL;
  });

  afterEach(() => {
    jest.useRealTimers();
  });

  it('drops the cached image of the chunk it updated', async () => {
    const wrapper = createWrapper();
    // The card renders the backend's img_id, `<dataset_id>-<chunk_id>`.
    const image = renderHook(
      () => useDocumentImageUrl('kb-1-chunk-1', 'doc-1'),
      { wrapper },
    );
    await waitFor(() => expect(image.result.current).toBeTruthy());
    expect(fetchMock).toHaveBeenCalledTimes(1);

    const { result } = renderHook(() => useCreateChunk(), { wrapper });
    let pending: Promise<any>;
    await act(async () => {
      pending = result.current.createChunk({
        chunk_id: 'chunk-1',
        doc_id: 'doc-1',
        kb_id: 'kb-1',
        image_base64: 'aGVsbG8=',
        content_with_weight: 'old text',
      });
      await Promise.resolve();
    });
    expect(mockSetChunk).toHaveBeenCalledTimes(1);
    for (let i = 0; i < 4; i++) {
      await act(async () => {
        jest.advanceTimersByTime(500);
        await Promise.resolve();
        await Promise.resolve();
      });
    }
    await act(async () => {
      await pending;
    });

    await act(async () => {
      renderHook(() => useDocumentImageUrl('kb-1-chunk-1', 'doc-1'), {
        wrapper,
      });
      await Promise.resolve();
    });
    await waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(2));
  });
});
