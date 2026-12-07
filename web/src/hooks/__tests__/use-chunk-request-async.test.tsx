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

import message from '@/components/ui/message';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, renderHook } from '@testing-library/react';
import { useCreateChunk } from '../use-chunk-request';

const mockSetChunk = jest.fn();
const mockCreateChunk = jest.fn();
const mockGetChunk = jest.fn();
const mockInvalidateAfterEdit = jest.fn();
const mockEvictDocumentImage = jest.fn();

jest.mock('@/services/knowledge-service', () => ({
  __esModule: true,
  default: {
    setChunk: (...args: unknown[]) => mockSetChunk(...args),
    createChunk: (...args: unknown[]) => mockCreateChunk(...args),
    getChunk: (...args: unknown[]) => mockGetChunk(...args),
  },
}));

jest.mock('@/components/ui/message', () => ({
  __esModule: true,
  default: {
    success: jest.fn(),
    info: jest.fn(),
    error: jest.fn(),
    warning: jest.fn(),
  },
}));

jest.mock('@/components/image', () => ({
  evictDocumentImage: (...args: unknown[]) => mockEvictDocumentImage(...args),
}));

jest.mock('@/ee/hooks/use-chunk-history-cache', () => ({
  useChunkHistoryCache: () => ({
    invalidateAfterEdit: mockInvalidateAfterEdit,
    invalidateAfterSwitch: jest.fn(),
  }),
}));

jest.mock('@/ee/hooks/use-chunk-id-query', () => ({
  useChunkIdQuery: () => undefined,
}));

jest.mock('@/hooks/route-hook', () => ({
  useGetKnowledgeSearchParams: () => ({
    type: '',
    documentId: 'doc-1',
    knowledgeId: 'kb-1',
  }),
}));

jest.mock('@/routes', () => ({ Routes: {} }));

jest.mock('react-i18next', () => ({
  __esModule: true,
  useTranslation: () => ({ t: (key: string) => key }),
  initReactI18next: { type: '3rdParty', init: jest.fn() },
}));

const baseline = {
  id: 'chunk-1',
  chunk_id: 'chunk-1',
  content_with_weight: 'same text',
  important_kwd: ['alpha'],
  question_kwd: [],
  available_int: 1,
  tag_kwd: [],
  tag_feas: {},
  img_id: '',
};

const editPayload = (overrides: Record<string, unknown> = {}) => ({
  chunk_id: 'chunk-1',
  doc_id: 'doc-1',
  kb_id: 'kb-1',
  content_with_weight: 'same text',
  important_kwd: ['alpha'],
  question_kwd: [],
  available_int: 1,
  tag_kwd: [],
  originalChunk: baseline,
  ...overrides,
});

async function tick(ms: number) {
  await act(async () => {
    jest.advanceTimersByTime(ms);
    await Promise.resolve();
    await Promise.resolve();
  });
}

async function exhaustPolling() {
  // The poll loop is bounded; advancing well past its window in small steps
  // lets each scheduled retry resolve before the next timer fires.
  for (let i = 0; i < 20; i++) {
    await tick(500);
  }
}

