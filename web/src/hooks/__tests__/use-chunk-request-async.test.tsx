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

// Advance past any legacy poll window so the RED run terminates on the
// assertion, not on a 5s real-timer timeout. Once polling is removed this is a
// no-op for the hook, but harmless for the test.
async function settle() {
  // The legacy poll schedules each retry from inside the previous one, so
  // timers must be advanced in small steps to let each iteration resolve.
  for (let i = 0; i < 20; i++) {
    await act(async () => {
      jest.advanceTimersByTime(500);
      await Promise.resolve();
      await Promise.resolve();
    });
  }
}

// The async write contract is fire-and-forget: POST/PATCH returns immediately
// with "processing", the user is told to check later, and the hook does NOT
// poll the chunk back. Any follow-up GET would be a client-side guess at when
// the background write became visible — the race that produced a 500
// "chunk not found" toast for a just-added chunk.
describe('useCreateChunk fire-and-forget acknowledgement', () => {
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
    expect(outcome.action).toBe('noop');
    expect(mockSetChunk).not.toHaveBeenCalled();
  });

  it('acknowledges a new chunk as submitted without any follow-up GET', async () => {
    const { result } = renderHook(() => useCreateChunk(), { wrapper });
    let pending: Promise<any>;
    await act(async () => {
      pending = result.current.createChunk({
        doc_id: 'doc-1',
        kb_id: 'kb-1',
        content: 'brand new text',
      });
      await Promise.resolve();
    });
    await settle();
    let outcome: any;
    await act(async () => {
      outcome = await pending!;
    });
    expect(outcome.action).toBe('submitted');
    expect(outcome.chunkId).toBe('new-chunk-1');
    expect(message.info).toHaveBeenCalledWith('chunk.processingTip');
    // The defining assertion: no polling means no GET for the pending chunk.
    expect(mockGetChunk).not.toHaveBeenCalled();
  });

  it('submits an edit when a single field differs, still without polling', async () => {
    const { result } = renderHook(() => useCreateChunk(), { wrapper });
    let pending: Promise<any>;
    await act(async () => {
      pending = result.current.createChunk(
        editPayload({ content_with_weight: 'changed text' }),
      );
      await Promise.resolve();
    });
    await settle();
    let outcome: any;
    await act(async () => {
      outcome = await pending!;
    });
    expect(outcome.action).toBe('submitted');
    expect(mockSetChunk).toHaveBeenCalledTimes(1);
    expect(mockGetChunk).not.toHaveBeenCalled();
  });

  it('does not invalidate the chunk list after submitting', async () => {
    const { result } = renderHook(() => useCreateChunk(), { wrapper });
    let pending: Promise<any>;
    await act(async () => {
      pending = result.current.createChunk({
        doc_id: 'doc-1',
        kb_id: 'kb-1',
        content: 'brand new text',
      });
      await Promise.resolve();
    });
    await settle();
    await act(async () => {
      await pending!;
    });
    expect(queryClient.invalidateQueries).not.toHaveBeenCalled();
    expect(mockInvalidateAfterEdit).not.toHaveBeenCalled();
  });

  it('reports failure when the backend does not acknowledge processing', async () => {
    mockCreateChunk.mockResolvedValue({
      data: { code: 0, data: { status: 'done' } },
    });
    const { result } = renderHook(() => useCreateChunk(), { wrapper });
    let outcome: any;
    await act(async () => {
      outcome = await result.current.createChunk({
        doc_id: 'doc-1',
        kb_id: 'kb-1',
        content: 'brand new text',
      });
    });
    expect(outcome.action).toBe('failed');
    expect(mockGetChunk).not.toHaveBeenCalled();
  });
});