describe('useCreateChunk async acknowledgement', () => {
  // `any` on purpose: jest.mock files go through a Babel pass that cannot
  // strip imported bindings used as type annotations.
  let queryClient: any;
  let wrapper: ({ children }: { children?: any }) => JSX.Element;

  beforeEach(() => {
    jest.useFakeTimers();
    jest.clearAllMocks();
    mockSetChunk.mockReset();
    mockCreateChunk.mockReset();
    mockGetChunk.mockReset();
    mockSetChunk.mockResolvedValue({
      data: { code: 0, data: { status: 'processing' } },
    });
    mockCreateChunk.mockResolvedValue({
      data: {
        code: 0,
        data: { status: 'processing', chunk: { id: 'new-chunk-1' } },
      },
    });
    mockGetChunk.mockResolvedValue({ data: { code: 0, data: baseline } });
    queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    });
    jest.spyOn(queryClient, 'invalidateQueries');
    wrapper = ({ children }: { children?: any }) => (
      <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
    );
  });

  afterEach(() => {
    jest.useRealTimers();
  });

  it('does not submit when the submitted values match the original chunk', async () => {
    const { result } = renderHook(() => useCreateChunk(), { wrapper });

    let outcome: any;
    await act(async () => {
      outcome = await result.current.createChunk(editPayload());
    });

    expect(mockSetChunk).not.toHaveBeenCalled();
    expect(message.info).toHaveBeenCalledWith('chunk.noChange');
    expect(outcome.action).toBe('noop');
  });

  it('submits when a single field differs, even though the text is identical', async () => {
    mockGetChunk.mockResolvedValue({
      data: { code: 0, data: { ...baseline, available_int: 0 } },
    });
    const { result } = renderHook(() => useCreateChunk(), { wrapper });

    let pending: Promise<any>;
    await act(async () => {
      pending = result.current.createChunk(editPayload({ available_int: 0 }));
      await Promise.resolve();
    });

    expect(mockSetChunk).toHaveBeenCalledTimes(1);
    await exhaustPolling();
    let outcome: any;
    await act(async () => {
      outcome = await pending;
    });
    expect(outcome.action).toBe('completed');
  });

  it('submits when only an image was attached', async () => {
    mockGetChunk.mockResolvedValue({
      data: { code: 0, data: { ...baseline, img_id: 'kb-1-object-key' } },
    });
    const { result } = renderHook(() => useCreateChunk(), { wrapper });

    let pending: Promise<any>;
    await act(async () => {
      pending = result.current.createChunk(
        editPayload({ image_base64: 'aGVsbG8=', doc_id: 'doc-1' }),
      );
      await Promise.resolve();
    });

    expect(mockSetChunk).toHaveBeenCalledTimes(1);
    await exhaustPolling();
    await act(async () => {
      await pending;
    });
  });

  it('reports the chunk state, never a success toast, when a derived field changes', async () => {
    mockGetChunk
      .mockResolvedValueOnce({ data: { code: 0, data: baseline } })
      .mockResolvedValue({
        data: {
          code: 0,
          data: { ...baseline, important_kwd: ['alpha', 'derived'] },
        },
      });
    const { result } = renderHook(() => useCreateChunk(), { wrapper });

    let pending: Promise<any>;
    await act(async () => {
      pending = result.current.createChunk(
        editPayload({ content_with_weight: 'edited text' }),
      );
      await Promise.resolve();
    });
    expect(message.info).toHaveBeenCalledWith('chunk.processingTip');
    expect(message.success).not.toHaveBeenCalledWith('message.created');

    await exhaustPolling();
    let outcome: any;
    await act(async () => {
      outcome = await pending;
    });

    expect(message.success).toHaveBeenCalledWith('chunk.updated');
    expect(outcome.action).toBe('completed');
    expect(mockInvalidateAfterEdit).toHaveBeenCalledTimes(1);
    expect(queryClient.invalidateQueries).toHaveBeenCalledWith({
      queryKey: ['fetchChunkList'],
    });
  });

  it('treats a key-order-only difference as unchanged and stops at the timeout', async () => {
    const reordered = {
      tag_feas: {},
      img_id: '',
      available_int: 1,
      question_kwd: [],
      important_kwd: ['alpha'],
      content_with_weight: 'same text',
      chunk_id: 'chunk-1',
      id: 'chunk-1',
      tag_kwd: [],
    };
    mockGetChunk.mockResolvedValue({ data: { code: 0, data: reordered } });
    const { result } = renderHook(() => useCreateChunk(), { wrapper });

    let pending: Promise<any>;
    await act(async () => {
      pending = result.current.createChunk(
        editPayload({ content_with_weight: 'edited text' }),
      );
      await Promise.resolve();
    });
    await exhaustPolling();
    let outcome: any;
    await act(async () => {
      outcome = await pending;
    });

    expect(message.success).not.toHaveBeenCalledWith('chunk.updated');
    expect(message.info).toHaveBeenCalledWith('chunk.processingLater');
    expect(outcome.action).toBe('processing');
  });

  it('bounds the poll and reports a different message when no change is seen', async () => {
    const { result } = renderHook(() => useCreateChunk(), { wrapper });

    let pending: Promise<any>;
    await act(async () => {
      pending = result.current.createChunk(
        editPayload({ content_with_weight: 'edited text' }),
      );
      await Promise.resolve();
    });
    await exhaustPolling();
    let outcome: any;
    await act(async () => {
      outcome = await pending;
    });

    expect(mockGetChunk.mock.calls.length).toBeLessThanOrEqual(12);
    expect(message.info).toHaveBeenCalledWith('chunk.processingLater');
    expect(message.success).not.toHaveBeenCalledWith('chunk.updated');
    expect(outcome.action).toBe('processing');
    expect(queryClient.invalidateQueries).toHaveBeenCalledWith({
      queryKey: ['fetchChunkList'],
    });
  });

  it('stops polling when the hook unmounts', async () => {
    const { result, unmount } = renderHook(() => useCreateChunk(), { wrapper });

    let pending: Promise<any>;
    await act(async () => {
      pending = result.current.createChunk(
        editPayload({ content_with_weight: 'edited text' }),
      );
      await Promise.resolve();
    });
    await tick(500);
    expect(mockGetChunk).toHaveBeenCalledTimes(1);

    unmount();
    const callsAtUnmount = mockGetChunk.mock.calls.length;
    await exhaustPolling();

    expect(mockGetChunk).toHaveBeenCalledTimes(callsAtUnmount);
    await act(async () => {
      await pending;
    });
  });

  it('polls a newly added chunk by its preallocated id until the row appears', async () => {
    mockGetChunk
      .mockResolvedValueOnce({ data: { code: 0, data: {} } })
      .mockResolvedValue({
        data: {
          code: 0,
          data: { id: 'new-chunk-1', content_with_weight: 'new text' },
        },
      });
    const { result } = renderHook(() => useCreateChunk(), { wrapper });

    let pending: Promise<any>;
    await act(async () => {
      pending = result.current.createChunk({
        content: 'new text',
        doc_id: 'doc-1',
        kb_id: 'kb-1',
      });
      await Promise.resolve();
    });
    expect(mockCreateChunk).toHaveBeenCalledTimes(1);
    await exhaustPolling();
    let outcome: any;
    await act(async () => {
      outcome = await pending;
    });

    expect(outcome.action).toBe('completed');
    expect(outcome.chunkId).toBe('new-chunk-1');
    expect(message.success).toHaveBeenCalledWith('chunk.updated');
  });
});
